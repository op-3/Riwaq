package directory_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	. "riwaq/admin/internal/directory"
	"riwaq/admin/internal/testdb"
)

func TestPermissionReview(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	must := func(sql string, args ...any) {
		t.Helper()
		if _, err := w.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	count := func(sql string, args ...any) (n int) {
		t.Helper()
		if err := w.pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	salem := testdb.Admin(t, w.pool, "salem@x.example", "super_admin", nil)
	mariam := testdb.Admin(t, w.pool, "mariam@x.example", "auditor", nil)
	hamad := testdb.Admin(t, w.pool, "hamad@x.example", "user_admin", nil)
	aisha := testdb.Admin(t, w.pool, "aisha@x.example", "user_admin", ptr(w.dep["Planning"]))
	people := testdb.Admin(t, w.pool, "people@x.example", "user_admin", nil) // may see roles, not change them
	must(`UPDATE users SET status = 'suspended' WHERE id = $1`, hamad)
	must(`WITH g AS (INSERT INTO groups (name) VALUES ('Security team') RETURNING id)
		INSERT INTO role_assignments (role_id, group_id) SELECT $1, id FROM g`, w.roleID["security_admin"])
	// Access that has already ended is not part of a review.
	must(`INSERT INTO role_assignments (role_id, user_id, ends_at) VALUES ($1, $2, now() - interval '1 day')`, w.roleID["security_admin"], mariam)
	day := func(days int) string { return time.Now().UTC().AddDate(0, 0, days).Format(time.DateOnly) }

	// What "last used" is measured from: a role that allowed something, not one that was only looked at for handing on.
	a := w.actor(aisha)
	if len(a.Used()) != 0 {
		t.Error("a role counts as used before it allowed anything")
	}
	if _ = a.CanGrant([]authz.Permission{{Area: "people", Action: authz.View, Scope: "all"}}, ptr(w.dep["Planning"])); len(a.Used()) != 0 {
		t.Error("asking whether a permission could be handed on counted as use")
	}
	if _, err := a.Can("people", authz.View); err != nil || len(a.Used()) != 1 {
		t.Errorf("a role that allowed something: %d used, %v", len(a.Used()), err)
	}
	if _, err := a.Can("backup", authz.Change); err == nil || len(a.Used()) != 1 {
		t.Error("a refusal counted as use")
	}

	// Who may do what.
	if _, err := w.s.Review(ctx, w.actor(mariam)); code(err) != "forbidden" {
		t.Errorf("an auditor reads the review: %s", code(err))
	}
	if st, err := w.s.Review(ctx, w.actor(people)); err != nil || st.Open != nil || st.Last != nil || st.MeasuredSince.IsZero() {
		t.Errorf("before any review: %+v, %v", st, err)
	}
	if _, err := w.s.StartReview(ctx, w.actor(people), day(30)); code(err) != "forbidden" {
		t.Errorf("someone who can't change roles starts a review: %s", code(err))
	}
	for due, want := range map[string]string{"soon": "due:unknown", day(1): "due:review_range", day(6): "due:review_range", day(400): "due:review_range", "": "due:unknown"} {
		if _, err := w.s.StartReview(ctx, w.rootFresh, due); code(err) != want {
			t.Errorf("due %q: %s, want %s", due, code(err), want)
		}
	}
	st, err := w.s.StartReview(ctx, w.rootFresh, day(30))
	if err != nil || st.Open == nil || len(st.Open.Items) != 7 || st.Open.Decided != 0 || st.Open.Overdue || st.Open.Due != day(30) {
		t.Fatalf("start: %+v, %v", st.Open, err)
	}
	review := st.Open.ID
	if _, err := w.s.StartReview(ctx, w.rootFresh, day(30)); code(err) != "review_open" {
		t.Errorf("a second review at the same time: %s", code(err))
	}
	item := func(user uuid.UUID) ReviewItem {
		t.Helper()
		st, err := w.s.Review(ctx, w.rootFresh)
		if err != nil || st.Open == nil {
			t.Fatalf("review: %v", err)
		}
		for _, i := range st.Open.Items {
			if i.UserID != nil && *i.UserID == user {
				return i
			}
		}
		t.Fatalf("no line for %s", user)
		return ReviewItem{}
	}

	// Suggestions come from what is known, and nothing is known before measuring began.
	for user, want := range map[uuid.UUID]string{hamad: "remove_inactive", mariam: "keep", salem: "keep", aisha: "keep"} {
		if got := item(user).Suggestion; got != want {
			t.Errorf("suggestion for %s: %s, want %s", user, got, want)
		}
	}
	must(`UPDATE settings SET value = jsonb_build_object('at', now() - interval '200 days') WHERE key = 'reviews.measured_since'`)
	must(`UPDATE role_assignments SET created_at = now() - interval '150 days' WHERE user_id = ANY($1)`, []uuid.UUID{salem, mariam, aisha})
	must(`UPDATE role_assignments SET last_used_at = now() - interval '100 days' WHERE user_id = $1`, mariam)
	must(`UPDATE role_assignments SET last_used_at = now() - interval '2 days' WHERE user_id = $1`, aisha)
	for user, want := range map[uuid.UUID]string{mariam: "remove_unused", salem: "remove_unused", aisha: "keep", people: "keep"} {
		if got := item(user).Suggestion; got != want {
			t.Errorf("suggestion for %s after 200 days of measuring: %s, want %s", user, got, want)
		}
	}

	// Decisions change nothing yet.
	keep, remove := "keep", "remove"
	line := func(user uuid.UUID) uuid.UUID { return item(user).AssignmentID }
	w.expect("an unknown decision", "decision:unknown", w.s.Decide(ctx, w.rootFresh, review, line(hamad), ptr("reduce")))
	w.expect("another review", "not_found", w.s.Decide(ctx, w.rootFresh, uuid.New(), line(hamad), &remove))
	w.expect("a line that is not in the review", "not_found", w.s.Decide(ctx, w.rootFresh, review, uuid.New(), &remove))
	w.expect("deciding without the right", "forbidden", w.s.Decide(ctx, w.actor(people), review, line(hamad), &remove))
	w.expect("remove", "ok", w.s.Decide(ctx, w.rootFresh, review, line(hamad), &remove))
	w.expect("the same again", "ok", w.s.Decide(ctx, w.rootFresh, review, line(hamad), &remove))
	w.expect("taken back", "ok", w.s.Decide(ctx, w.rootFresh, review, line(hamad), nil))
	w.expect("remove again", "ok", w.s.Decide(ctx, w.rootFresh, review, line(hamad), &remove))
	if n := count(`SELECT count(*) FROM audit_events WHERE action = 'review.decide'`); n != 3 {
		t.Errorf("%d decisions recorded, want 3", n)
	}
	if n := count(`SELECT count(*) FROM role_assignments WHERE user_id = $1`, hamad); n != 1 {
		t.Fatal("a decision removed a role before the review was finished")
	}
	if _, err := w.s.FinishReview(ctx, w.rootFresh, review); code(err) != "review_undecided" {
		t.Errorf("finishing with open lines before the date: %s", code(err))
	}
	if err := w.s.FinishDue(ctx); err != nil || count(`SELECT count(*) FROM access_reviews WHERE finished_at IS NULL`) != 1 {
		t.Errorf("Riwaq finished a review before its date (%v)", err)
	}

	st, _ = w.s.Review(ctx, w.rootFresh)
	for _, i := range st.Open.Items {
		d := &keep
		if i.UserID != nil && (*i.UserID == hamad || *i.UserID == salem) {
			d = &remove
		}
		w.expect("decide", "ok", w.s.Decide(ctx, w.rootFresh, review, i.AssignmentID, d))
	}
	must(`DELETE FROM role_assignments WHERE user_id = $1`, aisha) // removed by someone else while the review was open
	if _, err := w.s.FinishReview(ctx, w.actor(people), review); code(err) != "forbidden" {
		t.Errorf("finishing without the right: %s", code(err))
	}
	st, err = w.s.FinishReview(ctx, w.rootFresh, review)
	if err != nil || st.Open != nil || st.Last == nil || fmt.Sprint(st.Last.Kept, st.Last.Removed, st.Last.Gone, st.Last.Refused) != "4 2 1 0" {
		t.Fatalf("finish: %+v, %v", st.Last, err)
	}
	if n := count(`SELECT count(*) FROM role_assignments WHERE user_id = ANY($1)`, []uuid.UUID{hamad, salem}); n != 0 {
		t.Errorf("%d roles that were to be removed are still there", n)
	}
	if n := count(`SELECT count(*) FROM role_assignments WHERE user_id = ANY($1) AND (ends_at IS NULL OR ends_at > now())`, []uuid.UUID{w.root, mariam, people}); n != 3 {
		t.Errorf("%d of 3 kept roles are still there", n)
	}
	if n := count(`SELECT count(*) FROM audit_events WHERE action = 'role.unassign' AND actor_id = $1 AND context->>'review' = $2 AND context->>'undecided' = 'false'`, w.root, review.String()); n != 2 {
		t.Errorf("%d removals recorded, want 2", n)
	}
	if n := count(`SELECT count(*) FROM audit_events WHERE action = 'review.finish' AND (context->>'removed')::int = 2 AND context->>'afterDueDate' = 'false'`); n != 1 {
		t.Errorf("the end of the review was recorded %d times", n)
	}
	if _, err := w.s.FinishReview(ctx, w.rootFresh, review); code(err) != "not_found" {
		t.Errorf("finishing twice: %s", code(err))
	}

	// A review nobody decides: after the date Riwaq removes what is undecided, but never the last super administrator.
	st, err = w.s.StartReview(ctx, w.rootFresh, day(10))
	if err != nil || len(st.Open.Items) != 4 {
		t.Fatalf("second review: %v", err)
	}
	if err := w.s.FinishDue(ctx); err != nil || count(`SELECT count(*) FROM role_assignments`) != 5 {
		t.Fatalf("something was removed before the date (%v)", err)
	}
	must(`UPDATE access_reviews SET due = (now() - interval '2 days')::date WHERE finished_at IS NULL`)
	if st, _ := w.s.Review(ctx, w.rootFresh); st.Open == nil || !st.Open.Overdue {
		t.Error("the review does not say that its date has passed")
	}
	if err := w.s.FinishDue(ctx); err != nil {
		t.Fatal(err)
	}
	st, err = w.s.Review(ctx, w.actor(w.root))
	if err != nil || st.Open != nil || st.Last == nil || fmt.Sprint(st.Last.Kept, st.Last.Removed, st.Last.Gone, st.Last.Refused) != "0 3 0 1" || st.Last.FinishedBy != nil {
		t.Fatalf("after the date: %+v, %v", st.Last, err)
	}
	if n := count(`SELECT count(*) FROM role_assignments ra JOIN roles r ON r.id = ra.role_id WHERE r.key = 'super_admin' AND ra.user_id = $1`, w.root); n != 1 {
		t.Error("the last super administrator lost the role")
	}
	if n := count(`SELECT count(*) FROM role_assignments WHERE ends_at IS NULL`); n != 1 {
		t.Errorf("%d roles left, want only the super administrator's", n)
	}
	if n := count(`SELECT count(*) FROM audit_events WHERE action = 'role.unassign' AND actor_id IS NULL AND context->>'undecided' = 'true'`); n != 3 {
		t.Errorf("%d automatic removals recorded, want 3", n)
	}
	if err := w.s.FinishDue(ctx); err != nil {
		t.Errorf("with no open review: %v", err)
	}
}
