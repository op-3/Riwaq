package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"riwaq/agent/internal/engine"
	"riwaq/agent/internal/host"
	"riwaq/agent/internal/ops"
)

const token = "a-secret-of-at-least-thirty-two-characters"

type docker struct{ err error }

func (d docker) Services(context.Context) ([]engine.Service, error) {
	return []engine.Service{{Name: "postgres", State: "running", Health: "healthy"}}, d.err
}

func (d docker) Logs(_ context.Context, name string, _ time.Time, _ int) ([]engine.LogLine, error) {
	if name != "postgres" {
		return nil, engine.ErrUnknown
	}
	return []engine.LogLine{{Stream: "stdout", Text: "ready"}}, d.err
}

func TestAPI(t *testing.T) {
	release, started := make(chan struct{}), make(chan struct{}, 1)
	accept := func(context.Context, map[string]string) error { return nil }
	manager, err := ops.Open(context.Background(), t.TempDir(), map[string]ops.Kind{
		"test.hold": {Steps: []string{"one"}, Check: accept, Run: func(_ context.Context, r *ops.Run) error {
			r.Step("one", "")
			started <- struct{}{}
			<-release
			return &ops.Refused{Code: "disk_full", Detail: "The disk is full."}
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	down := &docker{}
	s := &Server{Version: "1.4.0", Name: "riwaq", Started: time.Now(), Token: token, Docker: down, Ops: manager,
		Resources: func() host.Resources { return host.Resources{Memory: &host.Memory{TotalBytes: 8, AvailableBytes: 4}} }}
	h := s.Handler()
	call := func(method, path, auth, body string) (int, map[string]any, string) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if auth != "" {
			r.Header.Set("Authorization", auth)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out, w.Body.String()
	}
	ok := "Bearer " + token

	// Nothing is said to a caller without the secret, not even whether an address exists.
	for _, auth := range []string{"", "Bearer", "Bearer ", "Bearer wrong", "Basic " + token, token, "Bearer " + token + "x", "Bearer " + token[:len(token)-1]} {
		for _, path := range []string{"/v1/status", "/v1/services", "/v1/operations", "/v1/nothing", "/"} {
			if code, out, _ := call("GET", path, auth, ""); code != 401 || out["code"] != "unauthorized" {
				t.Errorf("%q %s: %d", auth, path, code)
			}
		}
		if code, _, _ := call("POST", "/v1/operations", auth, `{"kind":"test.hold"}`); code != 401 {
			t.Errorf("%q start: %d", auth, code)
		}
	}
	if len(manager.List("", "", 10)) != 0 {
		t.Fatal("an unauthorized request started something")
	}
	// An Agent that was given no secret lets nobody in, rather than everybody.
	if code, _, _ := (func() (int, map[string]any, string) {
		open := (&Server{Token: "", Docker: down, Ops: manager, Resources: s.Resources}).Handler()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/v1/status", nil)
		r.Header.Set("Authorization", "Bearer ")
		open.ServeHTTP(w, r)
		return w.Code, nil, ""
	})(); code != 401 {
		t.Errorf("no secret configured: %d", code)
	}

	if code, out, _ := call("GET", "/v1/status", ok, ""); code != 200 || out["version"] != "1.4.0" || out["name"] != "riwaq" || out["running"] != nil {
		t.Errorf("status: %d %v", code, out)
	}
	if code, out, _ := call("GET", "/v1/services", ok, ""); code != 200 || len(out["services"].([]any)) != 1 {
		t.Errorf("services: %d %v", code, out)
	}
	if code, _, raw := call("GET", "/v1/resources", ok, ""); code != 200 || !strings.Contains(raw, `"cpu":null`) || !strings.Contains(raw, `"availableBytes":4`) {
		t.Errorf("resources: %d %s", code, raw)
	}
	if code, out, _ := call("GET", "/v1/nothing", ok, ""); code != 404 || out["code"] != "not_found" {
		t.Errorf("unknown address: %d", code)
	}
	// Docker's own words stay in the Agent's log.
	down.err = errors.New("dial unix /var/run/docker.sock: permission denied")
	if code, _, raw := call("GET", "/v1/services", ok, ""); code != 502 || strings.Contains(raw, "docker.sock") {
		t.Errorf("docker down: %d %s", code, raw)
	}

	actor := `"actor":{"id":"0190a1b2-0000-7000-8000-000000000001","name":"Noura"}`
	const key = `"key":"11111111-1111-4111-8111-111111111111"`
	for body, want := range map[string]int{
		`{"kind":"shell.run","params":{"command":"id"},` + key + `,` + actor + `}`: 422,
		`{"kind":"test.hold",` + key + `}`:                                         422, // nobody asked
		`{"kind":"test.hold","key":"1",` + actor + `}`:                             422,
		`{"kind":"test.hold",` + key + `,` + actor + `,"command":"id"}`:            400, // a field the Agent does not have
		`{"kind":"test.hold","params":{"a":["b"]},` + key + `,` + actor + `}`:      400,
		`not json`: 400,
		`{"kind":"test.hold","params":{"a":"` + strings.Repeat("x", 70000) + `"},` + key + `,` + actor + `}`: 400,
	} {
		if code, _, raw := call("POST", "/v1/operations", ok, body); code != want {
			t.Errorf("%.60s: %d %s", body, code, raw)
		}
	}
	if len(manager.List("", "", 10)) != 0 {
		t.Fatal("a refused request was recorded")
	}

	body := `{"kind":"test.hold","params":{"to":"second site"},` + key + `,` + actor + `}`
	code, first, _ := call("POST", "/v1/operations", ok, body)
	if code != 202 || first["state"] != "waiting" {
		t.Fatalf("start: %d %v", code, first)
	}
	id := first["id"].(string)
	<-started
	if code, again, _ := call("POST", "/v1/operations", ok, body); code != 202 || again["id"] != id {
		t.Errorf("replay: %d %v", code, again)
	}
	if code, out, _ := call("POST", "/v1/operations", ok, strings.Replace(body, "1111-4111", "2222-4111", 1)); code != 409 || out["code"] != "busy" || out["operation"] != id {
		t.Errorf("second operation: %d %v", code, out)
	}
	if code, out, _ := call("GET", "/v1/status", ok, ""); code != 200 || out["running"].(map[string]any)["id"] != id {
		t.Errorf("status while running: %v", out)
	}
	if code, out, _ := call("POST", "/v1/operations/"+id+"/retry", ok, `{"key":"33333333-3333-4333-8333-333333333333",`+actor+`}`); code != 409 || out["code"] != "not_failed" {
		t.Errorf("retry of a running operation: %d %v", code, out)
	}
	close(release)
	manager.Wait()
	code, got, _ := call("GET", "/v1/operations/"+id, ok, "")
	if code != 200 || got["state"] != "failed" || got["failure"].(map[string]any)["code"] != "disk_full" {
		t.Errorf("finished: %d %v", code, got)
	}
	if code, out, _ := call("GET", "/v1/operations?kind=test&limit=5", ok, ""); code != 200 || len(out["operations"].([]any)) != 1 {
		t.Errorf("history: %d %v", code, out)
	}
	if code, _, _ := call("GET", "/v1/operations/../../etc/passwd", ok, ""); code == 200 {
		t.Errorf("a path was read as an operation: %d", code)
	}
	if code, out, _ := call("GET", "/v1/operations/000000000000ffffffffffffffff", ok, ""); code != 404 || out["code"] != "not_found" {
		t.Errorf("missing operation: %d", code)
	}
}
