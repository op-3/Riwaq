// Package overview gathers the first page of Admin. Everything on it is read or checked at the moment of asking;
// what Riwaq does not measure yet (storage, backups, updates, processor and memory) is not in it.
package overview

import (
	"context"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/installed"
)

// Check asks one service whether it answers.
type Check struct {
	ID  string // database, sessions, sso
	Run func(context.Context) error
}

type Health struct {
	ID string `json:"id"`
	OK bool   `json:"ok"`
	Ms int64  `json:"ms"` // how long the answer took
}

// Overview holds a part only when the person may see that part of Admin.
type Overview struct {
	Health   []Health              `json:"health"`
	People   *db.PeopleCountsRow   `json:"people"`
	SignedIn []db.SignedInByDayRow `json:"signedIn"`
	Failed   *db.FailedSignInsRow  `json:"failed"`
	Apps     []installed.App       `json:"apps"`
	Activity []db.RecentAuditRow   `json:"activity"`
}

type Service struct {
	q      *db.Queries
	apps   *installed.Service
	checks []Check
}

func New(pool *pgxpool.Pool, apps *installed.Service, checks ...Check) *Service {
	return &Service{q: db.New(pool), apps: apps, checks: checks}
}

func whole(a *authz.Actor, area authz.Area) bool {
	r, err := a.Can(area, authz.View)
	return err == nil && r.All
}

func (s *Service) Get(ctx context.Context, a *authz.Actor) (Overview, error) {
	var out Overview
	var err error
	if whole(a, "monitoring") {
		out.Health = s.health(ctx)
	}
	if whole(a, "people") {
		row, err := s.q.PeopleCounts(ctx)
		if err != nil {
			return out, err
		}
		out.People = &row
	}
	if whole(a, "signin") {
		if out.SignedIn, err = s.q.SignedInByDay(ctx); err != nil {
			return out, err
		}
		row, err := s.q.FailedSignIns(ctx)
		if err != nil {
			return out, err
		}
		out.Failed = &row
	}
	if whole(a, "apps") {
		if out.Apps, err = s.apps.List(ctx, a); err != nil {
			return out, err
		}
	}
	if whole(a, "audit") {
		if out.Activity, err = s.q.RecentAudit(ctx); err != nil {
			return out, err
		}
	}
	return out, nil
}

// health asks every service at once and waits at most three seconds.
func (s *Service) health(ctx context.Context) []Health {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out := make([]Health, len(s.checks))
	var wg sync.WaitGroup
	for i, c := range s.checks {
		wg.Go(func() {
			start := time.Now()
			err := c.Run(ctx)
			out[i] = Health{ID: c.ID, OK: err == nil, Ms: time.Since(start).Milliseconds()}
		})
	}
	wg.Wait()
	return out
}
