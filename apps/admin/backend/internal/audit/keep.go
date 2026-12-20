package audit

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
)

// How long records are kept. Days 0 means they are never removed, which is how Riwaq starts.
// The database itself refuses to remove anything younger than MinDays.
type Keep struct {
	Days int `json:"days"`
}

const (
	MinDays = 90
	MaxDays = 3650
	keepKey = "audit.keep"
)

func GetKeep(ctx context.Context, q *db.Queries, a *authz.Actor) (Keep, error) {
	if r, err := a.Can("audit", authz.View); err != nil {
		return Keep{}, err
	} else if !r.All {
		return Keep{}, httpx.ErrForbidden
	}
	return keep(ctx, q)
}

// Kept returns the setting for code that has already decided who may see it.
func Kept(ctx context.Context, q *db.Queries) (Keep, error) { return keep(ctx, q) }

func keep(ctx context.Context, q *db.Queries) (k Keep, err error) {
	row, err := q.GetSetting(ctx, keepKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return k, nil
	}
	if err == nil {
		err = json.Unmarshal(row.Value, &k)
	}
	return k, err
}

func SetKeep(ctx context.Context, pool *pgxpool.Pool, a *authz.Actor, k Keep) error {
	if r, err := a.Can("audit", authz.Change); err != nil {
		return err
	} else if !r.All {
		return httpx.ErrForbidden
	}
	if k.Days != 0 && (k.Days < MinDays || k.Days > MaxDays) {
		return httpx.Invalid(map[string]string{"days": "range"})
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		before, err := keep(ctx, q)
		if err != nil || before == k {
			return err
		}
		value, _ := json.Marshal(k)
		if err := q.SaveSetting(ctx, db.SaveSettingParams{Key: keepKey, Value: value, UpdatedBy: &a.ID}); err != nil {
			return err
		}
		return Write(ctx, q, a, Event{Action: "audit.keep", Type: "settings", ResourceID: keepKey, Before: before, After: k})
	})
}

// Purge removes records older than the chosen time, and records that it did.
func Purge(ctx context.Context, pool *pgxpool.Pool) (removed int64, err error) {
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		k, err := keep(ctx, q)
		if err != nil || k.Days == 0 {
			return err
		}
		if removed, err = q.PurgeAudit(ctx, int32(k.Days)); err != nil || removed == 0 {
			return err
		}
		return Write(ctx, q, nil, Event{Action: "audit.purge", Type: "settings", ResourceID: keepKey, Context: map[string]any{"removed": removed, "days": k.Days}})
	})
	return removed, err
}

// Run purges once a day.
func Run(ctx context.Context, pool *pgxpool.Pool) {
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		if n, err := Purge(ctx, pool); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "old audit records were not removed", "error", err)
		} else if n > 0 {
			slog.InfoContext(ctx, "old audit records removed", "records", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
