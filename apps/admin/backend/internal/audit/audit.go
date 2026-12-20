// Package audit records who changed what. Records are written in the same transaction as the
// change, so neither can exist without the other.
package audit

import (
	"context"
	"encoding/json"
	"net/netip"

	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
)

type Event struct {
	Action                     string // such as "user.suspend"
	Type, ResourceID, Resource string
	Outcome                    string // empty means "ok"
	Before, After              any
	Context                    map[string]any
}

// Write records e. Without an actor, Riwaq itself made the change.
func Write(ctx context.Context, q *db.Queries, a *authz.Actor, e Event) error {
	marshal := func(v any) []byte {
		if v == nil {
			return nil
		}
		b, _ := json.Marshal(v)
		return b
	}
	if e.Outcome == "" {
		e.Outcome = "ok"
	}
	if e.Context == nil {
		e.Context = map[string]any{}
	}
	var ip *netip.Addr
	var id *uuid.UUID
	name := "Riwaq"
	if a != nil {
		id, name = &a.ID, a.Name
		if a.IP.IsValid() {
			ip = &a.IP
		}
	}
	return q.InsertAudit(ctx, db.InsertAuditParams{App: "admin", ActorID: id, ActorName: name, Action: e.Action, ResourceType: e.Type,
		ResourceID: e.ResourceID, ResourceName: e.Resource, Outcome: e.Outcome, Ip: ip, RequestID: httpx.RequestID(ctx),
		Before: marshal(e.Before), After: marshal(e.After), Context: marshal(e.Context)})
}
