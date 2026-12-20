package agent

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
)

var backupID = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{6}$`)

type BackupCopy struct {
	State  string    `json:"state"`
	At     time.Time `json:"at"`
	Detail string    `json:"detail,omitempty"`
}

// Backup is one backup as the Agent describes it. It holds no data and no secret.
type Backup struct {
	ID         string                      `json:"id"`
	Created    time.Time                   `json:"created"`
	Ended      time.Time                   `json:"ended"`
	Reason     string                      `json:"reason"`
	Scope      string                      `json:"scope"`
	Schedule   string                      `json:"schedule,omitempty"`
	Note       string                      `json:"note,omitempty"`
	Version    string                      `json:"version"`
	Databases  []string                    `json:"databases"`
	Rows       map[string]map[string]int64 `json:"rows,omitempty"`
	Files      int                         `json:"files"`
	Objects    int                         `json:"objects"`
	Size       int64                       `json:"size"`
	SHA256     string                      `json:"sha256"`
	KeyID      string                      `json:"keyId"`
	VerifiedAt *time.Time                  `json:"verifiedAt,omitempty"`
	Copies     map[string]BackupCopy       `json:"copies"`
	Operation  string                      `json:"operation,omitempty"`
}

type BackupSchedule struct {
	ID      string `json:"id"`
	Scope   string `json:"scope"`
	Every   string `json:"every"`
	Hours   int    `json:"hours,omitempty"`
	At      string `json:"at,omitempty"`
	Weekday int    `json:"weekday,omitempty"`
	On      bool   `json:"on"`
}

type BackupSettings struct {
	Schedules []BackupSchedule `json:"schedules"`
	Keep      struct {
		Daily   int `json:"daily"`
		Weekly  int `json:"weekly"`
		Monthly int `json:"monthly"`
		Manual  int `json:"manual"`
	} `json:"keep"`
	Second   bool   `json:"second"`
	TimeZone string `json:"timeZone"`
}

type Space struct {
	Total int64 `json:"total"`
	Free  int64 `json:"free"`
}

type Destination struct {
	ID     string `json:"id"`
	Path   string `json:"path"`
	Ready  bool   `json:"ready"`
	Reason string `json:"reason,omitempty"`
	Space  *Space `json:"space,omitempty"`
	Count  int    `json:"count"`
}

type BackupsView struct {
	Agent        Connection      `json:"agent"`
	Running      *Operation      `json:"running"`
	Backups      []Backup        `json:"backups"`
	Settings     *BackupSettings `json:"settings"`
	Destinations []Destination   `json:"destinations"`
	KeyID        string          `json:"keyId"`
	Due          []struct {
		Schedule string    `json:"schedule"`
		Last     time.Time `json:"last"`
	} `json:"due"`
}

func (c *Client) Backups(ctx context.Context, into *BackupsView) error {
	return c.do(ctx, http.MethodGet, "/v1/backups", nil, into)
}

// Backups is the Backup section: what exists, where it is kept and when the next ones are due.
func (s *Admin) Backups(ctx context.Context, a *authz.Actor) (BackupsView, error) {
	if err := whole(a, "backup", authz.View); err != nil {
		return BackupsView{}, err
	}
	out := BackupsView{Backups: []Backup{}, Destinations: []Destination{}}
	var err error
	if out.Agent, out.Running, err = s.connection(ctx); err != nil || out.Agent.State != "connected" {
		return out, err
	}
	err = s.c.Backups(ctx, &out)
	if errors.Is(err, httpx.ErrNotFound) {
		// An Agent without an installation directory (development) keeps no backups.
		out.Agent.State = "unmanaged"
		return out, nil
	}
	if out.Backups == nil {
		out.Backups = []Backup{}
	}
	return out, err
}

func (s *Admin) recordBackup(ctx context.Context, a *authz.Actor, action, resource string, op Operation, err error, extra map[string]any) error {
	return s.recordAs(ctx, a, action, "backup", resource, op, err, extra)
}

// recordAs writes who asked the Agent for an operation on a resource of a type, and how the Agent answered.
func (s *Admin) recordAs(ctx context.Context, a *authz.Actor, action, typ, resource string, op Operation, err error, extra map[string]any) error {
	e := audit.Event{Action: action, Type: typ, ResourceID: resource, Resource: resource, Context: map[string]any{}}
	for k, v := range extra {
		e.Context[k] = v
	}
	if op.ID != "" {
		e.Context["operation"] = op.ID
	}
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

func needKey(key uuid.UUID) error {
	if key == uuid.Nil {
		return httpx.Invalid(map[string]string{"key": "required"})
	}
	return nil
}

func scopeOK(scope string) error {
	if scope != "everything" && scope != "database" {
		return httpx.Invalid(map[string]string{"scope": "invalid"})
	}
	return nil
}

// CreateBackup starts a backup now.
func (s *Admin) CreateBackup(ctx context.Context, a *authz.Actor, scope string, key uuid.UUID) (Operation, error) {
	if err := whole(a, "backup", authz.Create); err != nil {
		return Operation{}, err
	}
	if err := errors.Join(needKey(key), scopeOK(scope)); err != nil {
		return Operation{}, err
	}
	op, err := s.c.Start(ctx, "backup.create", map[string]string{"scope": scope, "reason": "manual"}, key, by(a))
	return op, s.recordBackup(ctx, a, "backup.create", scope, op, err, nil)
}

// DeleteBackup removes a backup from every destination.
func (s *Admin) DeleteBackup(ctx context.Context, a *authz.Actor, id string, key uuid.UUID) (Operation, error) {
	if err := whole(a, "backup", authz.Delete); err != nil {
		return Operation{}, err
	}
	if !backupID.MatchString(id) {
		return Operation{}, httpx.ErrNotFound
	}
	if err := needKey(key); err != nil {
		return Operation{}, err
	}
	op, err := s.c.Start(ctx, "backup.delete", map[string]string{"id": id}, key, by(a))
	return op, s.recordBackup(ctx, a, "backup.delete", id, op, err, nil)
}

// RestoreBackup puts a backup back. It replaces the present data, so it needs both the right to change backups and
// the right to delete them; the Agent takes a backup of the present state first.
func (s *Admin) RestoreBackup(ctx context.Context, a *authz.Actor, id, scope string, key uuid.UUID) (Operation, error) {
	if err := errors.Join(whole(a, "backup", authz.Change), whole(a, "backup", authz.Delete)); err != nil {
		return Operation{}, httpx.ErrForbidden
	}
	if !backupID.MatchString(id) {
		return Operation{}, httpx.ErrNotFound
	}
	if err := errors.Join(needKey(key), scopeOK(scope)); err != nil {
		return Operation{}, err
	}
	op, err := s.c.Start(ctx, "backup.restore", map[string]string{"id": id, "scope": scope}, key, by(a))
	return op, s.recordBackup(ctx, a, "backup.restore", id, op, err, map[string]any{"scope": scope})
}

// PutBackupSettings changes schedules, retention and the second copy.
func (s *Admin) PutBackupSettings(ctx context.Context, a *authz.Actor, in BackupSettings) error {
	if err := whole(a, "backup", authz.Change); err != nil {
		return err
	}
	if in.Schedules == nil {
		in.Schedules = []BackupSchedule{}
	}
	err := s.c.do(ctx, http.MethodPut, "/v1/backups/settings", in, nil)
	return s.recordBackup(ctx, a, "backup.settings", "settings", Operation{}, err, map[string]any{"schedules": len(in.Schedules), "second": in.Second})
}

// RecoveryKey hands the backup key to an administrator who may restore, so that backups can be read on another
// server. It is recorded every time and never kept by Admin.
func (s *Admin) RecoveryKey(ctx context.Context, a *authz.Actor) (string, error) {
	if err := errors.Join(whole(a, "backup", authz.Change), whole(a, "backup", authz.Delete)); err != nil {
		return "", httpx.ErrForbidden
	}
	var out struct {
		Key   string `json:"key"`
		KeyID string `json:"keyId"`
	}
	err := s.c.do(ctx, http.MethodGet, "/v1/backups/key", nil, &out)
	if werr := s.recordBackup(ctx, a, "backup.key", out.KeyID, Operation{}, err, nil); werr != nil {
		return "", werr
	}
	return out.Key, nil
}

// LogLine is one line a service wrote.
type LogLine struct {
	At     time.Time `json:"at"`
	Stream string    `json:"stream"`
	Text   string    `json:"text"`
}

// LogSources is what the Logs page can read: the Agent's connection and the services it manages.
type LogSources struct {
	Agent    Connection `json:"agent"`
	Services []string   `json:"services"`
}

// LogSources lists the services whose logs can be read.
func (s *Admin) LogSources(ctx context.Context, a *authz.Actor) (LogSources, error) {
	if err := whole(a, "logs", authz.View); err != nil {
		return LogSources{}, err
	}
	out := LogSources{Services: []string{}}
	var err error
	if out.Agent, _, err = s.connection(ctx); err != nil || out.Agent.State != "connected" {
		return out, err
	}
	list, _, err := s.c.Services(ctx)
	if errors.Is(err, ErrUnreachable) {
		out.Agent.State = "unreachable"
		return out, nil
	} else if err != nil {
		return out, err
	}
	for _, v := range list {
		out.Services = append(out.Services, v.Name)
	}
	return out, nil
}

// Logs returns what a service wrote recently.
func (s *Admin) Logs(ctx context.Context, a *authz.Actor, service string, since time.Time, tail int) ([]LogLine, error) {
	if err := whole(a, "logs", authz.View); err != nil {
		return nil, err
	}
	if !serviceName.MatchString(service) {
		return nil, httpx.ErrNotFound
	}
	q := url.Values{"tail": {strconv.Itoa(min(max(tail, 1), 2000))}}
	if !since.IsZero() {
		q.Set("since", since.UTC().Format(time.RFC3339))
	}
	var out struct {
		Lines []LogLine `json:"lines"`
	}
	err := s.c.do(ctx, http.MethodGet, "/v1/services/"+url.PathEscape(service)+"/logs?"+q.Encode(), nil, &out)
	if out.Lines == nil {
		out.Lines = []LogLine{}
	}
	return out.Lines, err
}
