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
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/testdb"
	"riwaq/common/httpx"
)

func TestAppsOfTheCatalog(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	dir := t.TempDir()
	socket, tokenFile := filepath.Join(dir, "a.sock"), filepath.Join(dir, "token")
	os.WriteFile(tokenFile, []byte(secret), 0o600)
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Skipf("no Unix sockets here: %v", err)
	}
	var asked struct {
		Kind   string
		Params map[string]string
	}
	app := func(id, path string, needs, extra, services []string) map[string]any {
		return map[string]any{"id": id, "component": "meet", "name": map[string]string{"en": id, "ar": id}, "path": path, "needs": needs, "extra": extra, "services": services}
	}
	release := map[string]any{"version": "0.2.0", "published": "2026-12-01T08:00:00Z", "apps": []string{"meet-media"},
		"components": map[string]any{"meet": map[string]any{"version": "0.2.0", "size": 100}, "livekit": map[string]any{"version": "1.14.1", "size": 20}},
		"catalog":    []any{app("meet", "/meet/", nil, nil, []string{"meet"}), app("meet-media", "/", []string{"meet"}, []string{"livekit"}, []string{"livekit"})}}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/status":
			json.NewEncoder(w).Encode(map[string]any{"version": "0.2.0", "name": "riwaq-01", "startedAt": "2026-12-01T08:00:00Z", "release": release})
		case r.Method == "POST" && r.URL.Path == "/v1/operations":
			body, _ := io.ReadAll(r.Body)
			asked.Params = nil
			json.Unmarshal(body, &asked)
			w.WriteHeader(http.StatusAccepted)
			json.NewEncoder(w).Encode(map[string]any{"id": "op-app", "kind": asked.Kind, "state": "waiting"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})}
	go srv.Serve(l)
	defer srv.Close()

	actor := func(email, role string, at time.Time) *authz.Actor {
		return testdb.Actor(t, pool, authz.Actor{ID: testdb.Admin(t, pool, email, role, nil), Name: email, AuthTime: at})
	}
	root, stale, guard := actor("root@x.example", "super_admin", time.Now()), actor("old@x.example", "super_admin", time.Now().Add(-time.Hour)), actor("guard@x.example", "security_admin", time.Now())
	s := NewService(pool, New(socket, tokenFile))
	s.AdminURL, s.PortalURL = "https://admin.wahat.example", "https://portal.wahat.example"

	v, err := s.Catalog(ctx, root)
	if err != nil || len(v.Apps) != 2 {
		t.Fatalf("%+v %v", v, err)
	}
	// A part is installed when the Agent says so: nothing else knows it. It has no address, and its size counts its image.
	if m, p := v.Apps[0], v.Apps[1]; m.Installed || m.Suggested != "meet.wahat.example" || !p.Installed || p.Suggested != "" || p.Size != 120 {
		t.Errorf("%+v", v.Apps)
	}

	in := AppInput{Host: " Meet.Wahat.example ", With: []string{"meet-media", "meet-recording"}, MediaAddress: "203.0.113.24", Key: uuid.New()}
	if _, err := s.InstallApp(ctx, guard, "meet", in); !errors.Is(err, httpx.ErrForbidden) || asked.Kind != "" {
		t.Fatalf("without the right: %v", err)
	}
	if _, err := s.InstallApp(ctx, root, "meet", in); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"app": "meet", "backup": "no", "host": "meet.wahat.example", "with": "meet-media,meet-recording", "mediaIP": "203.0.113.24"}
	if asked.Kind != "app.install" || len(asked.Params) != len(want) {
		t.Fatalf("asked %+v", asked)
	}
	for k, w := range want {
		if asked.Params[k] != w {
			t.Errorf("%s = %q", k, asked.Params[k])
		}
	}
	bad := in
	bad.With = []string{"meet-media,drive"}
	asked.Kind = ""
	if _, err := s.InstallApp(ctx, root, "meet", bad); !errors.Is(err, httpx.ErrNotFound) || asked.Kind != "" {
		t.Errorf("a list hidden in a name: %v", err)
	}

	// Removing: keeping the data is the default; deleting it needs a recent sign-in.
	var he *httpx.Error
	if _, err := s.RemoveApp(ctx, guard, "meet", false, false, uuid.New()); !errors.Is(err, httpx.ErrForbidden) {
		t.Errorf("without the right: %v", err)
	}
	if _, err := s.RemoveApp(ctx, stale, "meet", true, false, uuid.New()); !errors.As(err, &he) || he.Code != "fresh_signin_required" || asked.Kind != "" {
		t.Errorf("deleting after an old sign-in: %v", err)
	}
	if _, err := s.RemoveApp(ctx, root, "meet", false, false, uuid.New()); err != nil || asked.Kind != "app.remove" || asked.Params["data"] != "keep" || asked.Params["backup"] != "no" {
		t.Errorf("%+v %v", asked, err)
	}
	if _, err := s.RemoveApp(ctx, root, "meet", true, false, uuid.New()); err != nil || asked.Params["data"] != "delete" {
		t.Errorf("%+v %v", asked, err)
	}
	var n int
	pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'app.remove' AND context->>'operation' = 'op-app'`).Scan(&n)
	if n != 2 {
		t.Errorf("audited %d times", n)
	}
}

func TestNoSuggestionWithoutADomain(t *testing.T) {
	s := &Admin{AdminURL: "https://riwaq.example/admin", PortalURL: "https://riwaq.example"}
	if layout, address, parent := s.layout(); layout != "single-domain" || address != "https://riwaq.example" || parent != "" {
		t.Error(layout, address, parent)
	}
}
