package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/meetadmin"
	"riwaq/common/httpx"
)

// meetRoutes are Riwaq Meet's pages: what Meet itself answers, and supervised viewing, which is decided here.
func (s *Server) meetRoutes(r chi.Router) {
	m := s.Meet
	if m == nil {
		m = &meetadmin.Service{Pool: s.Pool} // not installed: every request says so
	}
	for _, rt := range meetadmin.Routes {
		r.Method(rt.Method, "/meet"+rt.Path, s.as(m.Serve(rt)))
	}
	r.Get("/meet/reports/export", s.as(m.Export))
	r.Get("/meet/supervision", s.asPerson(func(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
		v, err := m.Supervision(r.Context(), a)
		return reply(w, ok, v, err)
	}))
	r.Put("/meet/supervision", s.asPerson(func(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
		var in meetadmin.WatchSettings
		if err := httpx.Decode(w, r, &in); err != nil {
			return err
		}
		return done(w, m.SaveSupervision(r.Context(), a, in))
	}))
	r.Get("/meet/watches", s.asPerson(func(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
		v, err := m.Watches(r.Context(), a)
		return reply(w, ok, v, err)
	}))
	r.Post("/meet/live/{id}/watches", s.asPerson(func(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		var in struct {
			Reason string `json:"reason"`
		}
		if err := httpx.Decode(w, r, &in); err != nil {
			return err
		}
		v, err := m.Ask(r.Context(), a, id, in.Reason)
		return reply(w, http.StatusCreated, v, err)
	}))
	r.Post("/meet/watches/{id}/decision", s.asPerson(func(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		var in struct {
			Approve bool   `json:"approve"`
			Why     string `json:"why"`
		}
		if err := httpx.Decode(w, r, &in); err != nil {
			return err
		}
		v, err := m.Decide(r.Context(), a, id, in.Approve, in.Why)
		return reply(w, ok, v, err)
	}))
	r.Post("/meet/watches/{id}/start", s.asPerson(func(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		page, err := m.Start(r.Context(), a, id)
		w.Header().Set("Cache-Control", "no-store")
		return reply(w, ok, map[string]string{"url": page}, err)
	}))
	r.Post("/meet/watches/{id}/stop", s.asPerson(func(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		return done(w, m.Stop(r.Context(), a, id))
	}))
}
