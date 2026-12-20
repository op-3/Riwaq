package ops

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"sync"
	"time"

	"riwaq/agent/internal/backup"
)

// Schedule starts scheduled backups and keeps the backup settings. The settings and the time each schedule last
// ran live in one file, changed only here.
type Schedule struct {
	Backups Backups
	mu      sync.Mutex
}

// Settings returns the backup settings.
func (s *Schedule) Settings() (backup.Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return backup.LoadSettings(s.Backups.Settings)
}

// Put replaces the settings an administrator changes. When a schedule last ran is kept.
func (s *Schedule) Put(in backup.Settings) error {
	if err := in.Check(); err != nil {
		return &Refused{"bad_settings", err.Error()}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := backup.LoadSettings(s.Backups.Settings)
	if err != nil {
		return err
	}
	in.Last = map[string]time.Time{}
	for _, sc := range in.Schedules {
		if t, ok := cur.Last[sc.ID]; ok {
			in.Last[sc.ID] = t
		}
	}
	return backup.SaveSettings(s.Backups.Settings, in)
}

// Run checks the schedules every half minute until ctx ends. A schedule whose time came while another operation
// was running waits for it; one that could not start within six hours is skipped and logged.
func (s *Schedule) Run(ctx context.Context, m *Manager) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		s.tick(ctx, m)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Schedule) tick(ctx context.Context, m *Manager) {
	s.mu.Lock()
	defer s.mu.Unlock()
	set, err := backup.LoadSettings(s.Backups.Settings)
	if err != nil {
		slog.Error("the backup settings can't be read", "error", err)
		return
	}
	loc, err := time.LoadLocation(set.TimeZone)
	if err != nil {
		loc = time.UTC
	}
	if set.Last == nil {
		set.Last = map[string]time.Time{}
	}
	before := maps.Clone(set.Last)
	now := s.Backups.Now()
	for _, sc := range set.Schedules {
		due := sc.Due(now, loc)
		last, seen := set.Last[sc.ID]
		switch {
		case !sc.On || due.IsZero():
		case !seen:
			// A new schedule starts with its next time, not with one that has already passed.
			set.Last[sc.ID] = due
		case !due.After(last):
		case now.Sub(due) > 6*time.Hour:
			slog.Warn("a scheduled backup was skipped: other work held the installation", "schedule", sc.ID, "due", due)
			set.Last[sc.ID] = due
		default:
			sum := sha256.Sum256([]byte(sc.ID + due.UTC().Format(time.RFC3339)))
			key := fmt.Sprintf("%x-%x-%x-%x-%x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
			_, err := m.Start(ctx, "backup.create", map[string]string{"scope": sc.Scope, "reason": backup.Scheduled, "schedule": sc.ID}, key, Actor{ID: "schedule", Name: sc.ID}, "")
			var busy *Busy
			if errors.As(err, &busy) {
				continue
			}
			if err != nil {
				slog.Error("a scheduled backup did not start", "schedule", sc.ID, "error", err)
			}
			set.Last[sc.ID] = due
		}
	}
	if !maps.Equal(before, set.Last) {
		if err := backup.SaveSettings(s.Backups.Settings, set); err != nil {
			slog.Error("the backup schedule's state was not written", "error", err)
		}
	}
}
