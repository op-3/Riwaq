package ops

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"riwaq/agent/internal/engine"
)

// fakeDocker is an installation with two services. after says how each service answers once it has been started.
type fakeDocker struct {
	mu    sync.Mutex
	calls []string
	state map[string]engine.Service
	after map[string][]engine.Service
}

func (f *fakeDocker) Service(_ context.Context, name string) (engine.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.state[name]
	if !ok {
		return engine.Service{}, engine.ErrUnknown
	}
	if next := f.after[name]; len(next) > 0 && slices.Contains(f.calls, "start "+name) {
		s = next[0]
		if len(next) > 1 {
			f.after[name] = next[1:]
		}
	}
	return s, nil
}

func (f *fakeDocker) Services(ctx context.Context) ([]engine.Service, error) {
	f.mu.Lock()
	names := make([]string, 0, len(f.state))
	for n := range f.state {
		names = append(names, n)
	}
	f.mu.Unlock()
	slices.Sort(names)
	out := []engine.Service{}
	for _, n := range names {
		s, _ := f.Service(ctx, n)
		s.Name = n
		out = append(out, s)
	}
	return out, nil
}

func (f *fakeDocker) Stop(_ context.Context, name string, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "stop "+name)
	return nil
}

func (f *fakeDocker) Remove(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "remove "+name)
	delete(f.state, name)
	return nil
}

func (f *fakeDocker) Start(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "start "+name)
	return nil
}

func TestRestart(t *testing.T) {
	steady = 2 * time.Second
	t.Cleanup(func() { steady = 5 * time.Second })
	ctx := context.Background()
	up := engine.Service{Name: "postgres", State: "running", Health: "healthy"}
	cases := []struct {
		name   string
		after  []engine.Service
		state  string
		code   string
		failed string
	}{
		{"becomes healthy", []engine.Service{{State: "starting", Health: "starting"}, up}, Done, "", ""},
		{"has no check", []engine.Service{{State: "running"}}, Done, "", ""},
		{"has no check and exits soon after", []engine.Service{{State: "running"}, {State: "running"}, {State: "stopped"}}, Failed, "stopped_again", "healthy"},
		{"stops again", []engine.Service{{State: "stopped"}}, Failed, "stopped_again", "healthy"},
		{"never healthy", []engine.Service{{State: "unhealthy", Health: "unhealthy"}}, Failed, "not_healthy", "healthy"},
	}
	for i, c := range cases {
		d := &fakeDocker{state: map[string]engine.Service{"postgres": up, "agent": {Name: "agent", State: "running"}}, after: map[string][]engine.Service{"postgres": c.after}}
		m, err := Open(ctx, t.TempDir(), map[string]Kind{"service.restart": Restart(d, "agent", time.Second, 1500*time.Millisecond)})
		if err != nil {
			t.Fatal(err)
		}
		o, err := m.Start(ctx, "service.restart", map[string]string{"service": "postgres"}, fmt.Sprintf("bbbbbbbb-bbbb-4bbb-8bbb-%012x", i), who, "")
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		m.Wait()
		got, _ := m.Get(o.ID)
		if got.State != c.state || (c.code != "" && got.Failure.Code != c.code) {
			t.Errorf("%s: %s %+v", c.name, got.State, got.Failure)
		}
		if !slices.Equal(d.calls, []string{"stop postgres", "start postgres"}) {
			t.Errorf("%s: docker was asked %v", c.name, d.calls)
		}
		reached := c.failed == ""
		for _, s := range got.Steps {
			want := Done
			if s.Name == c.failed {
				want, reached = Failed, true
			} else if reached && c.failed != "" {
				want = Waiting // after the step that failed
			}
			if s.State != want {
				t.Errorf("%s: step %s is %s", c.name, s.Name, s.State)
			}
		}
	}

	// The services declared to be restarted with the database follow it, one after the other; the others don't.
	d0 := &fakeDocker{state: map[string]engine.Service{
		"postgres": up, "agent": {State: "running", RestartWith: []string{"postgres"}},
		"keycloak": {State: "running", RestartWith: []string{"postgres"}}, "admin": {State: "running"}, "drive": {State: "running", RestartWith: []string{"valkey", "postgres"}},
	}}
	m0, _ := Open(ctx, t.TempDir(), map[string]Kind{"service.restart": Restart(d0, "agent", time.Second, time.Second)})
	o0, err := m0.Start(ctx, "service.restart", map[string]string{"service": "postgres"}, k1, who, "")
	if err != nil {
		t.Fatal(err)
	}
	m0.Wait()
	if got, _ := m0.Get(o0.ID); got.State != Done || !slices.Equal(d0.calls, []string{"stop postgres", "start postgres", "stop drive", "start drive", "stop keycloak", "start keycloak"}) {
		t.Errorf("dependants: %s %v", got.State, d0.calls)
	}

	// Refused before Docker is asked to change anything.
	d := &fakeDocker{state: map[string]engine.Service{"postgres": up, "agent": {Name: "agent", State: "running"}}}
	m, _ := Open(ctx, t.TempDir(), map[string]Kind{"service.restart": Restart(d, "agent", time.Second, time.Second)})
	for code, params := range map[string]map[string]string{
		"not_restartable": {"service": "agent"},
		"unknown_service": {"service": "someone-elses-database"},
		"bad_params":      {"service": "postgres", "signal": "KILL"},
		"bad_params ":     {},
		"bad_params  ":    {"container": "4f1d"},
	} {
		var refused *Refused
		if _, err := m.Start(ctx, "service.restart", params, k1, who, ""); !errors.As(err, &refused) || refused.Code != trim(code) {
			t.Errorf("%v: %v", params, err)
		}
	}
	m.Wait()
	if len(d.calls) != 0 || len(m.List("", "", 10)) != 0 {
		t.Errorf("docker was asked %v", d.calls)
	}
}
