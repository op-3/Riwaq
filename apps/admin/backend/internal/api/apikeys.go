package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"riwaq/admin/internal/apikeys"
	"riwaq/admin/internal/authz"
	"riwaq/common/httpx"
)

type keyCtx struct{}

// keyOrSession lets a program in with an API key, and everyone else with their session.
// A request that sends a key is judged as a key only: a session cookie beside it is ignored.
func (s *Server) keyOrSession(next http.Handler) http.Handler {
	person := s.Sessions.Require(next)
	return httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		header := r.Header.Get("Authorization")
		if header == "" {
			person.ServeHTTP(w, r)
			return nil
		}
		token, found := strings.CutPrefix(header, "Bearer ")
		if !found || s.APIKeys == nil {
			return apikeys.ErrBadKey
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			return apikeys.ErrReadOnly
		}
		ctx, ip := r.Context(), s.clientIP(r)
		a, err := s.APIKeys.Actor(ctx, token, authz.Actor{IP: ip})
		if err != nil {
			if err == apikeys.ErrBadKey {
				slog.WarnContext(ctx, "an API key was refused", "ip", ip.String())
			}
			return err
		}
		nets, err := s.Security.Trusted(ctx)
		if err != nil {
			return err
		}
		for _, n := range nets {
			a.Trusted = a.Trusted || n.Contains(ip)
		}
		if !a.Trusted {
			slog.WarnContext(ctx, "an API key was used outside the trusted networks", "ip", ip.String(), "key", a.ID.String())
			return authz.ErrNetwork
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, keyCtx{}, a)))
		return nil
	})
}

// asPerson is for what belongs to a signed-in person: their own profile, their notifications, and the keys themselves.
func (s *Server) asPerson(h handler) http.HandlerFunc {
	return s.as(func(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
		if a.Key {
			return apikeys.ErrPerson
		}
		return h(w, r, a)
	})
}

func (s *Server) listAPIKeys(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.APIKeys.State(r.Context(), a)
	return reply(w, ok, v, err)
}

func (s *Server) putAPIAccess(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	return done(w, s.APIKeys.SetEnabled(r.Context(), a, in.Enabled))
}

func (s *Server) createAPIKey(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in apikeys.Input
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.APIKeys.Create(r.Context(), a, in)
	w.Header().Set("Cache-Control", "no-store")
	return reply(w, created, v, err)
}

func (s *Server) revokeAPIKey(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return done(w, s.APIKeys.Revoke(r.Context(), a, id))
}
