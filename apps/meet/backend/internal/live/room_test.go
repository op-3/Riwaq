package live

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type fakeMedia struct {
	mu       sync.Mutex
	up       bool
	gave     map[string]Node
	suspects int
	node     string // the server Assign gives; "": n1
	permits  []string
	evicted  []string
}

func (f *fakeMedia) Available() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.up }
func (f *fakeMedia) Assign(room string) (Node, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.up {
		return Node{}, false
	}
	if f.gave == nil {
		f.gave = map[string]Node{}
	}
	id := f.node
	if id == "" {
		id = "n1"
	}
	f.gave[room] = Node{ID: id, URL: "wss://media.example.om"}
	return f.gave[room], true
}
func (f *fakeMedia) Token(n Node, room string, g Grant) (string, error) {
	return "token-for-" + g.Identity, nil
}
func (f *fakeMedia) Release(string) {}
func (f *fakeMedia) Permit(_, id string, s []string) {
	f.mu.Lock()
	f.permits = append(f.permits, id+":"+strings.Join(s, " "))
	f.mu.Unlock()
}
func (f *fakeMedia) Evict(_, id string) {
	f.mu.Lock()
	f.evicted = append(f.evicted, id)
	f.mu.Unlock()
}
func (f *fakeMedia) Suspect(string) { f.mu.Lock(); f.suspects++; f.mu.Unlock() }

type fakeRelay struct{}

func (fakeRelay) ICE(string) []ICEServer {
	return []ICEServer{{URLs: []string{"stun:relay.example.om"}}}
}

type member struct {
	t   *testing.T
	out Out
	got []map[string]any
	// wait is how long next waits; 3 s when not set.
	wait time.Duration
}

// next waits for the next message of type typ, skipping others.
func (m *member) next(typ string) map[string]any {
	m.t.Helper()
	wait := m.wait
	if wait == 0 {
		wait = 3 * time.Second
	}
	deadline := time.After(wait)
	for {
		select {
		case b := <-m.out.Send:
			var v map[string]any
			_ = json.Unmarshal(b, &v)
			m.got = append(m.got, v)
			if v["t"] == typ {
				return v
			}
		case <-deadline:
			m.t.Fatalf("no %q message", typ)
		}
	}
}

func modeOf(v map[string]any) map[string]any { return v["mode"].(map[string]any) }

// after waits for a welcome of a later epoch than the given one (earlier ones may still be queued).
func (m *member) after(epoch int) map[string]any {
	m.t.Helper()
	for {
		w := m.next("welcome")
		if int(modeOf(w)["epoch"].(float64)) > epoch {
			return w
		}
	}
}

func newRoom(t *testing.T, media *fakeMedia, p MediaPolicy) *Room {
	return newRoomAt(t, media, p, time.Now)
}

func newRoomAt(t *testing.T, media *fakeMedia, p MediaPolicy, now func() time.Time) *Room {
	return NewRoom(Config{ID: "r", Policy: p, Host: HostPolicy{MinCores: 2, MinUplinkKbps: 1000, StreamKbps: 500},
		Media: media, Relay: fakeRelay{}, Grace: 2 * time.Second, StartWithoutHost: true, Now: now})
}

// clock is the time plus an offset that a test moves forward.
type clock struct{ ahead atomic.Int64 }

func (c *clock) now() time.Time       { return time.Now().Add(time.Duration(c.ahead.Load())) }
func (c *clock) skip(d time.Duration) { c.ahead.Add(int64(d)) }

func join(t *testing.T, r *Room, name string, caps Caps) *member {
	t.Helper()
	o, ok := r.Join(context.Background(), Identity{Name: name, Role: RoleMember, User: name}, caps, "", false)
	if !ok {
		t.Fatal("join refused")
	}
	return &member{t: t, out: o}
}

var all = MediaPolicy{Allowed: []Mode{Direct, Hosted, Server}, Default: "auto", DirectMax: 2, HostMax: 5}

func TestRoomModesAndSignaling(t *testing.T) {
	media := &fakeMedia{up: true}
	r := newRoom(t, media, all)
	a := join(t, r, "a", Caps{})
	w := a.next("welcome")
	if modeOf(w)["mode"] != "direct" {
		t.Fatalf("alone: %v", w["mode"])
	}
	b := join(t, r, "b", Caps{})
	wb := b.next("welcome")
	epoch := int(modeOf(wb)["epoch"].(float64))
	a.next("join")
	// Direct: a signal reaches the other person, with the sender named by the server, not by the page.
	data := json.RawMessage(`{"description":{"type":"offer","sdp":"v=0"}}`)
	r.Receive(a.out.Peer, &In{T: "signal", To: b.out.Peer.ID, Epoch: epoch, Data: data})
	s := b.next("signal")
	if s["from"] != a.out.Peer.ID {
		t.Fatalf("from %v", s["from"])
	}
	// A signal for an older epoch is dropped.
	r.Receive(a.out.Peer, &In{T: "signal", To: b.out.Peer.ID, Epoch: epoch - 1, Data: data})
	// A third person moves the meeting to the server: everyone gets a new epoch and their own token.
	c := join(t, r, "c", Caps{})
	wc := c.next("welcome")
	m := modeOf(wc)
	if m["mode"] != "sfu" || m["token"] != "token-for-"+c.out.Peer.ID || int(m["epoch"].(float64)) != epoch+1 {
		t.Fatalf("third: %v", m)
	}
	wa := a.next("welcome")
	if modeOf(wa)["token"] != "token-for-"+a.out.Peer.ID {
		t.Fatalf("a's token: %v", modeOf(wa))
	}
	// In server mode nothing is passed between pages.
	r.Receive(a.out.Peer, &In{T: "signal", To: b.out.Peer.ID, Epoch: epoch + 1, Data: data})
	r.Receive(a.out.Peer, &In{T: "ping"})
	a.next("pong")
	signals := 0
	for _, v := range b.got {
		if v["t"] == "signal" {
			signals++
		}
	}
	for len(b.out.Send) > 0 {
		var v map[string]any
		_ = json.Unmarshal(<-b.out.Send, &v)
		if v["t"] == "signal" {
			signals++
		}
	}
	if signals != 1 {
		t.Fatalf("b received %d signals, want only the one of the current epoch", signals)
	}
	// Two leave: the meeting stays on the server.
	r.Receive(c.out.Peer, &In{T: "leave"})
	a.next("leave")
	r.Do(func(r *Room) {
		if r.Mode().Mode != Server {
			t.Errorf("moved down to %s", r.Mode().Mode)
		}
	})
}

func TestResumeKeepsTheSameParticipant(t *testing.T) {
	r := newRoom(t, &fakeMedia{}, all)
	a := join(t, r, "a", Caps{})
	w := a.next("welcome")
	resume := w["resume"].(string)
	b := join(t, r, "b", Caps{})
	b.next("welcome")
	r.Lost(a.out)
	away := b.next("peer")
	if away["peer"].(map[string]any)["away"] != true {
		t.Fatalf("not away: %v", away)
	}
	// Someone else can't take the place with the code.
	o, _ := r.Join(context.Background(), Identity{Name: "x", User: "x"}, Caps{}, resume, false)
	if o.Peer == a.out.Peer {
		t.Fatal("another person resumed a's place")
	}
	o2, ok := r.Join(context.Background(), Identity{Name: "a", User: "a"}, Caps{}, resume, false)
	if !ok || o2.Peer != a.out.Peer {
		t.Fatal("a could not come back")
	}
	// The old connection reporting its loss late changes nothing.
	r.Lost(a.out)
	back := (&member{t: t, out: o2}).next("welcome")
	if back["self"].(map[string]any)["id"] != a.out.Peer.ID {
		t.Fatal("came back as someone else")
	}
	r.Do(func(r *Room) {
		if !a.out.Peer.away.IsZero() {
			t.Error("a is marked away after coming back")
		}
	})
}

// A page loaded again comes without the code of its old connection, whose place is still kept for a while.
func TestAPageLoadedAgainIsNotOneMorePerson(t *testing.T) {
	r := newRoom(t, &fakeMedia{up: true}, all)
	a := join(t, r, "a", Caps{})
	b := join(t, r, "b", Caps{})
	r.Do(func(r *Room) { r.locked = true })
	r.Lost(a.out)
	again := join(t, r, "a", Caps{}) // was in it, so a locked meeting lets them back
	r.Do(func(r *Room) {
		if len(r.peers) != 2 || r.peers[a.out.Peer.ID] != nil || r.peers[again.out.Peer.ID] == nil {
			t.Errorf("%d people, the old place is still there: %v", len(r.peers), r.peers[a.out.Peer.ID] != nil)
		}
		if r.mode.Mode != Direct {
			t.Errorf("two people connect by %q", r.mode.Mode)
		}
	})
	if l := b.next("leave"); l["id"] != a.out.Peer.ID || l["reason"] != "replaced" {
		t.Fatalf("b was told %v", l)
	}
	// Another device of theirs that is connected stays, and nobody else profits from a lost place.
	r.Do(func(r *Room) { r.locked = false })
	join(t, r, "b", Caps{})
	r.Lost(again.out)
	r.Do(func(r *Room) {
		r.locked = true
		if len(r.peers) != 3 {
			t.Errorf("%d places, not 3", len(r.peers))
		}
	})
	if o, _ := r.Join(context.Background(), Identity{Name: "x", User: "x", Role: RoleMember}, Caps{}, "", false); o.Refused != "locked" {
		t.Fatalf("a stranger was not refused: %+v", o)
	}
}

func TestAwayTooLongLeaves(t *testing.T) {
	r := newRoom(t, &fakeMedia{}, all)
	a := join(t, r, "a", Caps{})
	a.next("welcome")
	b := join(t, r, "b", Caps{})
	b.next("welcome")
	r.Lost(b.out)
	a.next("peer")
	// After the 2 s grace, at the room's next 1 s tick: up to 3 s, and more on a busy machine.
	a.wait = 6 * time.Second
	l := a.next("leave")
	if l["id"] != b.out.Peer.ID {
		t.Fatalf("leave %v", l)
	}
}

func TestHostDeviceFailover(t *testing.T) {
	media := &fakeMedia{up: false}
	var c clock
	r := newRoomAt(t, media, all, c.now)
	strong := Caps{Cores: 8, UplinkKbps: 20000, Reach: "public", Forward: true}
	ok := Caps{Cores: 8, UplinkKbps: 10000, Reach: "cone", Forward: true}
	weak := Caps{Cores: 2, Reach: "symmetric", Forward: true}
	h := join(t, r, "h", strong)
	h.next("welcome")
	x := join(t, r, "x", ok)
	x.next("welcome")
	y := join(t, r, "y", weak)
	wy := y.next("welcome")
	if m := modeOf(wy); m["mode"] != "host" || m["host"] != h.out.Peer.ID {
		t.Fatalf("three without a server: %v", m)
	}
	// The host may only exchange signals with members; members never with each other.
	e := int(modeOf(wy)["epoch"].(float64))
	r.Receive(x.out.Peer, &In{T: "signal", To: y.out.Peer.ID, Epoch: e, Data: json.RawMessage(`{}`)})
	r.Receive(x.out.Peer, &In{T: "signal", To: h.out.Peer.ID, Epoch: e, Data: json.RawMessage(`{}`)})
	h.next("signal")
	// The host's page reports three times in a row that it can't keep up: the next capable device takes over.
	c.skip(HostSettle)
	for range 3 {
		r.Receive(h.out.Peer, &In{T: "stats", Stats: &Report{Quality: "good", CPU: "cpu"}})
	}
	w := x.after(e)
	if m := modeOf(w); m["host"] != x.out.Peer.ID {
		t.Fatalf("after the host struggled: %v", m)
	}
	// That host's connection drops: nobody can wait for a host.
	r.Lost(x.out)
	w = y.after(e + 1)
	// h struggled and is not chosen again, y can't host: the two who remain talk directly.
	if m := modeOf(w); m["mode"] != "direct" {
		t.Fatalf("after the second host left: %v", m)
	}
}

func TestServerLostMovesTheMeeting(t *testing.T) {
	media := &fakeMedia{up: true}
	r := newRoom(t, media, all)
	strong := Caps{Cores: 8, UplinkKbps: 20000, Reach: "public", Forward: true}
	a := join(t, r, "a", strong)
	b := join(t, r, "b", strong)
	c := join(t, r, "c", strong)
	c.next("welcome")
	a.next("welcome")
	media.mu.Lock()
	media.up = false
	media.mu.Unlock()
	r.Do(func(r *Room) { r.ServerLost() })
	w := b.after(2)
	if modeOf(w)["mode"] != "host" {
		t.Fatalf("after the server was lost: %v", modeOf(w))
	}
}

func TestTheMeetingGoesOnWhenAServerIsBack(t *testing.T) {
	media := &fakeMedia{up: true}
	r := newRoom(t, media, MediaPolicy{Default: "sfu", Allowed: []Mode{Server}})
	a := join(t, r, "a", Caps{})
	b := join(t, r, "b", Caps{})
	set := func(up bool) { media.mu.Lock(); media.up = up; media.mu.Unlock() }
	mode := func() (v ModeView) { r.Do(func(r *Room) { v = r.mode }); return }
	set(false)
	r.Do(func(r *Room) { r.ServerLost() })
	if v := mode(); v.Mode != "" || v.Reason != "server_unavailable" {
		t.Fatalf("without a server: %+v", v)
	}
	lost := mode().Epoch
	r.Do(func(r *Room) { r.expire() })
	if v := mode(); v.Epoch != lost {
		t.Fatalf("people were told again although nothing changed: %+v", v)
	}
	set(true)
	r.Do(func(r *Room) { r.expire() })
	if v := mode(); v.Mode != Server || v.Epoch != lost+1 {
		t.Fatalf("with the server back: %+v", v)
	}
	for _, p := range []*member{a, b} {
		if w := p.after(int(lost)); modeOf(w)["mode"] != "sfu" {
			t.Fatalf("they were not told: %v", modeOf(w))
		}
	}
}

func TestLiveConnectionLimits(t *testing.T) {
	r := newRoom(t, &fakeMedia{}, all)
	tickets := &Tickets{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		tk, ok := tickets.Use(req.URL.Query().Get("ticket"))
		if !ok {
			http.Error(w, "ticket", http.StatusForbidden)
			return
		}
		_ = Serve(w, req, tk)
	}))
	defer srv.Close()
	url := "ws" + strings.TrimPrefix(srv.URL, "http")
	ctx := context.Background()
	k := tickets.Issue(r, Identity{Name: "a", User: "a"}, false)
	// From another site: refused before anything is read.
	_, res, err := websocket.Dial(ctx, url+"?ticket="+k, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {"https://evil.example"}}})
	if err == nil || res == nil || res.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign origin: %v %v", err, res)
	}
	// The ticket was used up by that attempt.
	if _, _, err := websocket.Dial(ctx, url+"?ticket="+k, nil); err == nil {
		t.Fatal("a ticket worked twice")
	}
	// No hello: closed.
	k = tickets.Issue(r, Identity{Name: "a", User: "a"}, false)
	c, _, err := websocket.Dial(ctx, url+"?ticket="+k, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Write(ctx, websocket.MessageText, []byte(`{"t":"signal"}`))
	if _, _, err := c.Read(ctx); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatalf("without hello: %v", err)
	}
	// Flooding: closed.
	k = tickets.Issue(r, Identity{Name: "a", User: "a"}, false)
	c, _, err = websocket.Dial(ctx, url+"?ticket="+k, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Write(ctx, websocket.MessageText, []byte(`{"t":"hello","caps":{}}`))
	go func() {
		for i := 0; i < 2000; i++ {
			if c.Write(ctx, websocket.MessageText, []byte(`{"t":"ping"}`)) != nil {
				return
			}
		}
	}()
	for {
		_, _, err := c.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
				t.Fatalf("flood: %v", err)
			}
			break
		}
	}
	// An expired ticket.
	old := &Tickets{Now: func() time.Time { return time.Now().Add(-2 * time.Minute) }}
	k = old.Issue(r, Identity{}, false)
	old.Now = time.Now
	if _, ok := old.Use(k); ok {
		t.Fatal("an expired ticket worked")
	}
}

// A host device is not replaced by another that is struggling too, nor dropped while everyone's connections to it
// are still being made (measured: five people on one overloaded computer moved host three times in five seconds).
func TestHostDoesNotThrash(t *testing.T) {
	var c clock
	r := newRoomAt(t, &fakeMedia{up: false}, all, c.now)
	strong := Caps{Cores: 8, UplinkKbps: 20000, Reach: "public", Forward: true}
	ok := Caps{Cores: 8, UplinkKbps: 10000, Reach: "cone", Forward: true}
	h := join(t, r, "h", strong)
	x := join(t, r, "x", ok)
	y := join(t, r, "y", ok)
	y.next("welcome")
	host := func() string {
		var id string
		r.Do(func(r *Room) { id = r.mode.Host })
		return id
	}
	if host() != h.out.Peer.ID {
		t.Fatalf("host %q, want h", host())
	}
	report := func(m *member, q Report, n int) {
		for range n {
			r.Receive(m.out.Peer, &In{T: "stats", Stats: &q})
		}
	}
	cpu := Report{Quality: "good", CPU: "cpu"}
	// Just chosen: its first reports don't count.
	report(h, cpu, 3)
	if host() != h.out.Peer.ID {
		t.Fatal("a new host was replaced while it settled")
	}
	// Everyone else struggles on their own side too: nobody can do better, so h keeps the meeting.
	c.skip(HostSettle)
	report(x, Report{Quality: "poor", Cause: "local"}, 1)
	report(y, Report{Quality: "good", CPU: "cpu"}, 1)
	report(h, cpu, 3)
	if host() != h.out.Peer.ID {
		t.Fatalf("moved to %q, which struggles as well", host())
	}
	// Poor only because of someone else's network is not a reason to pass y over.
	report(y, Report{Quality: "poor", Cause: "remote"}, 1)
	report(h, cpu, 1)
	if host() != y.out.Peer.ID {
		t.Fatalf("host %q once y could take over, want y", host())
	}
	// y was just chosen: it settles before its own reports count.
	report(y, cpu, 3)
	if host() != y.out.Peer.ID {
		t.Fatal("the new host was replaced at once")
	}
}
