package agent

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestCollector(t *testing.T) {
	dir := t.TempDir()
	socket, tokenFile := filepath.Join(dir, "a.sock"), filepath.Join(dir, "token")
	if err := os.WriteFile(tokenFile, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Skipf("no Unix sockets here: %v", err)
	}
	agent := &fake{}
	srv := &http.Server{Handler: agent}
	go srv.Serve(l)
	defer srv.Close()

	// What the Agent reports, and nothing for the figures it does not have (memory, disk, network).
	c := Collector{C: New(socket, tokenFile)}
	want := `
# HELP riwaq_agent_up 1 when Riwaq Agent answered Admin.
# TYPE riwaq_agent_up gauge
riwaq_agent_up 1
# HELP riwaq_host_cpu_used_ratio Share of the server's processors in use.
# TYPE riwaq_host_cpu_used_ratio gauge
riwaq_host_cpu_used_ratio 0.415
# HELP riwaq_service_up 1 when the service runs and, if it has a health check, is healthy.
# TYPE riwaq_service_up gauge
riwaq_service_up{service="agent"} 1
riwaq_service_up{service="keycloak"} 1
riwaq_service_up{service="postgres"} 1
`
	if err := testutil.CollectAndCompare(c, strings.NewReader(want), "riwaq_agent_up", "riwaq_host_cpu_used_ratio", "riwaq_service_up", "riwaq_host_memory_total_bytes"); err != nil {
		t.Error(err)
	}

	// Docker not answering the Agent: the Agent is up, no service is claimed.
	agent.docker = true
	want = `
# HELP riwaq_agent_up 1 when Riwaq Agent answered Admin.
# TYPE riwaq_agent_up gauge
riwaq_agent_up 1
`
	if err := testutil.CollectAndCompare(c, strings.NewReader(want), "riwaq_agent_up", "riwaq_service_up"); err != nil {
		t.Error(err)
	}

	// No Agent at all.
	srv.Close()
	want = `
# HELP riwaq_agent_up 1 when Riwaq Agent answered Admin.
# TYPE riwaq_agent_up gauge
riwaq_agent_up 0
`
	if err := testutil.CollectAndCompare(c, strings.NewReader(want), "riwaq_agent_up", "riwaq_service_up", "riwaq_host_cpu_used_ratio"); err != nil {
		t.Error(err)
	}
}
