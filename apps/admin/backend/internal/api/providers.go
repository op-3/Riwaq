package api

import (
	"net/http"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/providers"
	"riwaq/common/httpx"
)

func (s *Server) listProviders(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Providers.List(r.Context(), a)
	return reply(w, ok, list{v, int64(len(v))}, err)
}

func (s *Server) getProvider(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := s.Providers.Get(r.Context(), a, id)
	return reply(w, ok, v, err)
}

func (s *Server) readProvider(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in struct {
		Kind string `json:"kind"`
		From string `json:"from"`
		File string `json:"file"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Providers.Read(r.Context(), a, in.Kind, in.From, in.File)
	return reply(w, ok, v, err)
}

func (s *Server) createProvider(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in providers.Input
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Providers.Create(r.Context(), a, in)
	return reply(w, http.StatusCreated, v, err)
}

func (s *Server) updateProvider(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in providers.Input
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Providers.Update(r.Context(), a, id, in)
	return reply(w, ok, v, err)
}

func (s *Server) deleteProvider(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return done(w, s.Providers.Delete(r.Context(), a, id))
}

func (s *Server) unlink(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	provider, err := pathID(r, "provider")
	if err != nil {
		return err
	}
	return done(w, s.SignIn.Unlink(r.Context(), a, id, provider))
}
