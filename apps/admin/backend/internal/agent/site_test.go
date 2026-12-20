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

func TestDomainsAndSiteChange(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	dir := t.TempDir()
	socket, tokenFile := filepath.Join(dir, "a.sock"), filepath.Join(dir, "token")
	os.WriteFile(tokenFile, []byte(secret), 0o600)
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Skipf("no Unix sockets here: %v", err)
	}
	var asked map[string]any
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/status":
			json.NewEncoder(w).Encode(map[string]any{"version": "1.4.0", "name": "riwaq-01", "startedAt": "2026-12-01T08:00:00Z"})
		case r.Method == "POST" && r.URL.Path == "/v1/operations":
			body, _ := io.ReadAll(r.Body)
			json.Unmarshal(body, &asked)
			w.WriteHeader(http.StatusAccepted)
			json.NewEncoder(w).Encode(map[string]any{"id": "op-site", "kind": "site.change", "state": "waiting"})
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
	s.AdminURL, s.PortalURL, s.SSOURL, s.DriveURL, s.TLS = "https://riwaq.wahat.example:8443/admin", "https://riwaq.wahat.example:8443", "https://riwaq.wahat.example:8443/sso", "https://riwaq.wahat.example:8443/drive", "it@wahat.example"

	d, err := s.Domains(ctx, root)
	if err != nil || d.Layout != "single-domain" || len(d.Domains) != 4 || d.Certificate != "public" || d.Email != "it@wahat.example" || d.Agent.State != "connected" {
		t.Fatalf("domains: %+v %v", d, err)
	}
	if _, err := s.Domains(ctx, guard); !errors.Is(err, httpx.ErrForbidden) {
		t.Fatalf("security admin: %v", err)
	}

	in := SiteInput{Layout: "subdomains", AdminHost: "admin.wahat.example", SSOHost: "id.wahat.example", PortalHost: "portal.wahat.example", DriveHost: "drive.wahat.example", Email: "it@wahat.example", Key: uuid.New()}
	var he *httpx.Error
	if _, err := s.ChangeSite(ctx, stale, in); !errors.As(err, &he) || he.Code != "fresh_signin_required" || asked != nil {
		t.Fatalf("stale sign-in: %v", err)
	}
	if _, err := s.ChangeSite(ctx, guard, in); !errors.Is(err, httpx.ErrForbidden) || asked != nil {
		t.Fatalf("security admin: %v", err)
	}
	op, err := s.ChangeSite(ctx, root, in)
	if err != nil || op.ID != "op-site" {
		t.Fatal(op, err)
	}
	params, _ := asked["params"].(map[string]any)
	want := map[string]any{"layout": "subdomains", "adminHost": "admin.wahat.example", "ssoHost": "id.wahat.example", "portalHost": "portal.wahat.example",
		"driveHost": "drive.wahat.example", "tls": "auto", "email": "it@wahat.example", "port": "8443"}
	if asked["kind"] != "site.change" || len(params) != len(want) {
		t.Fatalf("asked %v", asked)
	}
	for k, v := range want {
		if params[k] != v {
			t.Errorf("%s = %v, want %v", k, params[k], v)
		}
	}
	var n int
	pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'site.change' AND context->>'operation' = 'op-site'`).Scan(&n)
	if n != 1 {
		t.Errorf("audited %d times", n)
	}
	// With an uploaded certificate, the kind stays and no address for a certificate authority is sent.
	s.TLS, asked = "/certs/site.pem /certs/site.key", nil
	in.Key = uuid.New()
	if _, err := s.ChangeSite(ctx, root, in); err != nil {
		t.Fatal(err)
	}
	if params, _ := asked["params"].(map[string]any); params["tls"] != "own" || params["email"] != nil {
		t.Fatalf("own: %v", params)
	}
}
