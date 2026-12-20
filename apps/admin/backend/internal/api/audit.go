package api

import (
	"context"
	"encoding/csv"
	"net/http"
	"strings"
	"time"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
)

// The most records one export holds. A larger request is refused, so a file is never silently cut short.
const exportMost = 50000

// cell keeps a spreadsheet from running a value as a formula.
func cell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}

func (s *Server) exportAudit(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	reach, err := a.Can("audit", authz.View)
	if err != nil {
		return err
	}
	q := params(r)
	p := auditFilter(q, reach)
	if err := q.err(); err != nil {
		return err
	}
	ctx := r.Context()
	n, err := s.q.CountAudit(ctx, db.CountAuditParams{Actions: p.Actions, AllDepartments: p.AllDepartments, Departments: p.Departments, ActorID: p.ActorID, Action: p.Action, Outcome: p.Outcome,
		ResourceType: p.ResourceType, ResourceID: p.ResourceID, Search: p.Search, Since: p.Since, Until: p.Until, App: p.App, Most: exportMost + 1})
	if err != nil {
		return err
	}
	if n > exportMost {
		return httpx.E(http.StatusUnprocessableEntity, "too_many", "More than 50,000 records match. Choose a shorter time or more filters.")
	}
	// Taking the record out is itself recorded, before the first byte leaves.
	filters := map[string]any{"records": n}
	for k, v := range r.URL.Query() {
		if len(v) > 0 && v[0] != "" && k != "cursor" && k != "pageSize" {
			filters[k] = v[0]
		}
	}
	if err := audit.Write(context.WithoutCancel(ctx), s.q, a, audit.Event{Action: "audit.export", Type: "audit", Context: filters}); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="riwaq-audit-`+time.Now().UTC().Format("2006-01-02")+`.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Write([]byte("\xEF\xBB\xBF")) // so spreadsheets read Arabic names correctly
	out := csv.NewWriter(w)
	out.Write([]string{"time", "actor", "actor_id", "action", "resource_type", "resource_id", "resource", "outcome", "ip", "request_id", "before", "after", "context"})
	p.PageSize = 500
	for {
		rows, err := s.q.ListAudit(ctx, p)
		if err != nil {
			return err // the headers are out; the broken file ends here and the error is logged
		}
		for _, e := range rows {
			actor, ip := "", ""
			if e.ActorID != nil {
				actor = e.ActorID.String()
			}
			if e.Ip != nil {
				ip = e.Ip.String()
			}
			out.Write([]string{e.At.UTC().Format(time.RFC3339), cell(e.ActorName), actor, e.Action, e.ResourceType, cell(e.ResourceID), cell(e.ResourceName), e.Outcome, ip, e.RequestID,
				string(e.Before), string(e.After), string(e.Context)})
		}
		out.Flush()
		if len(rows) < int(p.PageSize) || out.Error() != nil {
			return out.Error()
		}
		last := rows[len(rows)-1]
		p.BeforeAt, p.BeforeID = &last.At, &last.ID
	}
}

func (s *Server) getAuditKeep(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	k, err := audit.GetKeep(r.Context(), s.q, a)
	return reply(w, ok, k, err)
}

func (s *Server) putAuditKeep(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in audit.Keep
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := audit.SetKeep(r.Context(), s.Pool, a, in); err != nil {
		return err
	}
	return s.getAuditKeep(w, r, a)
}
