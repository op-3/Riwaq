package people

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/testdb"
)

func TestImport(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	s := New(pool)
	var planning, finance uuid.UUID
	for id, names := range map[*uuid.UUID][2]string{&planning: {"Urban Planning", "التخطيط الحضري"}, &finance: {"Finance", "المالية"}} {
		if err := pool.QueryRow(ctx, "INSERT INTO departments (name_en, name_ar) VALUES ($1, $2) RETURNING id", names[0], names[1]).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	// Two departments that share a name can't be told apart in a file.
	if _, err := pool.Exec(ctx, "INSERT INTO departments (name_en, name_ar, parent_id) VALUES ('Archive', 'الأرشيف', $1), ('Archive', 'أرشيف المالية', $2)", planning, finance); err != nil {
		t.Fatal(err)
	}
	actor := func(id uuid.UUID) *authz.Actor {
		return testdb.Actor(t, pool, authz.Actor{ID: id, Name: "Tester", AuthTime: time.Now()})
	}
	root := actor(testdb.Admin(t, pool, "root@x.example", "super_admin", nil))
	omar := actor(testdb.Admin(t, pool, "omar@x.example", "user_admin", &planning)) // limited to Urban Planning
	auditor := actor(testdb.Admin(t, pool, "auditor@x.example", "auditor", nil))

	rows := []ImportRow{
		{Row: 2, Email: " Rami@X.example ", FirstName: "Rami", LastName: "Khalil", JobTitle: "Planner", Department: "urban  planning"},
		{Row: 3, Email: "lina@x.example", FirstName: "Lina", LastName: "Fadel", Department: "التخطيط الحضرى"}, // written with a different final letter
		{Row: 4, Email: "zayd@wahat", FirstName: "Zayd", LastName: "Amin"},
		{Row: 5, Email: "RAMI@x.example", FirstName: "Rami", LastName: "Again"},
		{Row: 6, Email: "sara@x.example", FirstName: "Sara", LastName: "Adel", Department: "Planing"},
		{Row: 7, Email: "omar@x.example", FirstName: "Omar", LastName: "Two"},
		{Row: 8, Email: "", FirstName: "", LastName: strings.Repeat("x", 101)},
		{Row: 9, Email: "huda@x.example", FirstName: "Huda", LastName: "Nabil", Department: "Archive"},
		{Row: 10, Email: "noor@x.example", FirstName: "Noor", LastName: "Saleh", Department: "Finance"},
		{Row: 11, Email: "adam@x.example", FirstName: "Adam", LastName: "Free"},
	}
	problems := func(out ImportOut) string {
		var b []string
		for _, r := range out.Rows {
			for _, field := range []string{"email", "firstName", "lastName", "jobTitle", "department"} {
				if c, ok := r.Problems[field]; ok {
					b = append(b, fmt.Sprintf("%d %s:%s", r.Row, field, c))
				}
			}
		}
		return strings.Join(b, ", ")
	}
	users := func() int { return count(t, pool, "SELECT count(*) FROM users") }
	before := users()

	// Who may import at all.
	if _, err := s.Import(ctx, auditor, ImportIn{Rows: rows}); code(err) != "forbidden" {
		t.Errorf("someone who can't add people: %s", code(err))
	}
	if _, err := s.Import(ctx, root, ImportIn{}); code(err) != "rows:count" {
		t.Errorf("no rows: %s", code(err))
	}
	if _, err := s.Import(ctx, root, ImportIn{Rows: make([]ImportRow, importMost+1)}); code(err) != "rows:count" {
		t.Errorf("too many rows: %s", code(err))
	}

	// A check says what a commit would do, and adds nobody.
	const rootSees = "4 email:incomplete, 5 email:duplicate, 6 department:unknown, 7 email:taken, 8 email:required, 8 firstName:required, 8 lastName:too_long, 9 department:ambiguous"
	out, err := s.Import(ctx, root, ImportIn{Rows: rows})
	if err != nil || problems(out) != rootSees || out.Ready != 4 || out.Imported != 0 || len(out.Rows) != len(rows) {
		t.Fatalf("check: ready %d, imported %d, %v\n got %s\nwant %s", out.Ready, out.Imported, err, problems(out), rootSees)
	}
	if users() != before || count(t, pool, "SELECT count(*) FROM audit_events WHERE action = 'user.import'") != 0 {
		t.Fatal("a check added people or was recorded as an import")
	}

	// An administrator of one department can't use a file to put people anywhere else, or nowhere.
	const omarSees = "4 email:incomplete, 4 department:outside_your_area, 5 email:duplicate, 5 department:outside_your_area, 6 department:unknown, 7 email:taken, 7 department:outside_your_area, " +
		"8 email:required, 8 firstName:required, 8 lastName:too_long, 8 department:outside_your_area, 9 department:ambiguous, 10 department:outside_your_area, 11 department:outside_your_area"
	out, err = s.Import(ctx, omar, ImportIn{Rows: rows, Commit: true})
	if err != nil || problems(out) != omarSees || out.Ready != 2 || out.Imported != 2 {
		t.Fatalf("limited commit: ready %d, imported %d, %v\n got %s\nwant %s", out.Ready, out.Imported, err, problems(out), omarSees)
	}
	if n := count(t, pool, "SELECT count(*) FROM users WHERE department_id IS DISTINCT FROM $1 AND email IN ('noor@x.example', 'adam@x.example', 'rami@x.example', 'lina@x.example')", planning); n != 0 {
		t.Errorf("%d people ended up outside the administrator's department", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM users u WHERE u.email IN ('rami@x.example', 'lina@x.example') AND u.status = 'invited' AND u.department_id = $1 AND u.first_name <> ''
		AND EXISTS (SELECT 1 FROM identity_jobs j WHERE j.user_id = u.id AND j.kind = 'sync_user')
		AND EXISTS (SELECT 1 FROM audit_events e WHERE e.action = 'user.create' AND e.resource_id = u.id::text AND e.actor_id = $2 AND e.context->>'import' = 'true')
		AND NOT EXISTS (SELECT 1 FROM invitations i WHERE i.user_id = u.id)`, planning, omar.ID); n != 2 {
		t.Errorf("%d of 2 imported people are complete: in the department, queued for the sign-in service, recorded, not invited", n)
	}
	if n := count(t, pool, "SELECT count(*) FROM audit_events WHERE action = 'user.import' AND (context->>'imported')::int = 2 AND (context->>'leftOut')::int = 8 AND context->>'invited' = 'false'"); n != 1 {
		t.Errorf("the import was recorded %d times", n)
	}
	if got := count(t, pool, "SELECT count(*) FROM users WHERE job_title = 'Planner' AND email = 'rami@x.example'"); got != 1 {
		t.Error("the job title or the cleaned address was not kept")
	}

	// The same file again adds nobody: the first two are taken now.
	out, err = s.Import(ctx, root, ImportIn{Rows: rows[:2], Commit: true})
	if err != nil || out.Imported != 0 || problems(out) != "2 email:taken, 3 email:taken" {
		t.Errorf("again: %d imported, %s, %v", out.Imported, problems(out), err)
	}

	// With invitations: refused as a whole without a mail server, then each new person gets one.
	rest := ImportIn{Rows: rows, Commit: true, Invite: true}
	before = users()
	if _, err := s.Import(ctx, root, rest); code(err) != "mail_not_set_up" || users() != before {
		t.Errorf("no mail server: %s, %d people added", code(err), users()-before)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO settings (key, value) VALUES ('mail', '{}')"); err != nil {
		t.Fatal(err)
	}
	out, err = s.Import(ctx, root, rest)
	if err != nil || out.Imported != 2 || users() != before+2 {
		t.Fatalf("with invitations: %d imported, %v, %s", out.Imported, err, problems(out))
	}
	if n := count(t, pool, `SELECT count(*) FROM invitations i JOIN users u ON u.id = i.user_id WHERE u.email IN ('noor@x.example', 'adam@x.example') AND i.invited_by = $1`, root.ID); n != 2 {
		t.Errorf("%d of 2 invitations written", n)
	}
	if n := count(t, pool, "SELECT count(*) FROM users WHERE email = 'noor@x.example' AND department_id = $1", finance); n != 1 {
		t.Error("Noor is not in Finance")
	}
	if n := count(t, pool, "SELECT count(*) FROM users WHERE email = 'adam@x.example' AND department_id IS NULL"); n != 1 {
		t.Error("Adam should have no department")
	}
}
