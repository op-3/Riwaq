package authz

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/google/uuid"

	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
)

var ErrLastSuperAdmin = httpx.E(http.StatusConflict, "last_super_admin", "Riwaq needs at least one active super administrator.")

// CanAffect allows touching a person only when the actor holds everything that person holds.
func (a *Actor) CanAffect(ctx context.Context, q *db.Queries, user uuid.UUID) error {
	perms, err := q.UserPermissions(ctx, user)
	if err != nil {
		return err
	}
	for _, p := range perms {
		if err := a.CanGrant([]Permission{{Area(p.Area), Action(p.Action), p.Scope}}, p.DepartmentID); err != nil {
			var e *httpx.Error
			if errors.As(err, &e) && e.Code == "escalation" {
				return httpx.E(http.StatusForbidden, "stronger_admin", "This person has permissions that you don't have.")
			}
			return err
		}
	}
	return nil
}

// CanJoin treats putting someone into a group, or taking them out, like handing out the group's roles.
func (a *Actor) CanJoin(ctx context.Context, q *db.Queries, groups ...uuid.UUID) error {
	if len(groups) == 0 {
		return nil
	}
	perms, err := q.GroupPermissions(ctx, groups)
	if err != nil {
		return err
	}
	for _, p := range perms {
		if err := a.CanGrant([]Permission{{Area(p.Area), Action(p.Action), p.Scope}}, p.DepartmentID); err != nil {
			return err
		}
	}
	return nil
}

// CanMoveBetween covers the groups that people enter and leave when their department changes.
func (a *Actor) CanMoveBetween(ctx context.Context, q *db.Queries, departments ...*uuid.UUID) error {
	var ids []uuid.UUID
	for _, d := range departments {
		if d != nil {
			ids = append(ids, *d)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	groups, err := q.DepartmentGroups(ctx, ids)
	if err != nil {
		return err
	}
	return a.CanJoin(ctx, q, groups...)
}

// CanPlaceUnder stops someone from widening a limited role by moving a department below another.
func (a *Actor) CanPlaceUnder(ctx context.Context, q *db.Queries, moved, parent uuid.UUID) error {
	perms, err := q.PermissionsAbove(ctx, parent)
	if err != nil {
		return err
	}
	for _, p := range perms {
		if err := a.CanGrant([]Permission{{Area(p.Area), Action(p.Action), p.Scope}}, &moved); err != nil {
			return err
		}
	}
	return nil
}

// KeepSuperAdmin runs at the end of a transaction that holds LockSuperAdmins.
func KeepSuperAdmin(ctx context.Context, q *db.Queries) error {
	n, err := q.CountSuperAdmins(ctx)
	if err == nil && n == 0 {
		return ErrLastSuperAdmin
	}
	return err
}

// Areas is the order in which the roles screen lists them, and what a custom role may hold. MeetWatch is not one.
var Areas = []Area{"organization", "people", "groups", "roles", "signin", "apps", "drive", "meet", "monitoring", "logs", "audit", "updates", "agent", "backup", "security", "settings"}
var Actions = []Action{View, Change, Create, Delete}

func (p Permission) Valid() bool {
	return slices.Contains(Areas, p.Area) && slices.Contains(Actions, p.Action) && (p.Scope == "all" || p.Scope == "department")
}

// Map tells the interface what to offer. The server still checks every request.
func (a *Actor) Map() map[Area]map[Action]string {
	out := map[Area]map[Action]string{}
	for c, gs := range a.grants {
		if out[c.area] == nil {
			out[c.area] = map[Action]string{}
		}
		scope := "department"
		if slices.ContainsFunc(gs, func(g grant) bool { return g.reach.All }) {
			scope = "all"
		}
		out[c.area][c.action] = scope
	}
	return out
}
