package api

import (
	"net/http"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/notify"
	"riwaq/common/httpx"
)

func (s *Server) listNotifications(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	q := params(r)
	topic := q.str("topic")
	if err := q.err(); err != nil {
		return err
	}
	v, err := s.Notify.Panel(r.Context(), a, topic)
	return reply(w, ok, v, err)
}

func (s *Server) readNotifications(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	return done(w, s.Notify.MarkRead(r.Context(), a))
}

func (s *Server) getNotifications(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Notify.Settings(r.Context(), a)
	return reply(w, ok, v, err)
}

func (s *Server) putNotifications(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in notify.Settings
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Notify.SaveSettings(r.Context(), a, in)
	return reply(w, ok, v, err)
}

func (s *Server) listDeliveries(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	q := params(r)
	page, size := q.page()
	f := notify.DeliveryFilter{Search: q.str("search"), State: q.str("status"), Days: q.int("days", 7, 90), Page: page, PageSize: size}
	if err := q.err(); err != nil {
		return err
	}
	rows, total, err := s.Notify.Deliveries(r.Context(), a, f)
	return reply(w, ok, list{rows, total}, err)
}

func (s *Server) resendDelivery(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return done(w, s.Notify.Resend(r.Context(), a, id))
}
