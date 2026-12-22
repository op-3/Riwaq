// Package api is Meet's HTTP server: sign-in, the meetings API, the door of every meeting (for people signed in and
// for guests) and the live connection. Every request is decided on the server: may this person use Meet now (from
// Admin's directory), and what may they do in this meeting.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"riwaq/common/directory"
	"riwaq/common/httpx"
	"riwaq/common/obs"
	"riwaq/common/session"
	"riwaq/meet/internal/limit"
	"riwaq/meet/internal/live"
	"riwaq/meet/internal/meetings"
)

// App is Meet's ID in the directory.
const App = meetings.App

type Server struct {
	Sessions  *session.Manager
	Directory *directory.Reader
	Meetings  *meetings.Service
	Tickets   *live.Tickets
	Limits    *limit.Limiter
	PublicURL string
	// Proxies are the reverse proxies whose X-Forwarded-For is believed (Caddy).
	Proxies []netip.Prefix
	Ready   func(context.Context) error
	// Static serves the pages. Without it (development, where Vite serves them) unknown addresses are 404.
	Static http.Handler
	Now    func() time.Time
	// Auth puts the signed-in person in the request. Unset, it is Sessions.Require; tests name a person instead.
	Auth func(http.Handler) http.Handler
	// Visitor names the signed-in person at a meeting's door, where signing in is not required. Unset, it reads
	// the session; tests name a person instead.
	Visitor func(*http.Request) (user, session string)
}

func (s *Server) Handler() http.Handler {
	if s.Now == nil {
		s.Now = time.Now
	}
	if s.Auth == nil {
		s.Auth = s.Sessions.Require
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
	if s.Sessions != nil {
		r.Post("/auth/backchannel", httpx.Handler(s.Sessions.Backchannel))
	}
	// The live connection: the ticket in the address was issued a moment ago to this person for this meeting.
	r.Get("/api/v1/live", httpx.Handler(s.live))
	r.Group(func(r chi.Router) {
		r.Use(httpx.SameOrigin(s.PublicURL))
		r.With(s.meetOn).Post("/api/v1/watch/again", httpx.Handler(s.watchAgain))
		if s.Sessions != nil {
			r.Get("/auth/login", httpx.Handler(s.Sessions.Login))
			r.Get("/auth/callback", httpx.Handler(s.Sessions.Callback))
			r.Post("/auth/logout", httpx.Handler(s.Sessions.Logout))
		}
		r.Route("/api/v1/join/{code}", func(r chi.Router) {
			r.Use(s.meetOn)
			r.Get("/", httpx.Handler(s.door))
			r.Post("/guest", httpx.Handler(s.guest))
			r.Post("/ticket", httpx.Handler(s.ticket))
			r.Get("/probe", httpx.Handler(s.probe))
			r.Post("/probe", httpx.Handler(s.probe))
		})
		r.Route("/api/v1", func(r chi.Router) {
			r.Use(s.Auth, s.mayUseMeet)
			r.Get("/me", httpx.Handler(s.me))
			r.Get("/preferences", s.do(s.preferences))
			r.Put("/preferences", s.do(s.setPreferences))
			r.Get("/people", s.do(s.people))
			r.Get("/meetings", s.do(s.upcoming))
			r.Post("/meetings", s.do(s.create))
			r.Get("/meetings/{id}", s.do(s.get))
			r.Patch("/meetings/{id}", s.do(s.update))
			r.Delete("/meetings/{id}", s.do(s.cancel))
			r.Post("/meetings/{id}/respond", s.do(s.respond))
			r.Get("/history", s.do(s.history))
			r.Get("/sessions/{id}", s.do(s.session))
			r.Get("/sessions/{id}/chat", s.do(s.sessionChat))
			r.Get("/recordings", s.do(s.recordings))
			r.Get("/meetings/{id}/recording-space", s.do(s.recordingSpace))
			r.Delete("/recordings/{id}", s.do(s.deleteRecording))
			r.Post("/recordings/{id}/retry", s.do(s.retryRecording))
		})
	})
	return r
}

var errCopy = httpx.E(http.StatusServiceUnavailable, "directory_unavailable", "Meet has not received the directory from Admin yet.")

// meetOn refuses everything at a meeting's door while Meet is switched off in Admin, or before Meet has the directory.
func (s *Server) meetOn(next http.Handler) http.Handler {
	return httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if !s.Directory.Ready() {
			return errCopy
		}
		if a, ok := s.Directory.Copy.App(App); !ok || a.State != "on" {
			return httpx.E(http.StatusServiceUnavailable, "app_off", "Riwaq Meet is not available now.")
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
		return nil
	})
}

// mayUseMeet refuses a person whom the directory does not let use Meet now, whatever their session says.
func (s *Server) mayUseMeet(next http.Handler) http.Handler {
	return httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if !s.Directory.Ready() {
			return errCopy
		}
		if d := s.Directory.Copy.MayOpen(App, session.From(r.Context()).UserID, s.Now()); !d.Allowed {
			return httpx.E(http.StatusForbidden, d.Reason, "You can't use Riwaq Meet now.")
		}
		next.ServeHTTP(w, r)
		return nil
	})
}

// do gives a handler the person's ID.
func (s *Server) do(f func(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error) http.HandlerFunc {
	return httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		actor, err := uuid.Parse(session.From(r.Context()).UserID)
		if err != nil {
			return httpx.ErrForbidden
		}
		return f(w, r, actor)
	})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) error {
	ses := session.From(r.Context())
	p, _ := s.Directory.Copy.Person(ses.UserID)
	o := s.Directory.Copy.Organization()
	portal := "/"
	if a, ok := s.Directory.Copy.App("portal"); ok {
		if portal = a.URL; a.Address != "" {
			portal = strings.TrimRight(a.Address, "/") + "/"
		}
	}
	pol, media, err := s.Meetings.Rules(r.Context())
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"id": p.ID, "portal": portal, "firstName": p.FirstName, "name": p.Name(), "email": p.Email,
		"lang": p.Lang, "photoVersion": p.PhotoVersion, "organization": map[string]string{"nameEn": o.NameEn, "nameAr": o.NameAr},
		"may": map[string]any{
			"create": pol.MayCreate(s.Directory.Copy.GroupsOf, ses.UserID),
			"record": pol.MayRecord(s.Directory.Copy.GroupsOf, ses.UserID, true),
		},
		"rules": map[string]any{"guests": pol.Guests, "linkJoin": pol.LinkJoin, "e2ee": pol.E2EE, "maxMinutes": pol.MaxMinutes,
			"maxPeople": pol.MaxPeople, "repeatMonths": pol.RepeatMonths, "captions": pol.Captions, "modes": media.Allowed,
			"organizerChoosesMode": media.OrganizerChooses}})
	return nil
}

// visitor is who is at a meeting's door: the signed-in person, or the guest whose pass for this meeting the
// request carries.
func (s *Server) visitor(r *http.Request) (meetings.Visitor, error) {
	var id, key string
	if s.Visitor != nil {
		id, key = s.Visitor(r)
	} else if ses, err := s.Sessions.Get(r); err == nil {
		id, key = ses.UserID, ses.Key()
	}
	if u, err := uuid.Parse(id); err == nil {
		return meetings.Visitor{UserID: &u, Session: key, Addr: limit.ClientIP(r, s.Proxies)}, nil
	}
	if c, err := r.Cookie(guestCookie(chi.URLParam(r, "code"))); err == nil {
		g, err := s.Meetings.GuestFor(r.Context(), c.Value)
		if err != nil {
			return meetings.Visitor{}, err
		}
		return meetings.Visitor{Guest: g, Addr: limit.ClientIP(r, s.Proxies)}, nil
	}
	return meetings.Visitor{}, nil
}

// guestCookie is the name of the cookie that holds a guest's pass for one meeting. It is sent only to meetings'
// doors, never to the rest of Meet or to other Riwaq applications, and is read only for this meeting's code.
func guestCookie(code string) string {
	return "riwaq_meet_guest_" + strings.ReplaceAll(meetings.CleanCode(code), "-", "")
}

func (s *Server) ip(r *http.Request) string { return limit.ClientIP(r, s.Proxies).String() }

// counted is whom a request is counted against: the person or the guest when known, otherwise the address. An office
// has one address for everybody in it, and its people come to a meeting in the same minute.
func (s *Server) counted(r *http.Request, v meetings.Visitor) string {
	switch {
	case v.UserID != nil:
		return v.UserID.String()
	case v.Guest != nil:
		return "guest:" + v.Guest.ID.String()
	}
	return s.ip(r)
}

func (s *Server) door(w http.ResponseWriter, r *http.Request) error {
	v, err := s.visitor(r)
	if err != nil {
		return err
	}
	// Guests are counted by address here: with a pass of its own to count against, each could guess codes anew.
	if err := s.Limits.Allow(r.Context(), limit.Lookup, s.counted(r, meetings.Visitor{UserID: v.UserID})); err != nil {
		return err
	}
	d, err := s.Meetings.Door(r.Context(), chi.URLParam(r, "code"), v)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, d)
	return nil
}

func (s *Server) guest(w http.ResponseWriter, r *http.Request) error {
	if err := s.Limits.Allow(r.Context(), limit.Guest, s.ip(r)); err != nil {
		return err
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	code := chi.URLParam(r, "code")
	pass, g, err := s.Meetings.GuestPass(r.Context(), code, in.Name)
	if err != nil {
		return err
	}
	// The path is every meeting's door, as the browser sees it (under /meet on the shared domain); the name ties the
	// pass to this meeting, and the server checks the pass's meeting as well.
	base := ""
	if u, err := url.Parse(s.PublicURL); err == nil {
		base = strings.TrimRight(u.Path, "/")
	}
	http.SetCookie(w, &http.Cookie{Name: guestCookie(code), Value: pass, Path: base + "/api/v1/join/",
		Expires: g.ExpiresAt, HttpOnly: true, Secure: strings.HasPrefix(s.PublicURL, "https://"), SameSite: http.SameSiteStrictMode})
	httpx.JSON(w, http.StatusCreated, map[string]any{"name": g.Name, "expiresAt": g.ExpiresAt})
	return nil
}

func (s *Server) ticket(w http.ResponseWriter, r *http.Request) error {
	v, err := s.visitor(r)
	if err != nil {
		return err
	}
	if err := s.Limits.Allow(r.Context(), limit.Ticket, s.counted(r, v)); err != nil {
		return err
	}
	breakout := 0
	if b := r.URL.Query().Get("breakout"); b != "" {
		n, err := strconv.Atoi(b)
		if err != nil || n < 1 || n > 50 {
			return httpx.Invalid(map[string]string{"breakout": "invalid"})
		}
		breakout = n
	}
	t, err := s.Meetings.Ticket(r.Context(), chi.URLParam(r, "code"), v, breakout)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"ticket": t})
	return nil
}

// watchAgain reconnects a supervisor's page, which proves itself with the code of its last welcome.
func (s *Server) watchAgain(w http.ResponseWriter, r *http.Request) error {
	if err := s.Limits.Allow(r.Context(), limit.Ticket, s.ip(r)); err != nil {
		return err
	}
	var in struct {
		Resume string `json:"resume"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	t, err := s.Meetings.Rooms.WatchAgain(r.Context(), in.Resume)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"ticket": t})
	return nil
}

// probe lets someone who may come into the meeting measure their network to Meet.
func (s *Server) probe(w http.ResponseWriter, r *http.Request) error {
	v, err := s.visitor(r)
	if err != nil {
		return err
	}
	if err := s.Limits.Allow(r.Context(), limit.Probe, s.counted(r, v)); err != nil {
		return err
	}
	d, err := s.Meetings.Door(r.Context(), chi.URLParam(r, "code"), v)
	if err != nil {
		return err
	}
	if d.State == "refused" || d.State == "sign_in" {
		return httpx.ErrNotFound
	}
	live.Probe(w, r)
	return nil
}

func (s *Server) live(w http.ResponseWriter, r *http.Request) error {
	t, ok := s.Tickets.Use(r.URL.Query().Get("ticket"))
	if !ok {
		return httpx.E(http.StatusUnauthorized, "ticket", "Join the meeting again.")
	}
	return live.Serve(w, r, t)
}

// Preferences are what a person chose in Meet's settings and keeps between meetings.
type Preferences struct {
	CameraOff    bool   `json:"cameraOff"`
	MicOff       bool   `json:"micOff"`
	Mirror       bool   `json:"mirror"`
	Layout       string `json:"layout"` // auto, speaker, grid
	HideSelf     bool   `json:"hideSelf"`
	CaptionsLang string `json:"captionsLang"`
	NoiseFilter  bool   `json:"noiseFilter"`
	Blur         bool   `json:"blur"`
	DataSaver    bool   `json:"dataSaver"`
}

func defaultPreferences() Preferences {
	return Preferences{Mirror: true, Layout: "auto", NoiseFilter: true}
}

func (s *Server) preferences(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	p := defaultPreferences()
	b, err := s.Meetings.Preferences(r.Context(), actor)
	if err != nil {
		return err
	}
	if b != nil {
		_ = json.Unmarshal(b, &p)
	}
	httpx.JSON(w, http.StatusOK, p)
	return nil
}

func (s *Server) setPreferences(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	p := defaultPreferences()
	if err := httpx.Decode(w, r, &p); err != nil {
		return err
	}
	if !slices.Contains([]string{"auto", "speaker", "grid"}, p.Layout) {
		return httpx.Invalid(map[string]string{"layout": "invalid"})
	}
	if len(p.CaptionsLang) > 10 {
		return httpx.Invalid(map[string]string{"captionsLang": "invalid"})
	}
	b, _ := json.Marshal(p)
	if err := s.Meetings.SetPreferences(r.Context(), actor, b); err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, p)
	return nil
}

// people finds people to invite: everyone in the directory who may use Meet.
func (s *Server) people(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if len([]rune(q)) > 100 {
		return httpx.Invalid(map[string]string{"q": "too_long"})
	}
	type found struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Email  string `json:"email,omitempty"`
		Detail string `json:"detail,omitempty"`
		Photo  int    `json:"photoVersion,omitempty"`
	}
	out := []found{}
	now := s.Now()
	if q != "" {
		for _, p := range s.Directory.Copy.People() {
			if p.ID == actor.String() || !(strings.Contains(strings.ToLower(p.Name()), q) || strings.Contains(strings.ToLower(p.Email), q)) {
				continue
			}
			if !s.Directory.Copy.MayOpen(App, p.ID, now).Allowed {
				continue
			}
			name := p.Name()
			if name == "" {
				name = p.Email
			}
			out = append(out, found{ID: p.ID, Name: name, Email: p.Email, Detail: p.JobTitle, Photo: p.PhotoVersion})
		}
	}
	slices.SortFunc(out, func(a, b found) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	if len(out) > 20 {
		out = out[:20]
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": out})
	return nil
}

func timeParam(r *http.Request, name string, def time.Time) (time.Time, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return t, httpx.Invalid(map[string]string{name: "invalid"})
	}
	return t, nil
}

func idParam(r *http.Request, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, name))
	if err != nil {
		return id, httpx.ErrNotFound
	}
	return id, nil
}

func (s *Server) upcoming(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	now := s.Now()
	from, err := timeParam(r, "from", now.Add(-24*time.Hour))
	if err != nil {
		return err
	}
	to, err := timeParam(r, "to", from.Add(14*24*time.Hour))
	if err != nil {
		return err
	}
	view := r.URL.Query().Get("view")
	if view == "" {
		view = "all"
	}
	list, err := s.Meetings.Upcoming(r.Context(), actor, from, to, view)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": list})
	return nil
}

func (s *Server) create(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	if err := s.Limits.Allow(r.Context(), limit.Create, actor.String()); err != nil {
		return err
	}
	var in meetings.Input
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	m, err := s.Meetings.Create(r.Context(), actor, in)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusCreated, m)
	return nil
}

func (s *Server) get(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	m, err := s.Meetings.Get(r.Context(), actor, id)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, m)
	return nil
}

func (s *Server) update(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	var in meetings.Input
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	m, err := s.Meetings.Update(r.Context(), actor, id, in)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, m)
	return nil
}

func (s *Server) cancel(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	var occurrence *time.Time
	if v := r.URL.Query().Get("occurrence"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return httpx.Invalid(map[string]string{"occurrence": "invalid"})
		}
		occurrence = &t
	}
	notify := r.URL.Query().Get("notify") != "false"
	if err := s.Meetings.Cancel(r.Context(), actor, id, occurrence, notify); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) respond(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Response string `json:"response"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := s.Meetings.Respond(r.Context(), actor, id, in.Response); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) history(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	before, err := timeParam(r, "before", s.Now())
	if err != nil {
		return err
	}
	n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if n <= 0 || n > 100 {
		n = 50
	}
	list, err := s.Meetings.History(r.Context(), actor, before, n)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": list})
	return nil
}

// recordings lists the recordings the person may see, of one meeting (?meeting=) or all.
func (s *Server) recordings(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	var meeting *uuid.UUID
	if m := r.URL.Query().Get("meeting"); m != "" {
		id, err := uuid.Parse(m)
		if err != nil {
			return httpx.Invalid(map[string]string{"meeting": "invalid"})
		}
		meeting = &id
	}
	items, err := s.Meetings.RecordingsFor(r.Context(), actor, meeting)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
	return nil
}

func (s *Server) recordingSpace(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	v, err := s.Meetings.SpaceForRecording(r.Context(), actor, id)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, v)
	return nil
}

func (s *Server) deleteRecording(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	if err := s.Meetings.DeleteRecording(r.Context(), actor, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) retryRecording(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	v, err := s.Meetings.RetryRecording(r.Context(), actor, id)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, v)
	return nil
}

func (s *Server) sessionChat(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	lines, err := s.Meetings.SessionChat(r.Context(), actor, id)
	if errors.Is(err, meetings.ErrNotFound) {
		return httpx.ErrNotFound
	}
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": lines})
	return nil
}

func (s *Server) session(w http.ResponseWriter, r *http.Request, actor uuid.UUID) error {
	id, err := idParam(r, "id")
	if err != nil {
		return err
	}
	past, people, err := s.Meetings.SessionAttendance(r.Context(), actor, id)
	if errors.Is(err, meetings.ErrNotFound) {
		return httpx.ErrNotFound
	}
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"session": past, "people": people})
	return nil
}
