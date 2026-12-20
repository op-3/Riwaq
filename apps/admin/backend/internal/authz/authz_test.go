package authz

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
)

var planning, permits, finance = uuid.New(), uuid.New(), uuid.New() // permits is inside planning

type fake []db.GrantsRow

func (f fake) Grants(context.Context, uuid.UUID) ([]db.GrantsRow, error) { return f, nil }
func (f fake) DepartmentTree(_ context.Context, roots []uuid.UUID) ([]uuid.UUID, error) {
	if roots[0] == planning {
		return []uuid.UUID{planning, permits}, nil
	}
	return roots, nil
}

func load(t *testing.T, a Actor, rows ...db.GrantsRow) *Actor {
	t.Helper()
	got, err := Load(context.Background(), fake(rows), a)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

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

func row(area, action, scope string, assigned, own *uuid.UUID) db.GrantsRow {
	return db.GrantsRow{Area: area, Action: action, Scope: scope, AssignedDepartment: assigned, OwnDepartment: own}
}

func TestReach(t *testing.T) {
	a := load(t, Actor{}, row("people", "change", "all", &planning, &finance), row("people", "delete", "department", nil, &permits),
		row("groups", "view", "all", nil, nil), row("drive", "view", "department", &finance, &planning), row("drive", "change", "department", nil, nil))
	for _, c := range []struct {
		area   Area
		action Action
		dep    *uuid.UUID
		want   string
	}{
		{"people", Change, &planning, "ok"}, {"people", Change, &permits, "ok"}, {"people", Change, &finance, "not_found"}, {"people", Change, nil, "not_found"},
		{"people", Delete, &permits, "ok"}, {"people", Delete, &planning, "not_found"}, // a child does not reach its parent
		{"groups", View, nil, "ok"}, {"groups", Change, nil, "forbidden"},
		{"drive", View, &planning, "forbidden"},   // limited to Finance, but belongs to Planning: nothing is left
		{"drive", Change, &planning, "forbidden"}, // "own department" without a department
	} {
		if got := code(a.CanIn(c.area, c.action, c.dep)); got != c.want {
			t.Errorf("%s %s: got %s, want %s", c.area, c.action, got, c.want)
		}
	}
	if load(t, Actor{}).IsAdmin() {
		t.Error("a person without roles is an administrator")
	}
}

func TestConditions(t *testing.T) {
	strict := row("backup", "create", "all", nil, nil)
	strict.RequireFreshSignin, strict.TrustedNetworkOnly = true, true
	old, now := time.Now().Add(-time.Hour), time.Now()
	for _, c := range []struct {
		trusted bool
		auth    time.Time
		want    string
	}{{false, now, "network_not_allowed"}, {true, old, "fresh_signin_required"}, {true, now, "ok"}} {
		_, err := load(t, Actor{Trusted: c.trusted, AuthTime: c.auth}, strict).Can("backup", Create)
		if code(err) != c.want {
			t.Errorf("got %s, want %s", code(err), c.want)
		}
	}
	// A second role without conditions is enough on its own.
	if _, err := load(t, Actor{AuthTime: old}, strict, row("backup", "create", "all", nil, nil)).Can("backup", Create); err != nil {
		t.Error(err)
	}
}

func TestCannotGrantMoreThanYouHave(t *testing.T) {
	a := load(t, Actor{}, row("people", "change", "all", &planning, nil), row("groups", "view", "all", nil, nil))
	for name, c := range map[string]struct {
		p    Permission
		dep  *uuid.UUID
		want string
	}{
		"same reach":               {Permission{"people", Change, "all"}, &planning, "ok"},
		"smaller reach":            {Permission{"people", Change, "all"}, &permits, "ok"},
		"another department":       {Permission{"people", Change, "all"}, &finance, "escalation"},
		"whole organization":       {Permission{"people", Change, "all"}, nil, "escalation"},
		"receiver's department":    {Permission{"people", Change, "department"}, nil, "escalation"},
		"an action you lack":       {Permission{"people", Delete, "all"}, &planning, "escalation"},
		"full reach, any receiver": {Permission{"groups", View, "department"}, nil, "ok"},
	} {
		if got := code(a.CanGrant([]Permission{c.p}, c.dep)); got != c.want {
			t.Errorf("%s: got %s, want %s", name, got, c.want)
		}
	}
}
