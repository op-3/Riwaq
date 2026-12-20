package people

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"riwaq/admin/internal/db"
	"riwaq/admin/internal/keycloak"
	"riwaq/admin/internal/signin"
)

type identity interface {
	SyncUser(context.Context, keycloak.Person) (string, error)
	SetDirectoryUser(ctx context.Context, id string, p keycloak.Person) error
	DeleteUser(context.Context, string) error
	EndSessions(context.Context, string) error
	SendInvitation(ctx context.Context, id string, validFor time.Duration, askName bool) error
	Events(ctx context.Context, since time.Time) ([]keycloak.Event, error)
	Credentials(ctx context.Context, id string) ([]keycloak.Credential, error)
	Ask(ctx context.Context, id, add string, remove ...string) error
	SetOrganization(context.Context, keycloak.Organization) error
	NameOf(ctx context.Context, id string) (first, last string, err error)
	PutGroup(ctx context.Context, id, name string) (string, error)
	DeleteGroup(ctx context.Context, id string) error
	SetMember(ctx context.Context, user, group string, member bool) error
	EndAppSessions(ctx context.Context, id, user string) error
}

// Run applies identity jobs until ctx ends. Several instances may run at the same time.
func (s *Service) Run(ctx context.Context, kc identity) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	var cleaned time.Time
	var shown keycloak.Organization // what the sign-in pages show, unknown after a start
	for {
		if err := s.showOrganization(ctx, kc, &shown); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "the sign-in pages will be updated again", "error", err)
		}
		if err := s.askForTwoStep(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "two-step policy", "error", err)
		}
		if err := s.mirrorGroups(ctx, kc); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "groups will be copied to Keycloak again", "error", err)
		}
		n, err := s.work(ctx, kc)
		if err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "identity worker", "error", err)
		}
		if n > 0 && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := s.readEvents(ctx, kc); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "sign-ins will be read again", "error", err)
			}
			if time.Since(cleaned) > time.Hour {
				if err := s.q.ForgetOldSignIns(ctx); err != nil && ctx.Err() == nil {
					slog.WarnContext(ctx, "old sign-ins stay for now", "error", err)
				}
				cleaned = time.Now()
			}
		case <-s.wake:
		}
	}
}

func (s *Service) showOrganization(ctx context.Context, kc identity, shown *keycloak.Organization) error {
	o, err := s.q.GetOrganization(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // Not set up yet.
	} else if err != nil {
		return err
	}
	now := keycloak.Organization{NameEn: o.NameEn, NameAr: o.NameAr, SupportEmail: o.SupportEmail, DefaultLang: o.DefaultLang}
	if now == *shown {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := kc.SetOrganization(ctx, now); err != nil {
		return err
	}
	*shown = now
	return nil
}

// askForTwoStep compares everyone with the policy. Roles, groups and second steps change in many places,
// so one look at all people is safer than a reminder in each of them.
func (s *Service) askForTwoStep(ctx context.Context) error {
	e, err := signin.LoadEnforcement(ctx, s.q)
	if err != nil {
		return err
	}
	_, err = s.q.AskForTwoStep(ctx, db.AskForTwoStepParams{Who: e.TwoStepFor, Methods: e.Methods, Ask: e.Ask})
	return err
}

var results = map[string]string{"": "ok", "invalid_user_credentials": "wrong", "user_not_found": "wrong", "invalid_authentication_session": "interrupted",
	"user_temporarily_disabled": "locked", "user_disabled": "suspended"}

// readEvents copies sign-ins to every app, and follows up on them: the first sign-in activates an account,
// and people who were invited by address alone have entered their name by then.
func (s *Service) readEvents(ctx context.Context, kc identity) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	at, err := s.q.EventsRead(ctx)
	if err != nil {
		return err
	}
	// Reads the last seconds again, because an event becomes visible slightly after its time.
	list, err := kc.Events(ctx, time.UnixMilli(max(0, at-15000)))
	if err != nil {
		return err
	}
	changed := map[string]db.User{}
	for _, e := range list {
		u, err := s.q.UserByKeycloakID(ctx, e.UserID)
		known := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		at = max(at, e.Time)
		// What the latest sign-ins through a provider showed: an accepted answer, or one that was refused.
		if alias := e.Details["identity_provider"]; alias != "" && e.Type == "LOGIN" {
			if err := s.q.ProviderWorked(ctx, db.ProviderWorkedParams{Alias: alias, At: new(time.UnixMilli(e.Time))}); err != nil {
				return err
			}
		}
		if strings.HasPrefix(e.Type, "IDENTITY_PROVIDER_") {
			if alias := e.Details["identity_provider"]; alias != "" {
				if err := s.q.ProviderFailed(ctx, db.ProviderFailedParams{Alias: alias, At: new(time.UnixMilli(e.Time)), Error: e.Error}); err != nil {
					return err
				}
			}
			continue
		}
		if e.Type != "LOGIN" && e.Type != "LOGIN_ERROR" {
			if known {
				changed[e.UserID] = u
			}
			continue
		}
		row := db.AddSignInEventParams{ID: e.ID, At: time.UnixMilli(e.Time), App: e.ClientID, SessionID: e.SessionID, Ip: e.IP, Result: results[e.Error]}
		if known {
			row.UserID = &u.ID
		}
		if row.Result == "" {
			row.Result = "interrupted" // Expired pages, cancelled steps and the like, not a wrong password.
		}
		if err := s.q.AddSignInEvent(ctx, row); err != nil {
			return err
		}
		if !known && e.Type == "LOGIN" {
			if err := s.q.WantSyncSoon(ctx); err != nil {
				return err
			}
		}
		if known && e.Type == "LOGIN" {
			if err := s.signedIn(ctx, kc, e); err != nil {
				return err
			}
		}
	}
	for _, u := range changed {
		if err := signin.Refresh(ctx, s.q, kc, u); err != nil {
			return err
		}
	}
	return s.q.SetEventsRead(ctx, at)
}

func (s *Service) signedIn(ctx context.Context, kc identity, e keycloak.Event) error {
	row, err := s.q.PersonSignedIn(ctx, db.PersonSignedInParams{KeycloakID: e.UserID, At: time.UnixMilli(e.Time)})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // Already recorded.
	} else if err != nil || !row.Unnamed {
		return err
	}
	first, last, err := kc.NameOf(ctx, e.UserID)
	if err != nil {
		return err
	}
	return s.q.NamePerson(ctx, db.NamePersonParams{ID: row.ID, FirstName: first, LastName: last})
}

// work keeps the row locks while it talks to Keycloak, so no other worker takes the same person.
func (s *Service) work(ctx context.Context, kc identity) (n int, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		jobs, err := q.DueIdentityJobs(ctx)
		if err != nil {
			return err
		}
		n = len(jobs)
		for _, j := range jobs {
			jc, cancel := context.WithTimeout(ctx, 20*time.Second)
			failure := s.apply(jc, q, kc, j)
			cancel()
			if failure == nil {
				err = q.FinishIdentityJob(ctx, j.ID)
			} else {
				slog.WarnContext(ctx, "identity change will be retried", "job", j.ID, "kind", j.Kind, "attempt", j.Attempts+1, "error", failure)
				err = q.RetryIdentityJob(ctx, db.RetryIdentityJobParams{ID: j.ID, LastError: failure.Error()})
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	return n, err
}

// apply sends the current state, not the state when the job was written, so repeats are harmless.
func (s *Service) apply(ctx context.Context, q *db.Queries, kc identity, j db.IdentityJob) error {
	row, err := q.GetUser(ctx, j.UserID)
	if err == pgx.ErrNoRows {
		return nil
	} else if err != nil {
		return err
	}
	u := row.User
	switch j.Kind {
	case "sync_user":
		lang := ""
		if u.Lang != nil {
			lang = *u.Lang
		}
		p := keycloak.Person{RiwaqID: u.ID.String(), Email: u.Email, FirstName: u.FirstName, LastName: u.LastName, Lang: lang, Enabled: u.Status == "active" || u.Status == "invited",
			Phone: u.Phone}
		if row.DepartmentEn != nil {
			p.Department = *row.DepartmentEn // Apps are told one name, the English one.
		}
		if u.Source == "directory" { // Keycloak creates and names these accounts. Synchronization catches up on one that is missing.
			if u.KeycloakID == nil {
				return nil
			}
			if err := kc.SetDirectoryUser(ctx, *u.KeycloakID, p); !keycloak.IsStatus(err, http.StatusNotFound) {
				return err
			}
			return nil
		}
		id, err := kc.SyncUser(ctx, p)
		if err != nil {
			return err
		}
		return q.SetKeycloakID(ctx, db.SetKeycloakIDParams{ID: u.ID, KeycloakID: &id})
	case "end_sessions":
		if u.KeycloakID == nil {
			return nil
		}
		return kc.EndSessions(ctx, *u.KeycloakID)
	case "send_invitation":
		inv, err := q.LatestInvitation(ctx, u.ID)
		if err != nil && err != pgx.ErrNoRows {
			return err
		}
		left := time.Until(inv.ExpiresAt)
		if err != nil || u.Status != "invited" || u.KeycloakID == nil || inv.SentAt != nil || left <= 0 {
			return nil // Accepted, withdrawn, already sent, or too late.
		}
		left = wholeUnits(left)
		if err := kc.SendInvitation(ctx, *u.KeycloakID, left, u.FirstName == "" && u.LastName == ""); err != nil {
			return err
		}
		return q.InvitationSent(ctx, db.InvitationSentParams{ID: inv.ID, Seconds: int32(left.Seconds())})
	case "two_step":
		if u.KeycloakID == nil {
			return nil
		}
		e, err := signin.LoadEnforcement(ctx, q)
		if err != nil {
			return err
		}
		action, err := q.TwoStepWanted(ctx, db.TwoStepWantedParams{Who: e.TwoStepFor, Methods: e.Methods, Ask: e.Ask, UserID: u.ID})
		if err != nil {
			return err
		}
		if err := kc.Ask(ctx, *u.KeycloakID, action, keycloak.AskOTP, keycloak.AskSecurityKey); err != nil {
			return err
		}
		return q.SetTwoStepAsked(ctx, db.SetTwoStepAskedParams{ID: u.ID, Action: action})
	case "delete_user":
		if u.KeycloakID == nil {
			return nil
		}
		return kc.DeleteUser(ctx, *u.KeycloakID)
	}
	return nil
}

// wholeUnits rounds a lifetime, because Keycloak's email writes anything else in minutes ("10071 minutes").
func wholeUnits(d time.Duration) time.Duration {
	const day = 24 * time.Hour
	if d > 23*time.Hour {
		return max(d.Round(day), day)
	}
	return max(d.Round(time.Hour), time.Hour)
}
