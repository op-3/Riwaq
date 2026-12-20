// Package security holds what an administrator sets to protect Admin itself: trusted networks, which roles can
// require, and blocked addresses, which can't open Admin at all.
package security

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
)

const (
	most = 200
	// A blocked range may not be wider than this many leading bits allow, so one entry can't shut out half the internet.
	minBlockedBits4, minBlockedBits6 = 8, 16
	// How long another process's change may go unnoticed. This process notices its own at once.
	fresh = 5 * time.Second
)

var (
	ErrBlocked    = httpx.E(http.StatusForbidden, "blocked_address", "This address is blocked.")
	errOwnNetwork = httpx.E(http.StatusConflict, "own_network", "You are on this network, and one of your roles works only on a trusted network.")
	errTooMany    = httpx.E(http.StatusConflict, "too_many_networks", "There are too many entries.")
)

type Networks struct {
	Trusted     []db.ListNetworksRow `json:"trusted"`
	Blocked     []db.ListNetworksRow `json:"blocked"`
	YourAddress string               `json:"yourAddress"`
	YourNetwork *uuid.UUID           `json:"yourNetwork"` // the trusted network the reader is on
	Required    bool                 `json:"required"`    // some role works only on a trusted network
}

type NetworkInput struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	CIDR string `json:"cidr"`
}

type Service struct {
	pool *pgxpool.Pool
	q    *db.Queries
	// Tell passes new and locked alerts on to the people who should hear of them. It runs in the alerts' transaction.
	Tell func(context.Context, *db.Queries) error

	mu     sync.Mutex
	cached map[string][]netip.Prefix
	at     time.Time
}

func New(pool *pgxpool.Pool) *Service { return &Service{pool: pool, q: db.New(pool)} }

func whole(a *authz.Actor, action authz.Action) error {
	r, err := a.Can("security", action)
	if err == nil && !r.All {
		return httpx.ErrForbidden
	}
	return err
}

// parse accepts one address or a range, and returns the range in its usual form.
func parse(s string) (netip.Prefix, bool) {
	s = strings.TrimSpace(s)
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Masked(), !p.Addr().Is4In6() && p.Addr().Zone() == ""
	}
	if a, err := netip.ParseAddr(s); err == nil && a.Zone() == "" {
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), true
	}
	return netip.Prefix{}, false
}

func contains(list []netip.Prefix, ip netip.Addr) bool {
	for _, p := range list {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// in returns what is in force for one kind. It is asked on every request, so the answer is kept for a moment.
func (s *Service) in(ctx context.Context, kind string) ([]netip.Prefix, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cached == nil || time.Since(s.at) > fresh {
		next := map[string][]netip.Prefix{}
		for _, k := range []string{"trusted", "blocked"} {
			rows, err := s.q.NetworksOfKind(ctx, k)
			if err != nil {
				return nil, err
			}
			for _, r := range rows {
				if p, err := netip.ParsePrefix(r); err == nil {
					next[k] = append(next[k], p)
				}
			}
		}
		s.cached, s.at = next, time.Now()
	}
	return s.cached[kind], nil
}

func (s *Service) forget() {
	s.mu.Lock()
	s.cached = nil
	s.mu.Unlock()
}

// Trusted returns the networks that roles may require.
func (s *Service) Trusted(ctx context.Context) ([]netip.Prefix, error) { return s.in(ctx, "trusted") }

// Blocked reports whether this address may not open Admin.
func (s *Service) Blocked(ctx context.Context, ip netip.Addr) (bool, error) {
	list, err := s.in(ctx, "blocked")
	return contains(list, ip), err
}

func (s *Service) List(ctx context.Context, a *authz.Actor) (Networks, error) {
	out := Networks{Trusted: []db.ListNetworksRow{}, Blocked: []db.ListNetworksRow{}}
	if err := whole(a, authz.View); err != nil {
		return out, err
	}
	rows, err := s.q.ListNetworks(ctx)
	if err != nil {
		return out, err
	}
	if a.IP.IsValid() {
		out.YourAddress = a.IP.String()
	}
	for _, r := range rows {
		if r.Kind == "blocked" {
			out.Blocked = append(out.Blocked, r)
			continue
		}
		out.Trusted = append(out.Trusted, r)
		if p, err := netip.ParsePrefix(r.Cidr); err == nil && r.Enabled && out.YourNetwork == nil && p.Contains(a.IP) {
			out.YourNetwork = &r.ID
		}
	}
	out.Required, err = s.q.RolesNeedingNetwork(ctx)
	return out, err
}

func (s *Service) tx(ctx context.Context, f func(*db.Queries) error) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return f(s.q.WithTx(tx)) })
	s.forget()
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.ConstraintName == "networks_once" {
		return httpx.Invalid(map[string]string{"cidr": "taken"})
	}
	return err
}

func (s *Service) Add(ctx context.Context, a *authz.Actor, in NetworkInput) error {
	if err := whole(a, authz.Change); err != nil {
		return err
	}
	bad := map[string]string{}
	in.Name = strings.Join(strings.Fields(in.Name), " ")
	if in.Kind != "trusted" && in.Kind != "blocked" {
		bad["kind"] = "unknown"
	}
	if in.Name == "" && in.Kind == "trusted" {
		bad["name"] = "required"
	} else if len([]rune(in.Name)) > 100 {
		bad["name"] = "too_long"
	}
	p, ok := parse(in.CIDR)
	switch {
	case !ok:
		bad["cidr"] = "not_address"
	case in.Kind == "blocked" && a.IP.IsValid() && p.Contains(a.IP):
		bad["cidr"] = "own_address" // nobody locks themselves out by a slip
	case in.Kind == "blocked" && ((p.Addr().Is4() && p.Bits() < minBlockedBits4) || (!p.Addr().Is4() && p.Bits() < minBlockedBits6)):
		bad["cidr"] = "too_wide"
	}
	if len(bad) > 0 {
		return httpx.Invalid(bad)
	}
	return s.tx(ctx, func(q *db.Queries) error {
		if n, err := q.CountNetworks(ctx); err != nil {
			return err
		} else if n >= most {
			return errTooMany
		}
		id, err := q.InsertNetwork(ctx, db.InsertNetworkParams{Kind: in.Kind, Name: in.Name, Cidr: p.String(), AddedBy: &a.ID})
		if err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "network.add", Type: "network", ResourceID: id.String(), Resource: p.String(),
			After: map[string]any{"kind": in.Kind, "name": in.Name, "cidr": p.String()}})
	})
}

// leaving refuses a change that takes away the trusted network the administrator is on while one of their roles needs it.
func leaving(ctx context.Context, q *db.Queries, a *authz.Actor, n db.GetNetworkRow) error {
	p, err := netip.ParsePrefix(n.Cidr)
	if err != nil || n.Kind != "trusted" || !n.Enabled || !p.Contains(a.IP) {
		return nil
	}
	needs, err := q.ActorNeedsNetwork(ctx, &a.ID)
	if err != nil || !needs {
		return err
	}
	// Another network that also covers the address keeps them in.
	rows, err := q.NetworksOfKind(ctx, "trusted")
	if err != nil {
		return err
	}
	for _, r := range rows {
		if other, err := netip.ParsePrefix(r); err == nil && other != p && other.Contains(a.IP) {
			return nil
		}
	}
	return errOwnNetwork
}

// SetEnabled switches a trusted network on or off.
func (s *Service) SetEnabled(ctx context.Context, a *authz.Actor, id uuid.UUID, enabled bool) error {
	if err := whole(a, authz.Change); err != nil {
		return err
	}
	return s.tx(ctx, func(q *db.Queries) error {
		n, err := q.GetNetwork(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && n.Kind != "trusted") {
			return httpx.ErrNotFound
		} else if err != nil || n.Enabled == enabled {
			return err
		}
		if !enabled {
			if err := leaving(ctx, q, a, n); err != nil {
				return err
			}
		}
		if err := q.SetNetworkEnabled(ctx, db.SetNetworkEnabledParams{ID: id, Enabled: enabled}); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "network.update", Type: "network", ResourceID: id.String(), Resource: n.Name,
			Before: map[string]any{"enabled": n.Enabled}, After: map[string]any{"enabled": enabled}})
	})
}

func (s *Service) Remove(ctx context.Context, a *authz.Actor, id uuid.UUID) error {
	if err := whole(a, authz.Change); err != nil {
		return err
	}
	return s.tx(ctx, func(q *db.Queries) error {
		n, err := q.GetNetwork(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		} else if err != nil {
			return err
		}
		if err := leaving(ctx, q, a, n); err != nil {
			return err
		}
		if err := q.DeleteNetwork(ctx, id); err != nil {
			return err
		}
		name := n.Name
		if n.Kind == "blocked" {
			name = n.Cidr
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "network.remove", Type: "network", ResourceID: id.String(), Resource: name,
			Before: map[string]any{"kind": n.Kind, "name": n.Name, "cidr": n.Cidr}})
	})
}
