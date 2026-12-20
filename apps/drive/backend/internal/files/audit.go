package files

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

// AuditSender delivers the audit outbox to Admin's private listener, with the secret Drive reads the directory with.
type AuditSender struct {
	URL    string // Admin's private address, as for the directory
	Secret string
	Client *http.Client
}

type auditEvent struct {
	ID           uuid.UUID       `json:"id"`
	At           time.Time       `json:"at"`
	ActorID      *uuid.UUID      `json:"actorId"`
	Action       string          `json:"action"`
	ResourceType string          `json:"resourceType"`
	ResourceID   string          `json:"resourceId"`
	ResourceName string          `json:"resourceName"`
	Context      json.RawMessage `json:"context"`
}

func (a *AuditSender) send(ctx context.Context, events []auditEvent) error {
	b, err := json.Marshal(map[string]any{"events": events})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(a.URL, "/")+"/internal/v1/audit", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.Secret)
	req.Header.Set("Content-Type", "application/json")
	res, err := a.Client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("admin answered %d", res.StatusCode)
	}
	return nil
}

// SendAudit delivers what is waiting, oldest first, and returns how many events Admin took.
func (s *Service) SendAudit(ctx context.Context, a *AuditSender) (int, error) {
	q := s.q()
	sent := 0
	for {
		rows, err := q.AuditBatch(ctx, 200)
		if err != nil || len(rows) == 0 {
			return sent, err
		}
		events := make([]auditEvent, len(rows))
		ids := make([]uuid.UUID, len(rows))
		for i, r := range rows {
			// The context names the drive, so the log can say where it happened without Admin reading Drive.
			data := map[string]any{}
			_ = json.Unmarshal(r.Data, &data)
			if r.SpaceID != nil {
				data["spaceId"] = r.SpaceID.String()
				if sp, err := q.GetSpace(ctx, *r.SpaceID); err == nil {
					data["spaceKind"] = sp.Kind
					if sp.Kind == "shared" {
						data["driveName"] = sp.Name
					}
				}
			}
			raw, _ := json.Marshal(data)
			typ, id := "drive", ""
			if r.ItemID != nil {
				typ, id = "file", r.ItemID.String()
			} else if r.SpaceID != nil {
				typ, id = "shared_drive", r.SpaceID.String()
			}
			events[i] = auditEvent{ID: r.ID, At: r.At, ActorID: r.ActorID, Action: r.Action, ResourceType: typ, ResourceID: id, ResourceName: r.Name, Context: raw}
			ids[i] = r.ID
		}
		if err := a.send(ctx, events); err != nil {
			return sent, err
		}
		if err := q.AuditSent(ctx, ids); err != nil {
			return sent, err
		}
		sent += len(rows)
	}
}

// DeliverAudit sends the outbox every few seconds until ctx ends. While Admin is away the events wait, in order;
// an hour's backlog is reported in the log, never the events themselves.
func (s *Service) DeliverAudit(ctx context.Context, a *AuditSender) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	warned := time.Time{}
	for {
		if _, err := s.SendAudit(ctx, a); err != nil && ctx.Err() == nil {
			if w, e := s.q().AuditWaiting(ctx); e == nil && w.N > 0 && time.Since(w.Oldest) > time.Hour && time.Since(warned) > time.Hour {
				slog.WarnContext(ctx, "audit events are waiting for Admin", "events", w.N, "oldest", w.Oldest, "error", err)
				warned = time.Now()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
