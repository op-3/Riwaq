package people

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"riwaq/admin/internal/audit"
)

// RestoreDays is how long a deleted account can be restored. After that it is removed for good.
const RestoreDays = 30

// PurgeDeleted removes the accounts whose restore time has passed. Their roles, memberships, photo and invitations go
// with them, and their address becomes free. Audit records keep the name they were written with.
func (s *Service) PurgeDeleted(ctx context.Context) (int, error) {
	n := 0
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		gone, err := q.PurgeDeletedUsers(ctx, RestoreDays)
		if err != nil {
			return err
		}
		for _, u := range gone {
			if err := audit.Write(ctx, q, nil, audit.Event{Action: "user.purge", Type: "user", ResourceID: u.ID.String(),
				Resource: strings.TrimSpace(u.FirstName + " " + u.LastName), Context: map[string]any{"days": RestoreDays}}); err != nil {
				return err
			}
		}
		n = len(gone)
		return nil
	})
	return n, err
}

// RunPurge removes them once a day.
func (s *Service) RunPurge(ctx context.Context) {
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		if n, err := s.PurgeDeleted(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "deleted accounts were not removed", "error", err)
		} else if n > 0 {
			slog.InfoContext(ctx, "deleted accounts removed for good", "accounts", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
