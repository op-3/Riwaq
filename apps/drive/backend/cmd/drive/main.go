// Command drive is Riwaq Drive's server:
//
//	drive migrate   applies the schema (as the database owner)
//	drive serve     serves the pages, sign-in and the files API, and does the background upkeep
//	drive health    exits 0 when the server is ready (the image's health check)
//	drive objects size|export|import
//	                the stored files, for Riwaq Agent's backups: their count and bytes as JSON, all of them as a
//	                tar stream on stdout, or put back from one on stdin (then how many, as JSON)
package main

import (
	"bufio"
	"context"
	"encoding/json"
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
	"riwaq/drive/internal/api"
	"riwaq/drive/internal/files"
	"riwaq/drive/internal/storage"
	"riwaq/drive/migrations"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	commands := map[string]func(context.Context, *env.Reader) error{"migrate": migrate, "serve": serve, "health": health, "objects": objects}
	run, ok := commands[cmd]
	if !ok {
		fmt.Fprintln(os.Stderr, "usage: drive migrate | serve | health | objects size|export|import")
		os.Exit(2)
	}
	e := &env.Reader{}
	obs.Logs("drive", e.String("LOG_LEVEL", "info"))
	if cmd == "objects" {
		// Its stdout carries the data.
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{ReplaceAttr: obs.Redact})).With("app", "drive"))
	}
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
	// Meet's secret for keeping recordings in Drive; unset while Meet is not installed.
	meetSecret := e.String("MEET_SECRET", "")
	maxAge, addr := e.Duration("SESSION_MAX_AGE", 30*24*time.Hour), e.String("LISTEN", ":8080")
	adminAddr := e.String("INTERNAL_LISTEN", ":8090")
	store := storage.Config{Endpoint: e.Required("STORAGE_ENDPOINT"), Region: e.String("STORAGE_REGION", "us-east-1"),
		AccessKey: e.Required("STORAGE_ACCESS_KEY"), SecretKey: e.Required("STORAGE_SECRET_KEY"), Bucket: e.String("STORAGE_BUCKET", "riwaq-drive")}
	limits := files.DefaultLimits
	limits.MaxFileBytes = int64(e.Int("MAX_FILE_BYTES", int(limits.MaxFileBytes)))
	limits.TrashFor = time.Duration(e.Int("TRASH_DAYS", 30)) * 24 * time.Hour
	limits.VersionsFor = time.Duration(e.Int("VERSION_DAYS", 180)) * 24 * time.Hour
	limits.VersionsKept = e.Int("VERSIONS_KEPT", 50)
	limits.PreviewMaxBytes = int64(e.Int("PREVIEW_MAX_BYTES", int(limits.PreviewMaxBytes)))
	previewURL, previewToken := e.String("PREVIEW_URL", ""), e.String("PREVIEW_TOKEN", "")
	// The malware scanner (ClamAV's clamd, host:port) when the installation runs one. Whether files must be
	// scanned is the organization's rule in Admin; without a scanner such files wait, locked.
	scanAddr := e.String("SCAN_ADDR", "")
	for ext := range strings.SplitSeq(strings.ToLower(e.String("BLOCKED_EXTENSIONS", "")), ",") {
		if ext = strings.TrimPrefix(strings.TrimSpace(ext), "."); ext != "" {
			limits.Blocked = append(limits.Blocked, ext)
		}
	}
	if err := e.Err(); err != nil {
		return err
	}
	at, err := url.Parse(publicURL)
	if err != nil || at.Host == "" {
		return errors.New("PUBLIC_URL: not a full address")
	}
	// The pages are built twice, since a page's own address is fixed when it is built: under /drive on the shared
	// domain, and at the root of a domain of its own.
	build := "path"
	switch at.Path {
	case "/drive":
	case "":
		build = "domain"
	default:
		return fmt.Errorf("PUBLIC_URL: Drive is served under /drive or at the root of its own domain, not under %q", at.Path)
	}
	if limits.MaxFileBytes <= 0 || limits.MaxFileBytes > storage.PartSize*storage.MaxParts {
		return fmt.Errorf("MAX_FILE_BYTES: between 1 and %d", storage.PartSize*storage.MaxParts)
	}
	if limits.TrashFor <= 0 {
		return errors.New("TRASH_DAYS: at least 1")
	}
	if limits.VersionsFor <= 0 || limits.VersionsKept < 1 {
		return errors.New("VERSION_DAYS and VERSIONS_KEPT: at least 1")
	}
	// On a first start the schema is created here; an update runs "drive migrate" before it starts the new version.
	if owner := e.String("DATABASE_OWNER_URL", ""); owner != "" {
		if err := pg.Migrate(ctx, owner, migrations.FS); err != nil {
			return err
		}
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
	sessions, err := session.New(session.Config{App: "drive", BaseURL: publicURL, Issuer: issuer, InternalURL: kcURL + "/realms/riwaq",
		ClientID: "riwaq-drive", ClientSecret: clientSecret, MaxAge: maxAge}, kv, box)
	if err != nil {
		return err
	}
	reader := &directory.Reader{Copy: directory.NewCopy(), Pool: pool, Feed: feedURL, Secret: feedSecret, Every: e.Duration("DIRECTORY_EVERY", 5*time.Second)}
	// The copy kept in the database decides at once after a restart, whether Admin answers or not.
	if err := reader.Load(ctx); err != nil {
		return fmt.Errorf("directory: %w", err)
	}
	go reader.Run(ctx)
	objects := storage.New(store)
	// The store may still be starting with the installation.
	starting, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := objects.Ready(starting); err != nil {
		return fmt.Errorf("storage: %w", err)
	}
	svc := &files.Service{Pool: pool, Store: objects, Directory: reader.Copy, Box: box, Limits: limits}
	// Without a converter, office documents say their preview is unavailable; everything else is still shown.
	if previewURL != "" {
		if len(previewToken) < 32 {
			return errors.New("PREVIEW_TOKEN: at least 32 characters with PREVIEW_URL")
		}
		svc.Converter = files.HTTPConverter{URL: previewURL, Token: previewToken, HTTP: &http.Client{Timeout: 5 * time.Minute}}
	}
	if scanAddr != "" {
		svc.Scanner = files.Clamd{Addr: scanAddr}
	}
	go svc.Upkeep(ctx)
	go svc.MakePreviews(ctx)
	go svc.Scan(ctx)
	go svc.DeliverAudit(ctx, &files.AuditSender{URL: feedURL, Secret: feedSecret, Client: &http.Client{Timeout: 30 * time.Second}})
	go func() {
		// Prometheus reads them on the metrics network; a metrics listener that fails does not stop the service.
		if err := obs.ServeMetrics(ctx, e.String("METRICS_LISTEN", ""), e.String("METRICS_TOKEN", "")); err != nil {
			slog.ErrorContext(ctx, "metrics listener", "error", err)
		}
	}()
	// Admin's figures, on the private network only. Either listener failing stops both.
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	private := make(chan error, 1)
	go func() {
		err := httpx.Serve(ctx, adminAddr, api.Internal(svc, feedSecret, meetSecret, reader.Ready))
		stop()
		private <- err
	}()
	srv := &api.Server{Sessions: sessions, Directory: reader, Files: svc, PublicURL: publicURL, Static: pages,
		Ready: func(ctx context.Context) error {
			if err := pool.Ping(ctx); err != nil {
				return err
			}
			if err := objects.Ping(ctx); err != nil {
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

func objects(ctx context.Context, e *env.Reader) error {
	store := storage.New(storage.Config{Endpoint: e.Required("STORAGE_ENDPOINT"), Region: e.String("STORAGE_REGION", "us-east-1"),
		AccessKey: e.Required("STORAGE_ACCESS_KEY"), SecretKey: e.Required("STORAGE_SECRET_KEY"), Bucket: e.String("STORAGE_BUCKET", "riwaq-drive")})
	if err := e.Err(); err != nil {
		return err
	}
	starting, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := store.Ready(starting); err != nil {
		return fmt.Errorf("storage: %w", err)
	}
	what := ""
	if len(os.Args) > 2 {
		what = os.Args[2]
	}
	out := bufio.NewWriterSize(os.Stdout, 1<<20)
	switch what {
	case "size":
		n, size, err := store.Total(ctx)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]int64{"objects": int64(n), "bytes": size})
	case "export":
		n, size, err := store.Export(ctx, out)
		if err == nil {
			err = out.Flush()
		}
		if err != nil {
			return err
		}
		slog.InfoContext(ctx, "exported", "objects", n, "bytes", size)
	case "import":
		added, kept, err := store.Import(ctx, bufio.NewReaderSize(os.Stdin, 1<<20))
		if err != nil {
			return err
		}
		slog.InfoContext(ctx, "imported", "added", added, "kept", kept)
		// What it received, which the Agent compares with what it sent.
		return json.NewEncoder(os.Stdout).Encode(map[string]int{"added": added, "kept": kept})
	default:
		return errors.New("usage: drive objects size|export|import")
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
