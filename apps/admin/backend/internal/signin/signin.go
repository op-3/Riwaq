// Package signin administers how people sign in: policies, second steps, sessions and history.
// Keycloak enforces all of it. Admin decides who may change what and records it.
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
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/keycloak"
	"riwaq/common/httpx"
)

const area authz.Area = "signin"

type identity interface {
	Policy(context.Context) (keycloak.Policy, error)
	SetPolicy(context.Context, keycloak.Policy) error
	Credentials(ctx context.Context, id string) ([]keycloak.Credential, error)
	RemoveCredential(ctx context.Context, id, credential string) error
	Ask(ctx context.Context, id, add string, remove ...string) error
	Asked(ctx context.Context, id string) ([]string, error)
	SendPasswordLink(ctx context.Context, id string, seconds int) error
	Locked(ctx context.Context, id string) (bool, int, error)
	Unlock(ctx context.Context, id string) error
	Sessions(ctx context.Context, id string) ([]keycloak.Session, error)
	AllSessions(context.Context) ([]keycloak.Session, error)
	EndSession(ctx context.Context, id string) error
	Links(ctx context.Context, id string) ([]keycloak.Link, error)
	Unlink(ctx context.Context, id, alias string) error
	EndSessions(ctx context.Context, id string) error
}

type Service struct {
	pool  *pgxpool.Pool
	q     *db.Queries
	kc    identity
	nudge func() // wakes the worker that applies identity jobs
}

func New(pool *pgxpool.Pool, kc identity, nudge func()) *Service {
	return &Service{pool, db.New(pool), kc, nudge}
}

func (s *Service) tx(ctx context.Context, f func(*db.Queries) error) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return f(s.q.WithTx(tx)) })
	if err == nil {
		s.nudge()
	}
	return err
}

// whole checks a permission that only makes sense for the whole organization.
func whole(a *authz.Actor, action authz.Action) error {
	r, err := a.Can(area, action)
	if err == nil && !r.All {
		return httpx.ErrForbidden
	}
	return err
}

const key = "signin"

// Enforcement is the part that Keycloak has no setting for: who has to use two steps.
// The worker in package people turns it into requests to individual accounts.
type Enforcement struct {
	TwoStepFor string   `json:"twoStepFor"` // everyone, administrators or no_one
	Methods    []string `json:"methods"`    // credential types that count as a second step now
	Ask        string   `json:"ask"`        // what people without one are asked to set up
}

func LoadEnforcement(ctx context.Context, q *db.Queries) (Enforcement, error) {
	row, err := q.GetSetting(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return Enforcement{"no_one", []string{"otp", "webauthn"}, keycloak.AskOTP}, nil
	} else if err != nil {
		return Enforcement{}, err
	}
	var e Enforcement
	return e, json.Unmarshal(row.Value, &e)
}

func enforcement(who string, m keycloak.Methods) Enforcement {
	e := Enforcement{TwoStepFor: who, Methods: []string{}, Ask: keycloak.AskOTP}
	if m.OTP {
		e.Methods = append(e.Methods, "otp")
	} else {
		e.Ask = keycloak.AskSecurityKey
	}
	if m.SecurityKey {
		e.Methods = append(e.Methods, "webauthn")
	}
	return e
}

type Settings struct {
	keycloak.Policy
	TwoStepFor string `json:"twoStepFor"`
}

type Coverage struct {
	People   int64 `json:"people"`
	TwoStep  int64 `json:"twoStep"`
	OTP      int64 `json:"otp"`
	Keys     int64 `json:"securityKey"`
	Passkeys int64 `json:"passkey"`
	Recovery int64 `json:"recoveryCodes"`
}

type SettingsView struct {
	Settings
	Defaults keycloak.Policy `json:"defaults"`
	Coverage Coverage        `json:"coverage"`
}

func (s *Service) coverage(ctx context.Context) (Coverage, error) {
	c, err := s.q.TwoStepCoverage(ctx)
	return Coverage{c.People, c.TwoStep, c.Otp, c.Webauthn, c.Passkey, c.Recovery}, err
}

func (s *Service) Settings(ctx context.Context, a *authz.Actor) (SettingsView, error) {
	out := SettingsView{Defaults: keycloak.DefaultPolicy}
	if err := whole(a, authz.View); err != nil {
		return out, err
	}
	var err error
	if out.Policy, err = s.kc.Policy(ctx); err != nil {
		return out, err
	}
	e, err := LoadEnforcement(ctx, s.q)
	if err != nil {
		return out, err
	}
	out.TwoStepFor = e.TwoStepFor
	out.Coverage, err = s.coverage(ctx)
	return out, err
}

func (in Settings) problems() map[string]string {
	bad := map[string]string{}
	between := func(name string, v, low, high int) {
		if v < low || v > high {
			bad[name] = "out_of_range"
		}
	}
	between("password.minLength", in.Password.MinLength, 8, 64)
	between("password.maxAgeDays", in.Password.MaxAgeDays, 0, 730)
	between("password.history", in.Password.History, 0, 24)
	between("sessions.maxMinutes", in.Sessions.MaxMinutes, 15, 43200)
	between("sessions.idleMinutes", in.Sessions.IdleMinutes, 5, 43200)
	if in.Sessions.IdleMinutes > in.Sessions.MaxMinutes {
		bad["sessions.idleMinutes"] = "longer_than_session"
	}
	between("lockout.attempts", in.Lockout.Attempts, 3, 50)
	between("lockout.minutes", in.Lockout.Minutes, 1, 1440)
	switch in.TwoStepFor {
	case "no_one":
	case "everyone", "administrators":
		if !in.Methods.OTP && !in.Methods.SecurityKey {
			bad["twoStepFor"] = "needs_method"
		}
	default:
		bad["twoStepFor"] = "unknown"
	}
	return bad
}

func (s *Service) Save(ctx context.Context, a *authz.Actor, in Settings) (SettingsView, error) {
	if err := whole(a, authz.Change); err != nil {
		return SettingsView{}, err
	}
	if bad := in.problems(); len(bad) > 0 {
		return SettingsView{}, httpx.Invalid(bad)
	}
	err := s.tx(ctx, func(q *db.Queries) error {
		old, err := s.kc.Policy(ctx)
		if err != nil {
			return err
		}
		e, err := LoadEnforcement(ctx, q)
		if err != nil {
			return err
		}
		value, err := json.Marshal(enforcement(in.TwoStepFor, in.Methods))
		if err != nil {
			return err
		}
		if err := q.SaveSetting(ctx, db.SaveSettingParams{Key: key, Value: value, UpdatedBy: &a.ID}); err != nil {
			return err
		}
		if err := audit.Write(ctx, q, a, audit.Event{Action: "signin.settings", Type: "settings", ResourceID: key, Before: Settings{old, e.TwoStepFor}, After: in}); err != nil {
			return err
		}
		// Last, so that a failure leaves the database as it was.
		if err := s.kc.SetPolicy(ctx, in.Policy); errors.Is(err, keycloak.ErrPolicy) {
			return httpx.E(http.StatusConflict, "policy_refused", "The sign-in service refused these settings.")
		} else {
			return err
		}
	})
	if err != nil {
		return SettingsView{}, err
	}
	return s.Settings(ctx, a)
}

type Who struct {
	ID           uuid.UUID `json:"id"`
	Email        string    `json:"email"`
	FirstName    string    `json:"firstName"`
	LastName     string    `json:"lastName"`
	PhotoVersion int32     `json:"photoVersion"`
}

type Locked struct {
	Who
	Failures int    `json:"failures"`
	IP       string `json:"ip"`
}

type Hour struct {
	Hour    int32 `json:"hour"`
	SignIns int64 `json:"signIns"`
}

type Overview struct {
	SignIns  int64    `json:"signIns"`
	People   int64    `json:"people"`
	Failed   int64    `json:"failed"`
	Hours    []Hour   `json:"hours"`
	Coverage Coverage `json:"coverage"`
	Locked   []Locked `json:"locked"`
}

// Overview describes today, counted from midnight where the organization is.
func (s *Service) Overview(ctx context.Context, a *authz.Actor) (Overview, error) {
	out := Overview{Hours: []Hour{}, Locked: []Locked{}}
	if err := whole(a, authz.View); err != nil {
		return out, err
	}
	day, err := s.q.StartOfDay(ctx)
	if err != nil {
		return out, err
	}
	t, err := s.q.SignInTotals(ctx, day)
	if err != nil {
		return out, err
	}
	out.SignIns, out.People, out.Failed = t.Ok, t.People, t.Failed
	hours, err := s.q.SignInsByHour(ctx, day)
	if err != nil {
		return out, err
	}
	for _, h := range hours {
		out.Hours = append(out.Hours, Hour{h.Hour, h.SignIns})
	}
	if out.Coverage, err = s.coverage(ctx); err != nil {
		return out, err
	}
	// A pause lasts at most a day. Only people with recent failures can be locked.
	rows, err := s.q.MostFailures(ctx, time.Now().Add(-24*time.Hour))
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		locked, n, err := s.kc.Locked(ctx, *r.KeycloakID)
		if err != nil {
			return out, err
		}
		if locked {
			out.Locked = append(out.Locked, Locked{Who{ID: *r.UserID, Email: r.Email, FirstName: r.FirstName, LastName: r.LastName}, n, r.Ip})
		}
	}
	return out, nil
}

type Filter struct {
	Search, Result string
	UserID         *uuid.UUID
	Days           int
	Page, PageSize int
}

type Attempt struct {
	ID     string    `json:"id"`
	At     time.Time `json:"at"`
	Person *Who      `json:"person"` // nil when nobody has the address that was typed
	App    string    `json:"app"`
	IP     string    `json:"ip"`
	Result string    `json:"result"`
	Device *Device   `json:"device"`
}

func (s *Service) History(ctx context.Context, a *authz.Actor, f Filter) ([]Attempt, int64, error) {
	if err := whole(a, authz.View); err != nil {
		return nil, 0, err
	}
	if !slices.Contains([]string{"", "ok", "failed", "wrong", "locked", "suspended", "interrupted"}, f.Result) {
		return nil, 0, httpx.Invalid(map[string]string{"result": "unknown"})
	}
	since := time.Now().AddDate(0, 0, -f.Days)
	if f.Days == 1 {
		day, err := s.q.StartOfDay(ctx)
		if err != nil {
			return nil, 0, err
		}
		since = day
	}
	rows, err := s.q.SignInHistory(ctx, db.SignInHistoryParams{Since: since, Result: f.Result, UserID: f.UserID, Search: f.Search, PageSize: int32(f.PageSize), Skip: int32((f.Page - 1) * f.PageSize)})
	if err != nil {
		return nil, 0, err
	}
	out, total := []Attempt{}, int64(0)
	for _, r := range rows {
		total = r.Total
		v := Attempt{ID: r.ID, At: r.At, App: appName(r.App), IP: r.Ip, Result: r.Result}
		if r.UserID != nil {
			v.Person = &Who{*r.UserID, *r.Email, *r.FirstName, *r.LastName, *r.PhotoVersion}
		}
		if r.UserAgent != nil {
			v.Device = parseDevice(*r.UserAgent)
		}
		out = append(out, v)
	}
	return out, total, nil
}
