package api

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"riwaq/admin/internal/authz"
	"riwaq/common/httpx"
)

func (s *Server) listInstalled(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Installed.List(r.Context(), a)
	return reply(w, ok, list{v, int64(len(v))}, err)
}

func (s *Server) getInstalled(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Installed.Get(r.Context(), a, chi.URLParam(r, "app"))
	return reply(w, ok, v, err)
}

func (s *Server) setInstalledState(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in struct {
		State string `json:"state"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Installed.SetState(r.Context(), a, chi.URLParam(r, "app"), in.State)
	return reply(w, ok, v, err)
}

func (s *Server) setGroupAccess(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Allow bool `json:"allow"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Installed.SetGroup(r.Context(), a, chi.URLParam(r, "app"), id, in.Allow)
	return reply(w, ok, v, err)
}

func (s *Server) removeGroupAccess(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := s.Installed.RemoveGroup(r.Context(), a, chi.URLParam(r, "app"), id)
	return reply(w, ok, v, err)
}

func (s *Server) setPersonAccess(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Allow bool       `json:"allow"`
		Until *time.Time `json:"until"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Installed.SetPerson(r.Context(), a, chi.URLParam(r, "app"), id, in.Allow, in.Until)
	return reply(w, ok, v, err)
}

func (s *Server) removePersonAccess(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := s.Installed.RemovePerson(r.Context(), a, chi.URLParam(r, "app"), id)
	return reply(w, ok, v, err)
}
