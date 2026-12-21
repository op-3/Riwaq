// Package meetings is Meet's meeting service: scheduling and changing meetings, who may come in and as what,
// guests, sessions and attendance, invitations, and the organization's rules for all of it. Every decision is made
// here, on the server.
package meetings

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/common/directory"
	"riwaq/common/httpx"
	"riwaq/meet/internal/db"
	"riwaq/meet/internal/policy"
)

// App is Meet's ID in the directory.
const App = "meet"

var (
	ErrNotFound     = httpx.ErrNotFound
	errNotAllowed   = httpx.E(http.StatusForbidden, "not_allowed", "You can't do this in this meeting.")
	errCantCreate   = httpx.E(http.StatusForbidden, "cant_create", "Your organization doesn't let you create meetings.")
	errStale        = httpx.E(http.StatusConflict, "changed", "Someone changed this meeting. Load it again to see the change.")
	errCancelled    = httpx.E(http.StatusConflict, "cancelled", "This meeting was cancelled.")
	errInstantFixed = httpx.E(http.StatusConflict, "instant", "An instant meeting has no time to change.")
)

type Service struct {
	Pool      *pgxpool.Pool
	Directory *directory.Copy
	// PublicURL is Meet's own address, for links in invitations.
	PublicURL string
	Now       func() time.Time
	// Changed is told when a meeting's rules change, so a meeting running now applies them.
	Changed func(meetingID uuid.UUID)
	// Rooms are the meetings running now; nil where none can run (tests of scheduling alone).
	Rooms *Rooms

	mu     sync.Mutex
	pol    *policy.Policy
	media  *policy.Media
	loaded time.Time
}

func (s *Service) q() *db.Queries { return db.New(s.Pool) }

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) groups(userID string) []string { return s.Directory.GroupsOf(userID) }

// Rules are the organization's current policy and media settings. They are read again every few seconds, so a
// change in Admin applies at once to new decisions.
func (s *Service) Rules(ctx context.Context) (policy.Policy, policy.Media, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pol != nil && s.now().Sub(s.loaded) < 5*time.Second {
		return *s.pol, *s.media, nil
	}
	p, m := policy.Default(), policy.DefaultMedia()
	q := s.q()
	for key, into := range map[string]any{"policy": &p, "media": &m} {
		raw, err := q.GetSetting(ctx, key)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return p, m, err
		}
		if err := json.Unmarshal(raw, into); err != nil {
			return p, m, err
		}
	}
	p.Normalize()
	s.pol, s.media, s.loaded = &p, &m, s.now()
	return p, m, nil
}

// SaveSetting stores the organization's rules for meetings ("policy") or media ("media"), checked by the caller.
// Meetings that start after this use them.
func (s *Service) SaveSetting(ctx context.Context, by *uuid.UUID, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := s.q().PutSetting(ctx, db.PutSettingParams{Key: key, Data: b, UpdatedBy: by}); err != nil {
		return err
	}
	s.forget()
	return nil
}

// forget makes the next Rules read the database.
func (s *Service) forget() {
	s.mu.Lock()
	s.pol = nil
	s.mu.Unlock()
}

func (s *Service) tx(ctx context.Context, f func(q *db.Queries) error) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error { return f(db.New(tx)) })
}

// audit writes an event for the organization's audit log in the same transaction as the change.
func audit(ctx context.Context, q *db.Queries, actor *uuid.UUID, action string, meeting *uuid.UUID, name string, data map[string]any) error {
	raw := []byte("{}")
	if data != nil {
		var err error
		if raw, err = json.Marshal(data); err != nil {
			return err
		}
	}
	return q.Audit(ctx, db.AuditParams{ActorID: actor, Action: "meet." + action, MeetingID: meeting, Name: name, Data: raw})
}

// newCode makes a meeting code: nine random digits in groups of three, as the approved design shows them. A code
// lets nobody in by itself: who may come in is the meeting's access rule, guests wait to be admitted, and code
// lookups are rate limited.
func newCode() string {
	b := make([]byte, 0, 11)
	for len(b) < 11 {
		var r [16]byte
		_, _ = rand.Read(r[:])
		for _, x := range r {
			if len(b) == 3 || len(b) == 7 {
				b = append(b, '-')
			}
			if x < 250 && len(b) < 11 { // no bias: 250 is the largest multiple of 10 up to 256
				b = append(b, '0'+x%10)
			}
		}
	}
	return string(b)
}

// CleanCode turns what someone typed (spaces, no dashes, a whole link) into a code, or "" if it isn't one.
func CleanCode(typed string) string {
	if i := strings.LastIndexByte(typed, '/'); i >= 0 {
		typed = typed[i+1:]
	}
	var d []byte
	for _, c := range []byte(typed) {
		switch {
		case c >= '0' && c <= '9':
			d = append(d, c)
		case c == ' ' || c == '-':
		default:
			return ""
		}
	}
	if len(d) != 9 {
		return ""
	}
	return string(d[:3]) + "-" + string(d[3:6]) + "-" + string(d[6:])
}

// Link is a meeting's address.
func (s *Service) Link(code string) string { return s.PublicURL + "/" + code }

func ptr[T any](v T) *T { return &v }

func (s *Service) changed(id uuid.UUID) {
	if s.Changed != nil {
		s.Changed(id)
	}
}
