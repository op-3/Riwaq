package api

import (
	"net/http"

	"riwaq/admin/internal/authz"
	"riwaq/common/httpx"
)

func (s *Server) getOverview(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Overview.Get(r.Context(), a)
	return reply(w, ok, v, err)
}

func (s *Server) getReview(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Directory.Review(r.Context(), a)
	return reply(w, ok, v, err)
}

func (s *Server) startReview(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in struct {
		Due string `json:"due"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Directory.StartReview(r.Context(), a, in.Due)
	return reply(w, http.StatusCreated, v, err)
}

func (s *Server) decideReview(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	review, err := pathID(r, "id")
	if err != nil {
		return err
	}
	assignment, err := pathID(r, "assignment")
	if err != nil {
		return err
	}
	var in struct {
		Decision *string `json:"decision"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := s.Directory.Decide(r.Context(), a, review, assignment, in.Decision); err != nil {
		return err
	}
	return s.getReview(w, r, a)
}

func (s *Server) finishReview(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	review, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := s.Directory.FinishReview(r.Context(), a, review)
	return reply(w, ok, v, err)
}
