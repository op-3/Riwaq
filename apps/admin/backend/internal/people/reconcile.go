package people

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/keycloak"
	"riwaq/common/httpx"
)

// Riwaq's records decide who exists and who may sign in; Keycloak holds the accounts. Each change travels there as
// an identity job, but a restore, a failure between two steps or a hand in Keycloak's own console can leave the two
// apart. Reconciliation compares them and repairs what Riwaq owns.

const (
	reconcileKey   = "identity.reconciliation"
	reconcileEvery = time.Hour
	unknownListed  = 100
)

// Accounts is the part of Keycloak that reconciliation uses.
type Accounts interface {
	Accounts(context.Context) ([]keycloak.Account, error)
	Account(ctx context.Context, id string) (*keycloak.Account, error)
	SetEnabled(ctx context.Context, id string, on bool) error
	EndSessions(context.Context, string) error
	DeleteUser(context.Context, string) error
}

// UnknownAccount is an account in the sign-in service that belongs to nobody in Riwaq.
type UnknownAccount struct {
	ID        string `json:"id"`
	Username  string `json:"username"`
	Email     string `json:"email"`
	Enabled   bool   `json:"enabled"`
	Directory bool   `json:"directory"` // read from a connected directory; the next synchronization decides about it
}

type Reconciliation struct {
	At           time.Time        `json:"at"`
	People       int              `json:"people"`       // records compared
	Accounts     int              `json:"accounts"`     // accounts read from the sign-in service
	Missing      int              `json:"missing"`      // had no account; one is created again
	WrongState   int              `json:"wrongState"`   // could sign in though suspended or deleted, or could not though active
	WrongDetails int              `json:"wrongDetails"` // address, name or link differed
	Waiting      int              `json:"waiting"`      // not compared: a change of theirs is still on its way
	Unknown      []UnknownAccount `json:"unknown"`      // at most 100
	UnknownTotal int              `json:"unknownTotal"`
}

// Reconcile compares once, queues the repairs and remembers the outcome.
func (s *Service) Reconcile(ctx context.Context, kc Accounts) (Reconciliation, error) {
	out := Reconciliation{Unknown: []UnknownAccount{}}
	// Accounts first. Someone added in between then looks like a person without an account, and the repair for that
	// is harmless to repeat. The other order would report their new account as belonging to nobody.
	all, err := kc.Accounts(ctx)
	if err != nil {
		return out, err
	}
	byID, byMark := map[string]*keycloak.Account{}, map[string][]*keycloak.Account{}
	for i := range all {
		a := &all[i]
		byID[a.ID] = a
		if a.RiwaqID != "" {
			byMark[a.RiwaqID] = append(byMark[a.RiwaqID], a)
		}
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		users, err := q.ReconcileUsers(ctx)
		if err != nil {
			return err
		}
		out.At, out.People, out.Accounts = time.Now().UTC(), len(users), len(all)
		claimed := map[string]bool{}
		for _, u := range users {
			var acct *keycloak.Account
			if u.KeycloakID != nil {
				acct = byID[*u.KeycloakID]
			}
			if marked := byMark[u.ID.String()]; acct == nil && u.Source == "local" && len(marked) > 0 {
				acct = marked[0]
			}
			if acct != nil {
				claimed[acct.ID] = true // a second account with the same mark stays unclaimed, and is reported
			}
			if u.Busy {
				out.Waiting++
				continue
			}
			may := u.Status == "active" || u.Status == "invited"
			wrong := &out.WrongDetails
			switch {
			case u.Source == "directory":
				// Keycloak creates these accounts from the directory, and synchronization catches up on a missing one.
				if acct == nil || acct.Enabled == may {
					continue
				}
				wrong = &out.WrongState
			case acct == nil:
				wrong = &out.Missing
			case acct.Enabled != may:
				wrong = &out.WrongState
			case acct.Email != strings.ToLower(u.Email) || acct.RiwaqID != u.ID.String() || u.KeycloakID == nil || *u.KeycloakID != acct.ID:
			case (u.FirstName != "" || u.LastName != "") && (acct.FirstName != u.FirstName || acct.LastName != u.LastName):
			default:
				continue
			}
			*wrong++
			// The same job as any other change: it sends the person's current state, so repeating it is harmless.
			if err := q.AddIdentityJob(ctx, db.AddIdentityJobParams{Kind: "sync_user", UserID: u.ID}); err != nil {
				return err
			}
		}
		for i := range all {
			if a := &all[i]; !claimed[a.ID] && !a.Service {
				out.Unknown = append(out.Unknown, UnknownAccount{a.ID, a.Username, a.Email, a.Enabled, a.Directory})
			}
		}
		slices.SortFunc(out.Unknown, func(a, b UnknownAccount) int { return strings.Compare(a.Username+a.ID, b.Username+b.ID) })
		out.UnknownTotal = len(out.Unknown)
		out.Unknown = out.Unknown[:min(len(out.Unknown), unknownListed)]
		value, err := json.Marshal(out)
		if err != nil {
			return err
		}
		if err := q.SaveSetting(ctx, db.SaveSettingParams{Key: reconcileKey, Value: value}); err != nil {
			return err
		}
		if repaired := out.Missing + out.WrongState + out.WrongDetails; repaired > 0 {
			return audit.Write(ctx, q, nil, audit.Event{Action: "identity.reconcile", Type: "signin", Context: map[string]any{
				"missing": out.Missing, "wrongState": out.WrongState, "wrongDetails": out.WrongDetails, "unknown": out.UnknownTotal}})
		}
		return nil
	})
	if err == nil && out.Missing+out.WrongState+out.WrongDetails > 0 {
		s.Nudge()
	}
	return out, err
}

// RunReconcile compares shortly after a start and then every hour, until ctx ends.
func (s *Service) RunReconcile(ctx context.Context, kc Accounts) {
	wait := time.NewTimer(time.Minute)
	defer wait.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-wait.C:
		}
		if r, err := s.Reconcile(ctx, kc); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "the comparison with the sign-in service will be tried again", "error", err)
		} else if n := r.Missing + r.WrongState + r.WrongDetails; n > 0 || r.UnknownTotal > 0 {
			slog.InfoContext(ctx, "compared with the sign-in service", "repaired", n, "unknown", r.UnknownTotal)
		}
		wait.Reset(reconcileEvery)
	}
}

// LastReconciliation returns the outcome of the latest comparison, or nil before the first one.
func (s *Service) LastReconciliation(ctx context.Context, a *authz.Actor) (*Reconciliation, error) {
	if err := whole(a, "signin", authz.View); err != nil {
		return nil, err
	}
	row, err := s.q.GetSetting(ctx, reconcileKey)
	if err == pgx.ErrNoRows {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var out Reconciliation
	return &out, json.Unmarshal(row.Value, &out)
}

// ReconcileNow is the comparison asked for by an administrator.
func (s *Service) ReconcileNow(ctx context.Context, a *authz.Actor, kc Accounts) (Reconciliation, error) {
	if err := whole(a, "signin", authz.Change); err != nil {
		return Reconciliation{}, err
	}
	return s.Reconcile(ctx, kc)
}

// CloseUnknown switches off or removes an account that belongs to nobody in Riwaq. Whether it does is decided here
// and now, from Keycloak and the database, never from what the browser was shown earlier.
func (s *Service) CloseUnknown(ctx context.Context, a *authz.Actor, kc Accounts, id, verb string) (Reconciliation, error) {
	none := Reconciliation{}
	if verb != "disable" && verb != "remove" {
		return none, httpx.ErrNotFound
	}
	if err := whole(a, "signin", authz.Change); err != nil {
		return none, err
	}
	acct, err := kc.Account(ctx, id)
	if err != nil {
		return none, err
	}
	if acct == nil || acct.Service {
		return none, httpx.ErrNotFound
	}
	if acct.Directory {
		return none, httpx.E(http.StatusConflict, "directory_account", "This account comes from a connected directory.")
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		owners, err := q.AccountOwner(ctx, db.AccountOwnerParams{KeycloakID: acct.ID, RiwaqID: acct.RiwaqID})
		if err != nil {
			return err
		}
		for _, o := range owners {
			// Somebody's own account: the one Riwaq stored for them, or the one that carries their mark while
			// the stored one is missing. Only a second account beside a person's real one belongs to nobody.
			theirs := o.KeycloakID == nil || *o.KeycloakID == acct.ID
			if !theirs {
				stored, err := kc.Account(ctx, *o.KeycloakID)
				if err != nil {
					return err
				}
				theirs = stored == nil
			}
			if theirs {
				return httpx.E(http.StatusConflict, "known_account", "This account belongs to a person in Riwaq.")
			}
		}
		if err := audit.Write(ctx, q, a, audit.Event{Action: "identity.account_" + verb, Type: "signin", ResourceID: acct.ID, Resource: acct.Username,
			Before: map[string]any{"email": acct.Email, "enabled": acct.Enabled}}); err != nil {
			return err
		}
		if verb == "remove" {
			return kc.DeleteUser(ctx, acct.ID)
		}
		if err := kc.SetEnabled(ctx, acct.ID, false); err != nil {
			return err
		}
		return kc.EndSessions(ctx, acct.ID)
	})
	if err != nil {
		return none, err
	}
	return s.Reconcile(ctx, kc)
}

func whole(a *authz.Actor, area authz.Area, action authz.Action) error {
	r, err := a.Can(area, action)
	if err == nil && !r.All {
		return httpx.ErrForbidden
	}
	return err
}
