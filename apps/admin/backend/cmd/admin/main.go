// Command admin is the Riwaq Admin backend.
//
//	admin migrate     apply database migrations (as the owner role)
//	admin provision   create or update the Keycloak realm
//	admin setup       create the organization and first administrator from JSON on standard input
//	admin serve       run the server
//	admin health      exit 0 when the local server answers (container health check)
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/prometheus/client_golang/prometheus"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/valkey-io/valkey-go"

	"riwaq/admin/internal/agent"
	"riwaq/admin/internal/api"
	"riwaq/admin/internal/apikeys"
	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/connected"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/directory"
	"riwaq/admin/internal/drivereport"
	"riwaq/admin/internal/federation"
	"riwaq/admin/internal/feed"
	"riwaq/admin/internal/history"
	"riwaq/admin/internal/installed"
	"riwaq/admin/internal/keycloak"
	"riwaq/admin/internal/mail"
	"riwaq/admin/internal/meetadmin"
	"riwaq/admin/internal/notify"
	"riwaq/admin/internal/overview"
	"riwaq/admin/internal/people"
	"riwaq/admin/internal/providers"
	"riwaq/admin/internal/security"
	"riwaq/admin/internal/setup"
	"riwaq/admin/internal/signin"
	"riwaq/admin/internal/updates"
	"riwaq/admin/internal/webhooks"
	"riwaq/admin/internal/wizard"
	"riwaq/admin/migrations"
	"riwaq/agent/release"
	"riwaq/common/env"
	"riwaq/common/httpx"
	"riwaq/common/obs"
	"riwaq/common/pg"
	"riwaq/common/seal"
	"riwaq/common/session"
	"riwaq/common/trust"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	commands := map[string]func(context.Context, *env.Reader) error{"migrate": migrate, "provision": provision, "setup": runSetup, "serve": serve, "health": health, "app": app, "wizard": runWizard}
	run, ok := commands[cmd]
	if !ok {
		fmt.Fprintln(os.Stderr, "usage: admin migrate | provision | setup | serve | health | app | wizard")
		os.Exit(2)
	}
	e := &env.Reader{}
	obs.Logs("admin", e.String("LOG_LEVEL", "info"))
	if err := run(ctx, e); err != nil {
		slog.Error("stopped", "command", cmd, "error", err)
		os.Exit(1)
	}
}

// version is set when a release is built.
var version = "0.0.0-dev"

// app records a product that the installer put on this server, or forgets one it removed:
//
//	admin app register <id> <version> < manifest.json
//	admin app remove <id>
//	admin app secret <id> < secret       what the product shows to read the directory; at least 32 characters
func app(ctx context.Context, e *env.Reader) error {
	url := e.Required("DATABASE_URL")
	if err := e.Err(); err != nil {
		return err
	}
	args := os.Args[2:]
	register := len(args) == 3 && args[0] == "register"
	if !register && !(len(args) == 2 && (args[0] == "remove" || args[0] == "secret")) {
		return errors.New("usage: admin app register <id> <version> < manifest.json | admin app remove <id> | admin app secret <id> < secret")
	}
	if args[0] == "secret" {
		raw, err := io.ReadAll(io.LimitReader(os.Stdin, 1024))
		if err != nil {
			return errors.New("app: the secret on standard input can't be read")
		}
		pool, err := pg.Open(ctx, url, 2)
		if err != nil {
			return err
		}
		defer pool.Close()
		return feed.New(pool).SetSecret(ctx, args[1], strings.TrimSpace(string(raw)))
	}
	var m installed.Manifest
	if register {
		d := json.NewDecoder(os.Stdin)
		d.DisallowUnknownFields()
		if err := d.Decode(&m); err != nil {
			return fmt.Errorf("app: the manifest on standard input can't be read: %w", err)
		}
	}
	pool, err := pg.Open(ctx, url, 2)
	if err != nil {
		return err
	}
	defer pool.Close()
	if register {
		apps := installed.New(pool)
		if apps.Addresses, err = installed.ParseAddresses(e.String("APP_ADDRESSES", "")); err != nil {
			return err
		}
		return apps.Register(ctx, args[1], args[2], m, false)
	}
	return installed.New(pool).Unregister(ctx, args[1])
}

func migrate(ctx context.Context, e *env.Reader) error {
	url := e.Required("DATABASE_OWNER_URL")
	if err := e.Err(); err != nil {
		return err
	}
	return pg.Migrate(ctx, url, migrations.FS)
}

func provision(ctx context.Context, e *env.Reader) error {
	base := e.Required("KEYCLOAK_URL")
	bootID, bootSecret := e.Required("KEYCLOAK_BOOTSTRAP_ID"), e.Required("KEYCLOAK_BOOTSTRAP_SECRET")
	cfg := keycloak.Config{
		ServiceClientID: "riwaq-service", ServiceSecret: e.Required("KEYCLOAK_SERVICE_SECRET"),
		DefaultLang: e.String("DEFAULT_LANG", "en"), LoginTheme: e.String("LOGIN_THEME", "riwaq"),
		Apps: []keycloak.App{{ClientID: "riwaq-admin", Secret: e.Required("OIDC_CLIENT_SECRET"), BaseURL: e.Required("PUBLIC_URL"), InternalURL: e.Required("INTERNAL_URL")}},
	}
	if portal := e.String("PORTAL_URL", ""); portal != "" {
		cfg.Apps = append(cfg.Apps, keycloak.App{ClientID: "riwaq-portal", Secret: e.Required("PORTAL_OIDC_CLIENT_SECRET"), BaseURL: strings.TrimRight(portal, "/"),
			InternalURL: e.String("PORTAL_INTERNAL_URL", "http://portal:8080")})
	}
	// Drive, once installed: the installation then has its address and its client's secret.
	if drive := e.String("DRIVE_URL", ""); drive != "" {
		cfg.Apps = append(cfg.Apps, keycloak.App{ClientID: "riwaq-drive", Secret: e.Required("DRIVE_OIDC_CLIENT_SECRET"), BaseURL: strings.TrimRight(drive, "/"),
			InternalURL: e.String("DRIVE_INTERNAL_URL", "http://drive:8080")})
	}
	// Meet, in the same way.
	if meet := e.String("MEET_URL", ""); meet != "" {
		cfg.Apps = append(cfg.Apps, keycloak.App{ClientID: "riwaq-meet", Secret: e.Required("MEET_OIDC_CLIENT_SECRET"), BaseURL: strings.TrimRight(meet, "/"),
			InternalURL: e.String("MEET_INTERNAL_URL", "http://meet:8080")})
	}
	if err := e.Err(); err != nil {
		return err
	}
	kc, err := keycloak.Bootstrap(ctx, base, bootID, bootSecret)
	if err != nil {
		return err
	}
	return kc.Provision(ctx, cfg)
}

func runSetup(ctx context.Context, e *env.Reader) error {
	url := e.Required("DATABASE_URL")
	kc := keycloak.New(e.Required("KEYCLOAK_URL"), "riwaq-service", e.Required("KEYCLOAK_SERVICE_SECRET"))
	if err := e.Err(); err != nil {
		return err
	}
	var in setup.Input
	d := json.NewDecoder(os.Stdin)
	d.DisallowUnknownFields()
	if err := d.Decode(&in); err != nil {
		return errors.New("setup: standard input is not the expected JSON") // err could repeat a value
	}
	pool, err := pg.Open(ctx, url, 2)
	if err != nil {
		return err
	}
	defer pool.Close()
	return setup.Run(ctx, pool, kc, in)
}

func serve(ctx context.Context, e *env.Reader) error {
	publicURL := strings.TrimRight(e.Required("PUBLIC_URL"), "/")
	dbURL, kvAddr, kvPass := e.Required("DATABASE_URL"), e.Required("VALKEY_ADDR"), e.Required("VALKEY_PASSWORD")
	kcURL, issuer := e.Required("KEYCLOAK_URL"), e.Required("OIDC_ISSUER")
	clientSecret, serviceSecret, key := e.Required("OIDC_CLIENT_SECRET"), e.Required("KEYCLOAK_SERVICE_SECRET"), e.Required("SESSION_KEY")
	maxAge, addr, proxies := e.Duration("SESSION_MAX_AGE", 30*24*time.Hour), e.String("LISTEN", ":8080"), e.String("TRUSTED_PROXIES", "")
	if err := e.Err(); err != nil {
		return err
	}
	var nets []netip.Prefix
	for p := range strings.SplitSeq(proxies, ",") {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		n, err := netip.ParsePrefix(p)
		if err != nil {
			return fmt.Errorf("TRUSTED_PROXIES: %w", err)
		}
		nets = append(nets, n)
	}
	// Admin lives under /admin/ of a shared domain or at the root of its own. Its pages are built for each.
	at, err := url.Parse(publicURL)
	if err != nil {
		return fmt.Errorf("PUBLIC_URL: %w", err)
	}
	// door is Admin's address as a path on its own host. A product never registers an address elsewhere.
	build, door := "path", "/admin/"
	switch at.Path {
	case "/admin":
	case "":
		build, door = "domain", "/"
	default:
		return fmt.Errorf("PUBLIC_URL: Admin is served under /admin or at the root of its own domain, not under %q", at.Path)
	}
	var pages http.Handler
	if dir := e.String("STATIC_DIR", ""); dir != "" {
		if pages, err = httpx.Static(os.DirFS(filepath.Join(dir, build))); err != nil {
			return err
		}
	}
	box, err := seal.New(key)
	if err != nil {
		return err
	}
	pool, err := pg.Open(ctx, dbURL, e.Int("DATABASE_MAX_CONNS", 15))
	if err != nil {
		return err
	}
	defer pool.Close()
	kv, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{kvAddr}, Username: e.String("VALKEY_USER", ""), Password: kvPass, DisableCache: true})
	if err != nil {
		return fmt.Errorf("valkey: %w", err)
	}
	defer kv.Close()
	sessions, err := session.New(session.Config{App: "admin", BaseURL: publicURL, Issuer: issuer, InternalURL: kcURL + "/realms/" + keycloak.Realm,
		ClientID: "riwaq-admin", ClientSecret: clientSecret, MaxAge: maxAge, // The policy in Keycloak normally ends a session much earlier.
		SignedIn: func(ctx context.Context, sid, userAgent string) {
			if err := db.New(pool).AddDevice(ctx, db.AddDeviceParams{SessionID: sid, UserAgent: strings.ToValidUTF8(userAgent[:min(len(userAgent), 400)], "")}); err != nil {
				slog.WarnContext(ctx, "the browser of a session was not recorded", "error", err)
			}
		}}, kv, box)
	if err != nil {
		return err
	}
	ps, kc := people.New(pool), keycloak.New(kcURL, "riwaq-service", serviceSecret)
	// The organization's own certificate authorities, written by the Agent (TRUST_DIR is unset in development).
	trusted := &trust.Store{Dir: e.String("TRUST_DIR", "")}
	fs := federation.New(pool, kc, ps.Nudge)
	fs.Trust = trusted
	// The two services that are always there. Other products are recorded when they are installed (`admin app`).
	apps := installed.New(pool)
	if apps.Addresses, err = installed.ParseAddresses(e.String("APP_ADDRESSES", "")); err != nil {
		return err
	}
	if err := apps.Register(ctx, "admin", version, installed.Manifest{URL: door}, true); err != nil {
		return err
	}
	// The sign-in service's version is the one it reports itself, once it answers (see RunVersion).
	if err := apps.RegisterKeepingVersion(ctx, "sso", installed.Manifest{}, true); err != nil {
		return err
	}
	// Portal is part of every installation that names its address: a core service at the root of the site.
	if e.String("PORTAL_URL", "") != "" {
		if err := apps.RegisterKeepingVersion(ctx, "portal", installed.Manifest{URL: "/"}, true); err != nil {
			return err
		}
	}
	// Admin's and Portal's sign-in clients follow the addresses in the settings, which change when the installation's
	// address is changed (site.change): their callback and logout addresses are put in step at every start.
	own := []keycloak.App{{ClientID: "riwaq-admin", Secret: clientSecret, BaseURL: publicURL, InternalURL: e.Required("INTERNAL_URL")}}
	if portal := strings.TrimRight(e.String("PORTAL_URL", ""), "/"); portal != "" && e.String("PORTAL_OIDC_CLIENT_SECRET", "") != "" {
		own = append(own, keycloak.App{ClientID: "riwaq-portal", Secret: e.String("PORTAL_OIDC_CLIENT_SECRET", ""), BaseURL: portal, InternalURL: e.String("PORTAL_INTERNAL_URL", "http://portal:8080")})
	}
	for _, app := range own {
		if err := e.Err(); err != nil {
			return err
		}
		if err := kc.EnsureApp(ctx, app); err != nil {
			return fmt.Errorf("the sign-in client %s: %w", app.ClientID, err)
		}
	}
	// Drive is part of the installation once the Agent has installed it, which gives it an address. Its sign-in client
	// is made here, with Admin's own service account.
	if drive := strings.TrimRight(e.String("DRIVE_URL", ""), "/"); drive != "" {
		if err := apps.RegisterKeepingVersion(ctx, "drive", installed.Manifest{URL: "/drive/"}, false); err != nil {
			return err
		}
		app := keycloak.App{ClientID: "riwaq-drive", Secret: e.Required("DRIVE_OIDC_CLIENT_SECRET"), BaseURL: drive, InternalURL: e.String("DRIVE_INTERNAL_URL", "http://drive:8080")}
		if err := e.Err(); err != nil {
			return err
		}
		if err := kc.EnsureApp(ctx, app); err != nil {
			return fmt.Errorf("Drive's sign-in client: %w", err)
		}
	}
	// Meet in the same way.
	if meet := strings.TrimRight(e.String("MEET_URL", ""), "/"); meet != "" {
		if err := apps.RegisterKeepingVersion(ctx, "meet", installed.Manifest{URL: "/meet/"}, false); err != nil {
			return err
		}
		app := keycloak.App{ClientID: "riwaq-meet", Secret: e.Required("MEET_OIDC_CLIENT_SECRET"), BaseURL: meet, InternalURL: e.String("MEET_INTERNAL_URL", "http://meet:8080")}
		if err := e.Err(); err != nil {
			return err
		}
		if err := kc.EnsureApp(ctx, app); err != nil {
			return fmt.Errorf("Meet's sign-in client: %w", err)
		}
	}
	// A product the Agent has removed has no address any more. It is forgotten here with its access list and its sign-in
	// client, so that nobody signs in to it and Portal no longer shows it.
	gone := installed.NotInstalled(e.String("APP_ADDRESSES", ""))
	for _, id := range gone {
		if err := apps.Unregister(ctx, id); errors.Is(err, httpx.ErrNotFound) {
			continue
		} else if err != nil {
			return err
		}
		if err := kc.RemoveApp(ctx, "riwaq-"+id); err != nil {
			return fmt.Errorf("removing the sign-in client of %s: %w", id, err)
		}
		slog.InfoContext(ctx, "a removed product was forgotten", "app", id)
	}
	// The secrets with which products read the directory, as the installation generated them: "id=secret,...".
	// A product that is not installed has an empty one.
	driveSecret, meetSecret := "", ""
	for pair := range strings.SplitSeq(e.String("FEED_SECRETS", ""), ",") {
		if pair = strings.TrimSpace(pair); pair == "" {
			continue
		}
		id, secret, ok := strings.Cut(pair, "=")
		if !ok {
			return errors.New("FEED_SECRETS: each entry is id=secret")
		}
		if secret == "" || slices.Contains(gone, id) { // a removed product's secret stays with its data
			continue
		}
		if err := feed.New(pool).SetSecret(ctx, id, secret); err != nil {
			return fmt.Errorf("FEED_SECRETS: %s: %w", id, err)
		}
		switch id {
		case "drive":
			driveSecret = secret
		case "meet":
			meetSecret = secret
		}
	}
	// Drive's figures come from its private listener, with the secret Drive itself checks.
	var driveAdmin *drivereport.Client
	if driveSecret != "" {
		driveAdmin = &drivereport.Client{URL: e.String("DRIVE_ADMIN_URL", "http://drive:8090"), Secret: driveSecret, HTTP: &http.Client{Timeout: 30 * time.Second}}
	}
	// Meet's pages work the same way. Without Meet, they say that it is not installed.
	meetAdmin := &meetadmin.Service{Pool: pool, PublicURL: publicURL}
	if meetSecret != "" {
		meetAdmin.Meet = &meetadmin.Client{URL: e.String("MEET_ADMIN_URL", "http://meet:8090"), Secret: meetSecret, HTTP: &http.Client{Timeout: 30 * time.Second}}
	}
	dir := directory.New(pool)
	sec := security.New(pool)
	post := mail.New(pool, box, kc)
	post.Trust = trusted
	told := notify.New(pool, post, publicURL)
	hooks := webhooks.New(pool, box)
	hooks.Trust = trusted
	told.Events = hooks.Queue
	sec.Tell = told.SecurityAlerts
	// What the first page asks when it is opened. Keycloak counts as answering when it serves the realm's description.
	sso := &http.Client{Timeout: 3 * time.Second}
	first := overview.New(pool, apps,
		overview.Check{ID: "database", Run: pool.Ping},
		overview.Check{ID: "sessions", Run: func(ctx context.Context) error { return kv.Do(ctx, kv.B().Ping().Build()).Error() }},
		overview.Check{ID: "sso", Run: func(ctx context.Context) error {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(kcURL, "/")+"/realms/riwaq/.well-known/openid-configuration", nil)
			if err != nil {
				return err
			}
			res, err := sso.Do(req)
			if err != nil {
				return err
			}
			res.Body.Close()
			if res.StatusCode != http.StatusOK {
				return fmt.Errorf("keycloak answered %d", res.StatusCode)
			}
			return nil
		}})
	agentClient := agent.New(e.String("AGENT_SOCKET", ""), e.String("AGENT_TOKEN_FILE", ""))
	if e.String("AGENT_SOCKET", "") != "" {
		prometheus.MustRegister(agent.Collector{C: agentClient})
	}
	keys, err := release.TrustedKeys()
	if err != nil {
		return err
	}
	upd := updates.New(pool, agentClient, updates.Config{Repository: e.String("RELEASE_REPOSITORY", ""), API: e.String("RELEASE_API", ""), Keys: keys,
		Upload: filepath.Join(filepath.Dir(e.String("AGENT_SOCKET", "/run/riwaq/agent.sock")), "upload")})
	agentAdmin := agentService(pool, agentClient, e, trusted)
	srv := &api.Server{Pool: pool, Installed: apps, Federation: fs, Providers: providers.New(pool, kc, issuer), Connected: connected.New(pool, kc, issuer, []connected.BuiltIn{{Name: "Riwaq Admin", ClientID: "riwaq-admin"}}, ps.Nudge), Sessions: sessions, People: ps, Identity: kc, Overview: first, Directory: dir, Security: sec, Mail: post, Notify: told, APIKeys: apikeys.New(pool), Webhooks: hooks, SignIn: signin.New(pool, kc, ps.Nudge), PublicURL: publicURL, Version: version, Proxies: nets,
		Static: pages,
		// Without AGENT_SOCKET (a development machine) the pages say that there is no Agent.
		Agent:   agentAdmin,
		Updates: upd, Drive: driveAdmin, Meet: meetAdmin, History: &history.Client{URL: e.String("PROMETHEUS_URL", ""), HTTP: &http.Client{Timeout: 15 * time.Second}},
		Ready: func(ctx context.Context) error {
			return errors.Join(pool.Ping(ctx), kv.Do(ctx, kv.B().Ping().Build()).Error())
		}}

	// If either listener can't start or stops, everything stops: half a server must not look healthy.
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var wg sync.WaitGroup
	wg.Go(func() { ps.Run(ctx, kc) })
	if meetAdmin.Meet != nil {
		wg.Go(func() { meetAdmin.Run(ctx, 20*time.Second) })
	}
	wg.Go(func() { apps.RunVersion(ctx, "sso", installed.Manifest{}, kc.Version) })
	// Portal's, Drive's and Meet's versions are the ones the installed release names; only the Agent reads it.
	if agentClient != nil {
		wg.Go(func() { agentAdmin.RunReconcile(ctx) })
		// Administrators are told of a newer release, and of an update, backup or restore that failed.
		wg.Go(func() {
			told.Watch(ctx, notify.Watched{Newer: upd.Newer, Operations: func(ctx context.Context, family string) ([]agent.Operation, error) {
				return agentClient.Operations(ctx, family, "", 30)
			}})
		})
		wg.Go(func() {
			apps.RunReleaseVersions(ctx, []string{"portal", "drive", "meet"}, func(ctx context.Context) (map[string]string, error) {
				st, err := agentClient.Status(ctx)
				if err != nil || st.Release == nil {
					return nil, errors.Join(err, errors.New("the Agent reads no installed release"))
				}
				out := map[string]string{}
				for name, c := range st.Release.Components {
					out[name] = c.Version
				}
				return out, nil
			})
		})
	}
	wg.Go(func() { fs.Run(ctx) })
	// The change feed for the other products has a listener of its own, which the public proxy never reaches.
	changes, internal := feed.New(pool), make(chan error, 1)
	wg.Go(func() { changes.Run(ctx) })
	wg.Go(func() { audit.Run(ctx, pool) })
	wg.Go(func() { ps.RunPurge(ctx) })
	wg.Go(func() { ps.RunReconcile(ctx, kc) })
	wg.Go(func() { sec.RunAlerts(ctx) })
	wg.Go(func() { told.Run(ctx) })
	wg.Go(func() { hooks.Run(ctx) })
	wg.Go(func() { post.RunTemplates(ctx) })
	wg.Go(func() { dir.RunReviews(ctx) })
	if e.String("AGENT_SOCKET", "") != "" {
		wg.Go(func() { upd.Run(ctx) })
	}
	go func() {
		// Prometheus reads them on the metrics network; a metrics listener that fails does not stop the service.
		if err := obs.ServeMetrics(ctx, e.String("METRICS_LISTEN", ""), e.String("METRICS_TOKEN", "")); err != nil {
			slog.ErrorContext(ctx, "metrics listener", "error", err)
		}
	}()
	if private := e.String("INTERNAL_LISTEN", ""); private != "" {
		go func() { internal <- httpx.Serve(ctx, private, changes.Handler()); stop() }()
	} else {
		slog.InfoContext(ctx, "INTERNAL_LISTEN is not set: other products can't read the directory")
		internal <- nil
	}
	err = httpx.Serve(ctx, addr, srv.Handler())
	stop()
	err = errors.Join(err, <-internal)
	wg.Wait()
	return err
}

// agentService is Admin's side of the Agent. New certificate authorities are left next to the Agent's socket.
func agentService(pool *pgxpool.Pool, c *agent.Client, e *env.Reader, trusted *trust.Store) *agent.Admin {
	socket := e.String("AGENT_SOCKET", "")
	s := agent.NewService(pool, c)
	s.Store = trusted
	s.AdminURL, s.PortalURL = e.String("PUBLIC_URL", ""), e.String("PORTAL_URL", "")
	s.SSOURL, s.DriveURL, s.MeetURL, s.TLS = e.String("SSO_URL", ""), e.String("DRIVE_URL", ""), e.String("MEET_URL", ""), e.String("SITE_TLS", "")
	if socket != "" {
		s.Upload = filepath.Join(filepath.Dir(socket), "upload")
	}
	return s
}

// runWizard serves the setup wizard. It needs the database, but neither a final address nor a set-up
// sign-in service: it creates them.
func runWizard(ctx context.Context, e *env.Reader) error {
	owner, dbURL, key, codeHash := e.Required("DATABASE_OWNER_URL"), e.Required("DATABASE_URL"), e.Required("SESSION_KEY"), e.Required("SETUP_CODE_HASH")
	cfg := wizard.Config{CodeHash: codeHash, Version: version, Run: e.String("SETUP_RUN", "/run/riwaq"),
		KeycloakURL: e.Required("KEYCLOAK_URL"), AdminInternal: e.String("ADMIN_INTERNAL_URL", "http://admin:8080"),
		BootstrapID: e.Required("KEYCLOAK_BOOTSTRAP_ID"), BootstrapKey: e.Required("KEYCLOAK_BOOTSTRAP_SECRET"),
		ServiceSecret: e.Required("KEYCLOAK_SERVICE_SECRET"), ClientSecret: e.Required("OIDC_CLIENT_SECRET"),
		PortalSecret: e.String("PORTAL_OIDC_CLIENT_SECRET", ""), PortalInternal: e.String("PORTAL_INTERNAL_URL", "http://portal:8080")}
	addr := e.String("LISTEN", ":8080")
	if err := e.Err(); err != nil {
		return err
	}
	if err := pg.Migrate(ctx, owner, migrations.FS); err != nil {
		return err
	}
	box, err := seal.New(key)
	if err != nil {
		return err
	}
	pool, err := pg.Open(ctx, dbURL, 5)
	if err != nil {
		return err
	}
	defer pool.Close()
	// An installation that has an administrator was set up some other way: nobody may claim it here.
	if n, err := db.New(pool).CountSuperAdmins(ctx); err != nil {
		return err
	} else if st, err := db.New(pool).SetupState(ctx); err != nil {
		return err
	} else if n > 0 && st.Phase != "done" && st.Phase != "installing" && st.Phase != "failed" {
		return errors.New("wizard: this installation already has a super administrator; setup is closed")
	}
	var pages http.Handler
	if dir := e.String("STATIC_DIR", ""); dir != "" {
		if pages, err = httpx.Static(os.DirFS(filepath.Join(dir, "domain"))); err != nil {
			return err
		}
	}
	w := wizard.New(cfg, pool, box, agent.New(e.String("AGENT_SOCKET", ""), e.String("AGENT_TOKEN_FILE", "")), pages)
	if err := w.Interrupted(ctx); err != nil {
		return err
	}
	return httpx.Serve(ctx, addr, w.Handler())
}

func health(ctx context.Context, e *env.Reader) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	addr := e.String("LISTEN", ":8080")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1"+addr[strings.LastIndexByte(addr, ':'):]+"/readyz", nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", res.StatusCode)
	}
	return nil
}
