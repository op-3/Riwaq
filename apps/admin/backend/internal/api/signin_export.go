package api

import (
	"context"
	"encoding/csv"
	"net/http"
	"strings"
	"time"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/signin"
	"riwaq/common/httpx"
)

// exportSignIns sends the sign-in history that the filters match as a file. Taking it out is recorded.
func (s *Server) exportSignIns(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	q := params(r)
	f := signin.Filter{Search: q.str("search"), Result: q.str("result"), UserID: q.id("userId"), Days: q.int("days", 1, 90), Page: 1, PageSize: 500}
	if err := q.err(); err != nil {
		return err
	}
	ctx := r.Context()
	rows, total, err := s.SignIn.History(ctx, a, f) // also decides who may
	if err != nil {
		return err
	}
	if total > exportMost {
		return httpx.E(http.StatusUnprocessableEntity, "too_many", "More than 50,000 records match. Choose a shorter time or more filters.")
	}
	filters := map[string]any{"records": total}
	for k, v := range r.URL.Query() {
		if len(v) > 0 && v[0] != "" {
			filters[k] = v[0]
		}
	}
	if err := audit.Write(context.WithoutCancel(ctx), s.q, a, audit.Event{Action: "signin.export", Type: "signin", Context: filters}); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="riwaq-sign-ins-`+time.Now().UTC().Format("2006-01-02")+`.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Write([]byte("\xEF\xBB\xBF")) // so spreadsheets read Arabic names correctly
	out := csv.NewWriter(w)
	out.Write([]string{"time", "person", "email", "person_id", "result", "app", "ip", "browser", "system"})
	seen := map[string]bool{} // new sign-ins arrive while the pages are read, and push records onto the next page
	for {
		for _, v := range rows {
			if seen[v.ID] {
				continue
			}
			seen[v.ID] = true
			rec := []string{v.At.UTC().Format(time.RFC3339), "", "", "", v.Result, v.App, v.IP, "", ""}
			if v.Person != nil {
				rec[1], rec[2], rec[3] = cell(strings.TrimSpace(v.Person.FirstName+" "+v.Person.LastName)), cell(v.Person.Email), v.Person.ID.String()
			}
			if v.Device != nil {
				rec[7], rec[8] = cell(v.Device.Browser), cell(v.Device.System)
			}
			if err := out.Write(rec); err != nil {
				return err // the headers are out; the broken file ends here and the error is logged
			}
		}
		if len(rows) < f.PageSize || len(seen) >= exportMost {
			break
		}
		f.Page++
		if rows, _, err = s.SignIn.History(ctx, a, f); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}
