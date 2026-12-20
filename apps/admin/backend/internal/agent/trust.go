package agent

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
	"riwaq/common/trust"
)

// Authorities is Security → Certificate authorities: the organization's own authorities, trusted next to the public
// ones by the sign-in service (directories, identity providers, its mail) and by Admin (mail, webhooks).
type Authorities struct {
	Agent       Connection        `json:"agent"`
	Authorities []trust.Authority `json:"authorities"`
	Running     *Operation        `json:"running"`
	// Managed is false where nothing holds the trust directory (development): the list is then always empty.
	Managed bool `json:"managed"`
}

// Authorities lists what is trusted now, read from the directory the sign-in service reads too.
func (s *Admin) Authorities(ctx context.Context, a *authz.Actor) (Authorities, error) {
	if err := whole(a, "security", authz.View); err != nil {
		return Authorities{}, err
	}
	out := Authorities{Authorities: []trust.Authority{}, Managed: s.Store != nil && s.Store.Dir != ""}
	var err error
	if out.Agent, out.Running, err = s.connection(ctx); err != nil {
		return out, err
	}
	if out.Managed {
		list, err := s.Store.List()
		if err != nil {
			return out, err
		}
		out.Authorities = append(out.Authorities, list...)
	}
	return out, nil
}

// Inspect shows what a pasted or uploaded text holds before anything is trusted.
func (s *Admin) Inspect(a *authz.Actor, text string) ([]trust.Authority, error) {
	if err := whole(a, "security", authz.Change); err != nil {
		return nil, err
	}
	return parse(text, s.now())
}

func (s *Admin) now() time.Time { return time.Now() }

func parse(text string, now time.Time) ([]trust.Authority, error) {
	list, err := trust.Parse([]byte(text), now)
	var p *trust.Problem
	if errors.As(err, &p) {
		return nil, httpx.E(http.StatusUnprocessableEntity, "authority_"+p.Code, p.Detail)
	}
	return list, err
}

// Trust adds the authorities in text to those trusted: Admin leaves them where the Agent picks them up, and the
// Agent checks them again, writes them and restarts the sign-in service. A person does this, not an API key.
func (s *Admin) Trust(ctx context.Context, a *authz.Actor, text string, key uuid.UUID) (Operation, error) {
	if err := whole(a, "security", authz.Change); err != nil {
		return Operation{}, err
	}
	if key == uuid.Nil {
		return Operation{}, httpx.Invalid(map[string]string{"key": "required"})
	}
	if s.Store == nil || s.Store.Dir == "" || s.Upload == "" {
		return Operation{}, httpx.E(http.StatusConflict, "agent_absent", "This installation has no Riwaq Agent.")
	}
	add, err := parse(text, s.now())
	if err != nil {
		return Operation{}, err
	}
	now, err := s.Store.List()
	if err != nil {
		return Operation{}, err
	}
	set := fingerprints(now)
	dir := filepath.Join(s.Upload, "trust")
	if err := os.MkdirAll(dir, 0o770); err != nil {
		return Operation{}, err
	}
	var names []string
	for _, x := range add {
		if slices.Contains(set, x.Fingerprint) {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, x.Fingerprint+".pem"), x.PEM, 0o640); err != nil {
			return Operation{}, err
		}
		set, names = append(set, x.Fingerprint), append(names, x.Subject)
	}
	if len(names) == 0 {
		return Operation{}, httpx.E(http.StatusConflict, "authority_known", "These authorities are trusted already.")
	}
	if len(set) > trust.MaxAuthorities {
		return Operation{}, httpx.E(http.StatusUnprocessableEntity, "authority_too_many", "At most 50 authorities can be trusted.")
	}
	op, err := s.c.Start(ctx, "trust.update", map[string]string{"set": strings.Join(set, ",")}, key, by(a))
	return op, s.recordTrust(ctx, a, "authority.add", add, op, err)
}

// Distrust stops trusting one authority.
func (s *Admin) Distrust(ctx context.Context, a *authz.Actor, fingerprint string, key uuid.UUID) (Operation, error) {
	if err := whole(a, "security", authz.Change); err != nil {
		return Operation{}, err
	}
	if key == uuid.Nil {
		return Operation{}, httpx.Invalid(map[string]string{"key": "required"})
	}
	if s.Store == nil || s.Store.Dir == "" || !trust.Fingerprint.MatchString(fingerprint) {
		return Operation{}, httpx.ErrNotFound
	}
	now, err := s.Store.List()
	if err != nil {
		return Operation{}, err
	}
	i := slices.IndexFunc(now, func(x trust.Authority) bool { return x.Fingerprint == fingerprint })
	if i < 0 {
		return Operation{}, httpx.ErrNotFound
	}
	gone := now[i]
	set := fingerprints(slices.Delete(now, i, i+1))
	op, err := s.c.Start(ctx, "trust.update", map[string]string{"set": strings.Join(set, ",")}, key, by(a))
	return op, s.recordTrust(ctx, a, "authority.remove", []trust.Authority{gone}, op, err)
}

func fingerprints(l []trust.Authority) []string {
	out := []string{}
	for _, x := range l {
		out = append(out, x.Fingerprint)
	}
	return out
}

func (s *Admin) recordTrust(ctx context.Context, a *authz.Actor, action string, l []trust.Authority, op Operation, err error) error {
	var subjects []string
	for _, x := range l {
		subjects = append(subjects, x.Subject)
	}
	e := audit.Event{Action: action, Type: "authority", ResourceID: l[0].Fingerprint, Resource: strings.Join(subjects, "; "),
		Context: map[string]any{"fingerprints": fingerprints(l)}}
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
