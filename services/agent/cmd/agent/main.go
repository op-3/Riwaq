// Riwaq Agent: the one service that manages this installation's containers.
//
//	agent serve    run (the default)
//	agent health   exit 0 when the local Agent answers (container health check)
//	agent env layout=... site=... tls=own lang=en [port=...]
//	               print the settings install.configure would write for these answers, and change nothing
//	               (scripts/routing-test.sh starts its stacks with exactly these)
//	agent replace  recreate the Agent's own container with the image the settings name, from a helper container
//	               the update starts (it can't be done from inside the container being replaced)
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"riwaq/agent/internal/api"
	"riwaq/agent/internal/backup"
	"riwaq/agent/internal/compose"
	"riwaq/agent/internal/engine"
	"riwaq/agent/internal/host"
	"riwaq/agent/internal/ops"
	"riwaq/agent/internal/settings"
	"riwaq/agent/release"
)

// version is set when a release is built.
var version = "0.0.0-dev"

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("app", "agent"))
	run := serve
	if len(os.Args) > 1 && os.Args[1] == "health" {
		run = health
	} else if len(os.Args) > 1 && os.Args[1] == "env" {
		run = printEnv
	} else if len(os.Args) > 1 && os.Args[1] == "replace" {
		run = replace
	} else if len(os.Args) > 1 && os.Args[1] == "unpack" {
		run = unpack
	} else if len(os.Args) > 1 && os.Args[1] != "serve" {
		fmt.Fprintln(os.Stderr, "usage: agent serve | agent health | agent env key=value... | agent replace | agent unpack BUNDLE DIR")
		os.Exit(2)
	}
	if err := run(); err != nil {
		slog.Error("stopped", "error", err)
		os.Exit(1)
	}
}

// unpack is the installer's part of a release: it verifies the bundle's signed manifest with the keys built into
// this binary, writes the release's files into the installation's directory, keeps the manifest, and prints one
// line per component, "name image id", for the installer to load, check and name the images. The installer runs
// it in this image only after checking the image's own ID against the manifest it verified with OpenSSL.
func unpack() error {
	if len(os.Args) != 4 {
		return errors.New("usage: agent unpack BUNDLE DIR")
	}
	bundle, dir := os.Args[2], os.Args[3]
	body, err := os.ReadFile(filepath.Join(bundle, release.ManifestAsset))
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(filepath.Join(bundle, release.SignatureAsset))
	if err != nil {
		return err
	}
	keys, err := release.TrustedKeys()
	if err != nil {
		return err
	}
	m, err := release.Verify(body, sig, keys, time.Now())
	if err != nil {
		return err
	}
	put := func(name string, b []byte, mode os.FileMode) error {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		tmp := path + ".new"
		if err := os.WriteFile(tmp, b, mode); err != nil {
			return err
		}
		return os.Rename(tmp, path)
	}
	for name, text := range m.Files {
		mode := os.FileMode(0o644)
		if strings.HasSuffix(name, ".sh") {
			mode = 0o755
		}
		if err := put(name, []byte(text), mode); err != nil {
			return err
		}
	}
	for name, b := range map[string][]byte{"release.json": body, "release.json.sig": sig,
		"state/releases/" + m.Version + ".json": body, "state/releases/" + m.Version + ".json.sig": sig} {
		if err := put(name, b, 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("version %s\n", m.Version)
	for _, name := range slices.Sorted(maps.Keys(m.Components)) {
		c := m.Components[name]
		fmt.Printf("image %s %s %s\n", name, c.Image, c.ID)
	}
	for _, name := range slices.Sorted(maps.Keys(m.Optional())) {
		c := m.Optional()[name]
		fmt.Printf("image %s %s %s\n", name, c.Image, c.ID)
	}
	return nil
}

func printEnv() error {
	p := map[string]string{}
	for _, a := range os.Args[2:] {
		k, v, ok := strings.Cut(a, "=")
		if !ok {
			return fmt.Errorf("%q is not key=value", a)
		}
		p[k] = v
	}
	s, err := settings.Parse(p)
	if err != nil {
		return err
	}
	e := s.Env()
	keys := slices.Sorted(maps.Keys(e))
	for _, k := range keys {
		fmt.Printf("%s=%s\n", k, e[k])
	}
	return nil
}

func project() (compose.Project, error) {
	dir, name := os.Getenv("AGENT_INSTALL_DIR"), os.Getenv("AGENT_PROJECT")
	if dir == "" || name == "" {
		return compose.Project{}, errors.New("AGENT_INSTALL_DIR and AGENT_PROJECT are needed")
	}
	return compose.Project{Binary: env("COMPOSE_BINARY", "/usr/local/bin/docker-compose"), Dir: dir, Name: name,
		Docker: env("DOCKER_SOCKET", "/var/run/docker.sock"), State: env("AGENT_STATE", "/var/lib/riwaq-agent")}, nil
}

// replace runs in the helper container: the old Agent has recorded its update as done; this recreates it with
// the new image and waits until it is healthy.
func replace() error {
	p, err := project()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	return p.Up(ctx, func(s string) { slog.Info(s) }, "agent")
}

type component struct {
	Version string `json:"version"`
	ID      string `json:"id"`
	Size    int64  `json:"size"`
}

// installedRelease reads what release.json says of the installed version. The file was checked when it was
// written; it is only described here.
func installedRelease(dir string) any {
	raw, err := os.ReadFile(filepath.Join(dir, "release.json"))
	if err != nil {
		return nil
	}
	var m struct {
		Version      string               `json:"version"`
		Channel      string               `json:"channel"`
		Published    time.Time            `json:"published"`
		Commit       string               `json:"commit"`
		Components   map[string]component `json:"components"`
		Requirements release.Requirements `json:"requirements"`
		Catalog      []release.App        `json:"catalog"`
		Apps         []string             `json:"apps"` // those installed, optional parts included
	}
	var full release.Manifest
	if json.Unmarshal(raw, &m) != nil || json.Unmarshal(raw, &full) != nil || full.Describe() != nil {
		return nil
	}
	m.Apps = ops.InstalledApps(dir)
	// The images of optional parts beside the components, and with each app the names of all it runs.
	for name, o := range full.Optional() {
		m.Components[name] = component{o.Version, o.ID, o.Size}
	}
	for i := range m.Catalog {
		m.Catalog[i].Extra = full.AppImages(m.Catalog[i])[1:]
	}
	return m
}

// secret reads the shared secret. It comes as a file so that it is in no environment and no process list.
func secret() (string, error) {
	path := os.Getenv("AGENT_TOKEN_FILE")
	if path == "" {
		return "", errors.New("AGENT_TOKEN_FILE is not set")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(raw))
	if len(token) < 32 {
		return "", errors.New("the Agent's secret is shorter than 32 characters")
	}
	return token, nil
}

func socketClient(path string) *http.Client {
	return &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}}
}

func health() error {
	token, err := secret()
	if err != nil {
		return err
	}
	req, _ := http.NewRequest(http.MethodGet, "http://agent/v1/status", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := socketClient(env("AGENT_SOCKET", "/run/riwaq/agent.sock")).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the Agent answered %d", res.StatusCode)
	}
	return nil
}

func serve() error {
	token, err := secret()
	if err != nil {
		return err
	}
	project, self := os.Getenv("AGENT_PROJECT"), env("AGENT_SERVICE", "agent")
	state, socket := env("AGENT_STATE", "/var/lib/riwaq-agent"), env("AGENT_SOCKET", "/run/riwaq/agent.sock")
	docker, err := engine.New(env("DOCKER_SOCKET", "/var/run/docker.sock"), project)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	kinds := map[string]ops.Kind{"service.restart": ops.Restart(docker, self, 30*time.Second, 2*time.Minute)}
	// The installation's directory (/opt/riwaq): only then can the Agent apply the setup wizard's settings.
	var schedule *ops.Schedule
	var installed func() any
	// The disk that matters is the one holding the installation's data, mounted read-only at HOST_DATA. Without it
	// the Agent measures its own state directory, which on a normal installation lies on the same disk.
	sampler := host.New(env("HOST_PROC", "/host/proc"), env("HOST_DATA", state), 5*time.Second)
	if dir := os.Getenv("AGENT_INSTALL_DIR"); dir != "" {
		cp := compose.Project{Binary: env("COMPOSE_BINARY", "/usr/local/bin/docker-compose"), Dir: dir, Name: project,
			Docker: env("DOCKER_SOCKET", "/var/run/docker.sock"), State: state}
		in := ops.Install{Dir: dir, Now: time.Now, Compose: cp}
		kinds["install.configure"], kinds["install.finish"], kinds["install.cleanup"] = in.Configure(), in.Finish(), in.Cleanup()
		kinds["trust.update"] = ops.Trust{Dir: dir, Docker: docker, Now: time.Now, Wait: 5 * time.Minute}.Kind()
		untouched := []string{"postgres", "valkey", "caddy", "agent", "setup"}
		backups := ops.Backups{Dir: dir, Docker: docker, Compose: cp, Stream: cp, Now: time.Now, Wait: 5 * time.Minute, Untouched: untouched,
			Settings: filepath.Join(state, "backup-settings.json"),
			Store:    backup.Store{Dir: filepath.Join(dir, "backups"), Second: filepath.Join(dir, "backups-second"), Key: filepath.Join(dir, "secrets", "backup.key"), Root: dir}}
		kinds["backup.create"], kinds["backup.delete"], kinds["backup.restore"] = backups.CreateKind(), backups.DeleteKind(), backups.RestoreKind()
		updates := ops.Updates{Dir: dir, Backups: backups, Docker: docker, Compose: cp, Keys: release.TrustedKeys, Resources: sampler.Latest,
			Now: time.Now, Project: project, Untouched: untouched}
		kinds["update.apply"], kinds["release.import"] = updates.ApplyKind(), updates.ImportKind()
		apps := ops.Apps{Updates: updates}
		kinds["app.install"], kinds["app.remove"] = apps.InstallKind(), apps.RemoveKind()
		kinds["site.change"] = ops.Site{Install: in, Healthy: updates.Healthy}.Kind()
		kinds["drive.scanner"] = ops.Scanner{Dir: dir, Compose: cp}.Kind()
		schedule = &ops.Schedule{Backups: backups}
		installed = func() any { return installedRelease(dir) }
	}
	manager, err := ops.Open(ctx, filepath.Join(state, "operations"), kinds)
	if err != nil {
		return err
	}
	go sampler.Run(ctx)
	if schedule != nil {
		go schedule.Run(ctx, manager)
	}

	// A socket left by an earlier run is in the way. Only a socket is removed, never another kind of file.
	if info, err := os.Lstat(socket); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("%s exists and is not a socket", socket)
		}
		if err := os.Remove(socket); err != nil {
			return err
		}
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	// Connecting needs write permission on the socket. It goes to the Agent and to the one group Admin runs in;
	// nobody else gets in, and the shared secret is asked for on top.
	if err := os.Chmod(socket, 0o660); err != nil {
		return err
	}
	if g := os.Getenv("AGENT_SOCKET_GROUP"); g != "" {
		gid, err := strconv.Atoi(g)
		if err != nil || gid < 1 {
			return errors.New("AGENT_SOCKET_GROUP must be a group number")
		}
		if err := os.Chown(socket, -1, gid); err != nil {
			return err
		}
	}
	srv := &http.Server{
		Handler:           (&api.Server{Version: version, Name: project, Started: time.Now(), Token: token, Docker: docker, Ops: manager, Resources: sampler.Latest, Schedule: schedule, Installed: installed}).Handler(),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute,
	}
	slog.Info("listening", "socket", socket, "project", project, "version", version)
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shut)
	}()
	if err := srv.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	// An operation that is still running is cut here and settled when the Agent starts again.
	manager.Wait()
	return nil
}
