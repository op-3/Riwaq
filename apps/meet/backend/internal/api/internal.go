package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"riwaq/common/httpx"
	"riwaq/common/seal"
	"riwaq/meet/internal/db"
	"riwaq/meet/internal/media"
	"riwaq/meet/internal/meetings"
	"riwaq/meet/internal/policy"
)

// Internal is what Admin's Meet pages call, on the private network, with the directory secret: the organization's
// rules for meetings and media, the media servers and relays, and the meetings running now. Admin decides which
// administrators may do this and records what they did; Meet checks the values.
func Internal(svc *meetings.Service, place *media.Placement, relays *media.LiveRelays, box *seal.Box, secret string, reload func(context.Context) error) http.Handler {
	in := &internal{svc: svc, place: place, own: relays, box: box, reload: reload}
	r := chi.NewRouter()
	r.Use(httpx.Base)
	r.NotFound(httpx.Handler(func(http.ResponseWriter, *http.Request) error { return httpx.ErrNotFound }))
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Route("/internal/v1", func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
				given, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
				if !found || secret == "" || subtle.ConstantTimeCompare([]byte(given), []byte(secret)) != 1 {
					return httpx.E(http.StatusUnauthorized, "unauthorized", "Not allowed.")
				}
				w.Header().Set("Cache-Control", "no-store")
				next.ServeHTTP(w, r)
				return nil
			})
		})
		r.Get("/settings", httpx.Handler(in.settings))
		r.Put("/settings/policy", httpx.Handler(in.savePolicy))
		r.Put("/settings/media", httpx.Handler(in.saveMedia))
		r.Get("/servers", httpx.Handler(in.servers))
		r.Post("/servers", httpx.Handler(in.saveServer))
		r.Put("/servers/{id}", httpx.Handler(in.saveServer))
		r.Put("/servers/{id}/state", httpx.Handler(in.serverState))
		r.Post("/servers/{id}/test", httpx.Handler(in.testServer))
		r.Delete("/servers/{id}", httpx.Handler(in.deleteServer))
		r.Get("/relays", httpx.Handler(in.relays))
		r.Post("/relays", httpx.Handler(in.saveRelay))
		r.Put("/relays/{id}", httpx.Handler(in.saveRelay))
		r.Post("/relays/{id}/test", httpx.Handler(in.testRelay))
		r.Delete("/relays/{id}", httpx.Handler(in.deleteRelay))
		r.Get("/live", httpx.Handler(in.live))
		r.Post("/live/{id}/end", httpx.Handler(in.end))
		in.monitoring(r)
		r.Get("/captions", httpx.Handler(in.captions(http.MethodGet, func(*http.Request) string { return "/v1/status" })))
		r.Put("/captions/settings", httpx.Handler(in.captions(http.MethodPut, func(*http.Request) string { return "/v1/settings" })))
		r.Post("/captions/models/{id}", httpx.Handler(in.captions(http.MethodPost, modelPath)))
		r.Delete("/captions/models/{id}", httpx.Handler(in.captions(http.MethodDelete, modelPath)))
	})
	return r
}

type internal struct {
	svc    *meetings.Service
	place  *media.Placement
	own    *media.LiveRelays
	box    *seal.Box
	reload func(context.Context) error
}

func modelPath(r *http.Request) string { return "/v1/models/" + url.PathEscape(chi.URLParam(r, "id")) }

// captions passes an administrator's request to the optional caption service, which checks the values.
func (in *internal) captions(method string, path func(*http.Request) string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		var body any
		if method == http.MethodPut {
			var raw json.RawMessage
			if err := httpx.Decode(w, r, &raw); err != nil {
				return err
			}
			body = raw
		}
		var c *meetings.Captions
		if in.svc.Rooms != nil {
			c = in.svc.Rooms.Captions
		}
		out, err := c.Admin(r.Context(), method, path(r), body)
		var ce *meetings.CaptionsError
		switch {
		case errors.Is(err, meetings.ErrNoCaptions):
			return httpx.E(http.StatusNotFound, "not_installed", "The caption service is not installed.")
		case errors.As(err, &ce) && ce.Status < 500:
			return httpx.E(ce.Status, ce.Code, "The caption service refused this.")
		case err != nil:
			return httpx.E(http.StatusBadGateway, "captions_unavailable", "The caption service doesn't answer.")
		}
		httpx.JSON(w, http.StatusOK, out)
		return nil
	}
}

// actor is the administrator Admin acted for, when it says.
func actor(r *http.Request) *uuid.UUID {
	if id, err := uuid.Parse(r.Header.Get("X-Riwaq-Actor")); err == nil {
		return &id
	}
	return nil
}

func (in *internal) settings(w http.ResponseWriter, r *http.Request) error {
	pol, m, err := in.svc.Rules(r.Context())
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"policy": pol, "media": m})
	return nil
}

func (in *internal) savePolicy(w http.ResponseWriter, r *http.Request) error {
	p := policy.Default()
	if err := httpx.Decode(w, r, &p); err != nil {
		return err
	}
	p.Normalize()
	if bad := p.Problems(); len(bad) > 0 {
		return httpx.Invalid(bad)
	}
	if err := in.svc.SaveSetting(r.Context(), actor(r), "policy", p); err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, p)
	return nil
}

func (in *internal) saveMedia(w http.ResponseWriter, r *http.Request) error {
	m := policy.DefaultMedia()
	if err := httpx.Decode(w, r, &m); err != nil {
		return err
	}
	if bad := m.Problems(); len(bad) > 0 {
		return httpx.Invalid(bad)
	}
	if err := in.svc.SaveSetting(r.Context(), actor(r), "media", m); err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, m)
	return nil
}

// serverView is a media server as Admin shows it: never its secret.
type serverView struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	URL        string          `json:"url"`
	APIURL     string          `json:"apiUrl"`
	APIKey     string          `json:"apiKey"`
	Group      string          `json:"group"`
	Priority   int             `json:"priority"`
	MaxPeople  int             `json:"maxPeople"`
	State      string          `json:"state"`
	MetricsURL string          `json:"metricsUrl"`
	Records    bool            `json:"records"`
	Builtin    bool            `json:"builtin"`
	Health     *media.Health   `json:"health,omitempty"`
	Rooms      int             `json:"rooms"`
	TestedAt   *time.Time      `json:"testedAt,omitempty"`
	Test       json.RawMessage `json:"test,omitempty"`
}

func (in *internal) servers(w http.ResponseWriter, r *http.Request) error {
	rows, err := db.New(in.svc.Pool).ListServers(r.Context())
	if err != nil {
		return err
	}
	snap := map[string]media.Snapshot{}
	for _, s := range in.place.Snapshot() {
		snap[s.Config.ID] = s
	}
	out := []serverView{}
	if b, ok := snap["builtin"]; ok {
		out = append(out, serverView{ID: "builtin", Name: b.Config.Name, URL: b.Config.URL, APIURL: b.Config.API, Group: b.Config.Group,
			Priority: b.Config.Priority, MaxPeople: b.Config.MaxPeople, State: b.Config.State, MetricsURL: b.Config.Metrics, Records: b.Config.Records, Builtin: true, Health: &b.Health, Rooms: len(b.Rooms)})
	}
	for _, s := range rows {
		v := serverView{ID: s.ID.String(), Name: s.Name, URL: s.Url, APIURL: s.ApiUrl, APIKey: s.ApiKey, Group: s.Grp, Priority: int(s.Priority),
			MaxPeople: int(s.MaxPeople), State: s.State, MetricsURL: s.MetricsUrl, TestedAt: s.TestedAt, Test: s.Test}
		if n, ok := snap[v.ID]; ok {
			v.Health, v.Rooms = &n.Health, len(n.Rooms)
		}
		out = append(out, v)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": out})
	return nil
}

type serverIn struct {
	Name       string `json:"name"`
	URL        string `json:"url"`
	APIURL     string `json:"apiUrl"`
	APIKey     string `json:"apiKey"`
	APISecret  string `json:"apiSecret"` // empty when changing: keep the one stored
	Group      string `json:"group"`
	Priority   int    `json:"priority"`
	MaxPeople  int    `json:"maxPeople"`
	MetricsURL string `json:"metricsUrl"` // empty: its processor, memory and traffic are not measured
}

func address(v string, schemes ...string) bool {
	u, err := url.Parse(v)
	return err == nil && u.Host != "" && slices.Contains(schemes, u.Scheme) && u.User == nil && len(v) <= 500
}

func (s *serverIn) problems(creating bool) map[string]string {
	bad := map[string]string{}
	s.Name, s.Group, s.APIKey = strings.TrimSpace(s.Name), strings.TrimSpace(s.Group), strings.TrimSpace(s.APIKey)
	if s.Name == "" || len([]rune(s.Name)) > 80 {
		bad["name"] = "required"
	}
	// Pages connect over TLS; ws:// would only work for a test installation without it, which is refused here.
	if !address(s.URL, "wss") {
		bad["url"] = "wss_required"
	}
	if !address(s.APIURL, "http", "https") {
		bad["apiUrl"] = "invalid"
	}
	if s.MetricsURL != "" && !address(s.MetricsURL, "http", "https") {
		bad["metricsUrl"] = "invalid"
	}
	if s.APIKey == "" || len(s.APIKey) > 200 {
		bad["apiKey"] = "required"
	}
	if creating && len(s.APISecret) < 32 || len(s.APISecret) > 500 || !creating && s.APISecret != "" && len(s.APISecret) < 32 {
		bad["apiSecret"] = "too_short"
	}
	if len([]rune(s.Group)) > 60 {
		bad["group"] = "too_long"
	}
	if s.Priority < 0 || s.Priority > 1000 {
		bad["priority"] = "invalid"
	}
	if s.MaxPeople < 0 || s.MaxPeople > 100000 {
		bad["maxPeople"] = "invalid"
	}
	return bad
}

func (in *internal) saveServer(w http.ResponseWriter, r *http.Request) error {
	var s serverIn
	if err := httpx.Decode(w, r, &s); err != nil {
		return err
	}
	idText := chi.URLParam(r, "id")
	if idText == meetings.BuiltinID {
		return in.saveBuiltin(w, r, s)
	}
	creating := idText == ""
	if bad := s.problems(creating); len(bad) > 0 {
		return httpx.Invalid(bad)
	}
	q := db.New(in.svc.Pool)
	ctx := r.Context()
	var row db.MediaServer
	var err error
	if creating {
		row, err = q.CreateServer(ctx, db.CreateServerParams{ID: uuid.New(), Name: s.Name, Url: s.URL, ApiUrl: s.APIURL, ApiKey: s.APIKey,
			ApiSecret: in.box.Seal([]byte(s.APISecret), media.ServerSecret), Grp: s.Group, Priority: int32(s.Priority),
			MaxPeople: int32(s.MaxPeople), State: media.Active, MetricsUrl: s.MetricsURL})
	} else {
		id, perr := uuid.Parse(idText)
		if perr != nil {
			return httpx.ErrNotFound
		}
		old, gerr := q.GetServer(ctx, id)
		if errors.Is(gerr, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		} else if gerr != nil {
			return gerr
		}
		sealed := old.ApiSecret
		if s.APISecret != "" {
			sealed = in.box.Seal([]byte(s.APISecret), media.ServerSecret)
		}
		row, err = q.UpdateServer(ctx, db.UpdateServerParams{ID: id, Name: s.Name, Url: s.URL, ApiUrl: s.APIURL, ApiKey: s.APIKey,
			ApiSecret: sealed, Grp: s.Group, Priority: int32(s.Priority), MaxPeople: int32(s.MaxPeople), MetricsUrl: s.MetricsURL})
	}
	if err != nil {
		return taken(err)
	}
	if err := in.reload(ctx); err != nil {
		return err
	}
	status := http.StatusOK
	if creating {
		status = http.StatusCreated
	}
	httpx.JSON(w, status, map[string]string{"id": row.ID.String()})
	return nil
}

// saveBuiltin changes what may be changed of the server installed with Meet: its group, priority and limit.
func (in *internal) saveBuiltin(w http.ResponseWriter, r *http.Request, s serverIn) error {
	bad := s.problems(false)
	for k := range bad {
		if k != "group" && k != "priority" && k != "maxPeople" {
			delete(bad, k)
		}
	}
	if s.MaxPeople < 1 {
		bad["maxPeople"] = "invalid"
	}
	if len(bad) > 0 {
		return httpx.Invalid(bad)
	}
	if err := in.changeBuiltin(r, func(b *meetings.BuiltinServer) { b.Group, b.Priority, b.MaxPeople = s.Group, s.Priority, s.MaxPeople }); err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"id": meetings.BuiltinID})
	return nil
}

func (in *internal) changeBuiltin(r *http.Request, change func(*meetings.BuiltinServer)) error {
	if _, _, ok := in.place.ServerByID(meetings.BuiltinID); !ok {
		return httpx.ErrNotFound
	}
	q := db.New(in.svc.Pool)
	b, err := meetings.Builtin(r.Context(), q)
	if err != nil {
		return err
	}
	change(&b)
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	if err := q.PutSetting(r.Context(), db.PutSettingParams{Key: meetings.BuiltinID, Data: raw}); err != nil {
		return err
	}
	return in.reload(r.Context())
}

func (in *internal) serverID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return id, httpx.ErrNotFound
	}
	return id, nil
}

// serverState drains a server (no new meetings, running ones stay), puts it in maintenance (its meetings move now),
// disables it, or makes it active again.
func (in *internal) serverState(w http.ResponseWriter, r *http.Request) error {
	var s struct {
		State string `json:"state"`
	}
	if err := httpx.Decode(w, r, &s); err != nil {
		return err
	}
	if !slices.Contains([]string{media.Active, media.Draining, media.Maintenance, media.Disabled}, s.State) {
		return httpx.Invalid(map[string]string{"state": "invalid"})
	}
	if chi.URLParam(r, "id") == meetings.BuiltinID {
		if err := in.changeBuiltin(r, func(b *meetings.BuiltinServer) { b.State = s.State }); err != nil {
			return err
		}
		if err := in.serverHappened(r, meetings.BuiltinID, "", s.State); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	id, err := in.serverID(r)
	if err != nil {
		return err
	}
	row, err := db.New(in.svc.Pool).SetServerState(r.Context(), db.SetServerStateParams{ID: id, State: s.State})
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.ErrNotFound
	} else if err != nil {
		return err
	}
	if err := in.serverHappened(r, id.String(), row.Name, s.State); err != nil {
		return err
	}
	if err := in.reload(r.Context()); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// testServer checks that Meet reaches the server with its key: the result is what it saw, kept with the server.
func (in *internal) testServer(w http.ResponseWriter, r *http.Request) error {
	if chi.URLParam(r, "id") == meetings.BuiltinID {
		srv, _, ok := in.place.ServerByID(meetings.BuiltinID)
		if !ok {
			return httpx.ErrNotFound
		}
		srv.HTTP = &http.Client{Timeout: 10 * time.Second}
		httpx.JSON(w, http.StatusOK, pingServer(r.Context(), srv))
		return nil
	}
	id, err := in.serverID(r)
	if err != nil {
		return err
	}
	q := db.New(in.svc.Pool)
	row, err := q.GetServer(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.ErrNotFound
	} else if err != nil {
		return err
	}
	secret, err := in.box.Open(row.ApiSecret, media.ServerSecret)
	if err != nil {
		return httpx.E(http.StatusConflict, "secret_unreadable", "The server's secret can't be read. Enter it again.")
	}
	srv := &media.Server{ID: row.ID.String(), URL: row.Url, API: row.ApiUrl, Key: row.ApiKey, Secret: string(secret),
		HTTP: &http.Client{Timeout: 10 * time.Second}}
	result := pingServer(r.Context(), srv)
	b, _ := json.Marshal(result)
	if err := q.SetServerTest(r.Context(), db.SetServerTestParams{ID: id, Test: b}); err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, result)
	return nil
}

func pingServer(ctx context.Context, srv *media.Server) map[string]any {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	start := time.Now()
	if err := srv.Ping(ctx); err != nil {
		return map[string]any{"ok": false, "error": testError(err)}
	}
	return map[string]any{"ok": true, "ms": time.Since(start).Milliseconds()}
}

// testError names what went wrong without repeating anything the server sent back.
func testError(err error) string {
	var api *media.APIError
	switch {
	case errors.As(err, &api) && (api.Status == http.StatusUnauthorized || api.Status == http.StatusForbidden):
		return "key_refused"
	case errors.As(err, &api):
		return "server_error"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case media.CertificateRefused(err):
		return "certificate"
	default:
		return "unreachable"
	}
}

func (in *internal) deleteServer(w http.ResponseWriter, r *http.Request) error {
	id, err := in.serverID(r)
	if err != nil {
		return err
	}
	for _, s := range in.place.Snapshot() {
		if s.Config.ID == id.String() && len(s.Rooms) > 0 {
			return httpx.E(http.StatusConflict, "in_use", "Meetings are running on this server. Put it in maintenance first.")
		}
	}
	n, err := db.New(in.svc.Pool).DeleteServer(r.Context(), id)
	if err != nil {
		return err
	}
	if n == 0 {
		return httpx.ErrNotFound
	}
	if err := in.reload(r.Context()); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type relayView struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	URLs    []string `json:"urls"`
	Secret  bool     `json:"hasSecret"`
	Enabled bool     `json:"enabled"`
	Builtin bool     `json:"builtin"`
}

func (in *internal) relays(w http.ResponseWriter, r *http.Request) error {
	rows, err := db.New(in.svc.Pool).ListRelays(r.Context())
	if err != nil {
		return err
	}
	out := []relayView{}
	if own, ok := in.own.Own(); ok {
		out = append(out, relayView{ID: "builtin", URLs: own.URLs, Secret: true, Enabled: true, Builtin: true})
	}
	for _, x := range rows {
		if x.Builtin {
			continue
		}
		out = append(out, relayView{ID: x.ID.String(), Name: x.Name, URLs: x.Urls, Secret: len(x.Secret) > 0, Enabled: x.Enabled})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": out})
	return nil
}

func relayURL(v string) bool {
	scheme, rest, ok := strings.Cut(v, ":")
	return ok && slices.Contains([]string{"stun", "turn", "turns"}, scheme) && rest != "" && !strings.ContainsAny(rest, " /@") && len(v) <= 300
}

func (in *internal) saveRelay(w http.ResponseWriter, r *http.Request) error {
	var s struct {
		Name    string   `json:"name"`
		URLs    []string `json:"urls"`
		Secret  string   `json:"secret"` // empty when changing: keep the one stored
		Enabled bool     `json:"enabled"`
	}
	if err := httpx.Decode(w, r, &s); err != nil {
		return err
	}
	bad := map[string]string{}
	if s.Name = strings.TrimSpace(s.Name); s.Name == "" || len([]rune(s.Name)) > 80 {
		bad["name"] = "required"
	}
	if len(s.URLs) == 0 || len(s.URLs) > 8 || slices.ContainsFunc(s.URLs, func(u string) bool { return !relayURL(u) }) {
		bad["urls"] = "invalid"
	}
	if s.Secret != "" && len(s.Secret) < 16 || len(s.Secret) > 500 {
		bad["secret"] = "too_short"
	}
	if len(bad) > 0 {
		return httpx.Invalid(bad)
	}
	q := db.New(in.svc.Pool)
	ctx := r.Context()
	var sealed []byte
	if s.Secret != "" {
		sealed = in.box.Seal([]byte(s.Secret), media.RelaySecret)
	}
	var row db.Relay
	var err error
	idText := chi.URLParam(r, "id")
	if idText == "" {
		row, err = q.CreateRelay(ctx, db.CreateRelayParams{ID: uuid.New(), Name: s.Name, Urls: s.URLs, Secret: sealed, Enabled: s.Enabled})
	} else {
		id, perr := uuid.Parse(idText)
		if perr != nil {
			return httpx.ErrNotFound
		}
		if sealed == nil {
			rows, lerr := q.ListRelays(ctx)
			if lerr != nil {
				return lerr
			}
			i := slices.IndexFunc(rows, func(x db.Relay) bool { return x.ID == id && !x.Builtin })
			if i < 0 {
				return httpx.ErrNotFound
			}
			sealed = rows[i].Secret
		}
		row, err = q.UpdateRelay(ctx, db.UpdateRelayParams{ID: id, Name: s.Name, Urls: s.URLs, Secret: sealed, Enabled: s.Enabled})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := in.reload(ctx); err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"id": row.ID.String()})
	return nil
}

// testRelay asks the relay for an address, as a page would, from this server.
func (in *internal) testRelay(w http.ResponseWriter, r *http.Request) error {
	var s media.RelayServer
	if chi.URLParam(r, "id") == "builtin" {
		own, ok := in.own.Own()
		if !ok {
			return httpx.ErrNotFound
		}
		s = own
	} else {
		id, err := in.serverID(r)
		if err != nil {
			return err
		}
		rows, err := db.New(in.svc.Pool).ListRelays(r.Context())
		if err != nil {
			return err
		}
		i := slices.IndexFunc(rows, func(x db.Relay) bool { return x.ID == id && !x.Builtin })
		if i < 0 {
			return httpx.ErrNotFound
		}
		s.URLs = rows[i].Urls
		if len(rows[i].Secret) > 0 {
			b, err := in.box.Open(rows[i].Secret, media.RelaySecret)
			if err != nil {
				return httpx.E(http.StatusConflict, "secret_unreadable", "The relay's secret can't be read. Enter it again.")
			}
			s.Secret = string(b)
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": s.Test(r.Context())})
	return nil
}

func (in *internal) deleteRelay(w http.ResponseWriter, r *http.Request) error {
	id, err := in.serverID(r)
	if err != nil {
		return err
	}
	n, err := db.New(in.svc.Pool).DeleteRelay(r.Context(), id)
	if err != nil {
		return err
	}
	if n == 0 {
		return httpx.ErrNotFound
	}
	if err := in.reload(r.Context()); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (in *internal) live(w http.ResponseWriter, r *http.Request) error {
	httpx.JSON(w, http.StatusOK, map[string]any{"items": in.svc.Rooms.Running(r.Context())})
	return nil
}

func (in *internal) end(w http.ResponseWriter, r *http.Request) error {
	id, err := in.serverID(r)
	if err != nil {
		return err
	}
	if !in.svc.Rooms.End(id, "ended_by_admin") {
		return httpx.ErrNotFound
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
