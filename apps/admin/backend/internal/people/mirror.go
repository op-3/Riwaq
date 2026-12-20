package people

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"riwaq/admin/internal/db"
)

// mirrorGroups keeps Keycloak's copy of the groups that connected apps depend on: the groups an app is limited to, and
// every group once an app is told about groups. Membership changes in many places (by hand, by department, through a
// child group, from a directory), so this compares what should be with what was sent instead of following each change.
//
// Someone who leaves a group that an app is limited to is signed out of that app's sessions.
func (s *Service) mirrorGroups(ctx context.Context, kc identity) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if mine, err := q.LockMirror(ctx); err != nil || !mine {
			return err // Another worker, or an app that is being saved, is at it.
		}
		gone, err := q.MirroredGroupsGone(ctx)
		if err != nil {
			return err
		}
		for _, g := range gone {
			if err := kc.DeleteGroup(ctx, g.KeycloakID); err != nil {
				return err
			}
			if err := q.DeleteMirroredMembers(ctx, g.GroupID); err != nil {
				return err
			}
			if err := q.DeleteMirroredGroup(ctx, g.GroupID); err != nil {
				return err
			}
		}
		groups, err := q.GroupsToMirror(ctx)
		if err != nil {
			return err
		}
		for _, g := range groups {
			id, err := kc.PutGroup(ctx, g.KeycloakID, g.Name)
			if err != nil {
				// Two groups that swap names collide for a moment. The others must not wait for them.
				slog.WarnContext(ctx, "a group will be copied to Keycloak again", "group", g.ID, "error", err)
				continue
			}
			if err := q.PutMirroredGroup(ctx, db.PutMirroredGroupParams{GroupID: g.ID, KeycloakID: id, Name: g.Name}); err != nil {
				return err
			}
		}
		leaving, err := q.MembersToUnmirror(ctx)
		if err != nil {
			return err
		}
		for _, m := range leaving {
			if err := kc.SetMember(ctx, m.KeycloakUser, m.KeycloakGroup, false); err != nil {
				return err
			}
			apps, err := q.AppsLimitedTo(ctx, &m.GroupID)
			if err != nil {
				return err
			}
			for _, app := range apps {
				if err := kc.EndAppSessions(ctx, *app, m.KeycloakUser); err != nil {
					return err
				}
			}
			if err := q.DeleteMirroredMember(ctx, db.DeleteMirroredMemberParams{GroupID: m.GroupID, UserID: m.UserID}); err != nil {
				return err
			}
		}
		joining, err := q.MembersToMirror(ctx)
		if err != nil {
			return err
		}
		for _, m := range joining {
			if err := kc.SetMember(ctx, m.KeycloakUser, m.KeycloakGroup, true); err != nil {
				return err
			}
			if err := q.PutMirroredMember(ctx, db.PutMirroredMemberParams{GroupID: m.GroupID, UserID: m.UserID, KeycloakUser: m.KeycloakUser}); err != nil {
				return err
			}
		}
		if len(leaving)+len(joining) >= 200 { // More are waiting.
			s.Nudge()
		}
		return nil
	})
}
