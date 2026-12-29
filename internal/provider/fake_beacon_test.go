package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
)

const (
	adminToken = "bcn_admin"
	readToken  = "bcn_read"
)

// fakeBeacon stands in for a beacon's config API. It follows the rules that
// the provider relies on: settings merge, loadouts match by name, an apply
// needs the current plan's hash, and changing the active loadout restarts the
// server. e2e/ runs the provider against the real thing.
type fakeBeacon struct {
	url string

	mu       sync.Mutex
	spec     map[string]any
	manage   []string
	source   string
	restarts int
	pending  bool // the server doesn't run the saved loadout yet
	// A loadout with this in it never comes back from its restart.
	brokenMOTD string
}

func newFakeBeacon(t *testing.T) *fakeBeacon {
	t.Helper()
	b := &fakeBeacon{manage: []string{}}
	b.set(t, `{
		"loadouts": {"items": []},
		"backups": {
			"schedule": {"enabled": false, "frequency": "daily", "keepDaily": 0},
			"announce": {"enabled": false, "startMessage": "", "finishMessage": ""},
			"capture": {"skipRegenerableCaches": true}
		},
		"map": {"mapMode": "live", "netherCeiling": 104, "vantageMemoryMiB": 512},
		"chat": {"announcer": {"enabled": true, "intervalMinutes": 30, "message": "hi"}}
	}`)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/config", b.export)
	mux.HandleFunc("POST /api/v1/config/plan", b.planOrApply(false))
	mux.HandleFunc("POST /api/v1/config/apply", b.planOrApply(true))
	mux.HandleFunc("GET /api/v1/operations/{id}", b.operation)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	b.url = server.URL
	return b
}

func (b *fakeBeacon) set(t *testing.T, spec string) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.spec = map[string]any{}
	if err := json.Unmarshal([]byte(spec), &b.spec); err != nil {
		t.Fatal(err)
	}
}

// edit changes the live beacon, like someone in the dashboard would.
func (b *fakeBeacon) edit(change func(spec map[string]any)) func() {
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		change(b.spec)
	}
}

func (b *fakeBeacon) export(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.authorize(w, r, false) {
		return
	}
	spec, manage := map[string]any{}, []string{}
	names := r.URL.Query().Get("sections")
	for key, value := range b.spec {
		if names == "" || slices.Contains(strings.Split(names, ","), key) {
			spec[key] = value
			if slices.Contains(b.manage, key) {
				manage = append(manage, key)
			}
		}
	}
	reply(w, http.StatusOK, map[string]any{"config": map[string]any{"manage": manage, "spec": spec}})
}

func (b *fakeBeacon) planOrApply(apply bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if !b.authorize(w, r, apply) {
			return
		}
		var body struct {
			Config struct {
				Manage []string       `json:"manage"`
				Spec   map[string]any `json:"spec"`
			} `json:"config"`
			PlanHash string `json:"planHash"`
			Source   string `json:"source"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			refuse(w, http.StatusBadRequest, "BAD_REQUEST", err.Error())
			return
		}
		next, sections := map[string]any{}, []any{}
		restarts := false
		changedAny := false
		for key, current := range b.spec {
			next[key] = current
			want, declared := body.Config.Spec[key]
			if !declared {
				continue
			}
			if message := invalidLoadouts(key, want); message != "" {
				refuse(w, http.StatusBadRequest, "BAD_REQUEST", message)
				return
			}
			next[key] = merge(current, want)
			changes := diff("", current, next[key])
			sectionRestarts := key == "loadouts" && (len(changes) > 0 || b.pending)
			restarts = restarts || sectionRestarts
			changedAny = changedAny || len(changes) > 0
			section := map[string]any{"section": key, "changes": changes, "notes": []string{}, "restartsServer": sectionRestarts}
			if sectionRestarts {
				section["notes"] = []string{"Restarts the server."}
				section["server"] = []map[string]any{{"path": "MOTD", "to": "do-not-print-me"}}
			}
			sections = append(sections, section)
		}
		slices.Sort(body.Config.Manage)
		var manage any
		if !slices.Equal(body.Config.Manage, b.manage) {
			manage = map[string]any{"from": b.manage, "to": body.Config.Manage}
		}
		hash := fmt.Sprintf("%v|%v|%v", next, manage, restarts)
		plan := map[string]any{
			"sections": sections, "manage": manage, "restartsServer": restarts, "hash": hash,
			"hasChanges": changedAny || restarts || manage != nil,
		}
		if !apply {
			reply(w, http.StatusOK, map[string]any{"plan": plan})
			return
		}
		if body.PlanHash != hash {
			refuse(w, http.StatusConflict, "PLAN_CHANGED", "The beacon changed since this plan was made.")
			return
		}
		b.spec, b.manage = next, body.Config.Manage
		if body.Source != "" {
			b.source = body.Source
		}
		operations := []string{}
		if restarts {
			b.restarts++
			b.pending = b.brokenMOTD != "" && strings.Contains(fmt.Sprint(next["loadouts"]), b.brokenMOTD)
			operations = append(operations, "restart")
		}
		reply(w, http.StatusOK, map[string]any{"plan": plan, "operationIds": operations, "warnings": []string{}})
	}
}

func (b *fakeBeacon) operation(w http.ResponseWriter, _ *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	operation := map[string]any{"status": "succeeded"}
	if b.pending {
		operation = map[string]any{"status": "failed", "errorMessage": "the server never answered"}
	}
	reply(w, http.StatusOK, map[string]any{"operation": operation, "log": []any{}})
}

func (b *fakeBeacon) authorize(w http.ResponseWriter, r *http.Request, admin bool) bool {
	switch r.Header.Get("Authorization") {
	case "Bearer " + adminToken:
		return true
	case "Bearer " + readToken:
		if !admin {
			return true
		}
		refuse(w, http.StatusForbidden, "FORBIDDEN", "This API token is read-only")
	default:
		refuse(w, http.StatusUnauthorized, "UNAUTHORIZED", "Missing or invalid API token")
	}
	return false
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func refuse(w http.ResponseWriter, status int, code, message string) {
	reply(w, status, map[string]any{"error": map[string]any{"code": code, "message": message}})
}

func invalidLoadouts(section string, want any) string {
	if section != "loadouts" {
		return ""
	}
	loadouts := want.(map[string]any)
	names := []any{}
	items, _ := loadouts["items"].([]any)
	for _, item := range items {
		names = append(names, item.(map[string]any)["name"])
	}
	if active := loadouts["active"]; active != nil && !slices.Contains(names, active) {
		return fmt.Sprintf("loadouts.active: no loadout named %q", active)
	}
	return ""
}

// merge overlays the keys of want. Lists of named objects merge by name, and
// a mod's default provider is dropped, as the beacon does.
func merge(current, want any) any {
	switch want := want.(type) {
	case map[string]any:
		out := map[string]any{}
		if have, ok := current.(map[string]any); ok {
			for key, value := range have {
				out[key] = value
			}
		}
		for key, value := range want {
			if key == "env" {
				out[key] = value // replaced as a whole
			} else {
				out[key] = merge(out[key], value)
			}
		}
		return out
	case []any:
		out := []any{}
		have, _ := current.([]any)
		for _, item := range have {
			if name := nameOf(item); name != "" && !slices.ContainsFunc(want, func(w any) bool { return nameOf(w) == name }) {
				out = append(out, item)
			}
		}
		for _, item := range want {
			if name := nameOf(item); name != "" {
				i := slices.IndexFunc(have, func(h any) bool { return nameOf(h) == name })
				if i >= 0 {
					item = merge(have[i], item)
				} else {
					item = merge(nil, item)
				}
			} else if mod, ok := item.(string); ok {
				item = strings.TrimPrefix(mod, "modrinth:")
			}
			out = append(out, item)
		}
		slices.SortFunc(out, func(a, b any) int { return strings.Compare(nameOf(a), nameOf(b)) })
		return out
	}
	return want
}

func nameOf(item any) string {
	entry, _ := item.(map[string]any)
	name, _ := entry["name"].(string)
	return name
}

func diff(path string, from, to any) []map[string]any {
	if reflect.DeepEqual(from, to) {
		return []map[string]any{}
	}
	fromMap, fromOK := asMap(from)
	toMap, toOK := asMap(to)
	if !fromOK || !toOK {
		return []map[string]any{{"path": path, "from": from, "to": to}}
	}
	changes := []map[string]any{}
	for key := range toMap {
		changes = append(changes, diff(strings.TrimPrefix(path+"."+key, "."), fromMap[key], toMap[key])...)
	}
	for key := range fromMap {
		if _, kept := toMap[key]; !kept {
			changes = append(changes, map[string]any{"path": strings.TrimPrefix(path+"."+key, "."), "from": fromMap[key]})
		}
	}
	return changes
}

// asMap views an object, or a list of named objects, as a map.
func asMap(value any) (map[string]any, bool) {
	if entry, ok := value.(map[string]any); ok {
		return entry, true
	}
	items, ok := value.([]any)
	if !ok || len(items) == 0 || nameOf(items[0]) == "" {
		return nil, false
	}
	out := map[string]any{}
	for _, item := range items {
		out[nameOf(item)] = item
	}
	return out, true
}
