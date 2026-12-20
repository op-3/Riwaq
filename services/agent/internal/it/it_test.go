//go:build integration

// Package it drives a running Agent over its socket, as Admin will. scripts/agent-test.sh starts the Agent
// against real Docker with a small stand-in installation and runs these tests.
package it

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

type service struct {
	Name, State, Health, Image string
	Since                      time.Time
	ExitCode                   *int
}

type operation struct {
	ID, Kind, State string
	Steps           []struct{ Name, State string }
	Failure         *struct{ Code, Detail string }
	Log             []struct{ Level, Text string }
}

const actor = `"actor":{"id":"0190a1b2-0000-7000-8000-000000000001","name":"Noura Al-Harbi"}`

func call(t *testing.T, method, path, body string, into any) int {
	t.Helper()
	raw, err := os.ReadFile(os.Getenv("AGENT_TOKEN_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", os.Getenv("AGENT_SOCKET"))
	}}}
	var res *http.Response
	// The Agent may be starting, or coming back after the restart this test run gives it.
	for range 60 {
		req, _ := http.NewRequest(method, "http://agent"+path, bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(raw)))
		if res, err = client.Do(req); err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	if into != nil {
		if err := json.NewDecoder(res.Body).Decode(into); err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
	}
	return res.StatusCode
}

func services(t *testing.T) map[string]service {
	t.Helper()
	var out struct{ Services []service }
	if code := call(t, "GET", "/v1/services", "", &out); code != 200 {
		t.Fatalf("services: %d", code)
	}
	by := map[string]service{}
	for _, s := range out.Services {
		by[s.Name] = s
	}
	return by
}

func finish(t *testing.T, id string, within time.Duration) operation {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		var o operation
		if code := call(t, "GET", "/v1/operations/"+id, "", &o); code != 200 {
			t.Fatalf("operation %s: %d", id, code)
		}
		if o.State == "done" || o.State == "failed" {
			return o
		}
		if time.Now().After(deadline) {
			t.Fatalf("operation %s is still %s after %s: %+v", id, o.State, within, o)
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func TestAgent(t *testing.T) {
	var status struct {
		Version, Name string
		Running       *operation
	}
	if code := call(t, "GET", "/v1/status", "", &status); code != 200 || status.Name != "riwaq-agent-test" || status.Version == "" || status.Running != nil {
		t.Fatalf("status: %d %+v", code, status)
	}

	// Exactly this installation: the other project's "web" is not here, and "web" here is ours.
	var all map[string]service
	for range 40 { // web needs a moment to report healthy
		if all = services(t); all["web"].State == "running" {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if len(all) != 5 {
		t.Fatalf("services: %+v", all)
	}
	if w := all["web"]; w.State != "running" || w.Health != "healthy" || w.Image != "alpine:3.25.1" || w.Since.IsZero() {
		t.Errorf("web: %+v", w)
	}
	if g := all["gone"]; g.State != "stopped" || g.ExitCode == nil || *g.ExitCode != 3 {
		t.Errorf("gone: %+v", g)
	}
	if a := all["agent"]; a.State != "running" && a.State != "starting" {
		t.Errorf("agent: %+v", a)
	}

	// The server's own numbers. Processor and network need two samples, five seconds apart.
	var res struct {
		CPU *struct {
			UsedPercent float64
			Cores       int
		}
		Memory  *struct{ TotalBytes, AvailableBytes uint64 }
		Disk    *struct{ TotalBytes, AvailableBytes uint64 }
		Network *struct{ ReceivedBytesPerSecond, SentBytesPerSecond uint64 }
	}
	for range 30 {
		if call(t, "GET", "/v1/resources", "", &res); res.CPU != nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if res.CPU == nil || res.CPU.Cores < 1 || res.CPU.UsedPercent < 0 || res.CPU.UsedPercent > 100 {
		t.Errorf("processor: %+v", res.CPU)
	}
	if res.Memory == nil || res.Memory.TotalBytes < 256<<20 || res.Memory.AvailableBytes == 0 || res.Memory.AvailableBytes > res.Memory.TotalBytes {
		t.Errorf("memory: %+v", res.Memory)
	}
	if res.Disk == nil || res.Disk.TotalBytes == 0 || res.Disk.AvailableBytes > res.Disk.TotalBytes {
		t.Errorf("disk: %+v", res.Disk)
	}
	if res.Network == nil {
		t.Error("network: not measured")
	}

	// A real restart: the container stops, starts and reports healthy again.
	before, follower := all["web"].Since, all["follower"].Since
	var started operation
	body := `{"kind":"service.restart","params":{"service":"web"},"key":"11111111-1111-4111-8111-111111111111",` + actor + `}`
	if code := call(t, "POST", "/v1/operations", body, &started); code != 202 {
		t.Fatalf("restart: %d", code)
	}
	var again operation
	if code := call(t, "POST", "/v1/operations", body, &again); code != 202 || again.ID != started.ID {
		t.Errorf("the same request made another operation: %d %s", code, again.ID)
	}
	done := finish(t, started.ID, 40*time.Second)
	if done.State != "done" || len(done.Steps) != 4 || len(done.Log) < 3 {
		t.Fatalf("restart ended as %+v", done)
	}
	for _, s := range done.Steps {
		if s.State != "done" {
			t.Errorf("step %s: %s", s.Name, s.State)
		}
	}
	if w := services(t)["web"]; w.State != "running" || w.Health != "healthy" || !w.Since.After(before) {
		t.Errorf("web after the restart: %+v (before: %s)", w, before)
	}
	// follower is declared (depends_on, restart: true) to be restarted with web, so it was, after web.
	if f := services(t)["follower"]; f.State != "running" || !f.Since.After(services(t)["web"].Since) || !f.Since.After(follower) {
		t.Errorf("follower after the restart: %+v (before: %s)", f, follower)
	}

	// A service that starts and exits again is reported as that, not as a success.
	var failing operation
	call(t, "POST", "/v1/operations", `{"kind":"service.restart","params":{"service":"gone"},"key":"22222222-2222-4222-8222-222222222222",`+actor+`}`, &failing)
	if f := finish(t, failing.ID, 40*time.Second); f.State != "failed" || f.Failure == nil || f.Failure.Code != "stopped_again" {
		t.Errorf("restart of a service that exits: %+v", f)
	}

	// What the Agent will not do, whoever asks.
	var problem struct{ Code string }
	for want, body := range map[string]string{
		"unknown_service": `{"kind":"service.restart","params":{"service":"riwaq-agent-decoy-web-1"},"key":"33333333-3333-4333-8333-333333333333",` + actor + `}`,
		"not_restartable": `{"kind":"service.restart","params":{"service":"agent"},"key":"33333333-3333-4333-8333-333333333333",` + actor + `}`,
		"unknown_kind":    `{"kind":"shell.run","params":{"command":"docker ps"},"key":"33333333-3333-4333-8333-333333333333",` + actor + `}`,
		"bad_params":      `{"kind":"service.restart","params":{"service":"web","image":"alpine:edge"},"key":"33333333-3333-4333-8333-333333333333",` + actor + `}`,
	} {
		if code := call(t, "POST", "/v1/operations", body, &problem); code != 422 || problem.Code != want {
			t.Errorf("%s: %d %s", want, code, problem.Code)
		}
	}
	var history struct{ Operations []operation }
	if call(t, "GET", "/v1/operations", "", &history); len(history.Operations) != 2 || history.Operations[0].ID != failing.ID {
		t.Errorf("history: %+v", history.Operations)
	}
}

// The socket is for the Agent and for Admin's group. Any other user of the server is turned away by the
// operating system, before the Agent's secret is even asked for.
func TestAStrangerCannotConnect(t *testing.T) {
	if os.Getuid() == 0 || os.Getgid() == 65532 {
		t.Fatal("this test must run as an unrelated user")
	}
	_, err := net.DialTimeout("unix", os.Getenv("AGENT_SOCKET"), 3*time.Second)
	if !errors.Is(err, fs.ErrPermission) && !errors.Is(err, syscall.EACCES) {
		t.Fatalf("a stranger got: %v", err)
	}
	info, err := os.Stat(os.Getenv("AGENT_SOCKET"))
	if err != nil || info.Mode().Perm() != 0o660 {
		t.Errorf("socket: %v %v", info.Mode(), err)
	}
}

const slowKey = "44444444-4444-4444-8444-444444444444"

func TestBeginSlowRestart(t *testing.T) {
	var o operation
	if code := call(t, "POST", "/v1/operations", `{"kind":"service.restart","params":{"service":"slow"},"key":"`+slowKey+`",`+actor+`}`, &o); code != 202 {
		t.Fatalf("restart: %d", code)
	}
	// Wait until it is really under way, so that the Agent is stopped in the middle of it.
	for range 160 {
		var now operation
		call(t, "GET", "/v1/operations/"+o.ID, "", &now)
		if len(now.Steps) == 4 && now.Steps[2].State == "running" {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatal("the restart never reached its last step")
}

func TestTheRestartWasFinishedAfterTheAgentCameBack(t *testing.T) {
	// The same key finds the operation again: nothing new is started.
	var o operation
	if code := call(t, "POST", "/v1/operations", `{"kind":"service.restart","params":{"service":"slow"},"key":"`+slowKey+`",`+actor+`}`, &o); code != 202 {
		t.Fatalf("finding the operation again: %d", code)
	}
	done := finish(t, o.ID, 90*time.Second)
	if done.State != "done" {
		t.Fatalf("ended as %+v", done)
	}
	said := false
	for _, l := range done.Log {
		said = said || strings.Contains(l.Text, "The Agent restarted")
	}
	if !said {
		t.Errorf("the record does not say that the Agent restarted: %+v", done.Log)
	}
	if s := services(t)["slow"]; s.State != "running" || s.Health != "healthy" {
		t.Errorf("slow: %+v", s)
	}
	var history struct{ Operations []operation }
	if call(t, "GET", "/v1/operations?kind=service", "", &history); len(history.Operations) != 3 {
		t.Errorf("history after the Agent's restart: %d operations", len(history.Operations))
	}
}
