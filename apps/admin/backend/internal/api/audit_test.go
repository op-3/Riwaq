package api

import (
	"context"
	"encoding/csv"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/testdb"
	"riwaq/common/httpx"
)

func TestAuditExportAndKeep(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	s := &Server{Pool: pool, q: db.New(pool)}
	var dept uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO departments (name_en, name_ar) VALUES ('Finance', 'المالية') RETURNING id`).Scan(&dept); err != nil {
		t.Fatal(err)
	}
	actor := func(name string, id uuid.UUID) *authz.Actor {
		return testdb.Actor(t, pool, authz.Actor{ID: id, Name: name, AuthTime: time.Now()})
	}
	root := actor("=HYPERLINK(\"http://x.example\")", testdb.Admin(t, pool, "root@x.example", "super_admin", nil))
	auditor := actor("نورة", testdb.Admin(t, pool, "auditor@x.example", "auditor", nil))
	local := actor("Local", testdb.Admin(t, pool, "local@x.example", "auditor", &dept))
	if _, err := pool.Exec(ctx, `UPDATE users SET department_id = $1 WHERE email = 'auditor@x.example'`, dept); err != nil {
		t.Fatal(err)
	}
	nobody := actor("Nobody", uuid.New())
	code := func(err error) string {
		var e *httpx.Error
		if errors.As(err, &e) {
			return e.Code
		}
		if err != nil {
			return err.Error()
		}
		return ""
	}
	write := func(a *authz.Actor, action, resource string) {
		t.Helper()
		if err := audit.Write(ctx, s.q, a, audit.Event{Action: action, Type: "user", ResourceID: "1", Resource: resource, After: map[string]any{"note": "a, \"b\"\nc"}}); err != nil {
			t.Fatal(err)
		}
	}
	write(root, "user.update", "+966 5 000")
	write(auditor, "user.suspend", "سارة القحطاني")
	write(nil, "user.delete", "@someone")

	export := func(a *authz.Actor, query string) ([][]string, string, error) {
		t.Helper()
		rec := httptest.NewRecorder()
		if err := s.exportAudit(rec, httptest.NewRequest("GET", "/api/v1/audit/export"+query, nil), a); err != nil {
			return nil, "", err
		}
		body := rec.Body.String()
		if !strings.HasPrefix(body, "\xEF\xBB\xBF") || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/csv") || !strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") {
			t.Errorf("not sent as a file: %v", rec.Header())
		}
		rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(body, "\xEF\xBB\xBF"))).ReadAll()
		if err != nil {
			t.Fatalf("the file can't be read back: %v", err)
		}
		return rows[1:], body, nil
	}

	if _, _, err := export(nobody, ""); code(err) != "forbidden" {
		t.Errorf("someone without the right: %v", err)
	}
	rows, body, err := export(root, "")
	// The export is recorded before anything is handed over, so its own record is the newest line of the file.
	if err != nil || len(rows) != 4 || rows[0][3] != "audit.export" || rows[0][2] != root.ID.String() {
		t.Fatalf("everything: %d rows, %v", len(rows), err)
	}
	rows = rows[1:]
	// Newest first; values that a spreadsheet would run are made harmless; nothing else is changed.
	if rows[0][3] != "user.delete" || rows[0][1] != "Riwaq" || rows[0][6] != "'@someone" || rows[2][1] != `'=HYPERLINK("http://x.example")` || rows[2][6] != "'+966 5 000" {
		t.Errorf("rows: %q", rows)
	}
	if rows[1][1] != "نورة" || rows[1][6] != "سارة القحطاني" || rows[1][2] != auditor.ID.String() || !strings.Contains(rows[1][11], `a, \"b\"\nc`) {
		t.Errorf("the middle row: %q", rows[1])
	}
	if strings.Contains(body, "\n=") || strings.Contains(body, ",=") || strings.Contains(body, ",@") || strings.Contains(body, ",+") {
		t.Error("a cell starts with a formula character")
	}
	// Taking records out is recorded, with how many and how they were narrowed.
	if rows, _, err = export(root, "?action=user.suspend&search=%D8%B3%D8%A7%D8%B1%D8%A9"); err != nil || len(rows) != 1 || rows[0][3] != "user.suspend" {
		t.Errorf("narrowed: %q, %v", rows, err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'audit.export' AND actor_id = $1 AND context->>'action' = 'user.suspend' AND (context->>'records')::int = 1`, root.ID).Scan(&n); err != nil || n != 1 {
		t.Errorf("the narrowed export was recorded %d times (%v)", n, err)
	}
	// Someone limited to a department gets only what people of that department did.
	if rows, _, err = export(local, ""); err != nil || len(rows) != 2 || rows[0][1] != "Local" || rows[0][3] != "audit.export" || rows[1][1] != "نورة" {
		t.Errorf("limited to a department: %q, %v", rows, err)
	}
	if _, _, err := export(root, "?since=yesterday"); code(err) != "invalid" {
		t.Errorf("an unreadable date: %v", err)
	}

	// Too many to hand over in one file: refused, not cut short.
	if _, err := pool.Exec(ctx, `INSERT INTO audit_events (at, app, actor_name, action, outcome) SELECT now() - interval '400 days', 'admin', 'Old', 'old.thing', 'ok' FROM generate_series(1, $1)`, exportMost+1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := export(root, ""); code(err) != "too_many" {
		t.Errorf("more than fits: %v", err)
	}
	if rows, _, err = export(root, "?since="+time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)); err != nil || len(rows) < 4 {
		t.Errorf("the last hour: %d rows, %v", len(rows), err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'audit.export'`).Scan(&n); err != nil || n != 4 {
		t.Errorf("%d exports recorded, want 4: refused ones hand nothing over (%v)", n, err)
	}

	// How long records are kept.
	if k, err := audit.GetKeep(ctx, s.q, auditor); err != nil || k.Days != 0 {
		t.Errorf("at the start: %+v, %v", k, err)
	}
	if _, err := audit.GetKeep(ctx, s.q, local); code(err) != "forbidden" {
		t.Errorf("a department's auditor reads the setting: %v", err)
	}
	if removed, err := audit.Purge(ctx, pool); err != nil || removed != 0 {
		t.Errorf("nothing is removed until someone chooses a time: %d, %v", removed, err)
	}
	if err := audit.SetKeep(ctx, pool, auditor, audit.Keep{Days: 365}); code(err) != "forbidden" {
		t.Errorf("an auditor changes the setting: %v", err)
	}
	for _, days := range []int{-1, 1, 89, 3651} {
		if err := audit.SetKeep(ctx, pool, root, audit.Keep{Days: days}); code(err) != "invalid" {
			t.Errorf("%d days: %v", days, err)
		}
	}
	if _, err := pool.Exec(ctx, `SELECT purge_audit(interval '89 days')`); err == nil {
		t.Error("the database removed records younger than 90 days")
	}
	if err := audit.SetKeep(ctx, pool, root, audit.Keep{Days: 365}); err != nil {
		t.Fatal(err)
	}
	if err := audit.SetKeep(ctx, pool, root, audit.Keep{Days: 365}); err != nil { // the same again changes nothing
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'audit.keep' AND after->>'days' = '365' AND before->>'days' = '0'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("the change was recorded %d times (%v)", n, err)
	}
	removed, err := audit.Purge(ctx, pool)
	if err != nil || removed != exportMost+1 {
		t.Errorf("removed %d, %v", removed, err)
	}
	var left, noted int
	if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE action LIKE 'user.%'), count(*) FILTER (WHERE action = 'audit.purge' AND actor_id IS NULL AND (context->>'removed')::int = $1) FROM audit_events`, exportMost+1).Scan(&left, &noted); err != nil || left != 3 || noted != 1 {
		t.Errorf("after removing: %d recent records left, the removal recorded %d times (%v)", left, noted, err)
	}
	if removed, err := audit.Purge(ctx, pool); err != nil || removed != 0 {
		t.Errorf("a second time: %d, %v", removed, err)
	}
	if err := audit.SetKeep(ctx, pool, root, audit.Keep{}); err != nil {
		t.Fatal(err)
	}
	if k, _ := audit.GetKeep(ctx, s.q, root); k.Days != 0 {
		t.Errorf("back to keeping everything: %+v", k)
	}

	// The security group holds the changes to protection and nothing else.
	write(root, "network.add", "10.0.0.0/8")
	write(root, "signin.settings", "Sign-in")
	rows, _, err = export(root, "?group=security")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, r := range rows {
		seen[r[3]]++
	}
	// Record keeping was changed earlier in this test, and belongs to the group too.
	if seen["network.add"] != 1 || seen["signin.settings"] != 1 || seen["audit.keep"] == 0 || seen["user.update"]+seen["user.suspend"]+seen["user.delete"]+seen["audit.export"] != 0 || len(seen) != 3 {
		t.Errorf("security changes: %v", seen)
	}
}
