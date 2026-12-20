package feed_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"riwaq/admin/internal/feed"
	"riwaq/admin/internal/installed"
	"riwaq/admin/internal/testdb"
)

// A product reports its events with its own secret. It writes only actions under its own name, each event once,
// and the name shown is the directory's.
func TestProductAudit(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	s, apps := feed.New(pool), installed.New(pool)
	for _, id := range []string{"drive", "portal"} {
		if err := apps.Register(ctx, id, "1.0.0", installed.Manifest{URL: "/" + id + "/"}, id == "portal"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetSecret(ctx, "drive", secret); err != nil {
		t.Fatal(err)
	}
	var lina uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (email, first_name, last_name, status) VALUES ('lina@x.example', 'Lina', 'Qasem', 'active') RETURNING id`).Scan(&lina); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	post := func(authorization, body string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/internal/v1/audit", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	id := uuid.Must(uuid.NewV7())
	event := `{"events":[{"id":"` + id.String() + `","at":"2026-12-01T09:00:00Z","actorId":"` + lina.String() + `","action":"drive.shared",` +
		`"resourceType":"file","resourceId":"x","resourceName":"plan.pdf","context":{"driveName":"Finance"}}]}`
	for what, authorization := range map[string]string{"nothing": "", "a wrong secret": "Bearer " + strings.Repeat("x", 40), "the secret alone": secret} {
		if st := post(authorization, event); st != 401 {
			t.Errorf("%s: %d", what, st)
		}
	}
	for what, body := range map[string]string{
		"another product's action": strings.Replace(event, "drive.shared", "user.delete", 1),
		"no product":               strings.Replace(event, "drive.shared", "shared", 1),
		"no id":                    strings.Replace(event, id.String(), "00000000-0000-0000-0000-000000000000", 1),
		"a context that is a list": strings.Replace(event, `{"driveName":"Finance"}`, `[1]`, 1),
	} {
		if st := post("Bearer "+secret, body); st != 422 {
			t.Errorf("%s: %d, want 422", what, st)
		}
	}
	for range 2 {
		if st := post("Bearer "+secret, event); st != 200 {
			t.Fatalf("report: %d", st)
		}
	}
	var n int
	var app, name, actor, outcome string
	if err := pool.QueryRow(ctx, `SELECT count(*) OVER (), app, actor_name, action, outcome FROM audit_events WHERE resource_name = 'plan.pdf'`).Scan(&n, &app, &name, &actor, &outcome); err != nil {
		t.Fatal(err)
	}
	if n != 1 || app != "drive" || name != "Lina Qasem" || actor != "drive.shared" || outcome != "ok" {
		t.Fatalf("stored: %d %s %s %s %s", n, app, name, actor, outcome)
	}
}
