package api

import (
	"net/http"

	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/federation"
	"riwaq/common/httpx"
)

func (s *Server) listDirectories(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Federation.List(r.Context(), a)
	return reply(w, ok, list{v, int64(len(v))}, err)
}

func (s *Server) getDirectory(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := s.Federation.Get(r.Context(), a, id)
	return reply(w, ok, v, err)
}

func (s *Server) createDirectory(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in federation.Input
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Federation.Create(r.Context(), a, in)
	return reply(w, http.StatusCreated, v, err)
}

func (s *Server) updateDirectory(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in federation.Input
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Federation.Update(r.Context(), a, id, in)
	return reply(w, ok, v, err)
}

func (s *Server) deleteDirectory(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return done(w, s.Federation.Delete(r.Context(), a, id))
}

func (s *Server) syncDirectory(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		SuspendMissing bool `json:"suspendMissing"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	return done(w, s.Federation.Sync(r.Context(), a, id, in.SuspendMissing))
}

func (s *Server) testDirectory(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in struct {
		ID *uuid.UUID `json:"id"`
		federation.Input
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	return done(w, s.Federation.Test(r.Context(), a, in.ID, in.Input))
}
