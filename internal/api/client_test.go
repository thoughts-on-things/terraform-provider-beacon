package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL+"/", "bcn_secret", "test")
	if err != nil {
		t.Fatal(err)
	}
	client.PollInterval = time.Millisecond
	return client
}

func TestNewClientRejectsBadURLs(t *testing.T) {
	for _, url := range []string{"", "mc.example.com", "ftp://mc.example.com", "https://"} {
		if _, err := NewClient(url, "token", "test"); err == nil {
			t.Errorf("%q was accepted", url)
		}
	}
}

func TestErrorsSayWhatToDo(t *testing.T) {
	for name, tc := range map[string]struct {
		handler http.HandlerFunc
		want    string
	}{
		"issues are listed": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprint(w, `{"error": {"code": "BAD_REQUEST", "message": "not valid", "issues": ["spec.map: no", "spec.chat: no"]}}`)
		}, "not valid:\n  - spec.map: no\n  - spec.chat: no"},
		"old beacon": {http.NotFound, "older than 0.87.0"},
		"redirect": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://elsewhere.example.com/", http.StatusMovedPermanently)
		}, "redirects to https://elsewhere.example.com/"},
		"not a beacon": {func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprint(w, "<html>")
		}, "did not answer like a beacon"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := newTestClient(t, tc.handler).Plan(t.Context(), NewDocument(nil, nil))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestWaitOperation(t *testing.T) {
	// answers plays the responses in order and repeats the last one.
	answers := func(responses ...string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			response := responses[0]
			if len(responses) > 1 {
				responses = responses[1:]
			}
			if response == "down" {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			_, _ = fmt.Fprintf(w, `{"operation": {"status": %q, "errorMessage": "why"}}`, response)
		}
	}

	t.Run("rides out a dashboard that blinks", func(t *testing.T) {
		if err := newTestClient(t, answers("queued", "down", "running", "succeeded")).WaitOperation(t.Context(), "op"); err != nil {
			t.Error(err)
		}
	})
	t.Run("reports a failure", func(t *testing.T) {
		err := newTestClient(t, answers("running", "failed")).WaitOperation(t.Context(), "op")
		if err == nil || !strings.Contains(err.Error(), "failed: why") {
			t.Errorf("got %v", err)
		}
	})
	t.Run("gives up at the deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		defer cancel()
		if err := newTestClient(t, answers("running")).WaitOperation(ctx, "op"); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("got %v", err)
		}
	})
}
