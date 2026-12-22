package meetadmin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
)

// Route is one thing administrators do in Meet: who may, and how the audit log calls it.
type Route struct {
	Method string
	Path   string // under /meet in Admin
	To     string // under /internal/v1 in Meet; the same path when empty
	Action authz.Action
	Audit  string // empty for reading
	Before string // read first, so that the audit log has what it was; for settings
	Query  []string
}

// Routes is everything Admin asks of Meet on an administrator's behalf, except watching (watch.go).
var Routes = []Route{
	{Method: "GET", Path: "/overview", Action: authz.View},
	{Method: "GET", Path: "/settings", Action: authz.View},
	{Method: "PUT", Path: "/settings/policy", Action: authz.Change, Audit: "meet.policy", Before: "/settings"},
	{Method: "PUT", Path: "/settings/media", Action: authz.Change, Audit: "meet.media", Before: "/settings"},
	{Method: "GET", Path: "/servers", Action: authz.View},
	{Method: "POST", Path: "/servers", Action: authz.Create, Audit: "meet.server.add"},
	{Method: "PUT", Path: "/servers/{id}", Action: authz.Change, Audit: "meet.server.change"},
	{Method: "PUT", Path: "/servers/{id}/state", Action: authz.Change, Audit: "meet.server.state"},
	{Method: "POST", Path: "/servers/{id}/test", Action: authz.Change, Audit: "meet.server.test"},
	{Method: "DELETE", Path: "/servers/{id}", Action: authz.Delete, Audit: "meet.server.remove"},
	{Method: "GET", Path: "/servers/{id}/activity", Action: authz.View},
	{Method: "GET", Path: "/balancing", Action: authz.View},
	{Method: "PUT", Path: "/balancing", Action: authz.Change, Audit: "meet.balancing", Before: "/balancing"},
	{Method: "POST", Path: "/groups", Action: authz.Create, Audit: "meet.group.add"},
	{Method: "PUT", Path: "/groups/{id}", Action: authz.Change, Audit: "meet.group.change"},
	{Method: "DELETE", Path: "/groups/{id}", Action: authz.Delete, Audit: "meet.group.remove"},
	{Method: "GET", Path: "/relays", Action: authz.View},
	{Method: "POST", Path: "/relays", Action: authz.Create, Audit: "meet.relay.add"},
	{Method: "PUT", Path: "/relays/{id}", Action: authz.Change, Audit: "meet.relay.change"},
	{Method: "POST", Path: "/relays/{id}/test", Action: authz.Change, Audit: "meet.relay.test"},
	{Method: "DELETE", Path: "/relays/{id}", Action: authz.Delete, Audit: "meet.relay.remove"},
	{Method: "GET", Path: "/live", Action: authz.View},
	{Method: "GET", Path: "/live/{id}", Action: authz.View},
	{Method: "POST", Path: "/live/{id}/end", Action: authz.Change, Audit: "meet.end"},
	{Method: "GET", Path: "/recordings", Action: authz.View},
	{Method: "POST", Path: "/recordings/retry", Action: authz.Change, Audit: "meet.recording.retry"},
	{Method: "POST", Path: "/recordings/{id}/retry", Action: authz.Change, Audit: "meet.recording.retry"},
	{Method: "POST", Path: "/recordings/{id}/delete", Action: authz.Delete, Audit: "meet.recording.delete"},
	{Method: "GET", Path: "/reports", Action: authz.View, Query: []string{"from", "until", "department"}},
	{Method: "GET", Path: "/captions", Action: authz.View},
	{Method: "PUT", Path: "/captions/settings", Action: authz.Change, Audit: "meet.captions", Before: "/captions"},
	{Method: "POST", Path: "/captions/models/{id}", Action: authz.Create, Audit: "meet.captions.model.add"},
	{Method: "DELETE", Path: "/captions/models/{id}", Action: authz.Delete, Audit: "meet.captions.model.remove"},
}

// Service is Admin's Meet pages.
type Service struct {
	Pool *pgxpool.Pool
	Meet *Client
	// PublicURL is Admin's own address, for links in email.
	PublicURL string
}

// may asks for a Meet permission that covers the organization: Meet has no part of its own per department.
func may(a *authz.Actor, action authz.Action) error {
	r, err := a.Can("meet", action)
	if err == nil && !r.All {
		return httpx.ErrForbidden
	}
	return err
}

// Serve handles one of Routes.
func (s *Service) Serve(rt Route) func(http.ResponseWriter, *http.Request, *authz.Actor) error {
	return func(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
		if err := may(a, rt.Action); err != nil {
			return err
		}
		id := chi.URLParam(r, "id")
		path := strings.ReplaceAll(rt.Path, "{id}", url.PathEscape(id))
		if rt.To != "" {
			path = rt.To
		}
		q := url.Values{}
		for _, k := range rt.Query {
			if v := r.URL.Query().Get(k); v != "" {
				q.Set(k, v)
			}
		}
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
		var body json.RawMessage
		if (rt.Method == http.MethodPost || rt.Method == http.MethodPut) && r.ContentLength != 0 {
			if err := httpx.Decode(w, r, &body); err != nil {
				return err
			}
		}
		var before json.RawMessage
		if rt.Before != "" {
			var err error
			if before, err = s.Meet.Call(r.Context(), a, http.MethodGet, rt.Before, nil); err != nil {
				return err
			}
		}
		out, err := s.Meet.Call(r.Context(), a, rt.Method, path, body)
		if err != nil {
			return err
		}
		if rt.Audit != "" {
			// Meet has done it: the record is written even if the page has gone.
			if err := s.record(context.WithoutCancel(r.Context()), a, rt, id, before, body, out); err != nil {
				return err
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		if len(out) == 0 {
			w.WriteHeader(http.StatusNoContent)
			return nil
		}
		httpx.JSON(w, http.StatusOK, out)
		return nil
	}
}

func (s *Service) record(ctx context.Context, a *authz.Actor, rt Route, id string, before, after, out json.RawMessage) error {
	e := audit.Event{Action: rt.Audit, Type: "meet", ResourceID: id, Resource: name(after)}
	if v := clean(before); v != nil {
		// Of all the settings, only the part that changed.
		if m, ok := v.(map[string]any); ok && rt.Before == "/settings" {
			v = m[strings.TrimPrefix(rt.Path, "/settings/")]
		}
		e.Before = v
	}
	if v := clean(after); v != nil {
		e.After = v
	}
	if strings.HasSuffix(rt.Audit, ".test") {
		e.Context = map[string]any{"result": clean(out)}
	}
	return audit.Write(ctx, db.New(s.Pool), a, e)
}

func name(b json.RawMessage) string {
	var v struct{ Name string }
	_ = json.Unmarshal(b, &v)
	return v.Name
}

// clean reads a body for the audit log without what must never be in it.
func clean(b json.RawMessage) any {
	var v any
	if len(b) == 0 || json.Unmarshal(b, &v) != nil {
		return nil
	}
	return strip(v)
}

func strip(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, y := range x {
			if l := strings.ToLower(k); strings.Contains(l, "secret") || strings.Contains(l, "password") || strings.Contains(l, "token") {
				if s, ok := y.(string); ok && s != "" {
					x[k] = "changed"
				}
				continue
			}
			x[k] = strip(y)
		}
	case []any:
		for i := range x {
			x[i] = strip(x[i])
		}
	}
	return v
}
