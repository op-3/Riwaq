package ops

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

var who = Actor{ID: "0190a1b2-0000-7000-8000-000000000001", Name: "Noura Al-Harbi"}

const (
	k1 = "11111111-1111-4111-8111-111111111111"
	k2 = "22222222-2222-4222-8222-222222222222"
	k3 = "33333333-3333-4333-8333-333333333333"
	k4 = "44444444-4444-4444-8444-444444444444"
)

type bench struct {
	runs    atomic.Int32
	release chan struct{}
	started chan struct{}
	// handover lets go of the installation that a finished test.handover keeps.
	handover func()
}

func (b *bench) kinds() map[string]Kind {
	accept := func(context.Context, map[string]string) error { return nil }
	hold := func(ctx context.Context, r *Run) error {
		b.runs.Add(1)
		r.Step("one", "")
		b.started <- struct{}{}
		select {
		case <-b.release:
			r.Step("two", "")
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return map[string]Kind{
		"test.ok": {Steps: []string{"one", "two"}, Check: accept, Run: func(_ context.Context, r *Run) error {
			b.runs.Add(1)
			r.Step("one", "first")
			r.Log("info", "did %s", r.Params["what"])
			r.Step("two", "")
			return nil
		}},
		"test.hold":       {Steps: []string{"one", "two"}, Check: accept, Run: hold},
		"test.hold.again": {Steps: []string{"one", "two"}, Check: accept, Run: hold, Repeatable: true},
		"test.refused": {Steps: []string{"one", "two"}, Check: accept, Run: func(_ context.Context, r *Run) error {
			r.Step("one", "")
			return &Refused{"disk_full", "The disk is full."}
		}},
		"test.handover": {Steps: []string{"one"}, Check: accept, Run: func(_ context.Context, r *Run) error {
			b.handover = r.Hold()
			return nil
		}},
		"test.panic": {Steps: []string{"one"}, Check: accept, Run: func(context.Context, *Run) error { panic("oops") }},
		"test.picky": {Steps: []string{"one"}, Check: func(_ context.Context, p map[string]string) error {
			if p["service"] != "db" {
				return &Refused{"unknown_service", "No such service."}
			}
			return nil
		}, Run: func(context.Context, *Run) error { return nil }},
	}
}

func open(t *testing.T, ctx context.Context, dir string) (*Manager, *bench) {
	t.Helper()
	b := &bench{release: make(chan struct{}), started: make(chan struct{}, 4)}
	m, err := Open(ctx, dir, b.kinds())
	if err != nil {
		t.Fatal(err)
	}
	return m, b
}

func TestAnOperationIsRecordedAndSurvivesARestart(t *testing.T) {
	dir, ctx := t.TempDir(), context.Background()
	m, b := open(t, ctx, dir)
	o, err := m.Start(ctx, "test.ok", map[string]string{"what": "the thing"}, k1, who, "")
	if err != nil {
		t.Fatal(err)
	}
	if o.State != Waiting || len(o.Steps) != 2 || o.Actor != who {
		t.Errorf("accepted as %+v", o)
	}
	m.Wait()
	got, _ := m.Get(o.ID)
	if got.State != Done || got.Steps[0].State != Done || got.Steps[0].Detail != "first" || got.Steps[1].State != Done || got.StartedAt == nil || got.EndedAt == nil || got.Failure != nil {
		t.Errorf("finished as %+v", got)
	}
	if len(got.Log) != 1 || got.Log[0].Text != "did the thing" {
		t.Errorf("log %+v", got.Log)
	}
	// The same key gives the same operation and runs nothing, also after the Agent has restarted.
	for range 2 {
		again, err := m.Start(ctx, "test.ok", map[string]string{"what": "the thing"}, k1, who, "")
		if err != nil || again.ID != o.ID || again.State != Done {
			t.Fatalf("replay: %+v %v", again, err)
		}
		if _, err := m.Start(ctx, "test.ok", map[string]string{"what": "something else"}, k1, who, ""); !errors.Is(err, ErrKeyReused) {
			t.Errorf("a key was accepted for a different request: %v", err)
		}
		if _, err := m.Start(ctx, "test.hold", map[string]string{"what": "the thing"}, k1, who, ""); !errors.Is(err, ErrKeyReused) {
			t.Errorf("a key was accepted for a different kind: %v", err)
		}
		m, _ = open(t, ctx, dir)
	}
	if b.runs.Load() != 1 {
		t.Errorf("ran %d times", b.runs.Load())
	}
	if after, err := m.Get(o.ID); err != nil || after.State != Done || len(after.Log) != 1 {
		t.Errorf("after a restart: %+v %v", after, err)
	}
	// No temporary file is left behind, and the record is private.
	left, _ := filepath.Glob(filepath.Join(dir, "*.tmp"))
	if info, err := os.Stat(filepath.Join(dir, o.ID+".json")); err != nil || len(left) != 0 {
		t.Errorf("files: %v %v %v", info, err, left)
	}
}

func TestWhatIsRefusedBeforeAnythingStarts(t *testing.T) {
	ctx := context.Background()
	m, b := open(t, ctx, t.TempDir())
	var refused *Refused
	cases := map[string]func() error{
		"unknown_kind": func() error {
			_, err := m.Start(ctx, "shell.run", map[string]string{"command": "id"}, k1, who, "")
			return err
		},
		"bad_key":    func() error { _, err := m.Start(ctx, "test.ok", nil, "again", who, ""); return err },
		"bad_actor":  func() error { _, err := m.Start(ctx, "test.ok", nil, k1, Actor{}, ""); return err },
		"bad_actor ": func() error { _, err := m.Start(ctx, "test.ok", nil, k1, Actor{ID: "x", Name: "a\nb"}, ""); return err },
		"unknown_service": func() error {
			_, err := m.Start(ctx, "test.picky", map[string]string{"service": "../../etc"}, k1, who, "")
			return err
		},
	}
	for want, try := range cases {
		err := try()
		if want == "unknown_kind" {
			if !errors.Is(err, ErrUnknownKind) {
				t.Errorf("%s: %v", want, err)
			}
			continue
		}
		if !errors.As(err, &refused) || refused.Code != trim(want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	m.Wait()
	if n := len(m.List("", "", 100)); n != 0 || b.runs.Load() != 0 {
		t.Errorf("%d operations recorded, %d run", n, b.runs.Load())
	}
}

func trim(s string) string {
	for len(s) > 0 && s[len(s)-1] == ' ' {
		s = s[:len(s)-1]
	}
	return s
}

func TestOneOperationAtATime(t *testing.T) {
	ctx := context.Background()
	m, b := open(t, ctx, t.TempDir())
	first, err := m.Start(ctx, "test.hold", nil, k1, who, "")
	if err != nil {
		t.Fatal(err)
	}
	<-b.started
	if cur := m.Current(); cur == nil || cur.ID != first.ID || cur.State != Running || cur.Steps[0].State != Running || cur.Steps[1].State != Waiting {
		t.Errorf("current: %+v", cur)
	}
	var busy *Busy
	if _, err := m.Start(ctx, "test.ok", nil, k2, who, ""); !errors.As(err, &busy) || busy.ID != first.ID {
		t.Fatalf("a second operation was accepted: %v", err)
	}
	// Asking again for the one that runs is not a second operation.
	if same, err := m.Start(ctx, "test.hold", nil, k1, who, ""); err != nil || same.ID != first.ID {
		t.Errorf("replay while running: %v", err)
	}
	close(b.release)
	m.Wait()
	if m.Current() != nil {
		t.Error("the installation is still held")
	}
	if _, err := m.Start(ctx, "test.ok", nil, k2, who, ""); err != nil {
		t.Errorf("after the first finished: %v", err)
	}
	m.Wait()
	// The refused attempt left no record: its key is free and was used just now.
	if list := m.List("", "", 100); len(list) != 2 || list[0].Kind != "test.ok" || list[1].ID != first.ID || len(list[1].Log) != 0 {
		t.Errorf("history: %+v", list)
	}
}

func TestFailureAndRetry(t *testing.T) {
	ctx := context.Background()
	m, _ := open(t, ctx, t.TempDir())
	o, err := m.Start(ctx, "test.refused", map[string]string{"to": "second site"}, k1, who, "")
	if err != nil {
		t.Fatal(err)
	}
	m.Wait()
	got, _ := m.Get(o.ID)
	if got.State != Failed || got.Failure == nil || got.Failure.Code != "disk_full" || got.Steps[0].State != Failed || got.Steps[1].State != Waiting || got.Log[len(got.Log)-1].Level != "error" {
		t.Fatalf("failed as %+v", got)
	}
	again, err := m.Retry(ctx, o.ID, k2, who)
	if err != nil || again.ID == o.ID || again.RetryOf != o.ID || again.Kind != o.Kind || again.Params["to"] != "second site" {
		t.Fatalf("retry: %+v %v", again, err)
	}
	if same, err := m.Retry(ctx, o.ID, k2, who); err != nil || same.ID != again.ID {
		t.Errorf("a repeated retry made another operation: %v", err)
	}
	m.Wait()
	done, _ := m.Start(ctx, "test.ok", nil, k3, who, "")
	m.Wait()
	if _, err := m.Retry(ctx, done.ID, k4, who); !errors.Is(err, ErrNotFailed) {
		t.Errorf("a finished operation was retried: %v", err)
	}
	if _, err := m.Retry(ctx, "000000000000ffffffffffffffff", k4, who); !errors.Is(err, ErrNotFound) {
		t.Errorf("retry of nothing: %v", err)
	}

	// A panic fails the operation, says nothing of its insides, and lets go of the installation.
	p, _ := m.Start(ctx, "test.panic", nil, k4, who, "")
	m.Wait()
	if got, _ := m.Get(p.ID); got.State != Failed || got.Failure.Code != "internal" || m.Current() != nil {
		t.Errorf("after a panic: %+v", got)
	}
}

func TestAnInterruptedOperationIsSettledAtTheNextStart(t *testing.T) {
	for kind, want := range map[string]string{"test.hold": Failed, "test.hold.again": Done} {
		dir := t.TempDir()
		ctx, stop := context.WithCancel(context.Background())
		m, b := open(t, ctx, dir)
		o, err := m.Start(ctx, kind, nil, k1, who, "")
		if err != nil {
			t.Fatal(err)
		}
		<-b.started
		stop() // the Agent is stopped in the middle
		m.Wait()
		var onDisk Operation
		raw, _ := os.ReadFile(filepath.Join(dir, o.ID+".json"))
		if json.Unmarshal(raw, &onDisk); onDisk.State != Running {
			t.Fatalf("%s: left on disk as %s", kind, onDisk.State)
		}

		m, b = open(t, context.Background(), dir)
		if want == Done {
			<-b.started
			if cur := m.Current(); cur == nil || cur.ID != o.ID {
				t.Errorf("%s: not running again", kind)
			}
			close(b.release)
		}
		m.Wait()
		got, _ := m.Get(o.ID)
		if got.State != want {
			t.Fatalf("%s: settled as %+v", kind, got)
		}
		if want == Failed && (got.Failure.Code != "interrupted" || got.Steps[0].State != Failed || got.EndedAt == nil || b.runs.Load() != 0) {
			t.Errorf("%s: %+v, ran %d times", kind, got, b.runs.Load())
		}
		if m.Current() != nil {
			t.Errorf("%s: the installation is still held", kind)
		}
		// Either way the administrator can go on.
		if _, err := m.Start(context.Background(), "test.ok", nil, k2, who, ""); err != nil {
			t.Errorf("%s: next operation: %v", kind, err)
		}
		m.Wait()
	}
}

func TestHistory(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	// A file that is not a record is left alone and does not stop the Agent.
	if err := os.WriteFile(filepath.Join(dir, "notes.json"), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, _ := open(t, ctx, dir)
	keys := []string{k1, k2, k3, k4}
	var ids []string
	for i, kind := range []string{"test.ok", "test.refused", "test.ok", "test.picky"} {
		o, err := m.Start(ctx, kind, map[string]string{"service": "db"}, keys[i], who, "")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, o.ID)
		m.Wait()
		time.Sleep(2 * time.Millisecond)
	}
	all := m.List("", "", 100)
	if len(all) != 4 || all[0].ID != ids[3] || all[3].ID != ids[0] {
		t.Fatalf("order: %v", all)
	}
	if page := m.List("", ids[2], 1); len(page) != 1 || page[0].ID != ids[1] {
		t.Errorf("paging: %+v", page)
	}
	if only := m.List("test.ok", "", 100); len(only) != 2 {
		t.Errorf("by kind: %d", len(only))
	}
	if _, err := os.Stat(filepath.Join(dir, "notes.json")); err != nil {
		t.Error("a file that is not a record was removed")
	}
}

func TestAFinishedOperationCanKeepTheInstallationUntilTheAgentIsReplaced(t *testing.T) {
	ctx := context.Background()
	m, b := open(t, ctx, t.TempDir())
	first, err := m.Start(ctx, "test.handover", nil, k1, who, "")
	if err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if o, _ := m.Get(first.ID); o.State != Done {
		t.Fatalf("the operation: %+v", o)
	}
	var busy *Busy
	if _, err := m.Start(ctx, "test.ok", nil, k2, who, ""); !errors.As(err, &busy) || busy.ID != first.ID {
		t.Fatalf("an operation started before the Agent was replaced: %v", err)
	}
	// The replacement did not happen: this Agent stays and works on.
	b.handover()
	if m.Current() != nil {
		t.Error("the installation is still held")
	}
	if _, err := m.Start(ctx, "test.ok", nil, k2, who, ""); err != nil {
		t.Errorf("after the handover was given up: %v", err)
	}
	m.Wait()
}
