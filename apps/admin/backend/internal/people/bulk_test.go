package people

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/testdb"
)

func TestMoveMany(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	s := New(pool)
	var planning, finance uuid.UUID
	for id, name := range map[*uuid.UUID]string{&planning: "Planning", &finance: "Finance"} {
		if err := pool.QueryRow(ctx, "INSERT INTO departments (name_en, name_ar) VALUES ($1, $1) RETURNING id", name).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	actor := func(id uuid.UUID) *authz.Actor {
		return testdb.Actor(t, pool, authz.Actor{ID: id, Name: "Tester", AuthTime: time.Now()})
	}
	rootID := testdb.Admin(t, pool, "root@x.example", "super_admin", nil)
	root := actor(rootID)
	omar := actor(testdb.Admin(t, pool, "omar@x.example", "user_admin", &planning)) // limited to Planning
	auditor := actor(testdb.Admin(t, pool, "auditor@x.example", "auditor", nil))
	person := func(email string, dept uuid.UUID, status string) (id uuid.UUID) {
		t.Helper()
		if err := pool.QueryRow(ctx, `INSERT INTO users (email, first_name, last_name, status, department_id) VALUES ($1, 'P', $1, $2, $3) RETURNING id`, email, status, dept).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	a, b := person("a@x.example", planning, "active"), person("b@x.example", planning, "invited")
	already := person("c@x.example", planning, "suspended")
	outside := person("d@x.example", finance, "active")
	status := func(id uuid.UUID) (st string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT status FROM users WHERE id = $1`, id).Scan(&st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	said := func(r BulkResult, err error) string {
		if err != nil {
			return "error " + code(err)
		}
		out := fmt.Sprint(r.Done, " done")
		for _, f := range r.Failed {
			out += " " + map[uuid.UUID]string{a: "a", b: "b", already: "c", outside: "d", rootID: "root", omar.ID: "omar"}[f.ID] + ":" + f.Code
		}
		return out
	}
	expect := func(what, want, got string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: got %q, want %q", what, got, want)
		}
	}

	// Refused as a whole: no right, nothing named, too many, no reason.
	expect("without the right", "error forbidden", said(s.MoveMany(ctx, auditor, []uuid.UUID{a}, "suspend", "leave")))
	expect("nobody named", "error ids:required", said(s.MoveMany(ctx, root, nil, "suspend", "leave")))
	expect("too many", "error ids:too_many", said(s.MoveMany(ctx, root, make([]uuid.UUID, MostAtOnce+1), "suspend", "leave")))
	expect("no reason", "error reason:required", said(s.MoveMany(ctx, root, []uuid.UUID{a, b}, "suspend", " ")))
	expect("an action that is not offered for many", "error not_found", said(s.MoveMany(ctx, root, []uuid.UUID{a}, "delete", "x")))
	if status(a) != "active" || status(b) != "invited" {
		t.Fatalf("a refusal changed something: %s %s", status(a), status(b))
	}

	// A department's administrator: theirs are suspended; the one outside, the one already suspended, themselves and
	// an unknown account are each reported, and stop nothing. A repeated name counts once.
	unknown := uuid.New()
	got := said(s.MoveMany(ctx, omar, []uuid.UUID{a, outside, b, already, omar.ID, a, unknown}, "suspend", "On leave"))
	if status(a) != "suspended" || status(b) != "suspended" || status(outside) != "active" {
		t.Errorf("after the bulk suspension: a %s, b %s, outside %s", status(a), status(b), status(outside))
	}
	// The account outside their departments is reported exactly like one that does not exist.
	expect("a mixed selection", "2 done d:not_found c:wrong_state omar:yourself :not_found", got)
	var records int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'user.suspend' AND outcome = 'ok' AND actor_id = $1`, omar.ID).Scan(&records); err != nil || records != 2 {
		t.Errorf("%d suspensions recorded, want 2 (%v)", records, err)
	}

	// Back again, each by the same rule as one at a time: someone who has signed in before is active, someone who
	// never did still has an invitation to accept, and the account that was never suspended is reported.
	if _, err := pool.Exec(ctx, `UPDATE users SET last_sign_in_at = now() WHERE id = $1`, a); err != nil {
		t.Fatal(err)
	}
	expect("reactivating", "3 done d:wrong_state", said(s.MoveMany(ctx, root, []uuid.UUID{a, b, already, outside}, "reactivate", "")))
	if status(a) != "active" || status(b) != "invited" || status(already) != "invited" || status(outside) != "active" {
		t.Errorf("after reactivating: a %s, b %s, c %s, d %s", status(a), status(b), status(already), status(outside))
	}
}
