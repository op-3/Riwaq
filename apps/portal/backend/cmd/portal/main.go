// Command portal is Riwaq Portal's server:
//
//	portal migrate   applies the schema (as the database owner)
//	portal serve     serves the pages, sign-in and the API
//	portal health    exits 0 when the server is ready (the image's health check)
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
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
	"riwaq/portal/internal/api"
	"riwaq/portal/migrations"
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
		fmt.Fprintln(os.Stderr, "usage: portal migrate | serve | health")
		os.Exit(2)
	}
	e := &env.Reader{}
	obs.Logs("portal", e.String("LOG_LEVEL", "info"))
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

func serve(ctx context.Context, e *env.Reader) error {
	publicURL := strings.TrimRight(e.Required("PUBLIC_URL"), "/")
	dbURL, kvAddr, kvPass := e.Required("DATABASE_URL"), e.Required("VALKEY_ADDR"), e.Required("VALKEY_PASSWORD")
	kcURL, issuer := e.Required("KEYCLOAK_URL"), e.Required("OIDC_ISSUER")
	clientSecret, key := e.Required("OIDC_CLIENT_SECRET"), e.Required("SESSION_KEY")
	feedURL, feedSecret := e.Required("DIRECTORY_URL"), e.Required("DIRECTORY_SECRET")
	maxAge, addr := e.Duration("SESSION_MAX_AGE", 30*24*time.Hour), e.String("LISTEN", ":8080")
	health, err := parseHealth(e.String("APP_HEALTH", ""))
	if err != nil {
		return err
	}
	if err := e.Err(); err != nil {
		return err
	}
	// Portal is at the root of the shared domain or of its own: one build of the pages serves both.
	if at, err := url.Parse(publicURL); err != nil || at.Host == "" || (at.Path != "" && at.Path != "/") {
		return errors.New("PUBLIC_URL: Portal is served at the root of its address")
	}
	// On a first start the schema is created here; an update runs "portal migrate" before it starts the new version.
	if owner := e.String("DATABASE_OWNER_URL", ""); owner != "" {
		if err := pg.Migrate(ctx, owner, migrations.FS); err != nil {
			return err
		}
	}
	var pages http.Handler
	if dir := e.String("STATIC_DIR", ""); dir != "" {
		if pages, err = httpx.Static(os.DirFS(filepath.Clean(dir))); err != nil {
			return err
		}
	}
	box, err := seal.New(key)
	if err != nil {
		return err
	}
	pool, err := pg.Open(ctx, dbURL, e.Int("DATABASE_MAX_CONNS", 5))
	if err != nil {
		return err
	}
	defer pool.Close()
	kv, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{kvAddr}, Username: e.String("VALKEY_USER", ""), Password: kvPass, DisableCache: true})
	if err != nil {
		return fmt.Errorf("valkey: %w", err)
	}
	defer kv.Close()
	sessions, err := session.New(session.Config{App: "portal", BaseURL: publicURL, Issuer: issuer, InternalURL: kcURL + "/realms/riwaq",
		ClientID: "riwaq-portal", ClientSecret: clientSecret, MaxAge: maxAge}, kv, box)
	if err != nil {
		return err
	}
	reader := &directory.Reader{Copy: directory.NewCopy(), Pool: pool, Feed: feedURL, Secret: feedSecret, Every: e.Duration("DIRECTORY_EVERY", 5*time.Second)}
	// The copy kept in the database decides at once after a restart, whether Admin answers or not.
	if err := reader.Load(ctx); err != nil {
		return fmt.Errorf("directory: %w", err)
	}
	go reader.Run(ctx)
	srv := &api.Server{Sessions: sessions, Directory: reader, PublicURL: publicURL, Health: health, Static: pages,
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
	go func() {
		// Prometheus reads them on the metrics network; a metrics listener that fails does not stop the service.
		if err := obs.ServeMetrics(ctx, e.String("METRICS_LISTEN", ""), e.String("METRICS_TOKEN", "")); err != nil {
			slog.ErrorContext(ctx, "metrics listener", "error", err)
		}
	}()
	slog.InfoContext(ctx, "serving", "address", addr, "version", version)
	return httpx.Serve(ctx, addr, srv.Handler())
}

// parseHealth reads "drive=http://drive:8080/readyz,...": each product's readiness address on the private network.
func parseHealth(v string) (map[string]string, error) {
	out := map[string]string{}
	for part := range strings.SplitSeq(v, ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		id, raw, ok := strings.Cut(part, "=")
		u, err := url.Parse(raw)
		if !ok || id == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("APP_HEALTH: %q is not id=http://host/path", part)
		}
		out[id] = raw
	}
	return out, nil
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
