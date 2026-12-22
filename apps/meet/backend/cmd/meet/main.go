// Command meet is Riwaq Meet's server:
//
//	meet migrate   applies the schema (as the database owner)
//	meet serve     serves the pages, sign-in, the meetings API and the live connections, and sends invitations
//	meet health    exits 0 when the server is ready (the image's health check)
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/valkey-io/valkey-go"

	"riwaq/common/directory"
	"riwaq/common/env"
	"riwaq/common/httpx"
	"riwaq/common/obs"
	"riwaq/common/pg"
	"riwaq/common/seal"
	"riwaq/common/session"
	"riwaq/meet/internal/api"
	"riwaq/meet/internal/db"
	"riwaq/meet/internal/limit"
	"riwaq/meet/internal/live"
	"riwaq/meet/internal/media"
	"riwaq/meet/internal/meetings"
	"riwaq/meet/migrations"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	commands := map[string]func(context.Context, *env.Reader) error{"migrate": migrate, "serve": serve, "health": health}
	run, ok := commands[cmd]
	if !ok {
		fmt.Fprintln(os.Stderr, "usage: meet migrate | serve | health")
		os.Exit(2)
	}
	e := &env.Reader{}
	obs.Logs("meet", e.String("LOG_LEVEL", "info"))
	if err := run(ctx, e); err != nil {
		slog.Error("stopped", "command", cmd, "error", err)
		os.Exit(1)
	}
}

// version is set when a release is built.
var version = "0.0.0-dev"

func migrate(ctx context.Context, e *env.Reader) error {
	url := e.Required("DATABASE_OWNER_URL")
	if err := e.Err(); err != nil {
		return err
	}
	return pg.Migrate(ctx, url, migrations.FS)
}

// builtin is the media server and relay installed with Meet, from the environment. Others are added in Admin.
type builtin struct {
	server      media.NodeConfig
	relayURLs   []string
	relaySecret string
}

func serve(ctx context.Context, e *env.Reader) error {
	publicURL := strings.TrimRight(e.Required("PUBLIC_URL"), "/")
	dbURL, kvAddr, kvPass := e.Required("DATABASE_URL"), e.Required("VALKEY_ADDR"), e.Required("VALKEY_PASSWORD")
	kcURL, issuer := e.Required("KEYCLOAK_URL"), e.Required("OIDC_ISSUER")
	clientSecret, key := e.Required("OIDC_CLIENT_SECRET"), e.Required("SESSION_KEY")
	feedURL, feedSecret := e.Required("DIRECTORY_URL"), e.Required("DIRECTORY_SECRET")
	maxAge, addr := e.Duration("SESSION_MAX_AGE", 30*24*time.Hour), e.String("LISTEN", ":8080")
	adminAddr := e.String("INTERNAL_LISTEN", ":8090")
	proxies := e.String("TRUSTED_PROXIES", "")
	// The media server installed with Meet (LiveKit): the address pages connect to, the one Meet calls on the
	// private network, and its key. Without it, meetings use direct connections only.
	var b builtin
	if lk := e.String("LIVEKIT_URL", ""); lk != "" {
		b.server = media.NodeConfig{Server: media.Server{ID: "builtin", URL: lk, API: e.Required("LIVEKIT_API_URL"),
			Key: e.Required("LIVEKIT_KEY"), Secret: e.Required("LIVEKIT_SECRET")},
			Name: "Built-in", Priority: 100, MaxPeople: e.Int("LIVEKIT_MAX_PEOPLE", 0), State: media.Active}
	}
	// Recording: Egress beside the built-in media server writes into a directory shared with Meet (RECORDINGS_DIR here,
	// EGRESS_RECORDINGS_DIR inside Egress), and Meet moves each finished file into the organizer's Drive through
	// Drive's private listener. Without both, recording is not offered.
	recDir, egressDir := e.String("RECORDINGS_DIR", ""), e.String("EGRESS_RECORDINGS_DIR", "/recordings")
	driveURL, driveSecret := e.String("DRIVE_INTERNAL_URL", ""), ""
	// The optional caption service: set when it is installed.
	captionsURL, captionsSecret := e.String("CAPTIONS_URL", ""), ""
	if captionsURL != "" {
		captionsSecret = e.Required("CAPTIONS_SECRET")
	}
	if driveURL != "" {
		driveSecret = e.Required("DRIVE_SECRET")
	}
	if b.server.ID != "" {
		b.server.Records = recDir != ""
	}
	// The relay installed with Meet (coturn), for people whose networks block direct connections.
	if t := e.String("TURN_URLS", ""); t != "" {
		b.relayURLs, b.relaySecret = strings.Split(t, ","), e.Required("TURN_SECRET")
	}
	if err := e.Err(); err != nil {
		return err
	}
	at, err := url.Parse(publicURL)
	if err != nil || at.Host == "" {
		return errors.New("PUBLIC_URL: not a full address")
	}
	build := "path"
	switch at.Path {
	case "/meet":
	case "":
		build = "domain"
	default:
		return fmt.Errorf("PUBLIC_URL: Meet is served under /meet or at the root of its own domain, not under %q", at.Path)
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
	if b.server.ID != "" && b.server.MaxPeople <= 0 {
		// Capacity is a measured number for the machine it runs on, not a guess: the installer measures it.
		return errors.New("LIVEKIT_MAX_PEOPLE: the number of people the built-in media server carries, at least 1")
	}
	if owner := e.String("DATABASE_OWNER_URL", ""); owner != "" {
		if err := pg.Migrate(ctx, owner, migrations.FS); err != nil {
			return err
		}
	}
	box, err := seal.New(key)
	if err != nil {
		return err
	}
	pool, err := pg.Open(ctx, dbURL, e.Int("DATABASE_MAX_CONNS", 10))
	if err != nil {
		return err
	}
	defer pool.Close()
	kv, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{kvAddr}, Username: e.String("VALKEY_USER", ""), Password: kvPass, DisableCache: true})
	if err != nil {
		return fmt.Errorf("valkey: %w", err)
	}
	defer kv.Close()
	var rooms *meetings.Rooms
	sessions, err := session.New(session.Config{App: "meet", BaseURL: publicURL, Issuer: issuer, InternalURL: kcURL + "/realms/riwaq",
		ClientID: "riwaq-meet", ClientSecret: clientSecret, MaxAge: maxAge,
		Ended: func(keys []string) { rooms.SessionsEnded(keys) }}, kv, box)
	if err != nil {
		return err
	}
	reader := &directory.Reader{Copy: directory.NewCopy(), Pool: pool, Feed: feedURL, Secret: feedSecret, Every: e.Duration("DIRECTORY_EVERY", 5*time.Second)}
	if err := reader.Load(ctx); err != nil {
		return fmt.Errorf("directory: %w", err)
	}
	go reader.Run(ctx)

	svc := &meetings.Service{Pool: pool, Directory: reader.Copy, PublicURL: publicURL}
	if err := svc.Recover(ctx); err != nil {
		return err
	}
	place := media.NewPlacement()
	var pages http.Handler
	if dir := e.String("STATIC_DIR", ""); dir != "" {
		if pages, err = httpx.Static(os.DirFS(filepath.Join(dir, build)), place.Origins); err != nil {
			return err
		}
	}
	relays := &media.LiveRelays{}
	rooms = &meetings.Rooms{Service: svc, Media: place, Relay: relays, Tickets: &live.Tickets{}, Log: slog.Default()}
	svc.Rooms = rooms
	place.Moved = rooms.ServerLost
	if driveURL != "" && recDir != "" {
		rooms.Recordings = &meetings.Recordings{Service: svc, Place: place, Drive: &meetings.Drive{URL: driveURL, Secret: driveSecret},
			Dir: recDir, EgressDir: egressDir, Log: slog.Default()}
		go rooms.Recordings.Run(ctx)
	}
	if captionsURL != "" {
		rooms.Captions = &meetings.Captions{URL: captionsURL, Secret: captionsSecret, Log: slog.Default()}
		go rooms.Captions.Run(ctx)
	}
	load := func(ctx context.Context) error { return loadMedia(ctx, db.New(pool), box, b, place, relays) }
	if err := load(ctx); err != nil {
		return err
	}
	go func() {
		// An administrator's change to the servers reaches running meetings within this time.
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := load(ctx); err != nil {
					slog.ErrorContext(ctx, "reading the media servers", "error", err)
				}
			}
		}
	}()
	go place.Watch(ctx, 5*time.Second)
	go rooms.Watch(ctx, 5*time.Second)
	client := &http.Client{Timeout: 30 * time.Second}
	go svc.Deliver(ctx, &meetings.AuditSender{URL: feedURL, Secret: feedSecret, Client: client},
		&meetings.MailSender{URL: feedURL, Secret: feedSecret, Client: client})
	go func() {
		if err := obs.ServeMetrics(ctx, e.String("METRICS_LISTEN", ""), e.String("METRICS_TOKEN", "")); err != nil {
			slog.ErrorContext(ctx, "metrics listener", "error", err)
		}
	}()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	private := make(chan error, 1)
	go func() {
		err := httpx.Serve(ctx, adminAddr, api.Internal(svc, place, box, feedSecret, load))
		stop()
		private <- err
	}()
	srv := &api.Server{Sessions: sessions, Directory: reader, Meetings: svc, Tickets: rooms.Tickets, Limits: &limit.Limiter{KV: kv},
		PublicURL: publicURL, Proxies: nets, Static: pages,
		Ready: func(ctx context.Context) error {
			if err := pool.Ping(ctx); err != nil {
				return err
			}
			if err := kv.Do(ctx, kv.B().Ping().Build()).Error(); err != nil {
				return err
			}
			if !reader.Ready() {
				return errors.New("the directory has not been read from Admin yet")
			}
			return nil
		}}
	slog.InfoContext(ctx, "serving", "address", addr, "version", version)
	err = httpx.Serve(ctx, addr, srv.Handler())
	stop()
	return errors.Join(err, <-private)
}

// loadMedia reads the media servers and relays: the built-in ones and those an administrator added.
func loadMedia(ctx context.Context, q *db.Queries, box *seal.Box, b builtin, place *media.Placement, relays *media.LiveRelays) error {
	servers, err := q.ListServers(ctx)
	if err != nil {
		return err
	}
	var cfgs []media.NodeConfig
	if b.server.ID != "" {
		cfgs = append(cfgs, b.server)
	}
	for _, s := range servers {
		secret, err := box.Open(s.ApiSecret, media.ServerSecret)
		if err != nil {
			slog.ErrorContext(ctx, "a media server's secret can't be read; it is not used", "server", s.Name)
			continue
		}
		cfgs = append(cfgs, media.NodeConfig{Server: media.Server{ID: s.ID.String(), URL: s.Url, API: s.ApiUrl, Key: s.ApiKey, Secret: string(secret)},
			Name: s.Name, Group: s.Grp, Priority: int(s.Priority), MaxPeople: int(s.MaxPeople), State: s.State})
	}
	place.Set(cfgs)
	rows, err := q.ListRelays(ctx)
	if err != nil {
		return err
	}
	var rs []media.RelayServer
	if len(b.relayURLs) > 0 {
		rs = append(rs, media.RelayServer{URLs: b.relayURLs, Secret: b.relaySecret})
	}
	for _, r := range rows {
		if !r.Enabled || r.Builtin {
			continue
		}
		var secret string
		if len(r.Secret) > 0 {
			plain, err := box.Open(r.Secret, media.RelaySecret)
			if err != nil {
				slog.ErrorContext(ctx, "a relay's secret can't be read; it is not used", "relay", r.Name)
				continue
			}
			secret = string(plain)
		}
		rs = append(rs, media.RelayServer{URLs: r.Urls, Secret: secret})
	}
	relays.Set(&media.Relays{Servers: rs})
	return nil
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
