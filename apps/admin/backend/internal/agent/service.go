package agent

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
	"riwaq/common/trust"
)

var (
	serviceName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	operationID = regexp.MustCompile(`^[0-9a-f]{28}$`)
)

// Admin is what Admin offers of the Agent: it checks the administrator's permission, asks the Agent and
// records who asked. The Agent's server is one thing, so a permission limited to a department does not reach it.
type Admin struct {
	pool *pgxpool.Pool
	c    *Client
	// Store is the directory of trusted authorities, Upload where Admin leaves new ones for the Agent (run/upload).
	Store  *trust.Store
	Upload string
	// Admin's and Portal's addresses, from which the Application Center knows the installation's layout.
	AdminURL, PortalURL string
	// The sign-in service's and Drive's addresses, and the certificate setting (an email address for public
	// certificates, or the uploaded certificate's files), for the Domains page.
	SSOURL, DriveURL, MeetURL, TLS string
}

func NewService(pool *pgxpool.Pool, c *Client) *Admin { return &Admin{pool: pool, c: c} }

func whole(a *authz.Actor, area authz.Area, action authz.Action) error {
	if r, err := a.Can(area, action); err != nil {
		return err
	} else if !r.All {
		return httpx.ErrForbidden
	}
	return nil
}

// Connection says whether the Agent can be asked at all, in words the page can show.
type Connection struct {
	State     string     `json:"state"` // connected, unreachable, absent
	Version   string     `json:"version,omitempty"`
	Name      string     `json:"name,omitempty"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
}

type Health struct {
	Agent     Connection `json:"agent"`
	CheckedAt *time.Time `json:"checkedAt"`
	Services  []Managed  `json:"services"`
	Resources *Resources `json:"resources"`
	Running   *Operation `json:"running"`
}

// Managed is one managed service as the page shows it.
type Managed struct {
	Name     string    `json:"name"`
	State    string    `json:"state"`
	Health   string    `json:"health"`
	Since    time.Time `json:"since"`
	Restarts int       `json:"restarts"`
	ExitCode *int      `json:"exitCode"`
	// Restartable is false for the Agent itself.
	Restartable bool `json:"restartable"`
	// Followers are restarted after this one, because they are declared to be.
	Followers []string `json:"followers"`
}

func (s *Admin) connection(ctx context.Context) (Connection, *Operation, error) {
	st, err := s.c.Status(ctx)
	switch {
	case errors.Is(err, ErrAbsent):
		return Connection{State: "absent"}, nil, nil
	case errors.Is(err, ErrUnreachable):
		return Connection{State: "unreachable"}, nil, nil
	case err != nil:
		return Connection{}, nil, err
	}
	return Connection{State: "connected", Version: st.Version, Name: st.Name, StartedAt: &st.StartedAt}, st.Running, nil
}

// Health is the Monitoring page: what runs, and how loaded the server is. Without an Agent the page says so;
// that is an answer, not an error.
func (s *Admin) Health(ctx context.Context, a *authz.Actor) (Health, error) {
	if err := whole(a, "monitoring", authz.View); err != nil {
		return Health{}, err
	}
	out := Health{Services: []Managed{}}
	var err error
	if out.Agent, out.Running, err = s.connection(ctx); err != nil || out.Agent.State != "connected" {
		return out, err
	}
	list, at, err := s.c.Services(ctx)
	if errors.Is(err, ErrUnreachable) { // the Agent answers but Docker does not
		out.Agent.State = "unreachable"
		return out, nil
	} else if err != nil {
		return out, err
	}
	out.CheckedAt = &at
	for _, v := range list {
		m := Managed{v.Name, v.State, v.Health, v.Since, v.Restarts, v.ExitCode, v.Name != "agent", []string{}}
		for _, o := range list {
			if o.Name != v.Name && o.Name != "agent" && slices.Contains(o.RestartWith, v.Name) {
				m.Followers = append(m.Followers, o.Name)
			}
		}
		out.Services = append(out.Services, m)
	}
	if res, err := s.c.Resources(ctx); err == nil {
		out.Resources = &res
	}
	return out, nil
}

func by(a *authz.Actor) Actor { return Actor{ID: a.ID.String(), Name: a.Name} }

// record writes who asked the Agent for what, and how the Agent answered.
func (s *Admin) record(ctx context.Context, a *authz.Actor, action, resource string, op Operation, err error) error {
	e := audit.Event{Action: action, Type: "service", ResourceID: resource, Resource: resource, Context: map[string]any{}}
	if op.ID != "" {
		e.Context["operation"] = op.ID
	}
	// Nothing was started: the Agent refused, or could not be asked. The reason is kept.
	var refused *httpx.Error
	if errors.As(err, &refused) {
		e.Outcome, e.Context["reason"] = "failed", refused.Code
	} else if err != nil {
		e.Outcome = "failed"
	}
	if werr := audit.Write(ctx, db.New(s.pool), a, e); werr != nil {
		return werr
	}
	return err
}

// Restart asks the Agent to restart one service. A person does this, not an API key; key makes a repeated
// click one restart.
func (s *Admin) Restart(ctx context.Context, a *authz.Actor, name string, key uuid.UUID) (Operation, error) {
	if err := whole(a, "monitoring", authz.Change); err != nil {
		return Operation{}, err
	}
	if !serviceName.MatchString(name) {
		return Operation{}, httpx.ErrNotFound
	}
	if key == uuid.Nil {
		return Operation{}, httpx.Invalid(map[string]string{"key": "required"})
	}
	op, err := s.c.Start(ctx, "service.restart", map[string]string{"service": name}, key, by(a))
	return op, s.record(ctx, a, "service.restart", name, op, err)
}

// Scanner asks the Agent to start the malware scanner, or to remove it, after Drive's scanning rule changed. The
// rule is what keeps files locked; the scanner only lets them open once found clean.
func (s *Admin) Scanner(ctx context.Context, a *authz.Actor, on bool, key uuid.UUID) (Operation, error) {
	if err := whole(a, "drive", authz.Change); err != nil {
		return Operation{}, err
	}
	if err := needKey(key); err != nil {
		return Operation{}, err
	}
	state := "off"
	if on {
		state = "on"
	}
	op, err := s.c.Start(ctx, "drive.scanner", map[string]string{"state": state}, key, by(a))
	return op, s.recordAs(ctx, a, "drive.scanner", "service", "clamav", op, err, map[string]any{"state": state})
}

type AgentView struct {
	Agent   Connection `json:"agent"`
	Running *Operation `json:"running"`
}

func (s *Admin) Agent(ctx context.Context, a *authz.Actor) (AgentView, error) {
	if err := whole(a, "agent", authz.View); err != nil {
		return AgentView{}, err
	}
	var out AgentView
	var err error
	out.Agent, out.Running, err = s.connection(ctx)
	return out, err
}

// Operations lists what the Agent has done, newest first. kind is a family: "service", "backup", "update", "app".
func (s *Admin) Operations(ctx context.Context, a *authz.Actor, kind, before string, limit int) ([]Operation, error) {
	if err := seeOperations(a, kind); err != nil {
		return nil, err
	}
	if (kind != "" && !serviceName.MatchString(kind)) || (before != "" && !operationID.MatchString(before)) {
		return nil, httpx.E(http.StatusBadRequest, "bad_filter", "The filter is not valid.")
	}
	if limit < 1 || limit > 100 {
		limit = 50
	}
	list, err := s.c.Operations(ctx, kind, before, limit)
	if list == nil {
		list = []Operation{}
	}
	return list, err
}

func (s *Admin) Operation(ctx context.Context, a *authz.Actor, id string) (Operation, error) {
	all := whole(a, "agent", authz.View)
	if all != nil && !mayReadSome(a) {
		return Operation{}, all
	}
	if !operationID.MatchString(id) {
		return Operation{}, httpx.ErrNotFound
	}
	o, err := s.c.Operation(ctx, id)
	if err != nil || all == nil {
		return o, err
	}
	if seeOperations(a, o.Kind) != nil {
		return Operation{}, httpx.ErrNotFound // not even whether it exists
	}
	return o, nil
}

// areaOf is the section whose readers may also follow an operation of this kind: who may see Updates sees the
// updates, who may see Backup the backups. Every other operation is for those who see the whole Agent.
func areaOf(kind string) authz.Area {
	switch {
	case kind == "":
		return ""
	case strings.HasPrefix(kind, "update") || strings.HasPrefix(kind, "release"):
		return "updates"
	case strings.HasPrefix(kind, "backup"):
		return "backup"
	case strings.HasPrefix(kind, "drive."):
		return "drive"
	case strings.HasPrefix(kind, "site."):
		return "settings"
	}
	return ""
}

func seeOperations(a *authz.Actor, kind string) error {
	err := whole(a, "agent", authz.View)
	if err != nil {
		if area := areaOf(kind); area != "" && whole(a, area, authz.View) == nil {
			return nil
		}
	}
	return err
}

func mayReadSome(a *authz.Actor) bool {
	return whole(a, "updates", authz.View) == nil || whole(a, "backup", authz.View) == nil
}

func (s *Admin) Retry(ctx context.Context, a *authz.Actor, id string, key uuid.UUID) (Operation, error) {
	if err := whole(a, "agent", authz.Change); err != nil {
		return Operation{}, err
	}
	if !operationID.MatchString(id) {
		return Operation{}, httpx.ErrNotFound
	}
	if key == uuid.Nil {
		return Operation{}, httpx.Invalid(map[string]string{"key": "required"})
	}
	op, err := s.c.Retry(ctx, id, key, by(a))
	return op, s.record(ctx, a, "operation.retry", id, op, err)
}
