package compose

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const fakeSocket = "fake-compose"

// TestMain lets the test binary stand in for the Compose plugin: Up runs it with the fake socket. It records each
// call's command in calls.txt and fails the first "fail" pulls.
func TestMain(m *testing.M) {
	if os.Getenv("DOCKER_HOST") != "unix://"+fakeSocket {
		os.Exit(m.Run())
	}
	home := os.Getenv("HOME")
	args := os.Args[1:]
	cmd := ""
	for i, a := range args { // what follows the options every call has
		if a == "plain" && i > 0 && args[i-1] == "--progress" {
			cmd = strings.Join(args[i+1:], " ")
			break
		}
	}
	f, _ := os.OpenFile(filepath.Join(home, "calls.txt"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	f.WriteString(cmd + "\n")
	f.Close()
	if strings.HasPrefix(cmd, "pull") {
		b, _ := os.ReadFile(filepath.Join(home, "fail"))
		n, _ := strconv.Atoi(string(b))
		if n > 0 {
			os.WriteFile(filepath.Join(home, "fail"), []byte(strconv.Itoa(n-1)), 0o600)
			os.Stdout.WriteString("failed to resolve reference\n")
			os.Exit(1)
		}
	}
	os.Exit(0)
}

func TestUpPullsAgainAfterARegistryFailure(t *testing.T) {
	PullWaits = []time.Duration{time.Millisecond, time.Millisecond}
	dir := t.TempDir()
	for _, d := range []string{"config", "secrets"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(dir, "config", "riwaq.env"), nil, 0o600)
	self, _ := os.Executable()
	p := Project{Binary: self, Dir: dir, Name: "riwaq", Docker: fakeSocket, State: dir}
	var logged []string
	log := func(s string) { logged = append(logged, s) }

	os.WriteFile(filepath.Join(dir, "fail"), []byte("2"), 0o600)
	if err := p.Up(context.Background(), log, "rustfs"); err != nil {
		t.Fatalf("up after two failures: %v %v", err, logged)
	}
	calls, _ := os.ReadFile(filepath.Join(dir, "calls.txt"))
	want := "pull --quiet --policy missing rustfs\npull --quiet --policy missing rustfs\npull --quiet --policy missing rustfs\nup --detach --wait --wait-timeout 600 --remove-orphans=false rustfs\n"
	if string(calls) != want {
		t.Fatalf("calls:\n%s", calls)
	}

	// Three failures in a row: the error is given, and nothing is started.
	os.Remove(filepath.Join(dir, "calls.txt"))
	os.WriteFile(filepath.Join(dir, "fail"), []byte("3"), 0o600)
	if err := p.Up(context.Background(), log, "rustfs"); err == nil {
		t.Fatal("up after three failures")
	}
	calls, _ = os.ReadFile(filepath.Join(dir, "calls.txt"))
	if strings.Contains(string(calls), "up ") || strings.Count(string(calls), "pull") != 3 {
		t.Fatalf("calls:\n%s", calls)
	}
}

// Services of no profile are removed without naming one: an empty profile is not a valid argument.
func TestRemove(t *testing.T) {
	dir := t.TempDir()
	self, _ := os.Executable()
	p := Project{Binary: self, Dir: dir, Name: "riwaq", Docker: fakeSocket, State: dir}
	if err := p.Remove(context.Background(), func(string) {}, "", "valkey"); err != nil {
		t.Fatal(err)
	}
	if err := p.Remove(context.Background(), func(string) {}, "scanner", "clamav"); err != nil {
		t.Fatal(err)
	}
	calls, _ := os.ReadFile(filepath.Join(dir, "calls.txt"))
	if want := "rm --stop --force valkey\n--profile scanner rm --stop --force clamav\n"; string(calls) != want {
		t.Fatalf("calls:\n%s", calls)
	}
}
