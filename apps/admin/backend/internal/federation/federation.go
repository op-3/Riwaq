// Package federation connects Riwaq to other places that know people: LDAP and Active Directory.
package federation

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/keycloak"
	"riwaq/common/httpx"
	"riwaq/common/trust"
)

type identity interface {
	CreateDirectory(context.Context, keycloak.Directory) (string, error)
	UpdateDirectory(ctx context.Context, id string, d keycloak.Directory) error
	DeleteDirectory(ctx context.Context, id string) error
	TestDirectory(ctx context.Context, id string, d keycloak.Directory) error
	SyncDirectory(ctx context.Context, id string) (keycloak.SyncResult, error)
	DirectoryUsers(ctx context.Context, id string) ([]keycloak.DirectoryUser, error)
}

type Service struct {
	pool  *pgxpool.Pool
	q     *db.Queries
	kc    identity
	nudge func() // wakes the worker that applies identity jobs
	wake  chan struct{}
	// Trust holds the organization's own certificate authorities, which the sign-in service trusts too. It is used
	// only to name why a directory's certificate was refused.
	Trust *trust.Store
}

func New(pool *pgxpool.Pool, kc identity, nudge func()) *Service {
	return &Service{pool: pool, q: db.New(pool), kc: kc, nudge: nudge, wake: make(chan struct{}, 1)}
}

// whole checks the permission: a directory always concerns the whole organization.
func whole(a *authz.Actor, action authz.Action) error {
	r, err := a.Can("signin", action)
	if err == nil && !r.All {
		return httpx.ErrForbidden
	}
	return err
}

type Input struct {
	Name           string    `json:"name"`
	Kind           string    `json:"kind"`
	Host           string    `json:"host"`
	Port           int       `json:"port"`
	TLS            bool      `json:"tls"`
	StartTLS       bool      `json:"startTls"` // with tls: upgrade on the LDAP port instead of LDAPS
	BaseDN         string    `json:"baseDn"`
	BindDN         string    `json:"bindDn"`
	Password       *string   `json:"password,omitempty"` // null keeps the stored one
	Filter         string    `json:"filter"`
	Enabled        bool      `json:"enabled"`
	SyncMinutes    int       `json:"syncMinutes"`
	SuspendMissing bool      `json:"suspendMissing"`
	UseDepartments bool      `json:"useDepartments"`
	Groups         []Mapping `json:"groups"`
}

// Mapping fills a group in Riwaq with the direct members of a group in the directory.
type Mapping struct {
	DN      string    `json:"dn"`
	GroupID uuid.UUID `json:"groupId"`
}

var dnSpaces = regexp.MustCompile(`\s*([,=])\s*`)

// dnKey makes two spellings of the same name equal. Directories compare names without regard to case.
func dnKey(dn string) string {
	return dnSpaces.ReplaceAllString(strings.ToLower(strings.TrimSpace(dn)), "$1")
}

type View struct {
	ID uuid.UUID `json:"id"`
	Input
	People    int64      `json:"people"`
	SyncedAt  *time.Time `json:"syncedAt"`
	TriedAt   *time.Time `json:"triedAt"`
	Waiting   bool       `json:"waiting"` // a synchronization starts in a moment or is running
	LastError string     `json:"lastError"`
	Skipped   int32      `json:"skipped"`
	Missing   int32      `json:"missing"`
	// Groups that people of the last synchronization belong to, to choose from.
	SeenGroups    []string `json:"seenGroups"`
	GroupsRefused int32    `json:"groupsRefused"`
}

func view(d db.Directory, people int64, groups []db.DirectoryGroupsRow) View {
	maps := make([]Mapping, len(groups))
	for i, g := range groups {
		maps[i] = Mapping{g.Dn, g.GroupID}
	}
	running := d.TriedAt != nil && (d.EndedAt == nil || d.EndedAt.Before(*d.TriedAt)) && time.Since(*d.TriedAt) < syncLimit
	return View{ID: d.ID, People: people, SyncedAt: d.SyncedAt, TriedAt: d.TriedAt, LastError: d.LastError, Skipped: d.Skipped, Missing: d.Missing, SeenGroups: d.SeenGroups, GroupsRefused: d.GroupsRefused,
		Waiting: d.Enabled && (running || !d.SyncAt.After(time.Now())),
		Input: Input{Groups: maps, Name: d.Name, Kind: d.Kind, Host: d.Host, Port: int(d.Port), TLS: d.Tls, StartTLS: d.Starttls, BaseDN: d.BaseDn, BindDN: d.BindDn, Filter: d.Filter, Enabled: d.Enabled,
			SyncMinutes: int(d.SyncMinutes), SuspendMissing: d.SuspendMissing, UseDepartments: d.UseDepartments}}
}

func (in *Input) problems() map[string]string {
	bad := map[string]string{}
	for name, v := range map[string]*string{"name": &in.Name, "host": &in.Host, "baseDn": &in.BaseDN, "bindDn": &in.BindDN, "filter": &in.Filter} {
		*v = strings.TrimSpace(*v)
		if *v == "" && name != "filter" {
			bad[name] = "required"
		} else if len([]rune(*v)) > 500 || name == "name" && len([]rune(*v)) > 100 {
			bad[name] = "too_long"
		}
	}
	if in.Host != "" && (len(in.Host) > 253 || strings.ContainsAny(in.Host, " /:@,\r\n\t")) {
		bad["host"] = "unknown_host"
	}
	if in.Port < 1 || in.Port > 65535 {
		bad["port"] = "unknown_port"
	}
	if in.Kind != "ad" && in.Kind != "ldap" {
		bad["kind"] = "unknown"
	}
	if in.BaseDN != "" && bad["baseDn"] == "" && !strings.Contains(in.BaseDN, "=") {
		bad["baseDn"] = "unknown_dn"
	}
	if f := in.Filter; f != "" && (f[0] != '(' || f[len(f)-1] != ')' || strings.Count(f, "(") != strings.Count(f, ")")) {
		bad["filter"] = "unknown_filter"
	}
	if in.SyncMinutes < 5 || in.SyncMinutes > 1440 {
		bad["syncMinutes"] = "out_of_range"
	}
	in.StartTLS = in.StartTLS && in.TLS
	if len(in.Groups) > 200 {
		bad["groups"] = "too_long"
	}
	for i := range in.Groups {
		g := &in.Groups[i]
		if g.DN = strings.TrimSpace(g.DN); !strings.Contains(g.DN, "=") || len(g.DN) > 500 {
			bad["groups"] = "unknown_dn"
		}
	}
	if in.Password != nil && len(*in.Password) > 500 {
		bad["password"] = "too_long"
	}
	return bad
}

// password checks that a stored password is only ever used for the server and account it was entered for.
func (in *Input) password(bad map[string]string, old *db.Directory) {
	if in.Password != nil {
		if *in.Password == "" {
			bad["password"] = "required" // LDAP treats an empty password as an anonymous visitor who always gets in.
		}
		return
	}
	if old == nil {
		bad["password"] = "required"
	} else if old.Host != in.Host || int(old.Port) != in.Port || old.Tls != in.TLS || old.Starttls != in.StartTLS || old.BindDn != in.BindDN {
		bad["password"] = "enter_again"
	}
}

func (in Input) directory() keycloak.Directory {
	return keycloak.Directory{Name: in.Name, Kind: in.Kind, Host: in.Host, Port: in.Port, TLS: in.TLS, StartTLS: in.StartTLS, BaseDN: in.BaseDN, BindDN: in.BindDN, Password: in.Password, Filter: in.Filter, Enabled: in.Enabled}
}

// refusal turns what Keycloak found into an answer that the interface has words for.
func refusal(err error) error {
	var e *keycloak.ErrDirectory
	if errors.As(err, &e) {
		return httpx.E(http.StatusConflict, "directory_"+e.Reason, "The directory could not be used.")
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.ConstraintName == "directories_name" {
		return httpx.Invalid(map[string]string{"name": "taken"})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.ErrNotFound
	}
	return err
}

func (s *Service) List(ctx context.Context, a *authz.Actor) ([]View, error) {
	if err := whole(a, authz.View); err != nil {
		return nil, err
	}
	rows, err := s.q.ListDirectories(ctx)
	out := make([]View, len(rows))
	for i, r := range rows {
		out[i] = view(r.Directory, r.People, nil)
	}
	return out, err
}

func (s *Service) Get(ctx context.Context, a *authz.Actor, id uuid.UUID) (View, error) {
	if err := whole(a, authz.View); err != nil {
		return View{}, err
	}
	r, err := s.q.GetDirectory(ctx, id)
	if err != nil {
		return View{}, refusal(err)
	}
	groups, err := s.q.DirectoryGroups(ctx, id)
	return view(r.Directory, r.People, groups), err
}

// saveGroups replaces the mappings. Filling a group hands out its roles, so the administrator must be allowed to do that.
func saveGroups(ctx context.Context, q *db.Queries, a *authz.Actor, id uuid.UUID, mappings []Mapping) error {
	if err := q.ClearDirectoryGroups(ctx, id); err != nil {
		return err
	}
	for _, m := range mappings {
		g, err := q.LockGroup(ctx, m.GroupID)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && a.CanIn("groups", authz.Change, g.DepartmentID) != nil {
			return httpx.Invalid(map[string]string{"groups": "outside_your_area"})
		} else if err != nil {
			return err
		}
		if g.Kind != "manual" {
			return httpx.Invalid(map[string]string{"groups": "follows_rule"})
		}
		if err := a.CanJoin(ctx, q, g.ID); err != nil {
			return err
		}
		if err := q.AddDirectoryGroup(ctx, db.AddDirectoryGroupParams{DirectoryID: id, Dn: m.DN, DnKey: dnKey(m.DN), GroupID: g.ID}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) Test(ctx context.Context, a *authz.Actor, id *uuid.UUID, in Input) error {
	if err := whole(a, authz.Change); err != nil {
		return err
	}
	var old *db.Directory
	component := ""
	if id != nil {
		r, err := s.q.GetDirectory(ctx, *id)
		if err != nil {
			return refusal(err)
		}
		old, component = &r.Directory, r.Directory.KeycloakID
	}
	in.Groups = nil // Not part of the connection.
	bad := in.problems()
	in.password(bad, old)
	if len(bad) > 0 {
		return httpx.Invalid(bad)
	}
	return refusal(s.named(ctx, in, s.kc.TestDirectory(ctx, component, in.directory())))
}

// named replaces "can't connect" or "refused the service account" by the certificate's fault when that is the
// reason: with STARTTLS the encryption starts only when the service account signs in.
func (s *Service) named(ctx context.Context, in Input, err error) error {
	var e *keycloak.ErrDirectory
	if !in.TLS || !errors.As(err, &e) || (e.Reason != "unreachable" && e.Reason != "credentials") {
		return err
	}
	if r := tlsReason(ctx, in.Host, in.Port, in.StartTLS, s.Trust.Pool()); r != "" {
		return &keycloak.ErrDirectory{Reason: "tls_" + r}
	}
	return err
}

func withoutPassword(in Input) Input {
	in.Password = nil
	return in
}

func (s *Service) record(ctx context.Context, q *db.Queries, a *authz.Actor, action string, id uuid.UUID, name string, before, after any, more map[string]any) error {
	return audit.Write(ctx, q, a, audit.Event{Action: action, Type: "directory", ResourceID: id.String(), Resource: name, Before: before, After: after, Context: more})
}

func (s *Service) Create(ctx context.Context, a *authz.Actor, in Input) (View, error) {
	if err := whole(a, authz.Change); err != nil {
		return View{}, err
	}
	bad := in.problems()
	in.password(bad, nil)
	if len(bad) > 0 {
		return View{}, httpx.Invalid(bad)
	}
	component, err := s.kc.CreateDirectory(ctx, in.directory())
	if err != nil {
		return View{}, refusal(err)
	}
	var id uuid.UUID
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		q := s.q.WithTx(tx)
		id, err = q.InsertDirectory(ctx, db.InsertDirectoryParams{KeycloakID: component, Name: in.Name, Kind: in.Kind, Host: in.Host, Port: int32(in.Port), Tls: in.TLS, Starttls: in.StartTLS, BaseDn: in.BaseDN, BindDn: in.BindDN,
			Filter: in.Filter, Enabled: in.Enabled, SyncMinutes: int32(in.SyncMinutes), SuspendMissing: in.SuspendMissing, UseDepartments: in.UseDepartments, UpdatedBy: &a.ID})
		if err != nil {
			return err
		}
		if err := saveGroups(ctx, q, a, id, in.Groups); err != nil {
			return err
		}
		return s.record(ctx, q, a, "directory.create", id, in.Name, nil, withoutPassword(in), nil)
	})
	if err != nil {
		return View{}, refusal(errors.Join(err, s.kc.DeleteDirectory(context.WithoutCancel(ctx), component)))
	}
	s.wakeUp()
	return s.Get(ctx, a, id)
}

func (s *Service) Update(ctx context.Context, a *authz.Actor, id uuid.UUID, in Input) (View, error) {
	if err := whole(a, authz.Change); err != nil {
		return View{}, err
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		old, err := q.LockDirectory(ctx, id)
		if err != nil {
			return err
		}
		in.Kind = old.Kind // Both kinds name the same person differently, so people would be imported twice.
		bad := in.problems()
		in.password(bad, &old)
		if len(bad) > 0 {
			return httpx.Invalid(bad)
		}
		if err := q.UpdateDirectory(ctx, db.UpdateDirectoryParams{ID: id, Name: in.Name, Host: in.Host, Port: int32(in.Port), Tls: in.TLS, Starttls: in.StartTLS, BaseDn: in.BaseDN, BindDn: in.BindDN, Filter: in.Filter, Enabled: in.Enabled,
			SyncMinutes: int32(in.SyncMinutes), SuspendMissing: in.SuspendMissing, UseDepartments: in.UseDepartments, UpdatedBy: &a.ID}); err != nil {
			return err
		}
		before, err := q.DirectoryGroups(ctx, id)
		if err != nil {
			return err
		}
		if err := saveGroups(ctx, q, a, id, in.Groups); err != nil {
			return err
		}
		if err := s.record(ctx, q, a, "directory.update", id, in.Name, view(old, 0, before).Input, withoutPassword(in), map[string]any{"passwordChanged": in.Password != nil}); err != nil {
			return err
		}
		return s.kc.UpdateDirectory(ctx, old.KeycloakID, in.directory()) // Last, so that a refusal undoes the rest.
	})
	if err != nil {
		return View{}, refusal(err)
	}
	s.wakeUp()
	return s.Get(ctx, a, id)
}

// Sync asks for a synchronization now. confirm also suspends people when unusually many have left.
func (s *Service) Sync(ctx context.Context, a *authz.Actor, id uuid.UUID, confirm bool) error {
	if err := whole(a, authz.Change); err != nil {
		return err
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		d, err := q.LockDirectory(ctx, id)
		if err != nil {
			return err
		}
		if !d.Enabled {
			return httpx.E(http.StatusConflict, "directory_off", "This directory is switched off.")
		}
		if err := q.WantSync(ctx, db.WantSyncParams{ID: id, ConfirmMissing: confirm}); err != nil {
			return err
		}
		return s.record(ctx, q, a, "directory.sync", id, d.Name, nil, nil, map[string]any{"suspendMissing": confirm})
	})
	if err != nil {
		return refusal(err)
	}
	s.wakeUp()
	return nil
}

// Delete disconnects the directory. Its people keep their place, files and roles, and need an invitation to choose a password.
func (s *Service) Delete(ctx context.Context, a *authz.Actor, id uuid.UUID) error {
	if err := whole(a, authz.Change); err != nil {
		return err
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := q.LockSuperAdmins(ctx); err != nil {
			return err
		}
		d, err := q.LockDirectory(ctx, id)
		if err != nil {
			return err
		}
		people, err := q.DetachDirectory(ctx, &id)
		if err != nil {
			return err
		}
		if err := authz.KeepSuperAdmin(ctx, q); err != nil {
			return err
		}
		for _, p := range people {
			if err := q.AddIdentityJob(ctx, db.AddIdentityJobParams{Kind: "sync_user", UserID: p}); err != nil {
				return err
			}
		}
		if err := q.DeleteDirectory(ctx, id); err != nil {
			return err
		}
		if err := s.record(ctx, q, a, "directory.delete", id, d.Name, view(d, 0, nil).Input, nil, map[string]any{"people": len(people)}); err != nil {
			return err
		}
		return s.kc.DeleteDirectory(ctx, d.KeycloakID)
	})
	if err == nil {
		s.nudge()
	}
	return refusal(err)
}
