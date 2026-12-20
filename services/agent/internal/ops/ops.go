// Package ops runs the Agent's operations. An operation is recorded on disk before it starts and after every
// step, so that it survives the caller going away, the Agent restarting and the server rebooting.
package ops

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	Waiting = "waiting"
	Running = "running"
	Done    = "done"
	Failed  = "failed"

	keep     = 500 // operations kept in history
	maxLines = 400 // log lines kept per operation
)

var (
	ErrUnknownKind = errors.New("ops: unknown kind of operation")
	ErrNotFound    = errors.New("ops: no such operation")
	ErrKeyReused   = errors.New("ops: this key already belongs to a different request")
	ErrNotFailed   = errors.New("ops: only a failed operation can be retried")
	keyForm        = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	idForm         = regexp.MustCompile(`^[0-9a-f]{28}$`)
)

// Busy is returned when another operation holds the installation.
type Busy struct{ ID string }

func (b *Busy) Error() string { return "ops: operation " + b.ID + " is changing the installation" }

// Refused is a failure with a reason an administrator can act on.
type Refused struct{ Code, Detail string }

func (r *Refused) Error() string { return r.Code + ": " + r.Detail }

type Actor struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Step struct {
	Name      string     `json:"name"`
	State     string     `json:"state"`
	Detail    string     `json:"detail,omitempty"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
}

type Line struct {
	At    time.Time `json:"at"`
	Level string    `json:"level"` // info, warn, error
	Text  string    `json:"text"`
}

type Failure struct {
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

type Operation struct {
	ID        string            `json:"id"`
	Kind      string            `json:"kind"`
	Params    map[string]string `json:"params"`
	Key       string            `json:"key"`
	Actor     Actor             `json:"actor"`
	State     string            `json:"state"`
	Steps     []Step            `json:"steps"`
	Failure   *Failure          `json:"failure,omitempty"`
	RetryOf   string            `json:"retryOf,omitempty"`
	CreatedAt time.Time         `json:"createdAt"`
	StartedAt *time.Time        `json:"startedAt,omitempty"`
	EndedAt   *time.Time        `json:"endedAt,omitempty"`
	Log       []Line            `json:"log"`
}

// Kind is one built-in operation. There is no other way to make the Agent do something.
type Kind struct {
	Steps []string
	// Check refuses parameters before anything is recorded. It must accept only what it understands.
	Check func(ctx context.Context, params map[string]string) error
	// Run does the work. It may be called again for the same operation after an interruption when Repeatable.
	Run func(ctx context.Context, r *Run) error
	// Repeatable: running it again from the start is safe.
	Repeatable bool
}

// Run is what a kind sees of its operation.
type Run struct {
	Params map[string]string
	m      *Manager
	id     string
}

// Hold keeps the installation locked after this operation ends, until release is called or this Agent stops:
// for the moments in which a helper replaces the Agent, so that nothing starts that the replacement would cut off.
func (r *Run) Hold() (release func()) {
	r.m.mu.Lock()
	r.m.held = r.id
	r.m.mu.Unlock()
	return func() {
		r.m.mu.Lock()
		defer r.m.mu.Unlock()
		if r.m.held == r.id {
			r.m.held = ""
			if r.m.holder == r.id {
				r.m.holder = ""
			}
		}
	}
}

// Step marks the named step as running and every step before it as done.
func (r *Run) Step(name, detail string) {
	r.m.change(r.id, func(o *Operation) {
		now := time.Now().UTC()
		for i := range o.Steps {
			s := &o.Steps[i]
			if s.Name == name {
				s.State, s.Detail, s.StartedAt = Running, detail, &now
				break
			}
			if s.State != Done {
				s.State, s.EndedAt = Done, &now
			}
		}
	})
}

// ID is the operation's ID.
func (r *Run) ID() string { return r.id }

func (r *Run) Log(level, format string, a ...any) {
	r.m.change(r.id, func(o *Operation) {
		o.Log = append(o.Log, Line{time.Now().UTC(), level, fmt.Sprintf(format, a...)})
		if len(o.Log) > maxLines {
			o.Log = o.Log[len(o.Log)-maxLines:]
		}
	})
}

type Manager struct {
	dir   string
	kinds map[string]Kind

	mu     sync.Mutex
	all    map[string]*Operation
	byKey  map[string]string
	holder string // the operation changing the installation now
	held   string // a finished operation that keeps the installation until the Agent is replaced
	wg     sync.WaitGroup
	ctx    context.Context
}

// Open reads the recorded operations and settles those that were cut short: a repeatable kind runs again, any
// other is marked failed with the reason "interrupted", because the Agent can't know how far it got.
func Open(ctx context.Context, dir string, kinds map[string]Kind) (*Manager, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	m := &Manager{dir: dir, kinds: kinds, all: map[string]*Operation{}, byKey: map[string]string{}, ctx: ctx}
	names, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		raw, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		var o Operation
		if err := json.Unmarshal(raw, &o); err != nil || !idForm.MatchString(o.ID) || o.ID+".json" != filepath.Base(name) {
			slog.Warn("an operation record can't be read and is left alone", "file", filepath.Base(name))
			continue
		}
		m.all[o.ID], m.byKey[o.Key] = &o, o.ID
	}
	m.prune()
	var again []string
	for _, o := range m.sorted() {
		if o.State != Waiting && o.State != Running {
			continue
		}
		if k, ok := kinds[o.Kind]; ok && k.Repeatable && m.holder == "" {
			m.holder = o.ID
			again = append(again, o.ID)
			continue
		}
		now := time.Now().UTC()
		o.State, o.EndedAt, o.Failure = Failed, &now, &Failure{"interrupted", "The Agent stopped while this was running. Nothing was done by halves on purpose; check the result, then try again."}
		for i := range o.Steps {
			if o.Steps[i].State == Running {
				o.Steps[i].State, o.Steps[i].EndedAt = Failed, &now
			}
		}
		if err := m.save(o); err != nil {
			return nil, err
		}
	}
	for _, id := range again {
		m.all[id].Log = append(m.all[id].Log, Line{time.Now().UTC(), "warn", "The Agent restarted. Starting this again from the beginning."})
		m.start(id)
	}
	return m, nil
}

// Wait returns when no operation is running. For shutdown and for tests.
func (m *Manager) Wait() { m.wg.Wait() }

func newID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	// Time first, so that names sort in the order operations were made.
	return fmt.Sprintf("%012x", time.Now().UnixMilli()) + hex.EncodeToString(b)
}

func (m *Manager) sorted() []*Operation {
	out := make([]*Operation, 0, len(m.all))
	for _, o := range m.all {
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (m *Manager) prune() {
	all := m.sorted()
	for i := 0; i < len(all)-keep; i++ {
		if o := all[i]; o.State == Done || o.State == Failed {
			delete(m.all, o.ID)
			delete(m.byKey, o.Key)
			_ = os.Remove(filepath.Join(m.dir, o.ID+".json"))
		}
	}
}

// save writes the record so that a crash leaves either the old one or the new one, never half of one.
func (m *Manager) save(o *Operation) error {
	raw, err := json.Marshal(o)
	if err != nil {
		return err
	}
	tmp := filepath.Join(m.dir, o.ID+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(m.dir, o.ID+".json"))
}

func (m *Manager) change(id string, f func(*Operation)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o := m.all[id]
	f(o)
	if err := m.save(o); err != nil {
		slog.Error("an operation's record was not written", "operation", id, "error", err)
	}
}

func copyOf(o *Operation) Operation {
	c := *o
	c.Params, c.Steps, c.Log = maps.Clone(o.Params), append([]Step{}, o.Steps...), append([]Line{}, o.Log...)
	return c
}

// Start records an operation and begins it. The same key gives the same operation back and starts nothing.
func (m *Manager) Start(ctx context.Context, kind string, params map[string]string, key string, actor Actor, retryOf string) (Operation, error) {
	k, ok := m.kinds[kind]
	if !ok {
		return Operation{}, ErrUnknownKind
	}
	if !keyForm.MatchString(key) {
		return Operation{}, &Refused{"bad_key", "The request needs a key in UUID form."}
	}
	if actor.ID == "" || len(actor.ID) > 64 || len(actor.Name) > 200 || strings.ContainsAny(actor.ID+actor.Name, "\r\n\x00") {
		return Operation{}, &Refused{"bad_actor", "The request does not say who asked."}
	}
	if params == nil {
		params = map[string]string{}
	}
	m.mu.Lock()
	if id, ok := m.byKey[key]; ok {
		defer m.mu.Unlock()
		if o := m.all[id]; o.Kind == kind && maps.Equal(o.Params, params) {
			return copyOf(o), nil
		}
		return Operation{}, ErrKeyReused
	}
	m.mu.Unlock()
	// Checked outside the lock: a check may ask Docker.
	if err := k.Check(ctx, params); err != nil {
		return Operation{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if id, ok := m.byKey[key]; ok { // the same request arrived twice at once
		return copyOf(m.all[id]), nil
	}
	if m.holder != "" {
		return Operation{}, &Busy{m.holder}
	}
	o := &Operation{ID: newID(), Kind: kind, Params: params, Key: key, Actor: actor, State: Waiting, RetryOf: retryOf, CreatedAt: time.Now().UTC(), Log: []Line{}}
	for _, s := range k.Steps {
		o.Steps = append(o.Steps, Step{Name: s, State: Waiting})
	}
	if err := m.save(o); err != nil {
		return Operation{}, fmt.Errorf("ops: the operation could not be recorded, so it was not started: %w", err)
	}
	m.all[o.ID], m.byKey[key], m.holder = o, o.ID, o.ID
	m.prune()
	m.start(o.ID)
	return copyOf(o), nil
}

// start runs the operation on its own. The caller holds the lock or is alone (Open).
func (m *Manager) start(id string) {
	o := m.all[id]
	k := m.kinds[o.Kind]
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.change(id, func(o *Operation) {
			now := time.Now().UTC()
			o.State, o.StartedAt, o.Failure = Running, &now, nil
			for i := range o.Steps {
				o.Steps[i] = Step{Name: o.Steps[i].Name, State: Waiting}
			}
		})
		err := func() (err error) {
			defer func() {
				if p := recover(); p != nil {
					slog.Error("an operation panicked", "operation", id, "panic", p)
					err = &Refused{"internal", "The Agent hit an error of its own. Its log has the details."}
				}
			}()
			return k.Run(m.ctx, &Run{Params: maps.Clone(o.Params), m: m, id: id})
		}()
		// When the Agent itself is stopping, the record stays "running" and Open settles it at the next start.
		if err != nil && m.ctx.Err() != nil {
			m.mu.Lock()
			m.holder = ""
			m.mu.Unlock()
			return
		}
		m.change(id, func(o *Operation) {
			now := time.Now().UTC()
			o.EndedAt, o.State = &now, Done
			if err != nil {
				o.State = Failed
				var r *Refused
				if errors.As(err, &r) {
					o.Failure = &Failure{r.Code, r.Detail}
				} else {
					o.Failure = &Failure{"failed", err.Error()}
				}
				o.Log = append(o.Log, Line{now, "error", err.Error()})
			}
			for i := range o.Steps {
				switch s := &o.Steps[i]; {
				case s.State == Running && err != nil:
					s.State, s.EndedAt = Failed, &now
				case s.State != Done && err == nil:
					s.State, s.EndedAt = Done, &now
				}
			}
			if m.held != id || err != nil {
				m.holder, m.held = "", ""
			}
		})
	}()
}

// Retry starts a failed operation's work again as a new operation that points back at it.
func (m *Manager) Retry(ctx context.Context, id, key string, actor Actor) (Operation, error) {
	m.mu.Lock()
	o, ok := m.all[id]
	if !ok {
		m.mu.Unlock()
		return Operation{}, ErrNotFound
	}
	if existing, ok := m.byKey[key]; ok && m.all[existing].RetryOf == id {
		defer m.mu.Unlock()
		return copyOf(m.all[existing]), nil
	}
	if o.State != Failed {
		m.mu.Unlock()
		return Operation{}, ErrNotFailed
	}
	kind, params := o.Kind, maps.Clone(o.Params)
	m.mu.Unlock()
	return m.Start(ctx, kind, params, key, actor, id)
}

func (m *Manager) Get(id string) (Operation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if o, ok := m.all[id]; ok {
		return copyOf(o), nil
	}
	return Operation{}, ErrNotFound
}

// Current is the operation that is changing the installation now, if any.
func (m *Manager) Current() *Operation {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.holder == "" {
		return nil
	}
	c := copyOf(m.all[m.holder])
	return &c
}

// List returns operations newest first, without their logs. before is an operation ID to continue after.
func (m *Manager) List(kind, before string, limit int) []Operation {
	m.mu.Lock()
	defer m.mu.Unlock()
	all := m.sorted()
	out := []Operation{}
	for i := len(all) - 1; i >= 0 && len(out) < limit; i-- {
		o := all[i]
		if (before != "" && o.ID >= before) || (kind != "" && !strings.HasPrefix(o.Kind, kind)) {
			continue
		}
		c := copyOf(o)
		c.Log = []Line{}
		out = append(out, c)
	}
	return out
}
