package directory

import (
	"context"
	"net/http"
	"net/netip"
	"slices"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
)

var errBuiltIn = httpx.E(http.StatusConflict, "built_in_role", "Built-in roles can't be changed. Create a custom role instead.")

type RoleInput struct {
	Name               string             `json:"name"`
	RequireFreshSignin bool               `json:"requireFreshSignin"`
	TrustedNetworkOnly bool               `json:"trustedNetworkOnly"`
	Permissions        []authz.Permission `json:"permissions"`
}

type Role struct {
	db.Role
	Permissions []db.RolePermissionsRow `json:"permissions"`
}

func (in *RoleInput) clean() error {
	in.Name = tidy(in.Name)
	bad := map[string]string{}
	text(bad, "name", in.Name, true, 100)
	if len(in.Permissions) == 0 {
		bad["permissions"] = "required"
	}
	seen := map[authz.Permission]bool{}
	for _, p := range in.Permissions {
		cell := authz.Permission{Area: p.Area, Action: p.Action}
		if !p.Valid() || seen[cell] {
			bad["permissions"] = "unknown"
		}
		seen[cell] = true
	}
	return problems(bad)
}

func (s *Service) Roles(ctx context.Context, a *authz.Actor) ([]db.ListRolesRow, error) {
	if _, err := a.Can("roles", authz.View); err != nil {
		return nil, err
	}
	return s.q.ListRoles(ctx)
}

func (s *Service) Role(ctx context.Context, a *authz.Actor, id uuid.UUID) (Role, error) {
	if _, err := a.Can("roles", authz.View); err != nil {
		return Role{}, err
	}
	return loadRole(ctx, s.q, id)
}

func loadRole(ctx context.Context, q *db.Queries, id uuid.UUID) (Role, error) {
	r, err := q.GetRole(ctx, id)
	if err != nil {
		return Role{}, missing(err)
	}
	perms, err := q.RolePermissions(ctx, id)
	return Role{r, perms}, err
}

func (r Role) permissions() []authz.Permission {
	out := make([]authz.Permission, len(r.Permissions))
	for i, p := range r.Permissions {
		out[i] = authz.Permission{Area: authz.Area(p.Area), Action: authz.Action(p.Action), Scope: p.Scope}
	}
	return out
}

// Networks returns the trusted networks that are in force. None are set until an administrator adds them.
func (s *Service) Networks(ctx context.Context) ([]netip.Prefix, error) {
	rows, err := s.q.NetworksOfKind(ctx, "trusted")
	var out []netip.Prefix
	for _, r := range rows {
		if p, err := netip.ParsePrefix(r); err == nil {
			out = append(out, p)
		}
	}
	return out, err
}

// everywhere is for role definitions, which apply to the whole organization.
func everywhere(a *authz.Actor, action authz.Action) error {
	r, err := a.Can("roles", action)
	if err == nil && !r.All {
		return httpx.ErrForbidden
	}
	return err
}

// SaveRole creates the role when id is nil.
func (s *Service) SaveRole(ctx context.Context, a *authz.Actor, id *uuid.UUID, in RoleInput) (Role, error) {
	var out Role
	action, verb := authz.Create, "role.create"
	if id != nil {
		action, verb = authz.Change, "role.update"
	}
	if err := everywhere(a, action); err != nil {
		return out, err
	}
	if err := in.clean(); err != nil {
		return out, err
	}
	if err := a.CanGrant(in.Permissions, nil); err != nil {
		return out, err
	}
	if in.TrustedNetworkOnly {
		if nets, err := s.Networks(ctx); err != nil {
			return out, err
		} else if len(nets) == 0 { // Nobody could use the role.
			return out, httpx.Invalid(map[string]string{"trustedNetworkOnly": "no_networks"})
		}
	}
	err := s.tx(ctx, func(q *db.Queries) error {
		var before any
		var role db.Role
		var err error
		if id == nil {
			role, err = q.InsertRole(ctx, db.InsertRoleParams{Name: in.Name, RequireFreshSignin: in.RequireFreshSignin, TrustedNetworkOnly: in.TrustedNetworkOnly})
		} else {
			old, e := s.changeable(ctx, q, a, *id)
			if e != nil {
				return e
			}
			before = old
			if err := q.ClearRolePermissions(ctx, *id); err != nil {
				return err
			}
			role, err = q.UpdateRole(ctx, db.UpdateRoleParams{ID: *id, Name: in.Name, RequireFreshSignin: in.RequireFreshSignin, TrustedNetworkOnly: in.TrustedNetworkOnly})
		}
		if err != nil {
			return err
		}
		for _, p := range in.Permissions {
			if err := q.AddRolePermission(ctx, db.AddRolePermissionParams{RoleID: role.ID, Area: string(p.Area), Action: string(p.Action), Scope: p.Scope}); err != nil {
				return err
			}
		}
		if out, err = loadRole(ctx, q, role.ID); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: verb, Type: "role", ResourceID: role.ID.String(), Resource: role.Name, Before: before, After: in})
	})
	return out, err
}

// changeable refuses built-in roles and roles that hold more than the actor does.
func (s *Service) changeable(ctx context.Context, q *db.Queries, a *authz.Actor, id uuid.UUID) (Role, error) {
	r, err := loadRole(ctx, q, id)
	if err != nil {
		return r, err
	}
	if r.Key != nil {
		return r, errBuiltIn
	}
	return r, a.CanGrant(r.permissions(), nil)
}

func (s *Service) DeleteRole(ctx context.Context, a *authz.Actor, id uuid.UUID) error {
	if err := everywhere(a, authz.Delete); err != nil {
		return err
	}
	return s.tx(ctx, func(q *db.Queries) error {
		old, err := s.changeable(ctx, q, a, id)
		if err != nil {
			return err
		}
		held, err := q.ListAssignments(ctx, db.ListAssignmentsParams{RoleID: &id})
		if err != nil {
			return err
		}
		if len(held) > 0 {
			return httpx.E(http.StatusConflict, "role_in_use", "Remove this role from everyone first.")
		}
		if err := q.DeleteRole(ctx, id); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "role.delete", Type: "role", ResourceID: id.String(), Resource: old.Name, Before: old})
	})
}

// Assignments lists who holds which role, limited to people and groups the actor may see.
func (s *Service) Assignments(ctx context.Context, a *authz.Actor, f db.ListAssignmentsParams) ([]db.ListAssignmentsRow, error) {
	r, err := a.Can("roles", authz.View)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListAssignments(ctx, f)
	if err != nil {
		return nil, err
	}
	out := rows[:0]
	for _, x := range rows {
		d := x.HolderDepartment
		if x.GroupID != nil {
			d = x.GroupDepartment
		}
		if r.Covers(d) {
			out = append(out, x)
		}
	}
	return out, nil
}

type AssignmentInput struct {
	RoleID       uuid.UUID  `json:"roleId"`
	UserID       *uuid.UUID `json:"userId"`
	GroupID      *uuid.UUID `json:"groupId"`
	DepartmentID *uuid.UUID `json:"departmentId"`
	EndsAt       *time.Time `json:"endsAt"`
	Reason       string     `json:"reason"`
}

func (s *Service) Assign(ctx context.Context, a *authz.Actor, in AssignmentInput) (db.RoleAssignment, error) {
	var out db.RoleAssignment
	if err := a.CanIn("roles", authz.Change, in.DepartmentID); err != nil {
		return out, asField(err, "departmentId")
	}
	in.Reason = tidy(in.Reason)
	bad := map[string]string{}
	text(bad, "reason", in.Reason, false, 300)
	if (in.UserID == nil) == (in.GroupID == nil) {
		bad["holder"] = "required"
	}
	if in.EndsAt != nil && !in.EndsAt.After(time.Now()) {
		bad["endsAt"] = "past"
	}
	if err := problems(bad); err != nil {
		return out, err
	}
	err := s.tx(ctx, func(q *db.Queries) error {
		role, err := loadRole(ctx, q, in.RoleID)
		if err != nil {
			return asField(err, "roleId")
		}
		if err := a.CanGrant(role.permissions(), in.DepartmentID); err != nil {
			return err
		}
		if slices.ContainsFunc(role.permissions(), func(p authz.Permission) bool { return p.Area == authz.MeetWatch }) {
			// Supervisors are named one by one, by someone else, for the whole organization.
			switch {
			case a.Key:
				return httpx.ErrForbidden
			case in.UserID == nil:
				return httpx.Invalid(map[string]string{"holder": "person_only"})
			case *in.UserID == a.ID:
				return httpx.Invalid(map[string]string{"holder": "not_yourself"})
			case in.DepartmentID != nil:
				return httpx.Invalid(map[string]string{"departmentId": "whole_only"})
			}
		}
		holder, err := holderName(ctx, q, a, in)
		if err != nil {
			return asField(err, "holder")
		}
		out, err = q.InsertAssignment(ctx, db.InsertAssignmentParams{RoleID: in.RoleID, UserID: in.UserID, GroupID: in.GroupID, DepartmentID: in.DepartmentID,
			EndsAt: in.EndsAt, Reason: in.Reason, AssignedBy: &a.ID})
		if err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "role.assign", Type: "role", ResourceID: in.RoleID.String(), Resource: role.Name, After: in, Context: map[string]any{"holder": holder}})
	})
	return out, err
}

func holderName(ctx context.Context, q *db.Queries, a *authz.Actor, in AssignmentInput) (string, error) {
	if in.UserID != nil {
		p, err := visible(ctx, q, a, []uuid.UUID{*in.UserID})
		if err != nil {
			return "", err
		}
		return p[0].Name(), nil
	}
	g, err := q.GetGroup(ctx, *in.GroupID)
	if err != nil {
		return "", missing(err)
	}
	if g.Kind == "everyone" {
		return "", httpx.Invalid(map[string]string{"holder": "everyone"})
	}
	return g.Name, a.CanIn("groups", authz.View, g.DepartmentID)
}

func (s *Service) Unassign(ctx context.Context, a *authz.Actor, id uuid.UUID) error {
	return s.tx(ctx, func(q *db.Queries) error {
		old, err := q.GetAssignment(ctx, id)
		if err != nil {
			return missing(err)
		}
		if err := a.CanIn("roles", authz.Change, old.DepartmentID); err != nil {
			return err
		}
		role, err := loadRole(ctx, q, old.RoleID)
		if err != nil {
			return err
		}
		if err := a.CanGrant(role.permissions(), old.DepartmentID); err != nil {
			return err
		}
		if err := q.DeleteAssignment(ctx, id); err != nil {
			return err
		}
		if err := authz.KeepSuperAdmin(ctx, q); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "role.unassign", Type: "role", ResourceID: role.ID.String(), Resource: role.Name, Before: old})
	})
}
