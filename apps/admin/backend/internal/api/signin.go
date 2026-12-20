package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/people"
	"riwaq/admin/internal/signin"
	"riwaq/common/httpx"
	"riwaq/common/session"
)

func (s *Server) signInOverview(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.SignIn.Overview(r.Context(), a)
	return reply(w, ok, v, err)
}

func (s *Server) getSignIn(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.SignIn.Settings(r.Context(), a)
	return reply(w, ok, v, err)
}

func (s *Server) putSignIn(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in signin.Settings
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.SignIn.Save(r.Context(), a, in)
	return reply(w, ok, v, err)
}

func (s *Server) signInHistory(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	q := params(r)
	page, size := q.page()
	f := signin.Filter{Search: q.str("search"), Result: q.str("result"), UserID: q.id("userId"), Days: q.int("days", 1, 90), Page: page, PageSize: size}
	if err := q.err(); err != nil {
		return err
	}
	rows, total, err := s.SignIn.History(r.Context(), a, f)
	return reply(w, ok, list{rows, total}, err)
}

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	q := params(r)
	page, size := q.page()
	f := signin.SessionFilter{Search: q.str("search"), App: q.str("app"), Kind: q.str("device"), Page: page, PageSize: size}
	if err := q.err(); err != nil {
		return err
	}
	rows, total, err := s.SignIn.Sessions(r.Context(), a, sid(r), f)
	return reply(w, ok, list{rows, total}, err)
}

func (s *Server) endSession(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	return done(w, s.SignIn.EndSession(r.Context(), a, chi.URLParam(r, "id")))
}

func (s *Server) endAllSessions(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	n, err := s.SignIn.EndAll(r.Context(), a)
	return reply(w, ok, map[string]int{"people": n}, err)
}

func (s *Server) personSignIn(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := s.SignIn.Person(r.Context(), a, id)
	return reply(w, ok, v, err)
}

func (s *Server) personSessions(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := s.SignIn.PersonSessions(r.Context(), a, id, sid(r))
	return reply(w, ok, list{v, int64(len(v))}, err)
}

func (s *Server) endPersonSessions(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return done(w, s.SignIn.EndPersonSessions(r.Context(), a, id))
}

func (s *Server) unlock(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return done(w, s.SignIn.Unlock(r.Context(), a, id))
}

func (s *Server) resetPassword(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		How string `json:"how"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	return done(w, s.SignIn.ResetPassword(r.Context(), a, id, in.How))
}

func (s *Server) askTwoStep(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Method string `json:"method"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	return done(w, s.SignIn.AskFor(r.Context(), a, id, in.Method))
}

func (s *Server) removeTwoStep(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return done(w, s.SignIn.RemoveMethod(r.Context(), a, id, chi.URLParam(r, "method")))
}

// The comparison of Riwaq's records with Keycloak's accounts.
func (s *Server) getReconciliation(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	last, err := s.People.LastReconciliation(r.Context(), a)
	return reply(w, ok, struct {
		Last *people.Reconciliation `json:"last"` // null before the first comparison
	}{last}, err)
}

func (s *Server) reconcileNow(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.People.ReconcileNow(r.Context(), a, s.Identity)
	return reply(w, ok, v, err)
}

func (s *Server) closeUnknown(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.People.CloseUnknown(r.Context(), a, s.Identity, chi.URLParam(r, "account"), chi.URLParam(r, "verb"))
	return reply(w, ok, v, err)
}

// sid is the caller's own session, which an API key does not have.
func sid(r *http.Request) string {
	if ses := session.From(r.Context()); ses != nil {
		return ses.SID
	}
	return ""
}
