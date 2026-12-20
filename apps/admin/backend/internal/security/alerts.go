package security

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
)

// FailedSignIns is how many failed attempts on one account within an hour raise an alert.
const FailedSignIns = 5

type AlertDetails struct {
	db.ListAlertsRow
	Events      []db.AlertEventsRow `json:"events"`
	SeenBefore  bool                `json:"seenBefore"`  // the person signed in from this address before the alert
	YourAddress bool                `json:"yourAddress"` // the address is the reader's own, so they can't block it
}

// Detect raises alerts from the sign-ins recorded so far and brings the open ones up to date.
func (s *Service) Detect(ctx context.Context) (int64, error) {
	var raised int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := q.GrowOpenAlerts(ctx); err != nil {
			return err
		}
		n, err := q.RaiseSignInAlerts(ctx, FailedSignIns)
		if raised = n; err != nil || s.Tell == nil {
			return err
		}
		return s.Tell(ctx, q) // saved with the alerts, or not at all
	})
	return raised, err
}

// RunAlerts looks once a minute.
func (s *Service) RunAlerts(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		if n, err := s.Detect(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "security alerts were not checked", "error", err)
		} else if n > 0 {
			slog.InfoContext(ctx, "security alerts raised", "alerts", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Service) Alerts(ctx context.Context, a *authz.Actor, closed bool) ([]db.ListAlertsRow, error) {
	if err := whole(a, authz.View); err != nil {
		return nil, err
	}
	return s.q.ListAlerts(ctx, db.ListAlertsParams{Closed: closed})
}

func (s *Service) Alert(ctx context.Context, a *authz.Actor, id uuid.UUID) (AlertDetails, error) {
	var out AlertDetails
	if err := whole(a, authz.View); err != nil {
		return out, err
	}
	for _, closed := range []bool{false, true} {
		rows, err := s.q.ListAlerts(ctx, db.ListAlertsParams{Closed: closed, ID: &id})
		if err != nil {
			return out, err
		}
		if len(rows) == 1 {
			out.ListAlertsRow = rows[0]
		}
	}
	if out.ID != id {
		return out, httpx.ErrNotFound
	}
	var err error
	if out.Events, err = s.q.AlertEvents(ctx, db.AlertEventsParams{UserID: &out.UserID, FirstAt: out.FirstAt, LastAt: out.LastAt}); err != nil {
		return out, err
	}
	out.YourAddress = a.IP.IsValid() && a.IP.String() == out.Ip
	out.SeenBefore, err = s.q.AddressSeenBefore(ctx, db.AddressSeenBeforeParams{UserID: &out.UserID, Ip: out.Ip, Before: out.FirstAt})
	return out, err
}

// Close marks an alert as dealt with. Later failed attempts on the account raise a new one.
func (s *Service) Close(ctx context.Context, a *authz.Actor, id uuid.UUID) error {
	if err := whole(a, authz.Change); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		row, err := q.CloseAlert(ctx, db.CloseAlertParams{ID: id, ClosedBy: &a.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound // unknown, or closed already
		} else if err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "alert.close", Type: "alert", ResourceID: id.String(), Context: map[string]any{"user": row.UserID, "failed": row.Count}})
	})
}
