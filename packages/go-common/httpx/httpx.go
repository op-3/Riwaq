// Package httpx holds the HTTP conventions shared by every Riwaq service.
package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Error is a failure that is safe to show to the client.
type Error struct {
	Status int               `json:"status"`
	Title  string            `json:"title"`
	Code   string            `json:"code"`
	Detail string            `json:"detail,omitempty"`
	Fields map[string]string `json:"fields,omitempty"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Detail }

func E(status int, code, detail string) *Error {
	return &Error{Status: status, Title: http.StatusText(status), Code: code, Detail: detail}
}

// Invalid reports bad input per field. Values are machine readable codes that the UI translates.
func Invalid(fields map[string]string) *Error {
	e := E(http.StatusUnprocessableEntity, "invalid", "Some fields need attention.")
	e.Fields = fields
	return e
}

var (
	ErrUnauthenticated = E(http.StatusUnauthorized, "signed_out", "Sign in to continue.")
	ErrForbidden       = E(http.StatusForbidden, "forbidden", "You don't have permission to do this.")
	ErrNotFound        = E(http.StatusNotFound, "not_found", "Not found.")
)

type ctxKey int

const requestIDKey ctxKey = iota

func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey).(string)
	return id
}

func JSON(w http.ResponseWriter, status int, v any) {
	if v == nil {
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Fail writes a problem body. Unknown errors are logged in full and shown as a plain 500.
func Fail(w http.ResponseWriter, r *http.Request, err error) {
	var e *Error
	if !errors.As(err, &e) {
		var tooBig *http.MaxBytesError
		switch {
		case errors.As(err, &tooBig):
			e = E(http.StatusRequestEntityTooLarge, "too_large", "The request is too large.")
		case errors.Is(err, context.Canceled):
			return // The client has gone.
		case unavailable(err):
			// A database or service restarting is a moment, not a fault: the client may try again.
			slog.WarnContext(r.Context(), "a dependency is not answering", "error", err, "method", r.Method, "path", r.URL.Path)
			w.Header().Set("Retry-After", "2")
			e = E(http.StatusServiceUnavailable, "unavailable", "A service Riwaq depends on is not answering. Try again in a moment.")
		default:
			slog.ErrorContext(r.Context(), "request failed", "error", err, "method", r.Method, "path", r.URL.Path)
			e = E(http.StatusInternalServerError, "internal", "Something went wrong on our side.")
		}
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(e.Status)
	_ = json.NewEncoder(w).Encode(struct {
		*Error
		RequestID string `json:"requestId,omitempty"`
	}{e, RequestID(r.Context())})
}

// unavailable tells a dependency that is down or restarting from a fault in a request: a refused or broken
// connection, or PostgreSQL saying that it is shutting down, starting or can't be connected to (SQLSTATE classes
// 08 and 57P). It looks at the error's SQLSTATE without depending on a database driver.
func unavailable(err error) bool {
	var state interface{ SQLState() string }
	if errors.As(err, &state) {
		s := state.SQLState()
		return strings.HasPrefix(s, "08") || strings.HasPrefix(s, "57P")
	}
	var op *net.OpError
	return errors.As(err, &op) || errors.Is(err, io.ErrUnexpectedEOF)
}

// Handler lets handlers return an error instead of writing it.
func Handler(f func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := f(w, r); err != nil {
			Fail(w, r, err)
		}
	}
}

// Decode reads one JSON object and rejects unknown fields, so typos do not pass silently.
func Decode(w http.ResponseWriter, r *http.Request, into any) error {
	if t, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); t != "application/json" {
		return E(http.StatusUnsupportedMediaType, "not_json", "Send JSON.")
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return err
		}
		return E(http.StatusBadRequest, "bad_json", "The request body could not be read.")
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return E(http.StatusBadRequest, "bad_json", "Send one JSON object.")
	}
	return nil
}

// Base adds the request ID, panic recovery, the access log and safe default headers.
func Base(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-Id")
		if _, err := uuid.Parse(id); err != nil {
			id = uuid.Must(uuid.NewV7()).String()
		}
		r = r.WithContext(context.WithValue(r.Context(), requestIDKey, id))
		h := w.Header()
		h.Set("X-Request-Id", id)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		rec := &recorder{ResponseWriter: w}
		start := time.Now()
		defer func() {
			if p := recover(); p != nil {
				if p == http.ErrAbortHandler {
					panic(p)
				}
				slog.ErrorContext(r.Context(), "panic", "value", fmt.Sprint(p), "stack", string(debug.Stack()))
				if rec.status == 0 {
					Fail(rec, r, E(http.StatusInternalServerError, "internal", "Something went wrong on our side."))
				}
			}
			level := slog.LevelInfo
			if rec.status >= 500 {
				level = slog.LevelError
			} else if strings.HasPrefix(r.URL.Path, "/healthz") || strings.HasPrefix(r.URL.Path, "/readyz") {
				level = slog.LevelDebug
			}
			// The query string is left out, it can carry codes and search terms.
			slog.Log(r.Context(), level, "request", "method", r.Method, "path", r.URL.Path, "status", rec.status,
				"bytes", rec.bytes, "ms", time.Since(start).Milliseconds())
		}()
		next.ServeHTTP(rec, r)
	})
}

type recorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *recorder) WriteHeader(s int) {
	if r.status == 0 {
		r.status = s
	}
	r.ResponseWriter.WriteHeader(s)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// SameOrigin is the CSRF defence. Changing requests must come from our own origin and carry a
// header that a cross-site form cannot add.
func SameOrigin(publicURL string) func(http.Handler) http.Handler {
	u, err := url.Parse(publicURL)
	if err != nil || u.Host == "" {
		panic("httpx: bad public URL")
	}
	origin := u.Scheme + "://" + u.Host
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
			default:
				if r.Header.Get("Origin") != origin || r.Header.Get("X-Riwaq-Request") == "" {
					Fail(w, r, E(http.StatusForbidden, "cross_site", "This request did not come from Riwaq."))
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Serve runs until ctx ends, then lets open requests finish.
func Serve(ctx context.Context, addr string, h http.Handler) error {
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 32 << 10}
	done := make(chan error, 1)
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		done <- srv.Shutdown(c)
	}()
	slog.Info("listening", "addr", addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return <-done
}
