// Package api is Portal's server: sign-in, the person's own details, and the apps they may open. Every answer is
// decided from Portal's copy of Admin's directory, on every request; nothing is decided by the page.
package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"riwaq/common/directory"
	"riwaq/common/httpx"
	"riwaq/common/obs"
	"riwaq/common/session"
)

// App is Portal's own ID in the directory. It is a core service: everyone who may sign in may open it.
const App = "portal"

type Server struct {
	Sessions  *session.Manager
	Directory *directory.Reader
	PublicURL string
	// Health names, for each product, the readiness address on the private network that tells whether it answers.
	// A product without one is not checked, and is never shown as not responding.
	Health map[string]string
	Ready  func(context.Context) error
	// Static serves the pages. Without it (development, where Vite serves them) unknown addresses are 404.
	Static http.Handler
	Client *http.Client
	Now    func() time.Time
	// Auth puts the signed-in person in the request. Unset, it is Sessions.Require; tests name a person instead.
	Auth func(http.Handler) http.Handler

	mu     sync.Mutex
	probes map[string]probe
}

type probe struct {
	up bool
	at time.Time
}

// probeFor is how long the answer of a product's readiness check is reused.
const probeFor = 10 * time.Second

func (s *Server) Handler() http.Handler {
	if s.Now == nil {
		s.Now = time.Now
	}
	if s.Auth == nil {
		s.Auth = s.Sessions.Require
	}
	if s.Client == nil {
		s.Client = &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	r := chi.NewRouter()
	r.Use(httpx.Base, obs.Metrics)
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		if p := r.URL.Path; s.Static == nil || strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/auth/") {
			httpx.Fail(w, r, httpx.ErrNotFound)
			return
		}
		s.Static.ServeHTTP(w, r)
	})
	r.MethodNotAllowed(httpx.Handler(func(http.ResponseWriter, *http.Request) error {
		return httpx.E(http.StatusMethodNotAllowed, "method_not_allowed", "This method is not supported here.")
	}))
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Get("/readyz", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := s.Ready(ctx); err != nil {
			slog.WarnContext(ctx, "not ready", "error", err)
			return httpx.E(http.StatusServiceUnavailable, "not_ready", "A required service is not available.")
		}
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ready"})
		return nil
	}))
	// Signed by Keycloak, called server to server.
	r.Post("/auth/backchannel", httpx.Handler(s.Sessions.Backchannel))
	r.Group(func(r chi.Router) {
		r.Use(httpx.SameOrigin(s.PublicURL))
		r.Get("/auth/login", httpx.Handler(s.Sessions.Login))
		r.Get("/auth/callback", httpx.Handler(s.Sessions.Callback))
		r.Post("/auth/logout", httpx.Handler(s.Sessions.Logout))
		r.Route("/api/v1", func(r chi.Router) {
			r.Use(s.Auth, s.mayUsePortal)
			r.Get("/me", httpx.Handler(s.me))
			r.Get("/apps", httpx.Handler(s.apps))
			r.Get("/apps/{id}", httpx.Handler(s.app))
		})
	})
	return r
}

var (
	errCopy = httpx.E(http.StatusServiceUnavailable, "directory_unavailable", "Portal has not received the directory from Admin yet.")
	// The reasons are the directory's own: suspended, deleted, unknown_person, app_off, maintenance, unknown_app.
	refused = func(reason string) error {
		return httpx.E(http.StatusForbidden, reason, "You can't use Riwaq Portal now.")
	}
)

// mayUsePortal refuses a person whom the directory does not let in, whatever their session says: a suspended
// person's next request is refused even before Keycloak ends their session.
func (s *Server) mayUsePortal(next http.Handler) http.Handler {
	return httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if !s.Directory.Ready() {
			return errCopy
		}
		if d := s.Directory.Copy.MayOpen(App, session.From(r.Context()).UserID, s.Now()); !d.Allowed {
			return refused(d.Reason)
		}
		next.ServeHTTP(w, r)
		return nil
	})
}

type me struct {
	ID           string       `json:"id"`
	FirstName    string       `json:"firstName"`
	Name         string       `json:"name"`
	Email        string       `json:"email"`
	JobTitle     string       `json:"jobTitle"`
	Lang         string       `json:"lang"`
	Directory    bool         `json:"directory"` // the account comes from a directory: no password here
	Organization organization `json:"organization"`
}

type organization struct {
	NameEn string `json:"nameEn"`
	NameAr string `json:"nameAr"`
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) error {
	ses := session.From(r.Context())
	p, _ := s.Directory.Copy.Person(ses.UserID) // mayUsePortal found them
	o := s.Directory.Copy.Organization()
	httpx.JSON(w, http.StatusOK, me{ID: p.ID, FirstName: p.FirstName, Name: p.Name(), Email: p.Email, JobTitle: p.JobTitle, Lang: p.Lang,
		Directory: ses.Directory, Organization: organization{o.NameEn, o.NameAr}})
	return nil
}

// launcherApp is an app as the launcher shows it. State is "on", "maintenance" or "unavailable" (its server does
// not answer); an app that is off, or that the person may not open, is not listed at all.
type launcherApp struct {
	ID    string `json:"id"`
	URL   string `json:"url"`
	State string `json:"state"`
}

func (s *Server) apps(w http.ResponseWriter, r *http.Request) error {
	listed := s.Directory.Copy.AppsFor(session.From(r.Context()).UserID, s.Now())
	out := make([]launcherApp, len(listed))
	var wg sync.WaitGroup
	for i, a := range listed {
		out[i] = launcherApp{ID: a.ID, URL: address(a.App), State: "maintenance"}
		if a.Maintenance {
			continue
		}
		wg.Go(func() { out[i].State = s.state(r.Context(), a.ID) })
	}
	wg.Wait()
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, map[string]any{"apps": out})
	return nil
}

// opening is the answer to "may I open this app now": the address when yes, the reason when no.
type opening struct {
	launcherApp
	Allowed bool       `json:"allowed"`
	Reason  string     `json:"reason,omitempty"`  // as the directory says, or "unavailable"
	EndedAt *time.Time `json:"endedAt,omitempty"` // when the person's own access ran out
}

func (s *Server) app(w http.ResponseWriter, r *http.Request) error {
	id := chi.URLParam(r, "id")
	a, known := s.Directory.Copy.App(id)
	if !known || a.Core {
		return httpx.ErrNotFound // core services are not opened from Portal
	}
	d := s.Directory.Copy.MayOpen(id, session.From(r.Context()).UserID, s.Now())
	out := opening{launcherApp: launcherApp{ID: id, State: a.State}, Allowed: d.Allowed, Reason: d.Reason, EndedAt: d.EndedAt}
	if d.Allowed {
		out.URL = address(a)
		if out.State = s.state(r.Context(), id); out.State == "unavailable" {
			out.Allowed, out.Reason = false, "unavailable"
		}
	} else if d.Reason == "app_off" || d.Reason == "no_access" {
		out.State = "" // says nothing about an app the person may not open
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, out)
	return nil
}

// address is where people open an app: its own address when it has one, otherwise its path on this server.
func address(a directory.App) string {
	if a.Address != "" {
		return strings.TrimRight(a.Address, "/") + "/"
	}
	return a.URL
}

// state is "on" when the product answers its readiness check (or has none), "unavailable" otherwise.
func (s *Server) state(ctx context.Context, id string) string {
	url, checked := s.Health[id]
	if !checked {
		return "on"
	}
	s.mu.Lock()
	p, ok := s.probes[id]
	s.mu.Unlock()
	if !ok || s.Now().Sub(p.at) > probeFor {
		p = probe{up: s.ready(ctx, url), at: s.Now()}
		s.mu.Lock()
		if s.probes == nil {
			s.probes = map[string]probe{}
		}
		s.probes[id] = p
		s.mu.Unlock()
	}
	if p.up {
		return "on"
	}
	return "unavailable"
}

func (s *Server) ready(ctx context.Context, url string) bool {
	req, err := http.NewRequestWithContext(context.WithoutCancel(ctx), http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	res, err := s.Client.Do(req)
	if err != nil {
		slog.WarnContext(ctx, "a product does not answer", "url", url, "error", err)
		return false
	}
	res.Body.Close()
	return res.StatusCode == http.StatusOK
}
