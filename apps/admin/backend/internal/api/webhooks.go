package api

import (
	"net/http"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/webhooks"
	"riwaq/common/httpx"
)

func (s *Server) listWebhooks(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Webhooks.List(r.Context(), a)
	if err != nil {
		return err
	}
	httpx.JSON(w, ok, map[string]any{"items": v, "total": len(v), "events": webhooks.Events})
	return nil
}

func (s *Server) getWebhook(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := s.Webhooks.Get(r.Context(), a, id)
	return reply(w, ok, v, err)
}

func (s *Server) createWebhook(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in webhooks.Input
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Webhooks.Create(r.Context(), a, in)
	w.Header().Set("Cache-Control", "no-store")
	return reply(w, created, v, err)
}

func (s *Server) putWebhook(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in webhooks.Input
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	return done(w, s.Webhooks.Update(r.Context(), a, id, in))
}

func (s *Server) deleteWebhook(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return done(w, s.Webhooks.Delete(r.Context(), a, id))
}

func (s *Server) testWebhook(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return done(w, s.Webhooks.Test(r.Context(), a, id))
}

// The secret is read with POST, so that it is never a link, never cached, and never within reach of an API key.
func (s *Server) webhookSecret(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	secret, err := s.Webhooks.Secret(r.Context(), a, id)
	w.Header().Set("Cache-Control", "no-store")
	return reply(w, ok, map[string]string{"secret": secret}, err)
}

func (s *Server) newWebhookSecret(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	secret, err := s.Webhooks.NewSecret(r.Context(), a, id)
	w.Header().Set("Cache-Control", "no-store")
	return reply(w, ok, map[string]string{"secret": secret}, err)
}
