// Package authz decides what an administrator may do. Every Admin endpoint goes through it.
package authz

import (
	"context"
	"net/netip"
	"slices"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
)

type Area string
type Action string

const (
	View   Action = "view"
	Change Action = "change"
	Create Action = "create"
	Delete Action = "delete"
)

// FreshFor is how long a sign-in counts as recent for sensitive changes.
const FreshFor = 10 * time.Minute

var (
	errNetwork = httpx.E(403, "network_not_allowed", "Administrators need to be on the office network or VPN.")
	errFresh   = httpx.E(403, "fresh_signin_required", "Sign in again to make this change.")

	// ErrNetwork is what a request from outside the trusted networks gets where one is required.
	ErrNetwork = errNetwork
)

// Reach is where a permission applies: everywhere, or in a set of departments.
type Reach struct {
	All         bool
	Departments []uuid.UUID
}

func (r Reach) None() bool { return !r.All && len(r.Departments) == 0 }

func (r Reach) Covers(department *uuid.UUID) bool {
	return r.All || (department != nil && slices.Contains(r.Departments, *department))
}

type cell struct {
	area   Area
	action Action
}

type grant struct {
	assignment uuid.UUID // the role assignment this comes from
	reach      Reach
	fresh      bool
	trustedNet bool
}

// Actor is the signed-in administrator with the permissions read for this request.
type Actor struct {
	ID       uuid.UUID
	Name     string
	IP       netip.Addr
	AuthTime time.Time
	Trusted  bool // the address is in a trusted network
	Key      bool // an API key, not a person: ID and Name are the key's
	grants   map[cell][]grant
	used     map[uuid.UUID]struct{} // assignments that allowed something in this request
}

// Used lists the role assignments that allowed something since the actor was loaded.
// It is what "last used" in a permission review is measured from.
func (a *Actor) Used() []uuid.UUID {
	out := make([]uuid.UUID, 0, len(a.used))
	for id := range a.used {
		out = append(out, id)
	}
	return out
}

type store interface {
	Grants(context.Context, uuid.UUID) ([]db.GrantsRow, error)
	DepartmentTree(context.Context, []uuid.UUID) ([]uuid.UUID, error)
}

// Load reads permissions on every request, so a removed role stops working at once.
func Load(ctx context.Context, q store, a Actor) (*Actor, error) {
	rows, err := q.Grants(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	a.grants, a.used = map[cell][]grant{}, map[uuid.UUID]struct{}{}
	trees := map[uuid.UUID][]uuid.UUID{}
	tree := func(root uuid.UUID) ([]uuid.UUID, error) {
		if t, ok := trees[root]; ok {
			return t, nil
		}
		t, err := q.DepartmentTree(ctx, []uuid.UUID{root})
		trees[root] = t
		return t, err
	}
	for _, r := range rows {
		g := grant{assignment: r.AssignmentID, fresh: r.RequireFreshSignin, trustedNet: r.TrustedNetworkOnly}
		switch {
		case r.Scope == "all" && r.AssignedDepartment == nil:
			g.reach.All = true
		case r.Scope == "all":
			g.reach.Departments, err = tree(*r.AssignedDepartment)
		case r.OwnDepartment != nil:
			g.reach.Departments, err = tree(*r.OwnDepartment)
			if err == nil && r.AssignedDepartment != nil { // Both limits apply.
				var limit []uuid.UUID
				limit, err = tree(*r.AssignedDepartment)
				g.reach.Departments = slices.DeleteFunc(slices.Clone(g.reach.Departments), func(d uuid.UUID) bool { return !slices.Contains(limit, d) })
			}
		}
		if err != nil {
			return nil, err
		}
		if !g.reach.None() {
			c := cell{Area(r.Area), Action(r.Action)}
			a.grants[c] = append(a.grants[c], g)
		}
	}
	return &a, nil
}

// KeyGrant is one permission that an API key takes from its role.
type KeyGrant struct {
	Area   Area
	Action Action
	Fresh  bool // the role asks for a fresh sign-in, which a key never has
}

// ForKey makes the actor for an API key. Its permissions cover the organization and hold only on a trusted network.
func ForKey(a Actor, cells []KeyGrant) *Actor {
	a.Key, a.AuthTime, a.used = true, time.Time{}, nil
	a.grants = map[cell][]grant{}
	for _, c := range cells {
		k := cell{c.Area, c.Action}
		a.grants[k] = append(a.grants[k], grant{reach: Reach{All: true}, fresh: c.Fresh, trustedNet: true})
	}
	return &a
}

// IsAdmin reports whether the person may open Admin at all.
func (a *Actor) IsAdmin() bool { return len(a.grants) > 0 }

// Can returns where the action is allowed, or why it is not.
// Grants that fail a condition are skipped, so a second role without it still counts.
func (a *Actor) Can(area Area, action Action) (Reach, error) { return a.can(area, action, true) }

// can does the work. Asking whether someone could hand a permission on is not a use of it, so that passes false.
func (a *Actor) can(area Area, action Action, use bool) (Reach, error) {
	var out Reach
	var blocked error
	for _, g := range a.grants[cell{area, action}] {
		switch {
		case g.trustedNet && !a.Trusted:
			blocked = errNetwork
			continue
		case g.fresh && action != View && time.Since(a.AuthTime) > FreshFor:
			if blocked == nil {
				blocked = errFresh
			}
			continue
		}
		if use && a.used != nil {
			a.used[g.assignment] = struct{}{}
		}
		out.All = out.All || g.reach.All
		for _, d := range g.reach.Departments {
			if !slices.Contains(out.Departments, d) {
				out.Departments = append(out.Departments, d)
			}
		}
	}
	if !out.None() {
		return out, nil
	}
	if blocked != nil {
		return out, blocked
	}
	return out, httpx.ErrForbidden
}

// CanIn checks one record. Outside the actor's reach it does not exist, which avoids confirming IDs.
func (a *Actor) CanIn(area Area, action Action, department *uuid.UUID) error {
	r, err := a.Can(area, action)
	if err != nil {
		return err
	}
	if !r.Covers(department) {
		return httpx.ErrNotFound
	}
	return nil
}

// MeetWatch is watching and hearing meetings. Only the built-in supervisor role holds it; administrators don't.
const MeetWatch Area = "meet_watch"

// Holds reports whether a role gives the action, whatever its conditions ask for at this moment (a fresh sign-in, a
// trusted network): what someone may be shown, not what they may do now.
func (a *Actor) Holds(area Area, action Action) bool { return len(a.grants[cell{area, action}]) > 0 }

// Permission is one cell of a role with its reach.
type Permission struct {
	Area   Area   `json:"area"`
	Action Action `json:"action"`
	Scope  string `json:"scope"`
}

// CanGrant stops privilege escalation: nobody can hand out, or edit into a role, a permission
// that they do not hold at the same or a wider reach.
func (a *Actor) CanGrant(perms []Permission, department *uuid.UUID) error {
	for _, p := range perms {
		area, action := p.Area, p.Action
		if area == MeetWatch {
			// Nobody who gives this has it. Whoever may change roles everywhere may name a supervisor, though never
			// themselves (see directory.Assign), and a second supervisor approves every use.
			area, action, department = "roles", Change, nil
		}
		r, err := a.can(area, action, false)
		if err != nil {
			if err == errNetwork || err == errFresh {
				return err
			}
			return httpx.E(403, "escalation", "You can't give a permission that you don't have.")
		}
		// "Own department" follows the receiver, whose department can change, so it needs full reach too.
		if !r.All && (p.Scope != "all" || department == nil || !r.Covers(department)) {
			return httpx.E(403, "escalation", "You can't give a permission that you don't have.")
		}
	}
	return nil
}
