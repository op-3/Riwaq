package people

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/directory"
	"riwaq/admin/internal/mail"
	"riwaq/common/httpx"
)

// InvitationState says what happened to the last invitation.
type InvitationState struct {
	State     string    `json:"state"` // sending, failing, sent or expired
	ExpiresAt time.Time `json:"expiresAt"`
}

// Invitation returns nil for accounts that are in use or were never invited.
func (s *Service) Invitation(ctx context.Context, u db.User) (*InvitationState, error) {
	if u.Status != "invited" {
		return nil, nil
	}
	inv, err := s.q.LatestInvitation(ctx, u.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	out := &InvitationState{"sending", inv.ExpiresAt}
	if time.Now().After(inv.ExpiresAt) {
		out.State = "expired"
	} else if inv.SentAt != nil {
		out.State = "sent"
	} else if failing, err := s.q.InvitationProblem(ctx, u.ID); err != nil {
		return nil, err
	} else if failing {
		out.State = "failing"
	}
	return out, nil
}

// Invite emails a link to someone who has not signed in yet. A newer link does not cancel an older
// one that is still valid: both went to the same mailbox, because changing the address ends all links.
func (s *Service) Invite(ctx context.Context, a *authz.Actor, id uuid.UUID, days int) error {
	if _, err := a.Can(area, authz.Change); err != nil {
		return err
	}
	if days < 1 || days > 30 {
		return httpx.Invalid(map[string]string{"days": "unknown"})
	}
	return s.tx(ctx, func(q *db.Queries) error {
		u, err := s.lock(ctx, q, a, id, authz.Change)
		if err != nil {
			return err
		}
		if u.Status != "invited" {
			return httpx.E(http.StatusConflict, "wrong_state", "The account has changed. Reload the page.")
		}
		if err := needMail(ctx, q); err != nil {
			return err
		}
		return send(ctx, q, a, u, days)
	})
}

func needMail(ctx context.Context, q *db.Queries) error {
	ok, err := q.HasSetting(ctx, mail.Key)
	if err == nil && !ok {
		return httpx.E(http.StatusConflict, "mail_not_set_up", "Set up the mail server first.")
	}
	return err
}

// send writes the invitation down. The worker sends it after the account exists in Keycloak.
func send(ctx context.Context, q *db.Queries, a *authz.Actor, u db.User, days int) error {
	if err := q.AddInvitation(ctx, db.AddInvitationParams{UserID: u.ID, InvitedBy: &a.ID, Days: int32(days)}); err != nil {
		return err
	}
	if err := q.AddIdentityJob(ctx, db.AddIdentityJobParams{Kind: "send_invitation", UserID: u.ID}); err != nil {
		return err
	}
	return audit.Write(ctx, q, a, audit.Event{Action: "user.invite", Type: "user", ResourceID: u.ID.String(), Resource: u.Name(), Context: map[string]any{"days": days}})
}

type Invitations struct {
	Emails       []string   `json:"emails"`
	DepartmentID *uuid.UUID `json:"departmentId"`
	GroupID      *uuid.UUID `json:"groupId"`
	Days         int        `json:"days"`
}

type Invited struct {
	Invited int      `json:"invited"`
	Skipped []string `json:"skipped"` // these addresses already have an account
}

// InviteNew creates an account for each address and emails the links. Keycloak asks each person for their name.
func (s *Service) InviteNew(ctx context.Context, a *authz.Actor, in Invitations) (Invited, error) {
	out := Invited{Skipped: []string{}}
	if err := a.CanIn(area, authz.Create, in.DepartmentID); err != nil {
		return out, outside(err)
	}
	if in.Days < 1 || in.Days > 30 {
		return out, httpx.Invalid(map[string]string{"days": "unknown"})
	}
	seen, emails := map[string]bool{}, []string{}
	for _, e := range in.Emails {
		clean, ok := CleanEmail(e)
		if !ok {
			return out, httpx.Invalid(map[string]string{"emails": "incomplete"})
		}
		if !seen[clean] {
			seen[clean], emails = true, append(emails, clean)
		}
	}
	if len(emails) == 0 || len(emails) > 200 {
		return out, httpx.Invalid(map[string]string{"emails": "count"})
	}
	err := s.tx(ctx, func(q *db.Queries) error {
		if err := q.LockSuperAdmins(ctx); err != nil {
			return err
		}
		if err := needMail(ctx, q); err != nil {
			return err
		}
		if err := a.CanMoveBetween(ctx, q, in.DepartmentID); err != nil {
			return err
		}
		taken, err := q.EmailsInUse(ctx, emails)
		if err != nil {
			return err
		}
		var ids []uuid.UUID
		for _, email := range emails {
			if slices.Contains(taken, email) {
				out.Skipped = append(out.Skipped, email)
				continue
			}
			u, err := q.InsertUser(ctx, db.InsertUserParams{Email: email, DepartmentID: in.DepartmentID, Status: "invited"})
			if err != nil {
				return err
			}
			if err := q.AddIdentityJob(ctx, db.AddIdentityJobParams{Kind: "sync_user", UserID: u.ID}); err != nil {
				return err
			}
			if err := audit.Write(ctx, q, a, audit.Event{Action: "user.create", Type: "user", ResourceID: u.ID.String(), Resource: email,
				After: Input{Email: email, DepartmentID: in.DepartmentID}}); err != nil {
				return err
			}
			if err := send(ctx, q, a, u, in.Days); err != nil {
				return err
			}
			ids = append(ids, u.ID)
		}
		out.Invited = len(ids)
		if in.GroupID == nil || len(ids) == 0 {
			return nil
		}
		return directory.Join(ctx, q, a, *in.GroupID, ids, "member")
	})
	return out, err
}
