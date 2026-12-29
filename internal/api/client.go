// Package api is a client for a beacon's configuration API
// (https://beacon-mc.io/docs/manage/config-as-code). The beacon validates,
// plans and applies documents itself; this package only carries them.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	apiVersion = "beacon-mc.io/v1"
	kind       = "Beacon"

	requestTimeout = 2 * time.Minute
)

// Document is a beacon.yaml document.
type Document struct {
	APIVersion string         `json:"apiVersion"`
	Kind       string         `json:"kind"`
	Manage     []string       `json:"manage"`
	Spec       map[string]any `json:"spec"`
}

// NewDocument returns a document that sets spec and locks the manage sections.
func NewDocument(spec map[string]any, manage []string) Document {
	if manage == nil {
		manage = []string{} // null is not a list to the API
	}
	return Document{APIVersion: apiVersion, Kind: kind, Manage: manage, Spec: spec}
}

// Change is one setting a plan would change. Its values are left out on
// purpose: they can hold secrets, and nothing here prints them.
type Change struct {
	Path string `json:"path"`
}

// SectionPlan is what a plan changes in one section.
type SectionPlan struct {
	Section        string   `json:"section"`
	Changes        []Change `json:"changes"`
	Server         []Change `json:"server"`
	Notes          []string `json:"notes"`
	RestartsServer bool     `json:"restartsServer"`
}

// Plan is what applying a document would change.
type Plan struct {
	Sections []SectionPlan `json:"sections"`
	// Manage is the change to the locked sections, or nil when there is none.
	Manage *struct {
		From []string `json:"from"`
		To   []string `json:"to"`
	} `json:"manage"`
	HasChanges     bool `json:"hasChanges"`
	RestartsServer bool `json:"restartsServer"`
	// Hash identifies the changes. Apply refuses a hash that no longer matches.
	Hash string `json:"hash"`
}

// ApplyResult is what an apply did.
type ApplyResult struct {
	OperationIDs []string `json:"operationIds"`
	Warnings     []string `json:"warnings"`
}

// Error is a refusal from the beacon.
type Error struct {
	Status  int      `json:"-"`
	Code    string   `json:"code"`
	Message string   `json:"message"`
	Issues  []string `json:"issues"`
}

func (e *Error) Error() string {
	if len(e.Issues) == 0 {
		return e.Message
	}
	return e.Message + ":\n  - " + strings.Join(e.Issues, "\n  - ")
}

// IsInvalid reports whether the beacon rejected the document itself.
func IsInvalid(err error) bool {
	var apiErr *Error
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest
}

// Client talks to one beacon.
type Client struct {
	base      string
	token     string
	userAgent string
	http      *http.Client
	// PollInterval is how often WaitOperation checks on an operation.
	PollInterval time.Duration
}

// NewClient returns a client for the beacon at rawURL.
func NewClient(rawURL, token, userAgent string) (*Client, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("%q is not an http:// or https:// URL", rawURL)
	}
	return &Client{
		base:      strings.TrimRight(rawURL, "/"),
		token:     token,
		userAgent: userAgent,
		http: &http.Client{
			Timeout: requestTimeout,
			// A redirect turns a POST into a GET and drops the token on another
			// host, so report it instead of following it.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		PollInterval: 2 * time.Second,
	}, nil
}

// Export returns the beacon's current configuration, for every section when
// none are named.
func (c *Client) Export(ctx context.Context, sections ...string) (Document, error) {
	route := "/config"
	if len(sections) > 0 {
		route += "?sections=" + url.QueryEscape(strings.Join(sections, ","))
	}
	var out struct {
		Config Document `json:"config"`
	}
	err := c.call(ctx, http.MethodGet, route, nil, &out)
	return out.Config, err
}

// Plan returns what applying doc would change. It changes nothing.
func (c *Client) Plan(ctx context.Context, doc Document) (Plan, error) {
	var out struct {
		Plan Plan `json:"plan"`
	}
	err := c.call(ctx, http.MethodPost, "/config/plan", map[string]any{"config": doc}, &out)
	return out.Plan, err
}

// Apply applies doc if the beacon still matches the plan with planHash. The
// source is shown next to the locked sections in the dashboard.
func (c *Client) Apply(ctx context.Context, doc Document, planHash, source string) (ApplyResult, error) {
	body := map[string]any{"config": doc, "planHash": planHash}
	if source != "" {
		body["source"] = source
	}
	var out ApplyResult
	err := c.call(ctx, http.MethodPost, "/config/apply", body, &out)
	return out, err
}

// WaitOperation follows a server restart until it ends or ctx does.
func (c *Client) WaitOperation(ctx context.Context, id string) error {
	var lastErr error
	for {
		var out struct {
			Operation struct {
				Status       string `json:"status"`
				ErrorMessage string `json:"errorMessage"`
			} `json:"operation"`
		}
		err := c.call(ctx, http.MethodGet, "/operations/"+url.PathEscape(id), nil, &out)
		var apiErr *Error
		switch {
		case errors.As(err, &apiErr) && apiErr.Status < 500:
			return err
		case err != nil:
			lastErr = err // The dashboard can blink during a restart: keep asking.
		case out.Operation.Status == "succeeded":
			return nil
		case out.Operation.Status == "failed", out.Operation.Status == "canceled":
			return fmt.Errorf("the server restart %s: %s", out.Operation.Status, out.Operation.ErrorMessage)
		default:
			lastErr = nil
		}
		select {
		case <-ctx.Done():
			return errors.Join(fmt.Errorf("gave up waiting for the server restart (operation %s): %w", id, ctx.Err()), lastErr)
		case <-time.After(c.PollInterval):
		}
	}
}

func (c *Client) call(ctx context.Context, method, route string, body, out any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/api/v1"+route, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("could not reach the beacon: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	payload, err := io.ReadAll(res.Body)
	if err != nil {
		return fmt.Errorf("could not read the beacon's response: %w", err)
	}

	if res.StatusCode == http.StatusOK {
		if err := json.Unmarshal(payload, out); err != nil {
			return fmt.Errorf("%s did not answer like a beacon: %w", c.base, err)
		}
		return nil
	}
	return c.refusal(res, payload)
}

// refusal turns a response that isn't 200 into an error that says what to do.
func (c *Client) refusal(res *http.Response, payload []byte) error {
	var out struct {
		Error *Error `json:"error"`
	}
	if json.Unmarshal(payload, &out) == nil && out.Error != nil && out.Error.Message != "" {
		out.Error.Status = res.StatusCode
		return out.Error
	}
	message := fmt.Sprintf("%s answered with HTTP %d", c.base, res.StatusCode)
	switch {
	case res.StatusCode == http.StatusNotFound:
		message = c.base + " has no config API. Check the URL, and update the beacon if it is older than 0.87.0."
	case res.StatusCode >= 300 && res.StatusCode < 400:
		message = fmt.Sprintf("%s redirects to %s. Set the provider's url to the beacon's own address.", c.base, res.Header.Get("Location"))
	}
	return &Error{Status: res.StatusCode, Message: message}
}
