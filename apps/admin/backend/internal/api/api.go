// Package api is the HTTP surface of Admin. Handlers translate; the services decide and authorize.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	agentapi "riwaq/admin/internal/agent"
	"riwaq/admin/internal/apikeys"
	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/connected"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/directory"
	"riwaq/admin/internal/drivereport"
	"riwaq/admin/internal/federation"
	"riwaq/admin/internal/history"
	apps "riwaq/admin/internal/installed"
	"riwaq/admin/internal/mail"
	"riwaq/admin/internal/meetadmin"
	"riwaq/admin/internal/notify"
	"riwaq/admin/internal/overview"
	"riwaq/admin/internal/people"
	"riwaq/admin/internal/providers"
	"riwaq/admin/internal/security"
	"riwaq/admin/internal/signin"
	"riwaq/admin/internal/updates"
	"riwaq/admin/internal/webhooks"
	"riwaq/common/httpx"
	"riwaq/common/obs"
	"riwaq/common/session"
)

type Server struct {
	Pool       *pgxpool.Pool
	Sessions   *session.Manager
	People     *people.Service
	Identity   people.Accounts // Keycloak's accounts, for the comparison with Riwaq's records
	Directory  *directory.Service
	Overview   *overview.Service
	Security   *security.Service
	Mail       *mail.Service
	Notify     *notify.Service
	APIKeys    *apikeys.Service
	Webhooks   *webhooks.Service
	SignIn     *signin.Service
	Federation *federation.Service
	Providers  *providers.Service
	Connected  *connected.Service
	Installed  *apps.Service
	PublicURL  string
	Version    string         // of this build
	Proxies    []netip.Prefix // where the reverse proxy connects from
	Ready      func(context.Context) error
	// Agent is the way to Riwaq Agent. It answers "absent" by itself when the installation has none.
	Agent *agentapi.Admin
	// Updates finds releases and asks the Agent to install them.
	Updates *updates.Service
	// Drive is the way to Drive's figures; nil when Drive is not installed.
	Drive *drivereport.Client
	Meet  *meetadmin.Service
	// History reads the metrics' history from Prometheus; its URL is empty where none runs.
	History *history.Client
	// Static serves the pages. Without it (development, where Vite serves them) unknown addresses are 404.
	Static http.Handler

	q *db.Queries
}

type handler = func(http.ResponseWriter, *http.Request, *authz.Actor) error

func (s *Server) Handler() http.Handler {
	s.q = db.New(s.Pool)
	if s.Security == nil {
		s.Security = security.New(s.Pool)
	}
	r := chi.NewRouter()
	r.Use(httpx.Base, obs.Metrics)
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		// An address that is nobody's gets the page, which shows its own "not found". The API's and the
		// sign-in endpoints' addresses never do: a client expecting JSON must not receive a page.
		if p := r.URL.Path; s.Static == nil || strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/auth/") || strings.HasPrefix(p, "/internal/") {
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
		r.Use(httpx.SameOrigin(s.PublicURL), s.notBlocked)
		r.Get("/auth/login", httpx.Handler(s.Sessions.Login))
		r.Get("/auth/callback", httpx.Handler(s.Sessions.Callback))
		r.Post("/auth/logout", httpx.Handler(s.Sessions.Logout))
		r.With(s.keyOrSession).Route("/api/v1", s.routes)
	})
	return r
}

func (s *Server) routes(r chi.Router) {
	r.Get("/me", s.asPerson(s.me))

	r.Get("/monitoring/health", s.as(s.monitoringHealth))
	r.Get("/monitoring/history", s.as(s.monitoringHistory))
	r.Get("/monitoring/metrics", s.as(s.monitoringMetrics))
	r.Post("/monitoring/services/{name}/restart", s.asPerson(s.restartService))
	r.Get("/agent", s.as(s.agentStatus))
	r.Get("/agent/operations", s.as(s.agentOperations))
	r.Get("/agent/operations/{id}", s.as(s.agentOperation))
	r.Post("/agent/operations/{id}/retry", s.asPerson(s.retryOperation))

	r.Get("/drive/policy", s.as(s.drivePolicy))
	r.Put("/drive/policy", s.as(s.saveDrivePolicy))
	r.Get("/drive/report", s.as(s.driveReport))
	s.meetRoutes(r)
	r.Get("/organization", s.as(s.getOrganization))
	r.Put("/organization", s.as(s.putOrganization))
	r.Get("/departments", s.as(s.listDepartments))
	r.Post("/departments", s.as(s.createDepartment))
	r.Put("/departments/{id}", s.as(s.updateDepartment))
	r.Delete("/departments/{id}", s.as(s.deleteDepartment))

	r.Get("/people", s.as(s.listPeople))
	r.Post("/people", s.as(s.createPerson))
	r.Post("/people/import", s.as(s.importPeople))
	r.Get("/people/{id}", s.as(s.getPerson))
	r.Get("/people/{id}/access", s.as(s.getAccess))
	r.Put("/people/{id}", s.as(s.updatePerson))
	r.Post("/people/bulk/{verb:suspend|reactivate}", s.as(s.movePeople))
	r.Post("/people/{id}/{verb:suspend|reactivate|delete|restore}", s.as(s.movePerson))

	r.Post("/people/{id}/invite", s.as(s.invite))
	r.Post("/invitations", s.as(s.inviteNew))

	r.Get("/people/{id}/sign-in", s.as(s.personSignIn))
	r.Post("/people/{id}/unlock", s.as(s.unlock))
	r.Post("/people/{id}/password-reset", s.as(s.resetPassword))
	r.Post("/people/{id}/two-step", s.as(s.askTwoStep))
	r.Delete("/people/{id}/two-step/{method}", s.as(s.removeTwoStep))
	r.Delete("/people/{id}/links/{provider}", s.as(s.unlink))
	r.Get("/people/{id}/sessions", s.as(s.personSessions))
	r.Delete("/people/{id}/sessions", s.as(s.endPersonSessions))

	r.Get("/sign-in/overview", s.as(s.signInOverview))
	r.Get("/sign-in/settings", s.as(s.getSignIn))
	r.Put("/sign-in/settings", s.as(s.putSignIn))
	r.Get("/sign-in/history", s.as(s.signInHistory))
	r.Get("/sign-in/reconciliation", s.as(s.getReconciliation))
	r.Post("/sign-in/reconciliation", s.as(s.reconcileNow))
	r.Post("/sign-in/reconciliation/accounts/{account}/{verb:disable|remove}", s.as(s.closeUnknown))
	r.Get("/sign-in/history/export", s.as(s.exportSignIns))
	r.Get("/sessions", s.as(s.listSessions))
	r.Delete("/sessions", s.as(s.endAllSessions))
	r.Delete("/sessions/{id}", s.as(s.endSession))

	r.Get("/directories", s.as(s.listDirectories))
	r.Post("/directories", s.as(s.createDirectory))
	r.Post("/directories/test", s.as(s.testDirectory))
	r.Get("/directories/{id}", s.as(s.getDirectory))
	r.Put("/directories/{id}", s.as(s.updateDirectory))
	r.Delete("/directories/{id}", s.as(s.deleteDirectory))
	r.Post("/directories/{id}/sync", s.as(s.syncDirectory))
	r.Get("/apps", s.as(s.listInstalled))
	r.Get("/apps/{app}", s.as(s.getInstalled))
	r.Put("/apps/{app}/state", s.as(s.setInstalledState))
	r.Put("/apps/{app}/groups/{id}", s.as(s.setGroupAccess))
	r.Delete("/apps/{app}/groups/{id}", s.as(s.removeGroupAccess))
	r.Put("/apps/{app}/people/{id}", s.as(s.setPersonAccess))
	r.Delete("/apps/{app}/people/{id}", s.as(s.removePersonAccess))
	r.Get("/connected-apps", s.as(s.listConnected))
	r.Post("/connected-apps", s.as(s.createConnected))
	r.Post("/connected-apps/read", s.as(s.readConnected))
	r.Get("/connected-apps/{id}", s.as(s.getConnected))
	r.Put("/connected-apps/{id}", s.as(s.updateConnected))
	r.Delete("/connected-apps/{id}", s.as(s.deleteConnected))
	r.Post("/connected-apps/{id}/secret", s.as(s.replaceConnectedSecret))
	r.Get("/providers", s.as(s.listProviders))
	r.Post("/providers", s.as(s.createProvider))
	r.Post("/providers/read", s.as(s.readProvider))
	r.Get("/providers/{id}", s.as(s.getProvider))
	r.Put("/providers/{id}", s.as(s.updateProvider))
	r.Delete("/providers/{id}", s.as(s.deleteProvider))

	r.Get("/notifications", s.asPerson(s.listNotifications))
	r.Post("/notifications/read", s.asPerson(s.readNotifications))
	r.Get("/settings/domains", s.as(s.getDomains))
	r.Post("/settings/domains", s.as(s.changeSite))
	r.Get("/settings/notifications", s.as(s.getNotifications))
	r.Put("/settings/notifications", s.as(s.putNotifications))
	r.Get("/settings/notifications/deliveries", s.as(s.listDeliveries))
	r.Post("/settings/notifications/deliveries/{id}/resend", s.as(s.resendDelivery))
	r.Get("/settings/mail", s.as(s.getMail))
	r.Put("/settings/mail", s.as(s.putMail))
	r.Post("/settings/mail/test", s.as(s.testMail))
	r.Get("/settings/mail/templates", s.as(s.listMailTemplates))
	r.Put("/settings/mail/templates/{id:invitation|password_reset}/{lang:en|ar}", s.as(s.putMailTemplate))
	r.Delete("/settings/mail/templates/{id:invitation|password_reset}/{lang:en|ar}", s.as(s.restoreMailTemplate))

	r.Get("/groups", s.as(s.listGroups))
	r.Post("/groups", s.as(s.createGroup))
	r.Get("/groups/{id}", s.as(s.getGroup))
	r.Put("/groups/{id}", s.as(s.updateGroup))
	r.Delete("/groups/{id}", s.as(s.deleteGroup))
	r.Get("/groups/{id}/members", s.as(s.listMembers))
	r.Post("/groups/{id}/members", s.as(s.addMembers))
	r.Delete("/groups/{id}/members/{user}", s.as(s.removeMember))

	r.Get("/overview", s.as(s.getOverview))
	r.Get("/system", s.as(s.getSystem))
	r.Get("/security/overview", s.as(s.securityOverview))
	r.Get("/security/alerts", s.as(s.listAlerts))
	r.Get("/security/alerts/{id}", s.as(s.getAlert))
	r.Post("/security/alerts/{id}/close", s.as(s.closeAlert))
	r.Get("/security/networks", s.as(s.listNetworks))
	r.Post("/security/networks", s.as(s.addNetwork))
	r.Put("/security/networks/{id}", s.as(s.putNetwork))
	r.Delete("/security/networks/{id}", s.as(s.deleteNetwork))
	s.upkeepRoutes(r)
	r.Get("/security/authorities", s.as(s.listAuthorities))
	r.Post("/security/authorities/inspect", s.asPerson(s.inspectAuthorities))
	r.Post("/security/authorities", s.asPerson(s.addAuthorities))
	r.Post("/security/authorities/{fingerprint}/remove", s.asPerson(s.removeAuthority))
	r.Get("/reviews/current", s.as(s.getReview))
	r.Post("/reviews", s.as(s.startReview))
	r.Put("/reviews/{id}/items/{assignment}", s.as(s.decideReview))
	r.Post("/reviews/{id}/finish", s.as(s.finishReview))
	r.Get("/roles", s.as(s.listRoles))
	r.Post("/roles", s.as(s.createRole))
	r.Get("/roles/{id}", s.as(s.getRole))
	r.Put("/roles/{id}", s.as(s.updateRole))
	r.Delete("/roles/{id}", s.as(s.deleteRole))
	r.Get("/role-assignments", s.as(s.listAssignments))
	r.Post("/role-assignments", s.as(s.assign))
	r.Delete("/role-assignments/{id}", s.as(s.unassign))

	r.Get("/settings/api-keys", s.asPerson(s.listAPIKeys))
	r.Post("/settings/api-keys", s.asPerson(s.createAPIKey))
	r.Put("/settings/api-keys/access", s.asPerson(s.putAPIAccess))
	r.Delete("/settings/api-keys/{id}", s.asPerson(s.revokeAPIKey))

	r.Get("/settings/webhooks", s.as(s.listWebhooks))
	r.Post("/settings/webhooks", s.asPerson(s.createWebhook))
	r.Get("/settings/webhooks/{id}", s.as(s.getWebhook))
	r.Put("/settings/webhooks/{id}", s.as(s.putWebhook))
	r.Delete("/settings/webhooks/{id}", s.as(s.deleteWebhook))
	r.Post("/settings/webhooks/{id}/test", s.as(s.testWebhook))
	r.Post("/settings/webhooks/{id}/secret/show", s.asPerson(s.webhookSecret))
	r.Post("/settings/webhooks/{id}/secret", s.asPerson(s.newWebhookSecret))

	r.Get("/audit", s.as(s.listAudit))
	r.Get("/audit/export", s.as(s.exportAudit))
	r.Get("/audit/keep", s.as(s.getAuditKeep))
	r.Put("/audit/keep", s.as(s.putAuditKeep))
}

// as loads the administrator's current permissions and records refused changes.
func (s *Server) as(h handler) http.HandlerFunc {
	return httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		a, err := s.actor(r)
		if err != nil {
			return err
		}
		err = h(w, r, a)
		if used := a.Used(); err == nil && len(used) > 0 {
			ctx := context.WithoutCancel(r.Context())
			if terr := s.q.TouchAssignments(ctx, used); terr != nil {
				slog.WarnContext(ctx, "could not record that a role was used", "error", terr)
			}
		}
		var e *httpx.Error
		if r.Method != http.MethodGet && errors.As(err, &e) && e.Status == http.StatusForbidden && e.Code != "fresh_signin_required" {
			ctx := context.WithoutCancel(r.Context())
			if werr := audit.Write(ctx, s.q, a, audit.Event{Action: "access.denied", Type: "request", ResourceID: chi.URLParam(r, "id"), Outcome: "denied",
				Resource: r.Method + " " + chi.RouteContext(r.Context()).RoutePattern(), Context: map[string]any{"code": e.Code}}); werr != nil {
				slog.ErrorContext(ctx, "could not record a refused request", "error", werr)
			}
		}
		return err
	})
}

func (s *Server) actor(r *http.Request) (*authz.Actor, error) {
	if key, is := r.Context().Value(keyCtx{}).(*authz.Actor); is {
		return key, nil
	}
	ctx, ses := r.Context(), session.From(r.Context())
	id, err := uuid.Parse(ses.UserID)
	if err != nil { // An account that Riwaq did not create.
		return nil, httpx.E(http.StatusForbidden, "not_admin", "This account can't open Admin.")
	}
	if err := s.q.SignedIn(ctx, db.SignedInParams{ID: id, At: ses.AuthTime}); err != nil {
		return nil, err
	}
	ip := s.clientIP(r)
	nets, err := s.Security.Trusted(ctx)
	if err != nil {
		return nil, err
	}
	trusted := false
	for _, n := range nets {
		trusted = trusted || n.Contains(ip)
	}
	a, err := authz.Load(ctx, s.q, authz.Actor{ID: id, Name: ses.Name, IP: ip, AuthTime: ses.AuthTime, Trusted: trusted})
	if err != nil {
		return nil, err
	}
	if !a.IsAdmin() {
		return nil, httpx.E(http.StatusForbidden, "not_admin", "This account can't open Admin.")
	}
	return a, nil
}

// clientIP believes X-Forwarded-For only as far as our own proxies wrote it.
func (s *Server) clientIP(r *http.Request) netip.Addr {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	ip, _ := netip.ParseAddr(host)
	ip = ip.Unmap()
	ours := func(a netip.Addr) bool {
		for _, p := range s.Proxies {
			if p.Contains(a) {
				return true
			}
		}
		return false
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0 && ours(ip); i-- {
		next, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		ip = next.Unmap()
	}
	return ip
}

func pathID(r *http.Request, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, name))
	if err != nil {
		return id, httpx.ErrNotFound
	}
	return id, nil
}

// query reads optional parameters and collects everything that is wrong with them.
type query struct {
	r   *http.Request
	bad map[string]string
}

func params(r *http.Request) *query { return &query{r, map[string]string{}} }

func (q *query) text(name string) *string {
	if v := strings.TrimSpace(q.r.URL.Query().Get(name)); v != "" {
		return &v
	}
	return nil
}

func (q *query) str(name string) string {
	if v := q.text(name); v != nil {
		return *v
	}
	return ""
}

func (q *query) id(name string) *uuid.UUID {
	v := q.text(name)
	if v == nil {
		return nil
	}
	id, err := uuid.Parse(*v)
	if err != nil {
		q.bad[name] = "unknown"
	}
	return &id
}

func (q *query) time(name string) *time.Time {
	v := q.text(name)
	if v == nil {
		return nil
	}
	t, err := time.Parse(time.RFC3339, *v)
	if err != nil {
		q.bad[name] = "unknown"
	}
	return &t
}

func (q *query) int(name string, fallback, limit int) int {
	v := q.text(name)
	if v == nil {
		return fallback
	}
	n, err := strconv.Atoi(*v)
	if err != nil || n < 1 || n > limit {
		q.bad[name] = "out_of_range"
		return fallback
	}
	return n
}

func (q *query) page() (int, int) { return q.int("page", 1, 1_000_000), q.int("pageSize", 25, 100) }

func (q *query) err() error {
	if len(q.bad) > 0 {
		return httpx.Invalid(q.bad)
	}
	return nil
}

type list struct {
	Items any   `json:"items"`
	Total int64 `json:"total"`
}

// reply writes v, or returns err for the caller to handle.
func reply(w http.ResponseWriter, status int, v any, err error) error {
	if err == nil {
		httpx.JSON(w, status, v)
	}
	return err
}

func done(w http.ResponseWriter, err error) error {
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
	}
	return err
}
