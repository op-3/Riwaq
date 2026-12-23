// Command meet is Riwaq Meet's server:
//
//	meet migrate   applies the schema (as the database owner)
//	meet serve     serves the pages, sign-in, the meetings API and the live connections, and sends invitations
//	meet health    exits 0 when the server is ready (the image's health check)
//	meet media     tries the media server and the relay beside it at the address people use, and says what it found
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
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
	"riwaq/common/trust"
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
	commands := map[string]func(context.Context, *env.Reader) error{"migrate": migrate, "serve": serve, "health": health, "media": tryMedia}
	run, ok := commands[cmd]
	if !ok {
		fmt.Fprintln(os.Stderr, "usage: meet migrate | serve | health | media")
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
	// Media servers and relays of the organization may have certificates of its own authorities.
	media.Trusted = &trust.Store{Dir: e.String("TRUST_DIR", "")}
	http.DefaultTransport.(*http.Transport).DialTLSContext = media.Trusted.DialTLS
	// The media server installed with Meet (LiveKit): the address pages connect to, the one Meet calls on the
	// private network, and its key. Without it, meetings use direct connections only.
	var b builtin
	if lk := e.String("LIVEKIT_URL", ""); lk != "" {
		// "/media": under Meet's own address, where the web server passes it on.
		if rest, ok := strings.CutPrefix(publicURL, "http"); ok && strings.HasPrefix(lk, "/") {
			lk = "ws" + rest + lk
		}
		b.server = media.NodeConfig{Server: media.Server{ID: "builtin", URL: lk, API: e.Required("LIVEKIT_API_URL"),
			Key: e.Required("LIVEKIT_KEY"), Secret: e.Required("LIVEKIT_SECRET")},
			Metrics: e.String("LIVEKIT_METRICS_URL", ""), Name: "Built-in", Own: true, Priority: 100, MaxPeople: e.Int("LIVEKIT_MAX_PEOPLE", media.PeopleFor(runtime.NumCPU())), State: media.Active}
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
	if t := e.String("TURN_URLS", ""); t != "" && !strings.Contains(t, "::") { // "turn::3478": no address set yet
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
		return errors.New("LIVEKIT_MAX_PEOPLE: at least 1")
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
	rooms.GroupOf = place.GroupOf
	history := meetings.NewServerHistory(svc, place)
	place.Tell = history.Tell
	if driveURL != "" && recDir != "" {
		rooms.Recordings = &meetings.Recordings{Service: svc, Place: place, Drive: &meetings.Drive{URL: driveURL, Secret: driveSecret},
			Dir: recDir, EgressDir: egressDir, Log: slog.Default()}
		go rooms.Recordings.Run(ctx)
	}
	if captionsURL != "" {
		rooms.Captions = &meetings.Captions{URL: captionsURL, Secret: captionsSecret, Log: slog.Default(), Changed: rooms.CaptionsChanged}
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
	go place.WatchUsage(ctx, 10*time.Second)
	go history.Run(ctx, time.Minute)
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
		err := httpx.Serve(ctx, adminAddr, api.Internal(svc, place, relays, box, feedSecret, load))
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
		set, err := meetings.Builtin(ctx, q)
		if err != nil {
			return err
		}
		cfgs = append(cfgs, set.Apply(b.server))
	}
	for _, s := range servers {
		secret, err := box.Open(s.ApiSecret, media.ServerSecret)
		if err != nil {
			slog.ErrorContext(ctx, "a media server's secret can't be read; it is not used", "server", s.Name)
			continue
		}
		cfgs = append(cfgs, media.NodeConfig{Server: media.Server{ID: s.ID.String(), URL: s.Url, API: s.ApiUrl, Key: s.ApiKey, Secret: string(secret)},
			Name: s.Name, Group: s.Grp, Priority: int(s.Priority), MaxPeople: int(s.MaxPeople), State: s.State, Metrics: s.MetricsUrl})
	}
	place.Set(cfgs)
	how, groups, err := meetings.Balancing(ctx, q)
	if err != nil {
		return err
	}
	place.Choose(how, groups)
	rows, err := q.ListRelays(ctx)
	if err != nil {
		return err
	}
	var rs []media.RelayServer
	if len(b.relayURLs) > 0 {
		rs = append(rs, media.RelayServer{URLs: b.relayURLs, Secret: b.relaySecret, Own: true})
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

// tryMedia is what the Agent runs after an installation: whether the media server's TCP port and the relay answer at
// the address people use, asked from inside this server. It never fails the installation: a router may not lead a
// server back to its own public address, and only somebody outside can say for certain that a port is open to them.
func tryMedia(ctx context.Context, e *env.Reader) error {
	ip, urls, secret := e.String("MEDIA_ADDRESS", ""), e.String("TURN_URLS", ""), e.String("TURN_SECRET", "")
	if ip == "" || secret == "" {
		return errors.New("MEDIA_ADDRESS and TURN_SECRET are not set")
	}
	if e.String("LIVEKIT_URL", "") != "" {
		at := net.JoinHostPort(ip, e.String("MEDIA_TCP_PORT", "7881"))
		conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", at)
		if err != nil {
			fmt.Printf("media tcp %s not_reached\n", at)
		} else {
			conn.Close()
			fmt.Printf("media tcp %s ok\n", at)
		}
	}
	for _, r := range (media.RelayServer{URLs: strings.Split(urls, ","), Secret: secret}).Test(ctx) {
		if r.OK {
			fmt.Printf("relay %s ok\n", r.URL)
		} else {
			fmt.Printf("relay %s %s\n", r.URL, r.Error)
		}
	}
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
