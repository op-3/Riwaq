package directory

import (
	"context"

	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
)

// Access explains what a person belongs to and may do. A part is nil when the viewer has no right to see it.
type Access struct {
	Groups      []db.PersonGroupsRow `json:"groups"`
	Roles       []db.PersonRolesRow  `json:"roles"`
	Permissions []db.RolePermission  `json:"permissions"`
	Apps        []db.PersonAppsRow   `json:"apps"`
}

// PersonAccess expects the caller to have checked that the actor may see this person.
func (s *Service) PersonAccess(ctx context.Context, a *authz.Actor, person db.User) (Access, error) {
	var out Access
	if r, err := a.Can("groups", authz.View); err == nil {
		rows, err := s.q.PersonGroups(ctx, person.ID)
		if err != nil {
			return out, err
		}
		out.Groups = []db.PersonGroupsRow{}
		for _, g := range rows {
			if r.Covers(g.DepartmentID) {
				out.Groups = append(out.Groups, g)
			}
		}
	}
	if r, err := a.Can("roles", authz.View); err == nil && r.Covers(person.DepartmentID) {
		if out.Roles, err = s.q.PersonRoles(ctx, &person.ID); err != nil {
			return out, err
		}
		ids := make([]uuid.UUID, len(out.Roles))
		for i, x := range out.Roles {
			ids[i] = x.RoleID
		}
		if out.Permissions, err = s.q.PermissionsOfRoles(ctx, ids); err != nil {
			return out, err
		}
	}
	// Which apps someone can open is part of how apps are set up, so it takes the right to see that.
	if r, err := a.Can("apps", authz.View); err == nil && r.All && person.Status != "deleted" {
		if out.Apps, err = s.q.PersonApps(ctx, person.ID); err != nil {
			return out, err
		}
	}
	return out, nil
}
