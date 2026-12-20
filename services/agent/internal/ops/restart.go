package ops

import (
	"context"
	"errors"
	"slices"
	"time"

	"riwaq/agent/internal/engine"
)

// Docker is what the built-in operations need from the engine.
type Docker interface {
	Services(ctx context.Context) ([]engine.Service, error)
	Service(ctx context.Context, name string) (engine.Service, error)
	Stop(ctx context.Context, name string, grace time.Duration) error
	Start(ctx context.Context, name string) error
}

// Restart stops one service of this installation, starts it and waits until it is healthy. Then it restarts the
// services declared to be restarted with it (Compose's depends_on with restart: true), one after the other, in
// the same way. It is repeatable: stopping what is stopped and starting what runs change nothing.
//
// self is the Agent's own service name. It can't restart itself: it would stop before it could start again.
func Restart(d Docker, self string, grace, wait time.Duration) Kind {
	stop := func(ctx context.Context, r *Run, name string) error {
		r.Log("info", "Stopping %s, with up to %s to finish its work", name, grace)
		return d.Stop(ctx, name, grace)
	}
	start := func(ctx context.Context, r *Run, name string) error {
		r.Log("info", "Starting %s", name)
		return d.Start(ctx, name)
	}
	return Kind{
		Steps:      []string{"stop", "start", "healthy", "dependants"},
		Repeatable: true,
		Check: func(ctx context.Context, p map[string]string) error {
			if len(p) != 1 || p["service"] == "" {
				return &Refused{"bad_params", "service.restart takes one parameter: service."}
			}
			if p["service"] == self {
				return &Refused{"not_restartable", "The Agent can't restart itself."}
			}
			if _, err := d.Service(ctx, p["service"]); errors.Is(err, engine.ErrUnknown) {
				return &Refused{"unknown_service", "This installation has no such service."}
			} else if err != nil {
				return err
			}
			return nil
		},
		Run: func(ctx context.Context, r *Run) error {
			name := r.Params["service"]
			r.Step("stop", "")
			if err := stop(ctx, r, name); err != nil {
				return err
			}
			r.Step("start", "")
			if err := start(ctx, r, name); err != nil {
				return err
			}
			r.Step("healthy", "")
			if err := settle(ctx, d, r, name, wait); err != nil {
				return err
			}
			r.Step("dependants", "")
			all, err := d.Services(ctx)
			if err != nil {
				return err
			}
			var with []string
			for _, s := range all {
				if s.Name != self && s.Name != name && slices.Contains(s.RestartWith, name) {
					with = append(with, s.Name)
				}
			}
			if len(with) == 0 {
				r.Log("info", "No service is declared to be restarted with %s", name)
			}
			for _, other := range with {
				r.Log("info", "%s is declared to be restarted with %s", other, name)
				if err := stop(ctx, r, other); err != nil {
					return err
				}
				if err := start(ctx, r, other); err != nil {
					return err
				}
				if err := settle(ctx, d, r, other, wait); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

// steady is how long a service without a health check of its own must keep running to count as started: one that
// fails at once is seen running for a moment first.
var steady = 5 * time.Second

// settle waits until a started service runs, healthy if it has a check of its own.
func settle(ctx context.Context, d Docker, r *Run, name string, wait time.Duration) error {
	deadline := time.Now().Add(wait)
	var since time.Time // when a service without a check was first seen running
	for {
		s, err := d.Service(ctx, name)
		if err != nil {
			return err
		}
		switch {
		case s.State == "running" && s.Health != "":
			r.Log("info", "%s is running and reports healthy", name)
			return nil
		case s.State == "running":
			if since.IsZero() {
				since = time.Now()
			}
			if time.Since(since) >= steady {
				r.Log("info", "%s is running. It has no health check of its own", name)
				return nil
			}
		case s.State == "stopped":
			return &Refused{"stopped_again", name + " started and stopped again. Its own log says why."}
		case time.Now().After(deadline):
			return &Refused{"not_healthy", name + " started but did not become healthy in " + wait.String() + "."}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
