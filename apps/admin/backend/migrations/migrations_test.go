package migrations

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"riwaq/common/pg"
	"riwaq/common/testkit"
)

func TestSchema(t *testing.T) {
	ctx := context.Background()
	root := testkit.Postgres(t)
	su, err := pgx.Connect(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"CREATE ROLE riwaq_admin_owner LOGIN PASSWORD 'o'", "CREATE ROLE riwaq_admin_app LOGIN PASSWORD 'a'", "CREATE DATABASE riwaq_admin OWNER riwaq_admin_owner"} {
		if _, err := su.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	as := func(user, pass string) string {
		return strings.Replace(strings.Replace(root, "postgres:test@", user+":"+pass+"@", 1), "/postgres?", "/riwaq_admin?", 1)
	}
	for range 2 { // The second run must change nothing.
		if err := pg.Migrate(ctx, as("riwaq_admin_owner", "o"), FS); err != nil {
			t.Fatal(err)
		}
	}
	db, err := pgx.Connect(ctx, as("riwaq_admin_app", "a"))
	if err != nil {
		t.Fatal(err)
	}
	must := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	denied := func(q string) {
		t.Helper()
		if _, err := db.Exec(ctx, q); err == nil {
			t.Errorf("allowed: %s", q)
		}
	}
	count := func(q string, args ...any) (n int) {
		t.Helper()
		if err := db.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}

	must("INSERT INTO audit_events (app, actor_name, action, outcome) VALUES ('admin','x','user.create','ok')")
	denied("UPDATE audit_events SET actor_name = 'y'")
	denied("DELETE FROM audit_events")
	denied("TRUNCATE audit_events")
	denied("SELECT purge_audit('1 day')")
	denied("ALTER TABLE audit_events DISABLE TRIGGER ALL")
	denied("INSERT INTO goose_db_version (version_id, is_applied) VALUES (9, true)")
	must("SELECT purge_audit('90 days')")

	must("INSERT INTO departments (id, name_en, name_ar) VALUES ('00000000-0000-7000-8000-000000000001','Finance','المالية')")
	must(`INSERT INTO users (id, email, first_name, last_name, status, department_id) VALUES
		('00000000-0000-7000-8000-0000000000a1','ahmad@x.example','أحمد','الحارثي','active','00000000-0000-7000-8000-000000000001'),
		('00000000-0000-7000-8000-0000000000a2','sara@x.example','Sara','Adel','active',NULL)`)
	for _, q := range []string{"احمد", "أَحْمَد", "الحارثى", "AHMAD"} {
		if n := count("SELECT count(*) FROM users WHERE search LIKE '%' || riwaq_fold($1) || '%'", q); n != 1 {
			t.Errorf("search %q found %d", q, n)
		}
	}
	denied("INSERT INTO users (email, first_name, last_name, status) VALUES ('Sara@x.example','S','A','active')")

	// Finance (by rule) sits in Committee, which sits in Board. Board in turn points back: a cycle must not hang.
	must(`INSERT INTO groups (id, name, kind, department_id) VALUES ('00000000-0000-7000-8000-0000000000b1','Board','manual',NULL),
		('00000000-0000-7000-8000-0000000000b2','Committee','manual',NULL), ('00000000-0000-7000-8000-0000000000b3','Finance','department','00000000-0000-7000-8000-000000000001')`)
	must("UPDATE groups SET parent_id = '00000000-0000-7000-8000-0000000000b1' WHERE name = 'Committee'")
	must("UPDATE groups SET parent_id = '00000000-0000-7000-8000-0000000000b2' WHERE name = 'Finance'")
	must("UPDATE groups SET parent_id = '00000000-0000-7000-8000-0000000000b3' WHERE name = 'Board'")
	if n := count("SELECT count(*) FROM effective_group_members m JOIN groups g ON g.id = m.group_id WHERE g.name = 'Board'"); n != 1 {
		t.Errorf("Board has %d members, want 1", n)
	}
	if n := count("SELECT count(*) FROM effective_group_members m JOIN groups g ON g.id = m.group_id WHERE g.kind = 'everyone'"); n != 2 {
		t.Errorf("All staff has %d members, want 2", n)
	}

	before := count("SELECT count(*) FROM directory_changes")
	must("UPDATE users SET last_sign_in_at = now()")
	if n := count("SELECT count(*) FROM directory_changes"); n != before {
		t.Error("a sign-in was published as a directory change")
	}
	must("UPDATE users SET status = 'suspended' WHERE first_name = 'Sara'")
	if n := count("SELECT count(*) FROM directory_changes"); n != before+1 {
		t.Error("a suspension was not published")
	}
}
