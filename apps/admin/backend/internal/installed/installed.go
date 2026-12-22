// Package installed keeps the list of Riwaq products on this server and who may open each of them.
//
// Admin only records the decision. Each product reads it from the directory feed and refuses, on every request,
// people who are not allowed and everyone while the product is off or in maintenance.
package installed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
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

// Need is something a product can't run without: another product or a service of the server.
type Need struct {
	ID      string `json:"id"`
	Version string `json:"version"` // the lowest that works; empty when any does
}

// Manifest is what a product says about itself when it is installed.
type Manifest struct {
	URL   string `json:"url"` // where people open it, as a path on this server
	Needs []Need `json:"needs"`
}

type App struct {
	ID      string `json:"id"`
	Version string `json:"version"` // empty when nothing reported it
	State   string `json:"state"`   // "on", "off" or "maintenance"
	Core    bool   `json:"core"`
	URL     string `json:"url"`
	// Address is the full address people open it at, from the installation's settings; empty: URL on this server.
	Address     string    `json:"address"`
	InstalledAt time.Time `json:"installedAt"`
	People      *int64    `json:"people"` // who can open it now; none for core services, which have no list
}

type NeedView struct {
	Need
	Met *bool `json:"met"` // unknown for services of the server, which nothing checks yet
}

type GroupAccess struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Kind   string    `json:"kind"`
	People int64     `json:"people"`
	Allow  bool      `json:"allow"`
}

type PersonAccess struct {
	ID        uuid.UUID  `json:"id"`
	FirstName string     `json:"firstName"`
	LastName  string     `json:"lastName"`
	Email     string     `json:"email"`
	Status    string     `json:"status"`
	Allow     bool       `json:"allow"`
	Until     *time.Time `json:"until"`
	Expired   bool       `json:"expired"`
}

type Details struct {
	App
	Needs   []NeedView     `json:"needs"`
	Groups  []GroupAccess  `json:"groups"`
	Persons []PersonAccess `json:"persons"`
}

var (
	ErrCore  = httpx.E(http.StatusConflict, "core_app", "A core service can't be turned off and has no access list.")
	appID    = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)
	appPath  = regexp.MustCompile(`^/[a-z0-9/-]*$`)
	versionN = regexp.MustCompile(`^\d+(\.\d+)*`)
)

type Service struct {
	pool *pgxpool.Pool
	q    *db.Queries
	// Addresses are the products' full addresses as the installation's settings give them (APP_ADDRESSES).
	// They are recorded with a product when it is registered; a manifest can't set one.
	Addresses map[string]string
}

var address = regexp.MustCompile(`^https?://[a-z0-9.-]+(:[0-9]{1,5})?(/[a-z0-9/-]*)?/$`)

// ParseAddresses reads "id=https://host/path,..." as the installer writes it. Each address ends with "/".
// An empty address (a product that is not part of this layout) is left out.
func ParseAddresses(s string) (map[string]string, error) {
	out := map[string]string{}
	for item := range strings.SplitSeq(s, ",") {
		if item = strings.TrimSpace(item); item == "" {
			continue
		}
		id, a, ok := strings.Cut(item, "=")
		if !ok || !appID.MatchString(id) {
			return nil, fmt.Errorf("APP_ADDRESSES: %q is not id=address", item)
		}
		if a == "" {
			continue
		}
		if !strings.HasSuffix(a, "/") {
			a += "/"
		}
		if !address.MatchString(a) {
			return nil, fmt.Errorf("APP_ADDRESSES: %q is not an address", a)
		}
		out[id] = a
	}
	return out, nil
}

// NotInstalled are the products such a list names without an address: this layout knows them, and they are not (or no
// longer) installed.
func NotInstalled(s string) []string {
	var out []string
	for item := range strings.SplitSeq(s, ",") {
		if id, a, ok := strings.Cut(strings.TrimSpace(item), "="); ok && a == "" && appID.MatchString(id) {
			out = append(out, id)
		}
	}
	return out
}

func New(pool *pgxpool.Pool) *Service { return &Service{pool: pool, q: db.New(pool)} }

func whole(a *authz.Actor, action authz.Action) error {
	r, err := a.Can("apps", action)
	if err == nil && !r.All {
		return httpx.ErrForbidden
	}
	return err
}

// Register records that a product is installed, or what changed about it. The installer calls it, never a person.
func (s *Service) Register(ctx context.Context, id, version string, m Manifest, core bool) error {
	if !appID.MatchString(id) {
		return errors.New("installed: app ID must be lower-case letters, digits and hyphens")
	}
	if m.URL != "" && !appPath.MatchString(m.URL) {
		return errors.New("installed: the app's address must be a path on this server")
	}
	if m.Needs == nil {
		m.Needs = []Need{}
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return s.q.PutInstalled(ctx, db.PutInstalledParams{ID: id, Version: version, Manifest: raw, Core: core, Address: s.Addresses[id]})
}

// RegisterKeepingVersion records a core service whose version is learnt later, keeping what was learnt before.
func (s *Service) RegisterKeepingVersion(ctx context.Context, id string, m Manifest, core bool) error {
	version := ""
	if cur, err := s.q.GetInstalled(ctx, id); err == nil {
		version = cur.App.Version
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	return s.Register(ctx, id, version, m, core)
}

// RunVersion records the version a service reports of itself: every minute until it answers, then every hour, so
// that an update of the service shows.
func (s *Service) RunVersion(ctx context.Context, id string, m Manifest, ask func(context.Context) (string, error)) {
	wait := time.Duration(0)
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		v, err := ask(ctx)
		if err == nil {
			err = s.Register(ctx, id, v, m, true)
		}
		if err != nil {
			slog.InfoContext(ctx, "the version of a service is not known yet", "app", id, "error", err)
			wait = time.Minute
			continue
		}
		wait = time.Hour
	}
}

// RunReleaseVersions records the versions of the products the installed release names (Portal, Drive), as Riwaq
// Agent reads them from the release it verified: every minute until the Agent answers, then every hour.
func (s *Service) RunReleaseVersions(ctx context.Context, ids []string, ask func(context.Context) (map[string]string, error)) {
	wait := time.Duration(0)
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		versions, err := ask(ctx)
		for _, id := range ids {
			if v := versions[id]; err == nil && v != "" {
				_, err = s.q.SetInstalledVersion(ctx, db.SetInstalledVersionParams{ID: id, Version: v})
			}
		}
		if err != nil {
			slog.InfoContext(ctx, "the installed release's versions are not known yet", "error", err)
			wait = time.Minute
			continue
		}
		wait = time.Hour
	}
}

// Unregister forgets a product that was removed, with its access list. Core services stay.
func (s *Service) Unregister(ctx context.Context, id string) error {
	n, err := s.q.RemoveInstalled(ctx, id)
	if err == nil && n == 0 {
		return httpx.ErrNotFound
	}
	return err
}

func view(a db.App, people int64) (App, Manifest) {
	var m Manifest
	_ = json.Unmarshal(a.Manifest, &m)
	out := App{ID: a.ID, Version: a.Version, State: a.State, Core: a.Core, URL: m.URL, Address: a.Address, InstalledAt: a.InstalledAt}
	if !a.Core {
		out.People = &people
	}
	return out, m
}

func (s *Service) List(ctx context.Context, a *authz.Actor) ([]App, error) {
	if err := whole(a, authz.View); err != nil {
		return nil, err
	}
	rows, err := s.q.ListInstalled(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]App, 0, len(rows))
	for _, r := range rows {
		v, _ := view(r.App, r.People)
		out = append(out, v)
	}
	return out, nil
}

// atLeast compares dotted numbers: 1.10 is later than 1.9. Anything after the numbers is ignored.
func atLeast(have, want string) bool {
	h, w := strings.Split(versionN.FindString(have), "."), strings.Split(versionN.FindString(want), ".")
	for i := range w {
		x, y := 0, 0
		if i < len(h) {
			x, _ = strconv.Atoi(h[i])
		}
		y, _ = strconv.Atoi(w[i])
		if x != y {
			return x > y
		}
	}
	return true
}

func (s *Service) Get(ctx context.Context, a *authz.Actor, id string) (*Details, error) {
	if err := whole(a, authz.View); err != nil {
		return nil, err
	}
	return s.get(ctx, s.q, id)
}

func (s *Service) get(ctx context.Context, q *db.Queries, id string) (*Details, error) {
	row, err := q.GetInstalled(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	app, m := view(row.App, row.People)
	out := &Details{App: app, Needs: make([]NeedView, 0, len(m.Needs)), Groups: []GroupAccess{}, Persons: []PersonAccess{}}
	all, err := q.ListInstalled(ctx)
	if err != nil {
		return nil, err
	}
	for _, n := range m.Needs {
		v := NeedView{Need: n}
		for _, other := range all {
			if other.App.ID == n.ID {
				// A product whose version nobody reported can't be said to be new enough.
				if other.App.Version != "" || n.Version == "" {
					met := other.App.State != "off" && atLeast(other.App.Version, n.Version)
					v.Met = &met
				}
			}
		}
		out.Needs = append(out.Needs, v)
	}
	if app.Core {
		return out, nil
	}
	groups, err := q.AccessGroups(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, g := range groups {
		out.Groups = append(out.Groups, GroupAccess{ID: g.ID, Name: g.Name, Kind: g.Kind, People: g.People, Allow: g.Allow})
	}
	persons, err := q.AccessPersons(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, p := range persons {
		out.Persons = append(out.Persons, PersonAccess(p))
	}
	return out, nil
}

// change runs work on an app that has an access list, and answers with the app as it is afterwards.
func (s *Service) change(ctx context.Context, a *authz.Actor, id string, work func(q *db.Queries, app db.App) error) (*Details, error) {
	if err := whole(a, authz.Change); err != nil {
		return nil, err
	}
	var out *Details
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		app, err := q.LockInstalled(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		}
		if err != nil {
			return err
		}
		if app.Core {
			return ErrCore
		}
		if err := work(q, app); err != nil {
			return err
		}
		out, err = s.get(ctx, q, id)
		return err
	})
	return out, err
}

// SetState turns an app on or off, or puts it in maintenance.
func (s *Service) SetState(ctx context.Context, a *authz.Actor, id, state string) (*Details, error) {
	if state != "on" && state != "off" && state != "maintenance" {
		return nil, httpx.Invalid(map[string]string{"state": "unknown"})
	}
	return s.change(ctx, a, id, func(q *db.Queries, app db.App) error {
		if app.State == state {
			return nil
		}
		if err := q.SetInstalledState(ctx, db.SetInstalledStateParams{ID: id, State: state}); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "installed.state", Type: "installed_app", ResourceID: id, Resource: id,
			Before: map[string]any{"state": app.State}, After: map[string]any{"state": state}})
	})
}

// SetGroup lets a group open the app, or keeps its row without letting it.
func (s *Service) SetGroup(ctx context.Context, a *authz.Actor, id string, group uuid.UUID, allow bool) (*Details, error) {
	return s.change(ctx, a, id, func(q *db.Queries, _ db.App) error {
		g, err := q.AccessGroupName(ctx, group)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.Invalid(map[string]string{"group": "unknown"})
		}
		if err != nil {
			return err
		}
		var before any
		if old, err := q.GroupAccess(ctx, db.GroupAccessParams{AppID: id, GroupID: &group}); err == nil {
			if old.Allow == allow {
				return nil
			}
			before = map[string]any{"allow": old.Allow}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := q.PutGroupAccess(ctx, db.PutGroupAccessParams{AppID: id, GroupID: &group, Allow: allow, UpdatedBy: &a.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "installed.access", Type: "installed_app", ResourceID: id, Resource: id,
			Before: before, After: map[string]any{"allow": allow}, Context: map[string]any{"group": group, "groupName": g.Name, "groupKind": g.Kind}})
	})
}

func (s *Service) RemoveGroup(ctx context.Context, a *authz.Actor, id string, group uuid.UUID) (*Details, error) {
	return s.change(ctx, a, id, func(q *db.Queries, _ db.App) error {
		old, err := q.GroupAccess(ctx, db.GroupAccessParams{AppID: id, GroupID: &group})
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := q.DeleteGroupAccess(ctx, db.DeleteGroupAccessParams{AppID: id, GroupID: &group}); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "installed.access_remove", Type: "installed_app", ResourceID: id, Resource: id,
			Before: map[string]any{"allow": old.Allow}, Context: map[string]any{"group": group, "groupName": old.Name}})
	})
}

// SetPerson gives one person a setting of their own: allowed, optionally until a time, or blocked.
func (s *Service) SetPerson(ctx context.Context, a *authz.Actor, id string, user uuid.UUID, allow bool, until *time.Time) (*Details, error) {
	if until != nil && !allow {
		return nil, httpx.Invalid(map[string]string{"until": "only_with_access"})
	}
	if until != nil && !until.After(time.Now()) {
		return nil, httpx.Invalid(map[string]string{"until": "past"})
	}
	return s.change(ctx, a, id, func(q *db.Queries, _ db.App) error {
		p, err := q.AccessPersonName(ctx, user)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.Invalid(map[string]string{"user": "unknown"})
		}
		if err != nil {
			return err
		}
		var before any
		if old, err := q.PersonAccess(ctx, db.PersonAccessParams{AppID: id, UserID: &user}); err == nil {
			before = map[string]any{"allow": old.Allow, "until": old.Until}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := q.PutPersonAccess(ctx, db.PutPersonAccessParams{AppID: id, UserID: &user, Allow: allow, Until: until, UpdatedBy: &a.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "installed.access", Type: "installed_app", ResourceID: id, Resource: id,
			Before: before, After: map[string]any{"allow": allow, "until": until}, Context: map[string]any{"user": user, "userName": strings.TrimSpace(p.FirstName + " " + p.LastName)}})
	})
}

func (s *Service) RemovePerson(ctx context.Context, a *authz.Actor, id string, user uuid.UUID) (*Details, error) {
	return s.change(ctx, a, id, func(q *db.Queries, _ db.App) error {
		old, err := q.PersonAccess(ctx, db.PersonAccessParams{AppID: id, UserID: &user})
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := q.DeletePersonAccess(ctx, db.DeletePersonAccessParams{AppID: id, UserID: &user}); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "installed.access_remove", Type: "installed_app", ResourceID: id, Resource: id,
			Before: map[string]any{"allow": old.Allow, "until": old.Until}, Context: map[string]any{"user": user}})
	})
}

// CanOpen says whether this person may use the app right now. Products ask the same question of their own copy.
func (s *Service) CanOpen(ctx context.Context, id string, user uuid.UUID) (bool, error) {
	return s.q.CanOpen(ctx, db.CanOpenParams{AppID: id, UserID: user})
}
