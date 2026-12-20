// Package apikeys lets programs read from Admin with a key instead of a person's session.
// A key carries one role, can only read, works only from a trusted network, and expires.
package apikeys

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
)

const (
	Prefix     = "rwq_"
	most       = 50
	settingKey = "api.access"
)

// Lifetimes a key may have, in days. None lasts forever.
var Lifetimes = []int{30, 90, 180, 365}

var (
	ErrBadKey   = httpx.E(http.StatusUnauthorized, "bad_key", "This key is not valid.")
	ErrOff      = httpx.E(http.StatusForbidden, "api_off", "API access is switched off.")
	ErrReadOnly = httpx.E(http.StatusForbidden, "key_read_only", "A key can only read.")
	ErrPerson   = httpx.E(http.StatusForbidden, "key_not_person", "This needs a signed-in person.")
	errTooMany  = httpx.E(http.StatusConflict, "too_many_keys", "There are too many keys. Revoke one first.")
)

type Service struct {
	pool *pgxpool.Pool
	q    *db.Queries
}

func New(pool *pgxpool.Pool) *Service { return &Service{pool: pool, q: db.New(pool)} }

type Key struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	Tail       string     `json:"tail"`
	RoleID     uuid.UUID  `json:"roleId"`
	RoleName   string     `json:"roleName"`
	RoleKey    *string    `json:"roleKey"`
	CreatedBy  string     `json:"createdBy"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
}

type State struct {
	Enabled bool  `json:"enabled"`
	Keys    []Key `json:"keys"`
}

type Input struct {
	Name   string    `json:"name"`
	RoleID uuid.UUID `json:"roleId"`
	Days   int       `json:"days"`
}

// Created is the only time the key itself leaves Riwaq.
type Created struct {
	Key       string    `json:"key"`
	ID        uuid.UUID `json:"id"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// whole asks for a settings permission that covers the organization, from a person.
func whole(a *authz.Actor, action authz.Action) error {
	if a.Key {
		return ErrPerson
	}
	if r, err := a.Can("settings", action); err != nil {
		return err
	} else if !r.All {
		return httpx.ErrForbidden
	}
	return nil
}

func enabled(ctx context.Context, q *db.Queries) (bool, error) {
	row, err := q.GetSetting(ctx, settingKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil // off until someone switches it on
	}
	on := false
	if err == nil {
		err = json.Unmarshal(row.Value, &on)
	}
	return on, err
}

func (s *Service) State(ctx context.Context, a *authz.Actor) (State, error) {
	out := State{Keys: []Key{}}
	if err := whole(a, authz.View); err != nil {
		return out, err
	}
	var err error
	if out.Enabled, err = enabled(ctx, s.q); err != nil {
		return out, err
	}
	rows, err := s.q.ListAPIKeys(ctx)
	for _, r := range rows {
		out.Keys = append(out.Keys, Key{ID: r.ID, Name: r.Name, Tail: r.Tail, RoleID: r.RoleID, RoleName: r.RoleName, RoleKey: r.RoleKey,
			CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, LastUsedAt: r.LastUsedAt})
	}
	return out, err
}

func (s *Service) SetEnabled(ctx context.Context, a *authz.Actor, on bool) error {
	if err := whole(a, authz.Change); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		before, err := enabled(ctx, q)
		if err != nil || before == on {
			return err
		}
		value, _ := json.Marshal(on)
		if err := q.SaveSetting(ctx, db.SaveSettingParams{Key: settingKey, Value: value, UpdatedBy: &a.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "apikey.access", Type: "settings", ResourceID: settingKey,
			Before: map[string]bool{"enabled": before}, After: map[string]bool{"enabled": on}})
	})
}

// Create makes a key that carries a role. Nobody can make a key that may see more than they may themselves.
func (s *Service) Create(ctx context.Context, a *authz.Actor, in Input) (Created, error) {
	var out Created
	if err := whole(a, authz.Change); err != nil {
		return out, err
	}
	in.Name = strings.TrimSpace(in.Name)
	bad := map[string]string{}
	if in.Name == "" {
		bad["name"] = "required"
	} else if len(in.Name) > 80 {
		bad["name"] = "too_long"
	}
	if !slices.Contains(Lifetimes, in.Days) {
		bad["days"] = "unknown"
	}
	if len(bad) > 0 {
		return out, httpx.Invalid(bad)
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return out, err
	}
	out.Key = Prefix + base64.RawURLEncoding.EncodeToString(secret)
	hash := sha256.Sum256([]byte(out.Key))
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		role, err := q.GetRole(ctx, in.RoleID)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.Invalid(map[string]string{"roleId": "unknown"})
		} else if err != nil {
			return err
		}
		perms, err := q.RolePermissions(ctx, role.ID)
		if err != nil {
			return err
		}
		grant := make([]authz.Permission, 0, len(perms))
		for _, p := range perms {
			grant = append(grant, authz.Permission{Area: authz.Area(p.Area), Action: authz.Action(p.Action), Scope: p.Scope})
		}
		if err := a.CanGrant(grant, nil); err != nil {
			return err
		}
		if n, err := q.CountAPIKeys(ctx); err != nil {
			return err
		} else if n >= most {
			return errTooMany
		}
		row, err := q.InsertAPIKey(ctx, db.InsertAPIKeyParams{Name: in.Name, Hash: hash[:], Tail: out.Key[len(out.Key)-4:], RoleID: role.ID, CreatedBy: &a.ID, Days: int32(in.Days)})
		if err != nil {
			return err
		}
		out.ID, out.ExpiresAt = row.ID, row.ExpiresAt
		return audit.Write(ctx, q, a, audit.Event{Action: "apikey.create", Type: "api_key", ResourceID: row.ID.String(), Resource: in.Name,
			After: map[string]any{"role": role.Name, "expiresAt": row.ExpiresAt}})
	})
	if err != nil {
		return Created{}, err
	}
	return out, nil
}

func (s *Service) Revoke(ctx context.Context, a *authz.Actor, id uuid.UUID) error {
	if err := whole(a, authz.Change); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		name, err := q.RevokeAPIKey(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		} else if err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "apikey.revoke", Type: "api_key", ResourceID: id.String(), Resource: name})
	})
}

// Actor turns the key a program sent into what it may do. Every failure looks the same from outside
// except "switched off", which tells nothing about any key.
func (s *Service) Actor(ctx context.Context, token string, base authz.Actor) (*authz.Actor, error) {
	if !strings.HasPrefix(token, Prefix) || len(token) > 100 {
		return nil, ErrBadKey
	}
	if on, err := enabled(ctx, s.q); err != nil {
		return nil, err
	} else if !on {
		return nil, ErrOff
	}
	hash := sha256.Sum256([]byte(token))
	key, err := s.q.FindAPIKey(ctx, hash[:])
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrBadKey
	} else if err != nil {
		return nil, err
	}
	rows, err := s.q.KeyGrants(ctx, key.RoleID)
	if err != nil {
		return nil, err
	}
	cells := make([]authz.KeyGrant, 0, len(rows))
	for _, r := range rows {
		cells = append(cells, authz.KeyGrant{Area: authz.Area(r.Area), Action: authz.Action(r.Action), Fresh: r.RequireFreshSignin})
	}
	base.ID, base.Name = key.ID, "API key: "+key.Name
	a := authz.ForKey(base, cells)
	return a, s.q.TouchAPIKey(context.WithoutCancel(ctx), key.ID)
}
