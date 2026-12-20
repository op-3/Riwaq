package signin

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/keycloak"
	"riwaq/common/httpx"
)

// Device is what the browser says about itself. It can be wrong, so it never decides anything.
type Device struct {
	Browser string `json:"browser"`
	System  string `json:"system"`
	Kind    string `json:"kind"` // desktop, tablet or phone
}

func parseDevice(ua string) *Device {
	first := func(pairs ...[2]string) string {
		for _, p := range pairs {
			if strings.Contains(ua, p[0]) {
				return p[1]
			}
		}
		return ""
	}
	// Order matters: Edge and Opera also call themselves Chrome, and Chrome calls itself Safari.
	d := Device{
		Browser: first([2]string{"Edg", "Edge"}, [2]string{"OPR/", "Opera"}, [2]string{"SamsungBrowser", "Samsung Internet"}, [2]string{"Firefox/", "Firefox"}, [2]string{"FxiOS", "Firefox"}, [2]string{"CriOS", "Chrome"}, [2]string{"Chrome/", "Chrome"}, [2]string{"Safari/", "Safari"}),
		System:  first([2]string{"iPhone", "iPhone"}, [2]string{"iPad", "iPad"}, [2]string{"Android", "Android"}, [2]string{"Windows", "Windows"}, [2]string{"Mac OS X", "Mac"}, [2]string{"CrOS", "ChromeOS"}, [2]string{"Linux", "Linux"}),
		Kind:    "desktop",
	}
	switch {
	case d.System == "iPhone", d.System == "Android" && strings.Contains(ua, "Mobile"):
		d.Kind = "phone"
	case d.System == "iPad", d.System == "Android":
		d.Kind = "tablet"
	}
	if d.Browser == "" && d.System == "" {
		return nil
	}
	return &d
}

// appName turns the Keycloak client of a Riwaq product into the product's ID.
func appName(client string) string { return strings.TrimPrefix(client, "riwaq-") }

type Session struct {
	ID         string    `json:"id"`
	Person     Who       `json:"person"`
	Apps       []string  `json:"apps"`
	IP         string    `json:"ip"`
	Device     *Device   `json:"device"`
	StartedAt  time.Time `json:"startedAt"`
	LastSeenAt time.Time `json:"lastSeenAt"`
	Current    bool      `json:"current"`
}

// describe adds people and devices. Accounts that Riwaq does not know are left out.
func (s *Service) describe(ctx context.Context, raw []keycloak.Session, search, current string) ([]Session, error) {
	ids, sids := []string{}, []string{}
	for _, r := range raw {
		ids, sids = append(ids, r.UserID), append(sids, r.ID)
	}
	people, err := s.q.PeopleOfSessions(ctx, db.PeopleOfSessionsParams{Search: search, Ids: ids})
	if err != nil {
		return nil, err
	}
	devices, err := s.q.Devices(ctx, sids)
	if err != nil {
		return nil, err
	}
	agent := map[string]string{}
	for _, d := range devices {
		agent[d.SessionID] = d.UserAgent
	}
	byID := map[string]db.PeopleOfSessionsRow{}
	for _, p := range people {
		byID[*p.KeycloakID] = p
	}
	out := []Session{}
	for _, r := range raw {
		p, known := byID[r.UserID]
		if !known || !p.Hit && !strings.HasPrefix(r.IPAddress, search) {
			continue
		}
		v := Session{ID: r.ID, Person: Who{p.ID, p.Email, p.FirstName, p.LastName, p.PhotoVersion}, Apps: []string{}, IP: r.IPAddress, Device: parseDevice(agent[r.ID]),
			StartedAt: time.UnixMilli(r.Start), LastSeenAt: time.UnixMilli(r.LastAccess), Current: r.ID == current}
		for _, c := range r.Clients {
			v.Apps = append(v.Apps, appName(c))
		}
		slices.Sort(v.Apps)
		out = append(out, v)
	}
	slices.SortFunc(out, func(x, y Session) int {
		if c := y.StartedAt.Compare(x.StartedAt); c != 0 {
			return c
		}
		return strings.Compare(x.ID, y.ID)
	})
	return out, nil
}

type SessionFilter struct {
	Search, App, Kind string
	Page, PageSize    int
}

func (s *Service) Sessions(ctx context.Context, a *authz.Actor, current string, f SessionFilter) ([]Session, int64, error) {
	if err := whole(a, authz.View); err != nil {
		return nil, 0, err
	}
	raw, err := s.kc.AllSessions(ctx)
	if err != nil {
		return nil, 0, err
	}
	all, err := s.describe(ctx, raw, f.Search, current)
	if err != nil {
		return nil, 0, err
	}
	all = slices.DeleteFunc(all, func(v Session) bool {
		return f.App != "" && !slices.Contains(v.Apps, f.App) || f.Kind != "" && (v.Device == nil || v.Device.Kind != f.Kind)
	})
	total := len(all)
	from := min((f.Page-1)*f.PageSize, total)
	return all[from:min(from+f.PageSize, total)], int64(total), nil
}

// EndSession finds the owner first, because the ID alone says nothing about who may end it.
func (s *Service) EndSession(ctx context.Context, a *authz.Actor, id string) error {
	raw, err := s.kc.AllSessions(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(raw, func(r keycloak.Session) bool { return r.ID == id })
	if i < 0 {
		return httpx.ErrNotFound
	}
	owner, err := s.q.UserByKeycloakID(ctx, raw[i].UserID)
	if err != nil {
		return httpx.ErrNotFound
	}
	return s.change(ctx, a, owner.ID, func(q *db.Queries, u db.User) error {
		if err := audit.Write(ctx, q, a, audit.Event{Action: "session.end", Type: "user", ResourceID: u.ID.String(), Resource: u.Name(), Context: map[string]any{"ip": raw[i].IPAddress}}); err != nil {
			return err
		}
		return s.kc.EndSession(ctx, id)
	})
}

// EndAll signs everyone out except the administrator who asks. The worker does it, so a person whose
// turn fails is tried again.
func (s *Service) EndAll(ctx context.Context, a *authz.Actor) (int, error) {
	if err := whole(a, authz.Change); err != nil {
		return 0, err
	}
	raw, err := s.kc.AllSessions(ctx)
	if err != nil {
		return 0, err
	}
	ids := []string{}
	for _, r := range raw {
		ids = append(ids, r.UserID)
	}
	people, err := s.q.PeopleOfSessions(ctx, db.PeopleOfSessionsParams{Ids: ids})
	if err != nil {
		return 0, err
	}
	n := 0
	err = s.tx(ctx, func(q *db.Queries) error {
		for _, p := range people {
			if p.ID == a.ID {
				continue
			}
			n++
			if err := q.AddIdentityJob(ctx, db.AddIdentityJobParams{Kind: "end_sessions", UserID: p.ID}); err != nil {
				return err
			}
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "session.end_all", Type: "session", Context: map[string]any{"people": n}})
	})
	return n, err
}

func (s *Service) PersonSessions(ctx context.Context, a *authz.Actor, id uuid.UUID, current string) ([]Session, error) {
	u, err := s.see(ctx, a, id)
	if err != nil || u.KeycloakID == nil {
		return []Session{}, err
	}
	raw, err := s.kc.Sessions(ctx, *u.KeycloakID)
	if err != nil {
		return nil, err
	}
	return s.describe(ctx, raw, "", current)
}

func (s *Service) EndPersonSessions(ctx context.Context, a *authz.Actor, id uuid.UUID) error {
	return s.change(ctx, a, id, func(q *db.Queries, u db.User) error {
		if err := q.AddIdentityJob(ctx, db.AddIdentityJobParams{Kind: "end_sessions", UserID: u.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "session.end", Type: "user", ResourceID: u.ID.String(), Resource: u.Name(), Context: map[string]any{"all": true}})
	})
}
