// Package api is the Agent's private interface, served on a Unix socket that only Admin can reach.
package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"riwaq/agent/internal/engine"
	"riwaq/agent/internal/host"
	"riwaq/agent/internal/ops"
)

// Docker is what the API reads from the engine.
type Docker interface {
	Services(ctx context.Context) ([]engine.Service, error)
	Logs(ctx context.Context, service string, since time.Time, tail int) ([]engine.LogLine, error)
}

type Server struct {
	Version   string
	Name      string // the installation's Compose project
	Started   time.Time
	Token     string
	Docker    Docker
	Ops       *ops.Manager
	Resources func() host.Resources
	Schedule  *ops.Schedule // nil when the Agent manages no installation directory
	// Installed describes the installed release: its version and the version of each component.
	Installed func() any
}

type problem struct {
	Type      string `json:"type"`
	Title     string `json:"title"`
	Status    int    `json:"status"`
	Code      string `json:"code"`
	Detail    string `json:"detail"`
	Operation string `json:"operation,omitempty"`
}

func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, code, detail, operation string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(problem{"about:blank", http.StatusText(status), status, code, detail, operation})
}

// failWith turns what the operations refuse into an answer. Anything else is the Agent's own trouble: it is
// logged here and the caller learns only that it happened.
func failWith(w http.ResponseWriter, r *http.Request, err error) {
	var busy *ops.Busy
	var refused *ops.Refused
	switch {
	case errors.As(err, &busy):
		fail(w, http.StatusConflict, "busy", "Another operation is changing the installation.", busy.ID)
	case errors.As(err, &refused):
		fail(w, http.StatusUnprocessableEntity, refused.Code, refused.Detail, "")
	case errors.Is(err, ops.ErrUnknownKind):
		fail(w, http.StatusUnprocessableEntity, "unknown_kind", "The Agent has no such operation.", "")
	case errors.Is(err, ops.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "There is no such operation.", "")
	case errors.Is(err, ops.ErrKeyReused):
		fail(w, http.StatusConflict, "key_reused", "This key already belongs to a different request.", "")
	case errors.Is(err, ops.ErrNotFailed):
		fail(w, http.StatusConflict, "not_failed", "Only a failed operation can be retried.", "")
	default:
		slog.ErrorContext(r.Context(), "request failed", "path", r.URL.Path, "error", err)
		fail(w, http.StatusBadGateway, "unavailable", "The Agent could not reach what it needed. Its log has the details.", "")
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		var installed any
		if s.Installed != nil {
			installed = s.Installed()
		}
		write(w, http.StatusOK, map[string]any{"version": s.Version, "name": s.Name, "startedAt": s.Started.UTC(), "running": s.Ops.Current(), "release": installed})
	})
	mux.HandleFunc("GET /v1/services", func(w http.ResponseWriter, r *http.Request) {
		list, err := s.Docker.Services(r.Context())
		if err != nil {
			failWith(w, r, err)
			return
		}
		write(w, http.StatusOK, map[string]any{"services": list, "checkedAt": time.Now().UTC()})
	})
	mux.HandleFunc("GET /v1/resources", func(w http.ResponseWriter, r *http.Request) {
		write(w, http.StatusOK, s.Resources())
	})
	mux.HandleFunc("GET /v1/operations", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit < 1 || limit > 100 {
			limit = 50
		}
		write(w, http.StatusOK, map[string]any{"operations": s.Ops.List(q.Get("kind"), q.Get("before"), limit)})
	})
	mux.HandleFunc("GET /v1/operations/{id}", func(w http.ResponseWriter, r *http.Request) {
		o, err := s.Ops.Get(r.PathValue("id"))
		if err != nil {
			failWith(w, r, err)
			return
		}
		write(w, http.StatusOK, o)
	})
	mux.HandleFunc("POST /v1/operations", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Kind   string            `json:"kind"`
			Params map[string]string `json:"params"`
			Key    string            `json:"key"`
			Actor  ops.Actor         `json:"actor"`
		}
		if !decode(w, r, &in) {
			return
		}
		o, err := s.Ops.Start(r.Context(), in.Kind, in.Params, in.Key, in.Actor, "")
		if err != nil {
			failWith(w, r, err)
			return
		}
		write(w, http.StatusAccepted, o)
	})
	mux.HandleFunc("POST /v1/operations/{id}/retry", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Key   string    `json:"key"`
			Actor ops.Actor `json:"actor"`
		}
		if !decode(w, r, &in) {
			return
		}
		o, err := s.Ops.Retry(r.Context(), r.PathValue("id"), in.Key, in.Actor)
		if err != nil {
			failWith(w, r, err)
			return
		}
		write(w, http.StatusAccepted, o)
	})
	mux.HandleFunc("GET /v1/services/{name}/logs", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		tail, _ := strconv.Atoi(q.Get("tail"))
		var since time.Time
		if v := q.Get("since"); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				fail(w, http.StatusBadRequest, "bad_request", "since must be an RFC 3339 time.", "")
				return
			}
			since = t
		}
		lines, err := s.Docker.Logs(r.Context(), r.PathValue("name"), since, max(tail, 200))
		if errors.Is(err, engine.ErrUnknown) {
			fail(w, http.StatusNotFound, "not_found", "There is no such service in this installation.", "")
			return
		} else if err != nil {
			failWith(w, r, err)
			return
		}
		write(w, http.StatusOK, map[string]any{"lines": lines})
	})
	s.backupRoutes(mux)
	want := sha256.Sum256([]byte(s.Token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// Hashed first, so the comparison takes the same time whatever the length of what was sent.
		given, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		got := sha256.Sum256([]byte(given))
		if !ok || s.Token == "" || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			slog.WarnContext(r.Context(), "a request without the Agent's secret was refused", "path", r.URL.Path)
			fail(w, http.StatusUnauthorized, "unauthorized", "This request does not carry the Agent's secret.", "")
			return
		}
		if _, pattern := mux.Handler(r); pattern == "" {
			fail(w, http.StatusNotFound, "not_found", "The Agent has no such address.", "")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func decode(w http.ResponseWriter, r *http.Request, into any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil {
		fail(w, http.StatusBadRequest, "bad_request", "The request is not the JSON the Agent expects.", "")
		return false
	}
	return true
}
