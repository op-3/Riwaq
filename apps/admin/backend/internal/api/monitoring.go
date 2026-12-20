package api

import (
	"net/http"
	agentapi "riwaq/admin/internal/agent"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	"riwaq/common/httpx"
)

// keyed reads the key that makes a request to the Agent safe to repeat.
func keyed(w http.ResponseWriter, r *http.Request) (uuid.UUID, error) {
	var in struct {
		Key uuid.UUID `json:"key"`
	}
	err := httpx.Decode(w, r, &in)
	return in.Key, err
}

func (s *Server) monitoringHealth(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Agent.Health(r.Context(), a)
	return reply(w, ok, v, err)
}

func (s *Server) monitoringHistory(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.History.Health(r.Context(), a)
	return reply(w, ok, v, err)
}

func (s *Server) monitoringMetrics(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.History.Metrics(r.Context(), a, r.URL.Query().Get("range"))
	return reply(w, ok, v, err)
}

func (s *Server) getDomains(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Agent.Domains(r.Context(), a)
	return reply(w, ok, v, err)
}

func (s *Server) changeSite(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in agentapi.SiteInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Agent.ChangeSite(r.Context(), a, in)
	return reply(w, http.StatusAccepted, v, err)
}

func (s *Server) restartService(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	key, err := keyed(w, r)
	if err != nil {
		return err
	}
	v, err := s.Agent.Restart(r.Context(), a, chi.URLParam(r, "name"), key)
	return reply(w, http.StatusAccepted, v, err)
}

func (s *Server) agentStatus(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Agent.Agent(r.Context(), a)
	return reply(w, ok, v, err)
}

func (s *Server) agentOperations(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	v, err := s.Agent.Operations(r.Context(), a, q.Get("kind"), q.Get("before"), limit)
	if err != nil {
		return err
	}
	httpx.JSON(w, ok, map[string]any{"items": v})
	return nil
}

func (s *Server) agentOperation(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Agent.Operation(r.Context(), a, chi.URLParam(r, "id"))
	return reply(w, ok, v, err)
}

func (s *Server) retryOperation(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	key, err := keyed(w, r)
	if err != nil {
		return err
	}
	v, err := s.Agent.Retry(r.Context(), a, chi.URLParam(r, "id"), key)
	return reply(w, http.StatusAccepted, v, err)
}

func (s *Server) listAuthorities(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Agent.Authorities(r.Context(), a)
	return reply(w, ok, v, err)
}

type authorityIn struct {
	PEM string    `json:"pem"`
	Key uuid.UUID `json:"key"`
}

func (s *Server) inspectAuthorities(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in authorityIn
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Agent.Inspect(a, in.PEM)
	if err != nil {
		return err
	}
	httpx.JSON(w, ok, map[string]any{"items": v})
	return nil
}

func (s *Server) addAuthorities(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in authorityIn
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Agent.Trust(r.Context(), a, in.PEM, in.Key)
	return reply(w, http.StatusAccepted, v, err)
}

func (s *Server) removeAuthority(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	key, err := keyed(w, r)
	if err != nil {
		return err
	}
	v, err := s.Agent.Distrust(r.Context(), a, chi.URLParam(r, "fingerprint"), key)
	return reply(w, http.StatusAccepted, v, err)
}
