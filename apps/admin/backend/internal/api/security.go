package api

import (
	"net/http"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/security"
	"riwaq/common/httpx"
)

// notBlocked turns away a blocked address before it reaches sign-in or the API.
func (s *Server) notBlocked(next http.Handler) http.Handler {
	return httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if blocked, err := s.Security.Blocked(r.Context(), s.clientIP(r)); err != nil {
			return err
		} else if blocked {
			return security.ErrBlocked
		}
		next.ServeHTTP(w, r)
		return nil
	})
}

func (s *Server) securityOverview(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Security.Overview(r.Context(), a)
	return reply(w, ok, v, err)
}

func (s *Server) listAlerts(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	rows, err := s.Security.Alerts(r.Context(), a, r.URL.Query().Get("closed") == "true")
	return reply(w, ok, list{rows, int64(len(rows))}, err)
}

func (s *Server) getAlert(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := s.Security.Alert(r.Context(), a, id)
	return reply(w, ok, v, err)
}

func (s *Server) closeAlert(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return reply(w, http.StatusNoContent, nil, s.Security.Close(r.Context(), a, id))
}

func (s *Server) listNetworks(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Security.List(r.Context(), a)
	return reply(w, ok, v, err)
}

func (s *Server) addNetwork(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in security.NetworkInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	return reply(w, http.StatusNoContent, nil, s.Security.Add(r.Context(), a, in))
}

func (s *Server) putNetwork(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	return reply(w, http.StatusNoContent, nil, s.Security.SetEnabled(r.Context(), a, id, in.Enabled))
}

func (s *Server) deleteNetwork(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return reply(w, http.StatusNoContent, nil, s.Security.Remove(r.Context(), a, id))
}
