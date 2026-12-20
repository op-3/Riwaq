package directory

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
)

var errEveryone = httpx.E(http.StatusConflict, "everyone_group", "This group always contains everyone and can't be changed that way.")

type GroupInput struct {
	Name           string      `json:"name"`
	Description    string      `json:"description"`
	Kind           string      `json:"kind"`
	DepartmentID   *uuid.UUID  `json:"departmentId"`
	ParentID       *uuid.UUID  `json:"parentId"`
	QuotaBytes     *int64      `json:"quotaBytes"`
	CanRequestMore bool        `json:"canRequestMore"`
	Managers       []uuid.UUID `json:"managers,omitempty"` // only when creating
	Members        []uuid.UUID `json:"members,omitempty"`  // only when creating
}

func (in *GroupInput) clean() error {
	in.Name, in.Description = tidy(in.Name), tidy(in.Description)
	bad := map[string]string{}
	text(bad, "name", in.Name, true, 100)
	text(bad, "description", in.Description, false, 300)
	quota(bad, in.QuotaBytes)
	switch in.Kind {
	case "manual", "everyone": // Creating "everyone" fails on its unique index; UpdateGroup guards the change.
	case "department":
		if in.DepartmentID == nil {
			bad["departmentId"] = "required"
		}
		if len(in.Members)+len(in.Managers) > 0 {
			bad["members"] = "follows_rule"
		}
	default:
		bad["kind"] = "unknown"
	}
	if len(in.Members)+len(in.Managers) > 1000 {
		bad["members"] = "too_many"
	}
	return problems(bad)
}

type GroupFilter struct {
	Search, Kind   string
	Page, PageSize int
}

func opt(s string) *string {
	if s = strings.TrimSpace(s); s == "" {
		return nil
	}
	return &s
}

func (s *Service) Groups(ctx context.Context, a *authz.Actor, f GroupFilter) ([]db.ListGroupsRow, int64, error) {
	r, err := a.Can("groups", authz.View)
	if err != nil {
		return nil, 0, err
	}
	rows, err := s.q.ListGroups(ctx, db.ListGroupsParams{AllDepartments: r.All, Departments: r.Departments, Search: opt(f.Search), Kind: opt(f.Kind),
		PageSize: int32(f.PageSize), Skip: int32((f.Page - 1) * f.PageSize)})
	if err != nil || len(rows) == 0 {
		return rows, 0, err
	}
	return rows, rows[0].Total, nil
}

func (s *Service) Group(ctx context.Context, a *authz.Actor, id uuid.UUID) (db.Group, error) {
	g, err := s.q.GetGroup(ctx, id)
	if err != nil {
		return g, missing(err)
	}
	return g, a.CanIn("groups", authz.View, g.DepartmentID)
}

func (s *Service) Members(ctx context.Context, a *authz.Actor, id uuid.UUID, page, size int) ([]db.ListMembersRow, int64, error) {
	if _, err := s.Group(ctx, a, id); err != nil {
		return nil, 0, err
	}
	rows, err := s.q.ListMembers(ctx, db.ListMembersParams{GroupID: id, PageSize: int32(size), Skip: int32((page - 1) * size)})
	if err != nil || len(rows) == 0 {
		return rows, 0, err
	}
	return rows, rows[0].Total, nil
}

// checkParent refuses loops, and refuses to lift members into a group with roles the actor can't give.
func checkParent(ctx context.Context, q *db.Queries, a *authz.Actor, group, parent uuid.UUID) error {
	p, err := q.GetGroup(ctx, parent)
	if err != nil {
		return asField(missing(err), "parentId")
	}
	if p.Kind == "everyone" {
		return httpx.Invalid(map[string]string{"parentId": "everyone"})
	}
	if err := a.CanIn("groups", authz.Change, p.DepartmentID); err != nil {
		return asField(err, "parentId")
	}
	above, err := q.GroupAncestors(ctx, parent)
	if err != nil {
		return err
	}
	if slices.Contains(above, group) {
		return httpx.Invalid(map[string]string{"parentId": "loop"})
	}
	return a.CanJoin(ctx, q, parent)
}

func (s *Service) CreateGroup(ctx context.Context, a *authz.Actor, in GroupInput) (db.Group, error) {
	var g db.Group
	if err := a.CanIn("groups", authz.Create, in.DepartmentID); err != nil {
		return g, asField(err, "departmentId")
	}
	if err := in.clean(); err != nil {
		return g, err
	}
	if in.Kind == "everyone" {
		return g, httpx.Invalid(map[string]string{"kind": "unknown"})
	}
	err := s.tx(ctx, func(q *db.Queries) (err error) {
		if in.ParentID != nil {
			if err := checkParent(ctx, q, a, uuid.Nil, *in.ParentID); err != nil {
				return err
			}
		}
		g, err = q.InsertGroup(ctx, db.InsertGroupParams{Name: in.Name, Description: in.Description, Kind: in.Kind, DepartmentID: in.DepartmentID, ParentID: in.ParentID,
			QuotaBytes: in.QuotaBytes, CanRequestMore: in.CanRequestMore})
		if err != nil {
			return err
		}
		for _, set := range []struct {
			field, role string
			ids         []uuid.UUID
		}{{"members", "member", in.Members}, {"managers", "manager", in.Managers}} {
			if _, err := visible(ctx, q, a, set.ids); err != nil {
				return asField(err, set.field)
			}
			for _, id := range set.ids {
				if err := q.PutMember(ctx, db.PutMemberParams{GroupID: g.ID, UserID: id, Role: set.role}); err != nil {
					return err
				}
			}
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "group.create", Type: "group", ResourceID: g.ID.String(), Resource: g.Name, After: in})
	})
	return g, err
}

func lockGroup(ctx context.Context, q *db.Queries, a *authz.Actor, id uuid.UUID, action authz.Action) (db.Group, error) {
	g, err := q.LockGroup(ctx, id)
	if err != nil {
		return g, missing(err)
	}
	return g, a.CanIn("groups", action, g.DepartmentID)
}

func (s *Service) UpdateGroup(ctx context.Context, a *authz.Actor, id uuid.UUID, in GroupInput) (db.Group, error) {
	var out db.Group
	if err := in.clean(); err != nil {
		return out, err
	}
	if in.Members != nil || in.Managers != nil {
		return out, httpx.Invalid(map[string]string{"members": "use_members"})
	}
	err := s.tx(ctx, func(q *db.Queries) error {
		g, err := lockGroup(ctx, q, a, id, authz.Change)
		if err != nil {
			return err
		}
		// Only the texts and the storage policy of "everyone" can change, and no other group can become it.
		if (g.Kind == "everyone") != (in.Kind == "everyone") || (g.Kind == "everyone" && (in.DepartmentID != nil || in.ParentID != nil)) {
			return errEveryone
		}
		if !same(g.DepartmentID, in.DepartmentID) {
			if err := a.CanIn("groups", authz.Change, in.DepartmentID); err != nil {
				return asField(err, "departmentId")
			}
		}
		if g.Kind != in.Kind || !same(g.DepartmentID, in.DepartmentID) { // Other people become members.
			if err := a.CanJoin(ctx, q, id); err != nil {
				return err
			}
		}
		if !same(g.ParentID, in.ParentID) {
			if g.ParentID != nil {
				if err := a.CanJoin(ctx, q, *g.ParentID); err != nil {
					return err
				}
			}
			if in.ParentID != nil {
				if err := checkParent(ctx, q, a, id, *in.ParentID); err != nil {
					return err
				}
			}
		}
		out, err = q.UpdateGroup(ctx, db.UpdateGroupParams{ID: id, Name: in.Name, Description: in.Description, Kind: in.Kind, DepartmentID: in.DepartmentID,
			ParentID: in.ParentID, QuotaBytes: in.QuotaBytes, CanRequestMore: in.CanRequestMore})
		if err != nil {
			return err
		}
		if err := authz.KeepSuperAdmin(ctx, q); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "group.update", Type: "group", ResourceID: id.String(), Resource: out.Name, Before: g, After: out})
	})
	return out, err
}

func (s *Service) DeleteGroup(ctx context.Context, a *authz.Actor, id uuid.UUID) error {
	return s.tx(ctx, func(q *db.Queries) error {
		g, err := lockGroup(ctx, q, a, id, authz.Delete)
		if err != nil {
			return err
		}
		if g.Kind == "everyone" {
			return errEveryone
		}
		if err := a.CanJoin(ctx, q, id); err != nil {
			return err
		}
		if n, err := q.AppsUsingGroup(ctx, &id); err != nil {
			return err
		} else if n > 0 {
			return httpx.E(http.StatusConflict, "group_in_use", "A connected app is limited to this group. Change the app first.")
		}
		if err := q.DeleteGroup(ctx, id); err != nil {
			return err
		}
		if err := authz.KeepSuperAdmin(ctx, q); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "group.delete", Type: "group", ResourceID: id.String(), Resource: g.Name, Before: g})
	})
}

// AddMembers also changes the role of people who are already in the group.
func (s *Service) AddMembers(ctx context.Context, a *authz.Actor, id uuid.UUID, users []uuid.UUID, role string) error {
	if role != "member" && role != "manager" {
		return httpx.Invalid(map[string]string{"role": "unknown"})
	}
	if len(users) == 0 || len(users) > 1000 {
		return httpx.Invalid(map[string]string{"users": "count"})
	}
	return s.tx(ctx, func(q *db.Queries) error { return Join(ctx, q, a, id, users, role) })
}

// Join is AddMembers inside a transaction that someone else holds.
func Join(ctx context.Context, q *db.Queries, a *authz.Actor, id uuid.UUID, users []uuid.UUID, role string) error {
	g, err := lockGroup(ctx, q, a, id, authz.Change)
	if err != nil {
		return err
	}
	if g.Kind != "manual" {
		return httpx.E(http.StatusConflict, "follows_rule", "Members of this group follow a rule.")
	}
	if err := a.CanJoin(ctx, q, id); err != nil {
		return err
	}
	people, err := visible(ctx, q, a, users)
	if err != nil {
		return asField(err, "users")
	}
	names := make([]string, len(people))
	for i, p := range people {
		if err := q.PutMember(ctx, db.PutMemberParams{GroupID: id, UserID: p.ID, Role: role}); err != nil {
			return err
		}
		names[i] = p.Name()
	}
	return audit.Write(ctx, q, a, audit.Event{Action: "group.add_members", Type: "group", ResourceID: id.String(), Resource: g.Name,
		After: map[string]any{"users": users, "names": names, "role": role}})
}

func (s *Service) RemoveMember(ctx context.Context, a *authz.Actor, id, user uuid.UUID) error {
	return s.tx(ctx, func(q *db.Queries) error {
		g, err := lockGroup(ctx, q, a, id, authz.Change)
		if err != nil {
			return err
		}
		if err := a.CanJoin(ctx, q, id); err != nil {
			return err
		}
		n, err := q.DeleteMember(ctx, db.DeleteMemberParams{GroupID: id, UserID: user})
		if err != nil {
			return err
		}
		if n == 0 {
			return httpx.ErrNotFound
		}
		if err := authz.KeepSuperAdmin(ctx, q); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "group.remove_member", Type: "group", ResourceID: id.String(), Resource: g.Name, Before: map[string]any{"user": user}})
	})
}
