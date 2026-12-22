package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	mine   = "4f1d000000000000000000000000000000000000000000000000000000000001"
	down   = "4f1d000000000000000000000000000000000000000000000000000000000002"
	theirs = "9a9a000000000000000000000000000000000000000000000000000000000003"
)

// daemon stands in for Docker. It deliberately ignores the filter it is sent, as a daemon that did not know
// the filter would, and returns a container of another project too.
type daemon struct {
	mu       sync.Mutex
	requests []string
}

func (d *daemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	d.requests = append(d.requests, r.Method+" "+r.URL.RequestURI())
	d.mu.Unlock()
	state := func(status, health, started, finished string, exit int) map[string]any {
		s := map[string]any{"Status": status, "StartedAt": started, "FinishedAt": finished, "ExitCode": exit}
		if health != "" {
			s["Health"] = map[string]any{"Status": health}
		}
		return s
	}
	switch {
	case r.URL.Path == "/_ping":
		w.Write([]byte("OK"))
	case r.URL.Path == "/containers/json":
		json.NewEncoder(w).Encode([]map[string]any{
			{"Id": mine, "Labels": map[string]string{projectLabel: "riwaq", serviceLabel: "postgres"}},
			{"Id": down, "Labels": map[string]string{projectLabel: "riwaq", serviceLabel: "admin"}},
			{"Id": theirs, "Labels": map[string]string{projectLabel: "dwms", serviceLabel: "postgres-of-another-project"}},
			{"Id": "../" + mine, "Labels": map[string]string{projectLabel: "riwaq", serviceLabel: "odd"}},
		})
	case r.URL.Path == "/containers/"+mine+"/json":
		json.NewEncoder(w).Encode(map[string]any{"Image": "sha256:aa", "RestartCount": 2, "Config": map[string]any{"Image": "postgres:18.7-alpine"},
			"State": state("running", "healthy", "2026-12-19T08:00:00.5Z", "0001-01-01T00:00:00Z", 0)})
	case r.URL.Path == "/containers/"+down+"/json":
		json.NewEncoder(w).Encode(map[string]any{"Image": "sha256:bb", "Config": map[string]any{"Image": "riwaq-admin"},
			"State": state("exited", "", "2026-12-19T08:00:00Z", "2026-12-19T09:30:00Z", 137)})
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/stop"), r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/start"):
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]string{"message": "no such container"})
	}
}

// A service that stops again after every start used to be shown as starting for as long as it did.
func TestACrashLoopIsNotStarting(t *testing.T) {
	for name, x := range map[string]struct {
		status, health string
		restarts       int
		want           string
	}{
		"its first start":              {"running", "starting", 0, "starting"},
		"started again once":           {"restarting", "starting", 1, "starting"},
		"between two of many tries":    {"restarting", "unhealthy", 9, "unhealthy"},
		"in one of many tries":         {"running", "starting", 9, "unhealthy"},
		"without a check, many tries":  {"restarting", "", 9, "unhealthy"},
		"well after trouble long gone": {"running", "healthy", 9, "running"},
	} {
		if got := stateOf(x.status, x.health, x.restarts); got != x.want {
			t.Errorf("%s: %s, not %s", name, got, x.want)
		}
	}
}

func TestRestartWith(t *testing.T) {
	for label, want := range map[string][]string{
		"": nil, "postgres:service_healthy:false": nil, "postgres:service_healthy:true": {"postgres"},
		"postgres:service_healthy:true,valkey:service_started:false,caddy:service_started:true": {"postgres", "caddy"},
		"broken": nil, ":service_started:true": nil,
	} {
		if got := restartWith(label); !slices.Equal(got, want) {
			t.Errorf("%q: %v", label, got)
		}
	}
}

func TestOnlyThisInstallation(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "d.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Skipf("no Unix sockets here: %v", err)
	}
	d := &daemon{}
	srv := &http.Server{Handler: d}
	go srv.Serve(l)
	defer srv.Close()

	ctx := context.Background()
	c, err := New(socket, "riwaq")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := c.Services(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Name != "admin" || list[1].Name != "postgres" {
		t.Fatalf("services: %+v", list)
	}
	if a := list[0]; a.State != "stopped" || a.ExitCode == nil || *a.ExitCode != 137 || !a.Since.Equal(time.Date(2026, 12, 19, 9, 30, 0, 0, time.UTC)) {
		t.Errorf("stopped service: %+v", a)
	}
	if p := list[1]; p.State != "running" || p.Health != "healthy" || p.Restarts != 2 || p.Image != "postgres:18.7-alpine" || p.ImageID != "sha256:aa" || p.ExitCode != nil {
		t.Errorf("running service: %+v", p)
	}
	// Docker was asked for this project only, and nothing was asked about the other project's container.
	if !strings.Contains(d.requests[1], "filters=") || !strings.Contains(d.requests[1], "com.docker.compose.project%3Driwaq") {
		t.Errorf("the list was not filtered: %s", d.requests[1])
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), mine[:12]) {
		t.Error("a container ID left the Agent")
	}

	if err := c.Stop(ctx, "postgres", 30*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := c.Start(ctx, "postgres"); err != nil {
		t.Fatal(err)
	}
	// Another project's service, a container ID, a path: none of them names a service of this installation.
	for _, name := range []string{"postgres-of-another-project", theirs, "../" + mine, "odd", "", "postgres/../../" + theirs} {
		if err := c.Stop(ctx, name, time.Second); !errors.Is(err, ErrUnknown) {
			t.Errorf("stop %q: %v", name, err)
		}
		if err := c.Start(ctx, name); !errors.Is(err, ErrUnknown) {
			t.Errorf("start %q: %v", name, err)
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var changed []string
	for _, r := range d.requests {
		if strings.Contains(r, theirs) {
			t.Errorf("docker was asked about another project's container: %s", r)
		}
		if strings.HasPrefix(r, "POST") {
			changed = append(changed, r)
		}
	}
	if !slices.Equal(changed, []string{"POST /containers/" + mine + "/stop?t=30", "POST /containers/" + mine + "/start"}) {
		t.Errorf("changes asked of docker: %v", changed)
	}

	for _, bad := range []string{"", "Riwaq", "riwaq,dwms", "riwaq\"]}", "*"} {
		if _, err := New(socket, bad); err == nil {
			t.Errorf("project name %q was accepted", bad)
		}
	}
	gone, _ := New(filepath.Join(t.TempDir(), "none.sock"), "riwaq")
	if _, err := gone.Services(ctx); err == nil {
		t.Error("a missing Docker was not reported")
	}
}
