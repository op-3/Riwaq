package api

import (
	"net/http"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/connected"
	"riwaq/common/httpx"
)

func (s *Server) listConnected(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Connected.List(r.Context(), a)
	return reply(w, ok, list{v, int64(len(v))}, err)
}

func (s *Server) getConnected(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := s.Connected.Get(r.Context(), a, id)
	return reply(w, ok, v, err)
}

func (s *Server) readConnected(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in struct {
		File string `json:"file"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Connected.ReadMetadata(r.Context(), a, in.File)
	return reply(w, ok, v, err)
}

func (s *Server) createConnected(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in connected.Input
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Connected.Create(r.Context(), a, in)
	return reply(w, http.StatusCreated, v, err)
}

func (s *Server) updateConnected(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in connected.Input
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Connected.Update(r.Context(), a, id, in)
	return reply(w, ok, v, err)
}

func (s *Server) replaceConnectedSecret(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := s.Connected.ReplaceSecret(r.Context(), a, id)
	return reply(w, ok, v, err)
}

func (s *Server) deleteConnected(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return done(w, s.Connected.Delete(r.Context(), a, id))
}
