package agent

import (
	"context"
	"log/slog"
	"time"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/db"
)

// A restore of the databases puts Admin's audit log back as it was when the backup was made: the request for the
// restore, and whatever was recorded between the backup and the restore, are no longer in it. They are in the
// safety backup the restore made first. The Agent keeps its operations outside the databases, so Admin can see
// that a restore ran and write it into the log again, naming who asked and where the missing entries are.

// ReconcileRestores writes "backup.restored" for each restore the Agent ran whose request the log no longer holds.
// It is safe to run again: a restore is written once.
func (s *Admin) ReconcileRestores(ctx context.Context) error {
	ops, err := s.c.Operations(ctx, "backup", "", 30)
	if err != nil {
		return err
	}
	var safety map[string]string // restore operation → the backup it made first
	q := db.New(s.pool)
	for _, op := range ops {
		if op.Kind != "backup.restore" || op.EndedAt == nil || (op.State != "done" && op.State != "failed") {
			continue
		}
		known, err := q.AuditOfOperation(ctx, db.AuditOfOperationParams{Actions: []string{"backup.restore", "backup.restored"}, Operation: op.ID})
		if err != nil {
			return err
		}
		if known {
			continue
		}
		if safety == nil {
			safety = map[string]string{}
			var v BackupsView
			if err := s.c.Backups(ctx, &v); err == nil {
				for _, b := range v.Backups {
					if b.Reason == "restore" && b.Operation != "" {
						safety[b.Operation] = b.ID
					}
				}
			}
		}
		e := audit.Event{Action: "backup.restored", Type: "backup", ResourceID: op.Params["id"], Resource: op.Params["id"], Context: map[string]any{
			"operation": op.ID, "scope": op.Params["scope"], "endedAt": op.EndedAt.UTC().Format(time.RFC3339),
			"requestedBy": map[string]string{"id": op.Actor.ID, "name": op.Actor.Name},
		}}
		if id := safety[op.ID]; id != "" {
			e.Context["safetyBackup"] = id // holds the entries recorded between the backup and the restore
		}
		if op.State == "failed" {
			e.Outcome = "failed"
			if op.Failure != nil {
				e.Context["reason"] = op.Failure.Code
			}
		}
		if err := audit.Write(ctx, q, nil, e); err != nil {
			return err
		}
	}
	return nil
}

// RunReconcile reconciles once a minute until ctx ends.
func (s *Admin) RunReconcile(ctx context.Context) {
	for {
		if err := s.ReconcileRestores(ctx); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "restores not reconciled with the audit log yet", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}
