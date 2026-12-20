package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/testdb"
	"riwaq/common/httpx"
)

const secret = "a-secret-of-at-least-thirty-two-characters"

// fake is an Agent as the contract describes it, on a real Unix socket.
type fake struct {
	mu      sync.Mutex
	asked   []string // method, path and body of everything that carried the secret
	refused int      // requests without it
	busy    bool
	docker  bool // Docker does not answer the Agent
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+secret {
		f.refused++
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	body, _ := io.ReadAll(r.Body)
	f.asked = append(f.asked, r.Method+" "+r.URL.RequestURI()+" "+string(body))
	say := func(status int, v any) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	op := map[string]any{"id": "0193d5a7f2c1aaaaaaaaaaaaaaaa", "kind": "service.restart", "state": "waiting", "params": map[string]string{"service": "postgres"}, "steps": []any{}, "log": []any{}}
	switch {
	case r.URL.Path == "/v1/status":
		say(200, map[string]any{"version": "1.4.0", "name": "riwaq", "startedAt": "2026-12-01T08:00:00Z", "running": nil})
	case r.URL.Path == "/v1/services" && f.docker:
		say(502, map[string]any{"code": "unavailable", "detail": "dial unix /var/run/docker.sock: connect: permission denied"})
	case r.URL.Path == "/v1/services":
		say(200, map[string]any{"checkedAt": "2026-12-19T10:00:00Z", "services": []map[string]any{
			{"name": "agent", "state": "running", "image": "ghcr.io/x/agent@sha256:aa", "imageId": "sha256:aa"},
			{"name": "postgres", "state": "running", "health": "healthy", "restarts": 1, "image": "postgres:18.7-alpine", "imageId": "sha256:bb"},
			{"name": "keycloak", "state": "running", "restartWith": []string{"postgres"}}}})
	case r.URL.Path == "/v1/resources":
		say(200, map[string]any{"cpu": map[string]any{"usedPercent": 41.5, "cores": 4}, "memory": nil, "disk": nil, "network": nil})
	case r.Method == "POST" && r.URL.Path == "/v1/operations" && f.busy:
		say(409, map[string]any{"code": "busy", "detail": "Another operation is changing the installation.", "operation": "0193d5a7f2c1bbbbbbbbbbbbbbbb"})
	case r.Method == "POST" && r.URL.Path == "/v1/operations" && strings.Contains(string(body), `"service":"mail"`):
		say(422, map[string]any{"code": "unknown_service", "detail": "This installation has no such service."})
	case r.Method == "POST" && r.URL.Path == "/v1/operations":
		say(202, op)
	case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/retry"):
		say(202, op)
	case r.URL.Path == "/v1/operations":
		say(200, map[string]any{"operations": []any{op}})
	case r.URL.Path == "/v1/operations/0193d5a7f2c1aaaaaaaaaaaaaaaa":
		say(200, op)
	default:
		say(404, map[string]any{"code": "not_found"})
	}
}

func code(err error) string {
	var e *httpx.Error
	if errors.As(err, &e) {
		return e.Code
	}
	if err != nil {
		return "other: " + err.Error()
	}
	return ""
}

func TestAdminAndTheAgent(t *testing.T) {
	ctx, pool, dir := context.Background(), testdb.New(t), t.TempDir()
	socket, tokenFile := filepath.Join(dir, "a.sock"), filepath.Join(dir, "token")
	if err := os.WriteFile(tokenFile, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Skipf("no Unix sockets here: %v", err)
	}
	agent := &fake{}
	srv := &http.Server{Handler: agent}
	go srv.Serve(l)
	defer srv.Close()

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var dept uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO departments (name_en, name_ar) VALUES ('IT', 'التقنية') RETURNING id`).Scan(&dept); err != nil {
		t.Fatal(err)
	}
	exec(`WITH r AS (INSERT INTO roles (key, name) VALUES ('dept_ops', 'Department operations') RETURNING id)
		INSERT INTO role_permissions (role_id, area, action, scope) SELECT id, a, x, 'department' FROM r, unnest(ARRAY['monitoring','agent']) a, unnest(ARRAY['view','change']) x`)
	actor := func(email, role string, d *uuid.UUID) *authz.Actor {
		return testdb.Actor(t, pool, authz.Actor{ID: testdb.Admin(t, pool, email, role, d), Name: "Noura Al-Harbi", AuthTime: time.Now()})
	}
	root, watcher := actor("root@x.example", "super_admin", nil), actor("sec@x.example", "security_admin", nil)
	limited, nobody := actor("dept@x.example", "dept_ops", &dept), actor("user@x.example", "user_admin", nil)

	s := NewService(pool, New(socket, tokenFile))
	key := uuid.MustParse("11111111-1111-4111-8111-111111111111")

	h, err := s.Health(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if h.Agent.State != "connected" || h.Agent.Version != "1.4.0" || len(h.Services) != 3 || h.CheckedAt == nil || h.Resources == nil || h.Resources.CPU.Cores != 4 || h.Resources.Memory != nil {
		t.Errorf("health: %+v", h)
	}
	if h.Services[0].Restartable || !h.Services[1].Restartable {
		t.Errorf("restartable: %+v", h.Services)
	}
	if !slices.Equal(h.Services[1].Followers, []string{"keycloak"}) || h.Services[2].Followers == nil || len(h.Services[2].Followers) != 0 {
		t.Errorf("followers: %+v", h.Services)
	}
	// What actually runs (image names and digests) is the Agent's to know; the page is not told.
	if raw, _ := json.Marshal(h); strings.Contains(string(raw), "sha256") || strings.Contains(string(raw), "ghcr.io") {
		t.Errorf("health tells images: %s", raw)
	}

	// Who may look, who may act. A permission limited to a department does not reach the server.
	if _, err := s.Health(ctx, watcher); err != nil {
		t.Errorf("a viewer was refused: %v", err)
	}
	for name, a := range map[string]*authz.Actor{"limited to a department": limited, "no monitoring permission": nobody} {
		if _, err := s.Health(ctx, a); code(err) != "forbidden" {
			t.Errorf("%s read health: %v", name, err)
		}
		if _, err := s.Agent(ctx, a); code(err) != "forbidden" {
			t.Errorf("%s read the Agent: %v", name, err)
		}
		if _, err := s.Operations(ctx, a, "", "", 10); code(err) != "forbidden" {
			t.Errorf("%s read operations: %v", name, err)
		}
	}
	before := len(agent.asked)
	for name, a := range map[string]*authz.Actor{"viewer": watcher, "limited to a department": limited, "no monitoring permission": nobody} {
		if _, err := s.Restart(ctx, a, "postgres", key); code(err) != "forbidden" {
			t.Errorf("%s restarted a service: %v", name, err)
		}
		if _, err := s.Retry(ctx, a, "0193d5a7f2c1aaaaaaaaaaaaaaaa", key); code(err) != "forbidden" {
			t.Errorf("%s retried an operation: %v", name, err)
		}
	}
	// Names that are not names never reach the Agent.
	for _, name := range []string{"", "Postgres", "../admin", "a b", "postgres;id", strings.Repeat("a", 70)} {
		if _, err := s.Restart(ctx, root, name, key); code(err) != "not_found" {
			t.Errorf("restart %q: %v", name, err)
		}
	}
	if _, err := s.Restart(ctx, root, "postgres", uuid.Nil); code(err) != "invalid" {
		t.Errorf("restart without a key: %v", err)
	}
	for _, id := range []string{"", "1", "../0193d5a7f2c1aaaaaaaaaaaaaaaa", "0193D5A7F2C1AAAAAAAAAAAAAAAA"} {
		if _, err := s.Operation(ctx, root, id); code(err) != "not_found" {
			t.Errorf("operation %q: %v", id, err)
		}
	}
	if _, err := s.Operations(ctx, root, "service; drop", "", 10); code(err) != "bad_filter" {
		t.Errorf("filter: %v", err)
	}
	if len(agent.asked) != before {
		t.Fatalf("the Agent was asked for something that should have stopped in Admin: %v", agent.asked[before:])
	}

	// A restart carries who asked and the key, and is recorded.
	op, err := s.Restart(ctx, root, "postgres", key)
	if err != nil || op.ID != "0193d5a7f2c1aaaaaaaaaaaaaaaa" {
		t.Fatalf("restart: %+v %v", op, err)
	}
	sent := agent.asked[len(agent.asked)-1]
	for _, want := range []string{"POST /v1/operations ", `"kind":"service.restart"`, `"params":{"service":"postgres"}`, `"key":"` + key.String() + `"`, `"id":"` + root.ID.String() + `"`, `"name":"Noura Al-Harbi"`} {
		if !strings.Contains(sent, want) {
			t.Errorf("the request lacks %s: %s", want, sent)
		}
	}
	if _, err := s.Restart(ctx, root, "mail", key); code(err) != "agent_unknown_service" {
		t.Errorf("unknown service: %v", err)
	}
	agent.busy = true
	_, err = s.Restart(ctx, root, "postgres", key)
	var he *httpx.Error
	if !errors.As(err, &he) || he.Status != 409 || he.Code != "agent_busy" || he.Fields["operation"] != "0193d5a7f2c1bbbbbbbbbbbbbbbb" {
		t.Errorf("busy: %+v", err)
	}
	agent.busy = false
	if _, err := s.Retry(ctx, root, "0193d5a7f2c1aaaaaaaaaaaaaaaa", key); err != nil {
		t.Errorf("retry: %v", err)
	}
	var trail string
	if err := pool.QueryRow(ctx, `SELECT string_agg(action || ':' || outcome || ':' || resource_id || ':' || coalesce(context->>'operation', '') || ':' || coalesce(context->>'reason', ''), ' ' ORDER BY at, id)
		FROM audit_events WHERE actor_id = $1`, root.ID).Scan(&trail); err != nil {
		t.Fatal(err)
	}
	want := "service.restart:ok:postgres:0193d5a7f2c1aaaaaaaaaaaaaaaa: service.restart:failed:mail::agent_unknown_service service.restart:failed:postgres::agent_busy operation.retry:ok:0193d5a7f2c1aaaaaaaaaaaaaaaa:0193d5a7f2c1aaaaaaaaaaaaaaaa:"
	if trail != want {
		t.Errorf("audit trail:\n got %s\nwant %s", trail, want)
	}
	if list, err := s.Operations(ctx, root, "service", "", 10); err != nil || len(list) != 1 {
		t.Errorf("operations: %v %v", list, err)
	}
	// The security administrator's role sees the server's health but not the Agent's operations.
	if _, err := s.Operations(ctx, watcher, "", "", 10); code(err) != "forbidden" {
		t.Errorf("a role without the agent area read operations: %v", err)
	}
	if _, err := s.Operation(ctx, root, "0193d5a7f2c1cccccccccccccccc"); code(err) != "not_found" {
		t.Errorf("missing operation: %v", err)
	}

	// The Agent answers but Docker does not: the page says the state is unknown, and Docker's words stay away.
	agent.docker = true
	if h, err := s.Health(ctx, root); err != nil || h.Agent.State != "unreachable" || len(h.Services) != 0 {
		t.Errorf("docker down: %+v %v", h, err)
	}
	agent.docker = false

	// A wrong secret, a stopped Agent and an installation without one are three states, none of them a crash.
	wrong := filepath.Join(dir, "wrong")
	os.WriteFile(wrong, []byte("not the secret"), 0o600)
	if h, err := NewService(pool, New(socket, wrong)).Health(ctx, root); err != nil || h.Agent.State != "unreachable" || agent.refused != 1 {
		t.Errorf("wrong secret: %+v %v", h, err)
	}
	if h, err := NewService(pool, New(filepath.Join(dir, "none.sock"), tokenFile)).Health(ctx, root); err != nil || h.Agent.State != "unreachable" {
		t.Errorf("stopped agent: %+v %v", h, err)
	}
	none := NewService(pool, New("", ""))
	if h, err := none.Health(ctx, root); err != nil || h.Agent.State != "absent" || h.Services == nil {
		t.Errorf("no agent: %+v %v", h, err)
	}
	if _, err := none.Restart(ctx, root, "postgres", key); code(err) != "agent_absent" {
		t.Errorf("restart without an agent: %v", err)
	}
	var attempts int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'service.restart' AND outcome = 'failed' AND context->>'reason' = 'agent_absent'`).Scan(&attempts); err != nil || attempts != 1 {
		t.Errorf("the attempt without an Agent was recorded %d times: %v", attempts, err)
	}
	if _, err := none.Health(ctx, nobody); code(err) != "forbidden" {
		t.Errorf("permission is checked before the Agent is: %v", err)
	}
}
