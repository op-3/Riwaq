package signin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/keycloak"
	"riwaq/common/httpx"
)

// LinkMinutes is how long a password link works.
const LinkMinutes = 30

type Method struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"` // otp, webauthn, webauthn-passwordless or recovery-authn-codes
	Label     string    `json:"label"`
	CreatedAt time.Time `json:"createdAt"`
	Left      *int      `json:"left"` // recovery codes that still work
	Total     *int      `json:"total"`
}

type PersonView struct {
	Methods       []Method   `json:"methods"`
	PasswordSetAt *time.Time `json:"passwordSetAt"` // nil when there is none yet
	Locked        bool       `json:"locked"`
	Failures      int        `json:"failures"`
	Asked         []string   `json:"asked"` // what the next sign-in will ask for
	Sessions      int        `json:"sessions"`
	// Providers that this person signs in through.
	Links []PersonLink `json:"links"`
}

type PersonLink struct {
	ProviderID uuid.UUID `json:"providerId"`
	Provider   string    `json:"provider"`
	Account    string    `json:"account"` // the name of the account at the provider
}

func (s *Service) links(ctx context.Context, keycloakID string) ([]PersonLink, error) {
	out := []PersonLink{}
	list, err := s.kc.Links(ctx, keycloakID)
	if err != nil || len(list) == 0 {
		return out, err
	}
	known, err := s.q.ListProviders(ctx)
	if err != nil {
		return out, err
	}
	for _, l := range list {
		for _, p := range known {
			if p.Alias == l.Alias {
				out = append(out, PersonLink{p.ID, p.Name, l.Name})
			}
		}
	}
	return out, nil
}

// Unlink ends the tie between a person and a provider, and their sessions: a sign-in through that provider is
// no longer taken as this person. They can link again by signing in there and proving who they are in Riwaq.
func (s *Service) Unlink(ctx context.Context, a *authz.Actor, id, provider uuid.UUID) error {
	return s.change(ctx, a, id, func(q *db.Queries, u db.User) error {
		p, err := q.GetProvider(ctx, provider)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		} else if err != nil {
			return err
		}
		if err := s.record(ctx, q, a, u, "user.unlink", map[string]any{"provider": p.Name}); err != nil {
			return err
		}
		if err := s.kc.Unlink(ctx, *u.KeycloakID, p.Alias); err != nil {
			return err
		}
		return s.kc.EndSessions(ctx, *u.KeycloakID)
	})
}

var secondSteps = []string{"otp", "webauthn", "webauthn-passwordless", "recovery-authn-codes"}

// see allows people administrators within their departments, and sign-in administrators everywhere.
func (s *Service) see(ctx context.Context, a *authz.Actor, id uuid.UUID) (db.User, error) {
	row, err := s.q.GetUser(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.User{}, httpx.ErrNotFound
	} else if err != nil {
		return db.User{}, err
	}
	if err := a.CanIn("people", authz.View, row.User.DepartmentID); err != nil && whole(a, authz.View) != nil {
		return db.User{}, err
	}
	return row.User, nil
}

// change locks the person, checks the same two permissions, and refuses to touch stronger administrators.
func (s *Service) change(ctx context.Context, a *authz.Actor, id uuid.UUID, f func(*db.Queries, db.User) error) error {
	return s.tx(ctx, func(q *db.Queries) error {
		u, err := q.LockUser(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		} else if err != nil {
			return err
		}
		if err := a.CanIn("people", authz.Change, u.DepartmentID); err != nil && whole(a, authz.Change) != nil {
			return err
		}
		if id != a.ID {
			if err := a.CanAffect(ctx, q, id); err != nil {
				return err
			}
		}
		if u.KeycloakID == nil || u.Status == "deleted" {
			return httpx.E(http.StatusConflict, "wrong_state", "The account has changed. Reload the page.")
		}
		return f(q, u)
	})
}

func methods(list []keycloak.Credential) (out []Method, password *time.Time) {
	out = []Method{}
	for _, c := range list {
		at := time.UnixMilli(c.Created)
		if c.Type == "password" {
			password = &at
			continue
		}
		if !slices.Contains(secondSteps, c.Type) {
			continue
		}
		m := Method{ID: c.ID, Type: c.Type, Label: c.Label, CreatedAt: at}
		if c.Type == "recovery-authn-codes" {
			var d struct {
				Left  *int `json:"remainingCodes"`
				Total *int `json:"totalCodes"`
			}
			if json.Unmarshal([]byte(c.Data), &d) == nil {
				m.Left, m.Total = d.Left, d.Total
			}
		}
		out = append(out, m)
	}
	return out, password
}

// Refresh copies which second steps a person has. The worker calls it after Keycloak reports a change.
func Refresh(ctx context.Context, q *db.Queries, kc interface {
	Credentials(context.Context, string) ([]keycloak.Credential, error)
}, u db.User) error {
	list, err := kc.Credentials(ctx, *u.KeycloakID)
	if err != nil {
		return err
	}
	types := []string{}
	for _, c := range list {
		if slices.Contains(secondSteps, c.Type) && !slices.Contains(types, c.Type) {
			types = append(types, c.Type)
		}
	}
	slices.Sort(types)
	return q.SetTwoStep(ctx, db.SetTwoStepParams{ID: u.ID, Methods: types})
}

func (s *Service) Person(ctx context.Context, a *authz.Actor, id uuid.UUID) (PersonView, error) {
	out := PersonView{Methods: []Method{}, Asked: []string{}, Links: []PersonLink{}}
	u, err := s.see(ctx, a, id)
	if err != nil || u.KeycloakID == nil {
		return out, err
	}
	list, err := s.kc.Credentials(ctx, *u.KeycloakID)
	if err != nil {
		return out, err
	}
	out.Methods, out.PasswordSetAt = methods(list)
	if out.Locked, out.Failures, err = s.kc.Locked(ctx, *u.KeycloakID); err != nil {
		return out, err
	}
	asked, err := s.kc.Asked(ctx, *u.KeycloakID)
	if err != nil {
		return out, err
	}
	out.Asked = append(out.Asked, asked...)
	if out.Links, err = s.links(ctx, *u.KeycloakID); err != nil {
		return out, err
	}
	open, err := s.kc.Sessions(ctx, *u.KeycloakID)
	out.Sessions = len(open)
	return out, err
}

func (s *Service) record(ctx context.Context, q *db.Queries, a *authz.Actor, u db.User, action string, more map[string]any) error {
	return audit.Write(ctx, q, a, audit.Event{Action: action, Type: "user", ResourceID: u.ID.String(), Resource: u.Name(), Context: more})
}

// ResetPassword never shows or sets a password: the person chooses it.
func (s *Service) ResetPassword(ctx context.Context, a *authz.Actor, id uuid.UUID, how string) error {
	if how != "email" && how != "next_sign_in" {
		return httpx.Invalid(map[string]string{"how": "unknown"})
	}
	return s.change(ctx, a, id, func(q *db.Queries, u db.User) error {
		if u.Status != "active" {
			return httpx.E(http.StatusConflict, "wrong_state", "The account has changed. Reload the page.")
		}
		if u.Source == "directory" {
			return httpx.E(http.StatusConflict, "password_in_directory", "The password belongs to the connected directory.")
		}
		if err := s.record(ctx, q, a, u, "user.password_reset", map[string]any{"how": how}); err != nil {
			return err
		}
		if how == "next_sign_in" {
			return s.kc.Ask(ctx, *u.KeycloakID, keycloak.AskPassword)
		}
		if ok, err := q.HasSetting(ctx, "mail"); err != nil {
			return err
		} else if !ok {
			return httpx.E(http.StatusConflict, "mail_not_set_up", "Set up the mail server first.")
		}
		err := s.kc.SendPasswordLink(ctx, *u.KeycloakID, LinkMinutes*60)
		if keycloak.IsStatus(err, http.StatusInternalServerError) { // How Keycloak reports a mail server that refuses.
			return httpx.E(http.StatusBadGateway, "mail_failed", "The email could not be sent. Check the email settings.")
		}
		return err
	})
}

// RemoveMethod takes a second step away, for example after a phone is lost. The password is not a method here.
func (s *Service) RemoveMethod(ctx context.Context, a *authz.Actor, id uuid.UUID, credential string) error {
	return s.change(ctx, a, id, func(q *db.Queries, u db.User) error {
		list, err := s.kc.Credentials(ctx, *u.KeycloakID)
		if err != nil {
			return err
		}
		have, _ := methods(list)
		i := slices.IndexFunc(have, func(m Method) bool { return m.ID == credential })
		if i < 0 {
			return httpx.ErrNotFound
		}
		if err := s.record(ctx, q, a, u, "user.two_step_remove", map[string]any{"method": have[i].Type}); err != nil {
			return err
		}
		if err := s.kc.RemoveCredential(ctx, *u.KeycloakID, credential); err != nil {
			return err
		}
		return Refresh(ctx, q, s.kc, u)
	})
}

// AskFor makes the next sign-in start a setup.
func (s *Service) AskFor(ctx context.Context, a *authz.Actor, id uuid.UUID, what string) error {
	action := map[string]string{"otp": keycloak.AskOTP, "webauthn": keycloak.AskSecurityKey, "webauthn-passwordless": keycloak.AskPasskey, "recovery-authn-codes": keycloak.AskRecoveryCodes}[what]
	if action == "" {
		return httpx.Invalid(map[string]string{"method": "unknown"})
	}
	p, err := s.kc.Policy(ctx)
	if err != nil {
		return err
	}
	if on := map[string]bool{"otp": p.Methods.OTP, "webauthn": p.Methods.SecurityKey, "webauthn-passwordless": p.Methods.Passkey, "recovery-authn-codes": p.Methods.RecoveryCodes}[what]; !on {
		return httpx.E(http.StatusConflict, "method_off", "This method is switched off.")
	}
	return s.change(ctx, a, id, func(q *db.Queries, u db.User) error {
		if err := s.record(ctx, q, a, u, "user.two_step_ask", map[string]any{"method": what}); err != nil {
			return err
		}
		return s.kc.Ask(ctx, *u.KeycloakID, action)
	})
}

func (s *Service) Unlock(ctx context.Context, a *authz.Actor, id uuid.UUID) error {
	return s.change(ctx, a, id, func(q *db.Queries, u db.User) error {
		if err := s.record(ctx, q, a, u, "user.unlock", nil); err != nil {
			return err
		}
		return s.kc.Unlock(ctx, *u.KeycloakID)
	})
}
