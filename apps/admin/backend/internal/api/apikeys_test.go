package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/apikeys"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/security"
	"riwaq/admin/internal/testdb"
	"riwaq/common/httpx"
)

func TestAPIKeys(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	keys, sec := apikeys.New(pool), security.New(pool)
	h := (&Server{Pool: pool, PublicURL: "https://riwaq.example/admin", APIKeys: keys, Security: sec}).Handler()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	roleID := func(key string) (id uuid.UUID) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT id FROM roles WHERE key = $1`, key).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	code := func(err error) string {
		if e, is := err.(*httpx.Error); is {
			return e.Code
		}
		if err != nil {
			return err.Error()
		}
		return ""
	}
	exec(`WITH r AS (INSERT INTO roles (key, name) VALUES ('settings_only', 'Settings only') RETURNING id)
		INSERT INTO role_permissions (role_id, area, action, scope) SELECT id, 'settings', x, 'all' FROM r, unnest(ARRAY['view','change']) x`)
	exec(`WITH r AS (INSERT INTO roles (key, name, require_fresh_signin) VALUES ('mixed', 'Mixed', true) RETURNING id)
		INSERT INTO role_permissions (role_id, area, action, scope) SELECT id, a, x, s FROM r, (VALUES ('audit','view','all'), ('audit','change','all'), ('people','view','department')) v(a, x, s)`)
	root := testdb.Actor(t, pool, authz.Actor{ID: testdb.Admin(t, pool, "root@x.example", "super_admin", nil), Name: "Root", AuthTime: time.Now()})
	limited := testdb.Actor(t, pool, authz.Actor{ID: testdb.Admin(t, pool, "settings@x.example", "settings_only", nil), Name: "S", AuthTime: time.Now()})
	auditor := testdb.Actor(t, pool, authz.Actor{ID: testdb.Admin(t, pool, "auditor@x.example", "auditor", nil), Name: "A", AuthTime: time.Now()})

	call := func(method, key, path, ip string) (int, string) {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader("{}"))
		req.RemoteAddr = ip + ":4000"
		if key != "" {
			req.Header.Set("Authorization", key)
		}
		if method != "GET" { // as a program that knows what the browser sends
			req.Header.Set("Origin", "https://riwaq.example")
			req.Header.Set("X-Riwaq-Request", "1")
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var p struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &p)
		return rec.Code, p.Code
	}
	want := func(what string, status int, wantCode string, gotStatus int, gotCode string) {
		t.Helper()
		if gotStatus != status || gotCode != wantCode {
			t.Errorf("%s: got %d %q, want %d %q", what, gotStatus, gotCode, status, wantCode)
		}
	}
	const office, outside = "203.0.113.7", "198.51.100.9"

	// Who may make a key, and for which role.
	if _, err := keys.Create(ctx, auditor, apikeys.Input{Name: "x", RoleID: roleID("auditor"), Days: 30}); code(err) != "forbidden" {
		t.Errorf("someone without the settings permission made a key: %v", err)
	}
	if _, err := keys.Create(ctx, limited, apikeys.Input{Name: "x", RoleID: roleID("super_admin"), Days: 30}); code(err) != "escalation" {
		t.Errorf("a key for a role that holds more than its maker: %v", err)
	}
	if _, err := keys.Create(ctx, limited, apikeys.Input{Name: "x", RoleID: roleID("auditor"), Days: 30}); code(err) != "escalation" {
		t.Errorf("a key for a role its maker does not hold: %v", err)
	}
	for _, in := range []apikeys.Input{{Name: " ", RoleID: roleID("auditor"), Days: 30}, {Name: "x", RoleID: roleID("auditor"), Days: 3650}, {Name: "x", RoleID: roleID("auditor")}, {Name: "x", RoleID: uuid.New(), Days: 30}, {Name: strings.Repeat("x", 81), RoleID: roleID("auditor"), Days: 30}} {
		if _, err := keys.Create(ctx, root, in); code(err) != "invalid" {
			t.Errorf("%+v was accepted: %v", in, err)
		}
	}
	made, err := keys.Create(ctx, root, apikeys.Input{Name: " Report tool ", RoleID: roleID("auditor"), Days: 30})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(made.Key, "rwq_") || len(made.Key) != 47 || time.Until(made.ExpiresAt).Round(time.Hour) != 30*24*time.Hour {
		t.Errorf("key %d characters, expires %v", len(made.Key), made.ExpiresAt)
	}
	bearer := "Bearer " + made.Key

	// Only a fingerprint is kept, and the key is in no record.
	var stored []byte
	var tail, everything string
	if err := pool.QueryRow(ctx, `SELECT hash, tail, (SELECT string_agg(k::text, ' ') FROM api_keys k) || (SELECT string_agg(e::text, ' ') FROM audit_events e) FROM api_keys WHERE id = $1`, made.ID).Scan(&stored, &tail, &everything); err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256([]byte(made.Key)); string(stored) != string(sum[:]) || tail != made.Key[43:] {
		t.Error("the stored fingerprint or tail is wrong")
	}
	if strings.Contains(everything, made.Key[4:]) || strings.Contains(everything, made.Key[4:40]) {
		t.Error("the key itself was stored")
	}
	state, err := keys.State(ctx, root)
	if err != nil || state.Enabled || len(state.Keys) != 1 || state.Keys[0].Name != "Report tool" || state.Keys[0].LastUsedAt != nil || state.Keys[0].RoleName != "Auditor" {
		t.Fatalf("state %+v, %v", state, err)
	}
	if _, err := keys.State(ctx, auditor); code(err) != "forbidden" {
		t.Errorf("someone without the settings permission listed keys: %v", err)
	}

	// Off until switched on; then only from a trusted network.
	st, c := call("GET", bearer, "/audit", office)
	want("while API access is off", 403, "api_off", st, c)
	if err := keys.SetEnabled(ctx, auditor, true); code(err) != "forbidden" {
		t.Errorf("someone without the settings permission switched access on: %v", err)
	}
	if err := keys.SetEnabled(ctx, root, true); err != nil {
		t.Fatal(err)
	}
	st, c = call("GET", bearer, "/audit", office)
	want("with no trusted network", 403, "network_not_allowed", st, c)
	if err := sec.Add(ctx, root, security.NetworkInput{Kind: "trusted", Name: "Office", CIDR: "203.0.113.0/24"}); err != nil {
		t.Fatal(err)
	}
	st, c = call("GET", bearer, "/audit", outside)
	want("from outside the trusted network", 403, "network_not_allowed", st, c)
	st, c = call("GET", bearer, "/audit", office)
	want("reading what the role can view", 200, "", st, c)
	st, c = call("GET", bearer, "/audit/export", office)
	want("an export the role can view", 200, "", st, c)

	// It is its role, read only, and not a person.
	st, c = call("GET", bearer, "/security/networks", office)
	want("reading what the role can't view", 403, "forbidden", st, c)
	st, c = call("PUT", bearer, "/audit/keep", office)
	want("changing something", 403, "key_read_only", st, c)
	st, c = call("DELETE", bearer, "/settings/api-keys/"+made.ID.String(), office)
	want("revoking itself", 403, "key_read_only", st, c)
	for _, path := range []string{"/me", "/notifications", "/settings/api-keys"} {
		st, c = call("GET", bearer, path, office)
		want("a person's own "+path, 403, "key_not_person", st, c)
	}
	for what, header := range map[string]string{"a wrong key": "Bearer " + made.Key[:46] + "-", "no prefix": "Bearer " + made.Key[4:], "another scheme": "Basic " + made.Key,
		"an empty key": "Bearer ", "a huge key": "Bearer rwq_" + strings.Repeat("a", 5000), "a key with a space": "Bearer  " + made.Key} {
		st, c = call("GET", header, "/audit", office)
		want(what, 401, "bad_key", st, c)
	}
	var used *time.Time
	if err := pool.QueryRow(ctx, `SELECT last_used_at FROM api_keys WHERE id = $1`, made.ID).Scan(&used); err != nil || used == nil {
		t.Errorf("last use was not recorded: %v", err)
	}
	var written int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'audit.export' AND actor_name = 'API key: Report tool' AND actor_id = $1`, made.ID).Scan(&written); err != nil || written != 1 {
		t.Errorf("the export by the key is recorded %d times: %v", written, err)
	}

	// A role's limits carry over: "own department" gives a key nothing, and a role that needs a fresh sign-in can't change through a key.
	mixed, err := keys.Create(ctx, root, apikeys.Input{Name: "Mixed", RoleID: roleID("mixed"), Days: 365})
	if err != nil {
		t.Fatal(err)
	}
	a, err := keys.Actor(ctx, mixed.Key, authz.Actor{Trusted: true})
	if err != nil || !a.Key {
		t.Fatal(err)
	}
	if r, err := a.Can("audit", authz.View); err != nil || !r.All {
		t.Errorf("the key can't view what its role views: %v", err)
	}
	if _, err := a.Can("people", authz.View); code(err) != "forbidden" {
		t.Errorf("an own-department permission reached a key: %v", err)
	}
	if _, err := a.Can("audit", authz.Change); code(err) != "fresh_signin_required" {
		t.Errorf("a key passed for a fresh sign-in: %v", err)
	}
	a.Trusted = false
	if _, err := a.Can("audit", authz.View); code(err) != "network_not_allowed" {
		t.Errorf("a key outside the trusted networks may view: %v", err)
	}

	// What the role loses, the key loses at once.
	exec(`DELETE FROM role_permissions WHERE role_id = $1 AND area = 'audit'`, roleID("auditor"))
	st, c = call("GET", bearer, "/audit", office)
	want("after the role lost the permission", 403, "forbidden", st, c)
	exec(`INSERT INTO role_permissions (role_id, area, action, scope) VALUES ($1, 'audit', 'view', 'all')`, roleID("auditor"))
	st, c = call("GET", bearer, "/audit", office)
	want("after the role got it back", 200, "", st, c)

	// Switched off, expired, revoked.
	if err := keys.SetEnabled(ctx, root, false); err != nil {
		t.Fatal(err)
	}
	st, c = call("GET", bearer, "/audit", office)
	want("after API access was switched off", 403, "api_off", st, c)
	if err := keys.SetEnabled(ctx, root, true); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE api_keys SET expires_at = now() - interval '1 second' WHERE id = $1`, mixed.ID)
	if _, err := keys.Actor(ctx, mixed.Key, authz.Actor{}); code(err) != "bad_key" {
		t.Errorf("an expired key works: %v", err)
	}
	if err := keys.Revoke(ctx, limited, made.ID); err != nil { // revoking needs the settings permission only
		t.Fatal(err)
	}
	st, c = call("GET", bearer, "/audit", office)
	want("after it was revoked", 401, "bad_key", st, c)
	if err := keys.Revoke(ctx, root, made.ID); code(err) != "not_found" {
		t.Errorf("revoking twice: %v", err)
	}
	if err := keys.Revoke(ctx, auditor, mixed.ID); code(err) != "forbidden" {
		t.Errorf("someone without the settings permission revoked a key: %v", err)
	}
	var actions string
	if err := pool.QueryRow(ctx, `SELECT string_agg(action, ' ' ORDER BY at, id) FROM audit_events WHERE action LIKE 'apikey.%'`).Scan(&actions); err != nil ||
		actions != "apikey.create apikey.access apikey.create apikey.access apikey.access apikey.revoke" {
		t.Errorf("recorded %q, %v", actions, err)
	}
}
