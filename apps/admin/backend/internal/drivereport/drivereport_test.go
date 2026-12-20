package drivereport

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/testdb"
	"riwaq/common/httpx"
)

func code(err error) string {
	var e *httpx.Error
	if errors.As(err, &e) {
		return e.Code
	}
	if err != nil {
		return err.Error()
	}
	return "ok"
}

// Only someone with Drive everywhere sees the figures; Admin proves itself to Drive with Drive's own secret, and
// says plainly when Drive is missing or silent.
func TestReport(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	actor := func(id uuid.UUID) *authz.Actor {
		return testdb.Actor(t, pool, authz.Actor{ID: id, Name: "Tester", AuthTime: time.Now()})
	}
	root := actor(testdb.Admin(t, pool, "root@x.example", "super_admin", nil))
	people := actor(testdb.Admin(t, pool, "people@x.example", "user_admin", nil))

	up := true
	drive := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.URL.Path != "/internal/v1/report" || r.Header.Get("Authorization") != "Bearer drive's secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"files":3}`))
	}))
	defer drive.Close()
	c := &Client{URL: drive.URL, Secret: "drive's secret", HTTP: drive.Client()}

	if _, err := c.Report(ctx, people); code(err) != "forbidden" {
		t.Fatalf("a people administrator: %v", err)
	}
	if b, err := c.Report(ctx, root); err != nil || string(b) != `{"files":3}` {
		t.Fatalf("report: %s %v", b, err)
	}
	if _, err := (&Client{URL: drive.URL, Secret: "another", HTTP: drive.Client()}).Report(ctx, root); code(err) != "drive_unreachable" {
		t.Fatalf("a wrong secret: %v", err)
	}
	up = false
	if _, err := c.Report(ctx, root); code(err) != "drive_unreachable" {
		t.Fatalf("Drive down: %v", err)
	}
	var none *Client
	if _, err := none.Report(ctx, root); code(err) != "drive_absent" {
		t.Fatalf("no Drive: %v", err)
	}
}
