package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/testdb"
	"riwaq/common/httpx"
)

func TestSystem(t *testing.T) {
	pool := testdb.New(t)
	s := &Server{Pool: pool, q: db.New(pool), Version: "1.2.3"}
	actor := func(id uuid.UUID) *authz.Actor {
		return testdb.Actor(t, pool, authz.Actor{ID: id, Name: "T", AuthTime: time.Now()})
	}
	rec := httptest.NewRecorder()
	if err := s.getSystem(rec, httptest.NewRequest("GET", "/api/v1/system", nil), actor(testdb.Admin(t, pool, "root@x.example", "super_admin", nil))); err != nil {
		t.Fatal(err)
	}
	var got System
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != "1.2.3" || !strings.HasPrefix(got.Database, "18.") || got.License != "AGPL-3.0" || got.Processors < 1 || !strings.HasPrefix(got.Runtime, "go") || got.StartedAt.IsZero() {
		t.Errorf("system: %+v", got)
	}
	// Someone without the right to see settings learns nothing about the server.
	err := s.getSystem(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/v1/system", nil), actor(testdb.Admin(t, pool, "users@x.example", "user_admin", nil)))
	if err != httpx.ErrForbidden {
		t.Errorf("without the right: %v", err)
	}
}
