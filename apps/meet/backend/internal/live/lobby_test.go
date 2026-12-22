package live

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"
)

type seen struct {
	joined []string
	left   []string
	locked []bool
	cohost [][]string
	ended  []string
}

type recorder struct {
	noted, measured []string
	said            []string
	mu              sync.Mutex
	joined          []string
	left            []string
	locked          []bool
	cohost          [][]string
	ended           []string
}

func (e *recorder) Joined(p *Peer) {
	e.mu.Lock()
	e.joined = append(e.joined, p.Who.Name)
	e.mu.Unlock()
}
func (e *recorder) Left(p *Peer, r string) {
	e.mu.Lock()
	e.left = append(e.left, p.Who.Name+":"+r)
	e.mu.Unlock()
}
func (e *recorder) Said(p *Peer, text string, _ time.Time) {
	e.mu.Lock()
	e.said = append(e.said, p.Who.Name+":"+text)
	e.mu.Unlock()
}
func (e *recorder) Locked(on bool)     { e.mu.Lock(); e.locked = append(e.locked, on); e.mu.Unlock() }
func (e *recorder) Cohosts(u []string) { e.mu.Lock(); e.cohost = append(e.cohost, u); e.mu.Unlock() }
func (e *recorder) Ended(by, why string) {
	e.mu.Lock()
	e.ended = append(e.ended, by+":"+why)
	e.mu.Unlock()
}
func (e *recorder) Noted(kind, name string, data map[string]any) {
	e.mu.Lock()
	e.noted = append(e.noted, kind+":"+name)
	e.mu.Unlock()
}
func (e *recorder) Measured(p *Peer) {
	e.mu.Lock()
	e.measured = append(e.measured, p.Visit())
	e.mu.Unlock()
}
func (e *recorder) has(note string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Contains(e.noted, note)
}
func (e *recorder) snapshot() seen {
	e.mu.Lock()
	defer e.mu.Unlock()
	return seen{joined: append([]string{}, e.joined...), left: append([]string{}, e.left...), locked: append([]bool{}, e.locked...),
		cohost: append([][]string{}, e.cohost...), ended: append([]string{}, e.ended...)}
}

func room(t *testing.T, cfg Config) (*Room, *recorder) {
	ev := &recorder{}
	cfg.ID, cfg.Policy, cfg.Media, cfg.Relay, cfg.Events = "r", all, &fakeMedia{up: true}, fakeRelay{}, ev
	if cfg.Grace == 0 {
		cfg.Grace = 2 * time.Second
	}
	return NewRoom(cfg), ev
}

func enter(t *testing.T, r *Room, who Identity, wait bool) (*member, string) {
	t.Helper()
	o, ok := r.Join(context.Background(), who, Caps{E2EE: true, Key: pageKey(1)}, "", wait)
	if !ok {
		return nil, o.Refused
	}
	return &member{t: t, out: o}, ""
}

func host(name string) Identity { return Identity{User: name, Name: name, Role: RoleHost} }
func user(name string) Identity { return Identity{User: name, Name: name, Role: RoleMember} }
func guest(name string) Identity {
	return Identity{GuestID: name, Name: name, Role: RoleGuest, Guest: true}
}

func TestWaitingRoom(t *testing.T) {
	r, ev := room(t, Config{StartWithoutHost: true})
	h, _ := enter(t, r, host("h"), false)
	h.next("welcome")
	g, _ := enter(t, r, guest("g"), true)
	w := g.next("waiting")
	if w["reason"] != "room" {
		t.Fatalf("guest: %v", w)
	}
	lobby := h.next("lobby")
	for len(lobby["x"].([]any)) == 0 { // the empty one sent when the host came
		lobby = h.next("lobby")
	}
	ws := lobby["x"].([]any)
	if len(ws) != 1 || ws[0].(map[string]any)["guest"] != true {
		t.Fatalf("host's lobby: %v", lobby)
	}
	// Someone waiting can't do anything in the meeting.
	r.Receive(g.out.Peer, &In{T: "signal", To: h.out.Peer.ID, Epoch: 1})
	r.Receive(g.out.Peer, &In{T: "admit", ID: g.out.Peer.ID})
	r.Receive(g.out.Peer, &In{T: "ping"})
	g.next("pong")
	// Only a host admits.
	m, _ := enter(t, r, user("m"), false)
	m.next("welcome")
	r.Receive(m.out.Peer, &In{T: "admit", ID: g.out.Peer.ID})
	if ref := m.next("refused"); ref["reason"] != "not_host" {
		t.Fatalf("member admitted: %v", ref)
	}
	r.Receive(h.out.Peer, &In{T: "admit", ID: g.out.Peer.ID})
	g.next("welcome")
	if got := ev.snapshot().joined; len(got) != 3 || got[2] != "g" {
		t.Fatalf("joined: %v", got)
	}
	// A second guest is declined: told so, and gone.
	g2, _ := enter(t, r, guest("g2"), true)
	g2.next("waiting")
	r.Receive(h.out.Peer, &In{T: "deny", ID: g2.out.Peer.ID})
	select {
	case why := <-g2.out.Kick:
		if why != "denied" {
			t.Fatalf("declined: %s", why)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the declined guest was not told")
	}
}

func TestWaitingForTheHost(t *testing.T) {
	r, _ := room(t, Config{})
	a, _ := enter(t, r, user("a"), false)
	if w := a.next("waiting"); w["reason"] != "host" {
		t.Fatalf("before the host: %v", w)
	}
	b, _ := enter(t, r, user("b"), true) // the waiting room applies to b: the host's arrival doesn't let b in
	b.next("waiting")
	h, _ := enter(t, r, host("h"), false)
	h.next("welcome")
	a.next("welcome")
	r.Do(func(r *Room) {
		if in, waiting := r.Count(); in != 2 || waiting != 1 {
			t.Errorf("in %d, waiting %d", in, waiting)
		}
	})
}

func TestLockRemoveRoleEnd(t *testing.T) {
	r, ev := room(t, Config{StartWithoutHost: true, MaxPeople: 4, Organizer: "h"})
	h, _ := enter(t, r, host("h"), false)
	h.next("welcome")
	m, _ := enter(t, r, user("m"), false)
	m.next("welcome")
	on := true
	r.Receive(h.out.Peer, &In{T: "lock", On: &on})
	m.next("locked")
	if _, why := enter(t, r, user("late"), false); why != "locked" {
		t.Fatalf("locked meeting let someone in: %q", why)
	}
	// Hosts still come in.
	h2, _ := enter(t, r, Identity{User: "h2", Name: "h2", Role: RoleCohost}, false)
	h2.next("welcome")
	off := false
	r.Receive(h.out.Peer, &In{T: "lock", On: &off})
	// Made co-host, then removed: a removed person can't come back in this meeting.
	r.Receive(h.out.Peer, &In{T: "role", ID: m.out.Peer.ID, Value: "cohost"})
	m.next("lobby")
	r.Receive(h2.out.Peer, &In{T: "remove", ID: h.out.Peer.ID}) // a co-host can't remove the organizer
	r.Receive(h.out.Peer, &In{T: "remove", ID: m.out.Peer.ID})
	if why := <-m.out.Kick; why != "removed" {
		t.Fatalf("removed: %s", why)
	}
	if _, why := enter(t, r, user("m"), false); why != "removed" {
		t.Fatalf("a removed person came back: %q", why)
	}
	// Full.
	enter(t, r, user("x"), false)
	enter(t, r, user("y"), false)
	if _, why := enter(t, r, user("z"), false); why != "full" {
		t.Fatalf("over the limit: %q", why)
	}
	r.Receive(h.out.Peer, &In{T: "end"})
	if why := <-h2.out.Kick; why != "ended_by_host" {
		t.Fatalf("end: %s", why)
	}
	select {
	case <-r.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("an ended meeting stayed open")
	}
	got := ev.snapshot()
	if len(got.locked) != 2 || len(got.ended) != 1 || got.ended[0] != "h:ended_by_host" || len(got.cohost) != 1 || got.cohost[0][0] != "m" {
		t.Fatalf("events: %+v", got)
	}
}

func TestTimeLimit(t *testing.T) {
	var mu sync.Mutex
	now := time.Now()
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	r, ev := room(t, Config{StartWithoutHost: true, MaxDuration: time.Hour, Now: clock})
	a, _ := enter(t, r, user("a"), false)
	a.next("welcome")
	mu.Lock()
	now = now.Add(51 * time.Minute)
	mu.Unlock()
	if n := a.next("notice"); n["reason"] != "time_limit_soon" {
		t.Fatalf("warning: %v", n)
	}
	mu.Lock()
	now = now.Add(10 * time.Minute)
	mu.Unlock()
	if why := <-a.out.Kick; why != "time_limit" {
		t.Fatalf("limit: %s", why)
	}
	if got := ev.snapshot().ended; len(got) != 1 || got[0] != ":time_limit" {
		t.Fatalf("ended: %v", got)
	}
}

func TestServerLostReports(t *testing.T) {
	media := &fakeMedia{up: true}
	r := NewRoom(Config{ID: "r", Policy: all, Chosen: "sfu", Media: media, Relay: fakeRelay{}, Grace: 2 * time.Second, StartWithoutHost: true})
	var ms []*member
	for _, n := range []string{"a", "b", "c"} {
		m, _ := enter(t, r, user(n), false)
		ms = append(ms, m)
	}
	var epoch int
	r.Do(func(r *Room) { epoch = r.Mode().Epoch })
	if r.Mode().Mode != Server {
		t.Fatalf("mode: %+v", r.Mode())
	}
	suspects := func() int { media.mu.Lock(); defer media.mu.Unlock(); return media.suspects }
	r.Receive(ms[0].out.Peer, &In{T: "server_down", Epoch: epoch})
	r.Receive(ms[0].out.Peer, &In{T: "server_down", Epoch: epoch}) // the same person twice is still one
	r.Receive(ms[1].out.Peer, &In{T: "server_down", Epoch: epoch - 1})
	r.Do(func(*Room) {})
	if n := suspects(); n != 0 {
		t.Fatalf("one person (and an old epoch) asked for a check: %d", n)
	}
	r.Receive(ms[1].out.Peer, &In{T: "server_down", Epoch: epoch})
	r.Receive(ms[2].out.Peer, &In{T: "server_down", Epoch: epoch})
	r.Do(func(*Room) {})
	if n := suspects(); n != 1 {
		t.Fatalf("two people: one check, not %d", n)
	}
}
