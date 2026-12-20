package api

import (
	"context"
	"encoding/csv"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/signin"
	"riwaq/admin/internal/testdb"
	"riwaq/common/httpx"
)

func TestSignInExport(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	s := &Server{Pool: pool, q: db.New(pool), SignIn: signin.New(pool, nil, nil)}
	if _, err := pool.Exec(ctx, `INSERT INTO organization (name_en, name_ar, default_lang, time_zone) VALUES ('X', 'س', 'en', 'UTC') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	rootID := testdb.Admin(t, pool, "root@x.example", "super_admin", nil)
	root := testdb.Actor(t, pool, authz.Actor{ID: rootID, Name: "Root", AuthTime: time.Now()})
	helper := testdb.Actor(t, pool, authz.Actor{ID: testdb.Admin(t, pool, "users@x.example", "user_admin", nil), Name: "U", AuthTime: time.Now()})
	if _, err := pool.Exec(ctx, `UPDATE users SET first_name = '=cmd', last_name = 'القحطاني' WHERE id = $1`, rootID); err != nil {
		t.Fatal(err)
	}
	// More than one page, so the paging is exercised; plus one attempt on an address nobody has.
	for i := range 620 {
		result := "ok"
		if i%3 == 0 {
			result = "wrong"
		}
		if _, err := pool.Exec(ctx, `INSERT INTO signin_events (id, at, user_id, app, session_id, ip, result) VALUES ($1, now() - make_interval(secs => $2), $3, 'riwaq-admin', $1, '203.0.113.7', $4)`,
			fmt.Sprint("e", i), i, rootID, result); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO signin_events (id, at, user_id, app, session_id, ip, result) VALUES ('nobody', now(), NULL, 'riwaq-admin', '', '198.51.100.9', 'wrong')`); err != nil {
		t.Fatal(err)
	}
	export := func(a *authz.Actor, query string) ([][]string, error) {
		t.Helper()
		rec := httptest.NewRecorder()
		if err := s.exportSignIns(rec, httptest.NewRequest("GET", "/api/v1/sign-in/history/export"+query, nil), a); err != nil {
			return nil, err
		}
		body := rec.Body.String()
		if !strings.HasPrefix(body, "\xEF\xBB\xBF") || !strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") {
			t.Errorf("not sent as a file: %v", rec.Header())
		}
		rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(body, "\xEF\xBB\xBF"))).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		return rows[1:], nil
	}
	if _, err := export(helper, "?days=7"); err != httpx.ErrForbidden {
		t.Errorf("someone without the right exports sign-ins: %v", err)
	}
	all, err := export(root, "?days=7")
	if err != nil || len(all) != 621 {
		t.Fatalf("%d rows, want 621 (%v)", len(all), err)
	}
	// A name that a spreadsheet would run as a formula is made harmless; an unknown address has no person.
	safe, unknown := 0, 0
	for _, r := range all {
		switch {
		case strings.HasPrefix(r[1], "'=cmd") && r[2] == "root@x.example":
			safe++
		case r[1] == "" && r[3] == "" && r[6] == "198.51.100.9":
			unknown++
		}
	}
	if safe != 620 || unknown != 1 {
		t.Errorf("%d rows with the name made harmless, %d for the unknown address", safe, unknown)
	}
	failed, err := export(root, "?days=7&result=failed")
	if err != nil || len(failed) != 208 { // every third of 620, and the unknown address
		t.Errorf("%d failed rows, want 208 (%v)", len(failed), err)
	}
	var recorded int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'signin.export' AND outcome = 'ok'`).Scan(&recorded); err != nil || recorded != 2 {
		t.Errorf("%d exports recorded, want 2 (%v)", recorded, err)
	}
}
