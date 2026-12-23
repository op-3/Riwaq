package media

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"riwaq/meet/internal/live"
)

// Node states, set by an administrator.
const (
	Active      = "active"      // takes new meetings
	Draining    = "draining"    // keeps its meetings, takes no new ones
	Maintenance = "maintenance" // takes nothing; its meetings are moved off
	Disabled    = "disabled"    // the same, and it is not checked
)

// NodeConfig is a media server as an administrator registered it.
type NodeConfig struct {
	Server
	Name      string
	Group     string
	Priority  int // lower is tried first
	MaxPeople int // capacity an administrator set from measurements; 0: no new meetings until it is set
	State     string
	Metrics   string // where its own figures are read; empty: they are not
	// Records: Egress runs beside it and writes into Meet's recordings directory.
	Records bool
	// Own: installed with Meet and used by nothing else, so every room on it is one Meet placed.
	Own bool
}

// Health is what Meet last saw of a server.
type Health struct {
	Up       bool      `json:"up"`
	Checked  time.Time `json:"checked"`
	Since    time.Time `json:"since"` // since when it is up or down
	Failures int       `json:"failures"`
	Rooms    int       `json:"rooms"`
	People   int       `json:"people"`
	Error    string    `json:"error,omitempty"`
	Usage    *Usage    `json:"usage,omitempty"` // none: not measured
}

type node struct {
	cfg      NodeConfig
	health   Health
	counters counters // the last reading of its figures
	// lost: meetings moved off when it stopped answering. A LiveKit server with a Redis lists them, with the people
	// they had, after it is back, and can't end them ("could not find object"): they must not use up its capacity.
	lost map[string]bool
}

// Group is the media servers of one place and the networks whose people should use them.
type Group struct {
	Name     string
	Networks []netip.Prefix
	Fallback string // the group used when this one is full or down
	Others   bool   // for guests and people from any other network
}

// How a server is chosen for a meeting.
const (
	Closest = "closest" // the group most of its people's networks belong to, then its fallback, then any; least busy first
	Least   = "least"   // the least busy
	Fixed   = "fixed"   // by priority, then the least busy
)

// Happened is something about a server that administrators see in its history.
type Happened struct {
	Server, Name string
	Kind         string // down, up, moved, drained
	Meetings     int    // moved: how many
}

// Placement keeps every meeting on one media server and chooses that server when the meeting first needs one, among
// the active, answering servers that have room (see Closest, Least, Fixed). Members of one meeting are never spread
// over several servers.
type Placement struct {
	mu    sync.Mutex
	nodes map[string]*node
	rooms map[string]string // room -> server ID
	// recording: rooms that must go to a server that records, when they are placed
	recording map[string]bool
	groups    []Group
	how       string
	near      map[string]string // room -> the group its people are closest to
	drained   map[string]bool   // draining servers already reported as empty
	// Tell is told what happened to servers; it must not block.
	Tell func(Happened)
	// People is how many participants a new meeting is counted as, until the server reports its real number.
	People int
	// Moved is told about meetings whose server stopped answering or was put into maintenance.
	Moved func(rooms []string)
	Log   *slog.Logger
	// holding: by room and participant, what they may publish (nil: nothing, they are out), while it is being applied.
	holding map[string][]string
	// evictEvery is the time between two removals of the same person, evictFor how long they go on: the tokens
	// LiveKit gives a connected page to come back with are good for ten minutes.
	evictEvery, evictFor time.Duration
}

func NewPlacement() *Placement {
	return &Placement{nodes: map[string]*node{}, rooms: map[string]string{}, recording: map[string]bool{}, near: map[string]string{}, drained: map[string]bool{}, how: Closest, People: 2, Log: slog.Default(),
		evictEvery: 15 * time.Second, evictFor: 10*time.Minute + 30*time.Second}
}

// Set replaces the list of servers (after an administrator changed it). Health already known is kept.
func (p *Placement) Set(cfgs []NodeConfig) {
	p.mu.Lock()
	defer p.mu.Unlock()
	next := map[string]*node{}
	for _, c := range cfgs {
		n := &node{cfg: c}
		if old := p.nodes[c.ID]; old != nil {
			n.health, n.counters, n.lost = old.health, old.counters, old.lost
		}
		next[c.ID] = n
	}
	p.nodes = next
	var moved []string
	for room, id := range p.rooms {
		if n := next[id]; n == nil || n.cfg.State == Maintenance || n.cfg.State == Disabled {
			delete(p.rooms, room)
			moved = append(moved, room)
		}
	}
	if len(moved) > 0 && p.Moved != nil {
		go p.Moved(moved)
	}
}

// Origins are the addresses pages may connect to: those of the servers a meeting can be on. livekit-client also asks
// the same address over HTTP why a connection failed.
func (p *Placement) Origins() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, n := range p.nodes {
		u, err := url.Parse(n.cfg.URL)
		if err != nil || u.Host == "" || n.cfg.State == Disabled || strings.ContainsAny(u.Host, "; ,'\"") {
			continue
		}
		switch u.Scheme {
		case "ws":
			out = append(out, "ws://"+u.Host, "http://"+u.Host)
		case "wss":
			out = append(out, "wss://"+u.Host, "https://"+u.Host)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (p *Placement) usable(n *node, extra int) bool {
	return n.cfg.State == Active && n.health.Up && n.cfg.MaxPeople > 0 && n.health.People+extra <= n.cfg.MaxPeople
}

func (p *Placement) pick(recording bool, near string) *node {
	var best *node
	busy := func(n *node) float64 { return float64(n.health.People) / float64(n.cfg.MaxPeople) }
	rank := func(n *node) int {
		switch p.how {
		case Fixed:
			return n.cfg.Priority
		case Closest:
			return p.distance(near, n.cfg.Group)
		}
		return 0
	}
	for _, n := range p.nodes {
		if !p.usable(n, p.People) || recording && !n.cfg.Records {
			continue
		}
		// The last comparison only makes the choice the same every time.
		if best == nil || cmp.Or(cmp.Compare(rank(n), rank(best)), cmp.Compare(busy(n), busy(best)), cmp.Compare(n.cfg.Priority, best.cfg.Priority),
			cmp.Compare(n.cfg.ID, best.cfg.ID)) < 0 {
			best = n
		}
	}
	return best
}

// distance is how far a group is from the one a meeting's people are closest to: itself, its fallback, their
// fallback in turn, then every other group.
func (p *Placement) distance(from, to string) int {
	if from == "" {
		return 0 // no group is closer: the least busy
	}
	at := from
	for d := range len(p.groups) {
		if at == to {
			return d
		}
		i := slices.IndexFunc(p.groups, func(g Group) bool { return g.Name == at })
		if i < 0 || p.groups[i].Fallback == "" {
			break
		}
		at = p.groups[i].Fallback
	}
	return len(p.groups) + 1
}

// Choose sets how servers are chosen, and the groups.
func (p *Placement) Choose(how string, groups []Group) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.how, p.groups = how, groups
}

// GroupOf is the group an address belongs to: the narrowest network that holds it, or the group for all others.
func (p *Placement) GroupOf(a netip.Addr, guest bool) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	name, bits, others := "", -1, ""
	for _, g := range p.groups {
		if g.Others {
			others = g.Name
		}
		for _, n := range g.Networks {
			if !guest && n.Contains(a.Unmap()) && n.Bits() > bits {
				name, bits = g.Name, n.Bits()
			}
		}
	}
	return cmp.Or(name, others)
}

// Near says which group the room's people are closest to, for when it is placed.
func (p *Placement) Near(room, group string) {
	p.mu.Lock()
	p.near[room] = group
	p.mu.Unlock()
}

func (p *Placement) tell(h Happened) {
	if p.Tell != nil {
		p.Tell(h)
	}
}

func (p *Placement) Available() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pick(false, "") != nil
}

// CanRecord reports whether a server that records could take a meeting now.
func (p *Placement) CanRecord() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pick(true, "") != nil
}

// HasRecorder reports whether any server records, whatever its state now: recording is offered at all.
func (p *Placement) HasRecorder() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, n := range p.nodes {
		if n.cfg.Records {
			return true
		}
	}
	return false
}

// ForRecording asks that the room, when it is placed, go to a server that records.
func (p *Placement) ForRecording(room string) {
	p.mu.Lock()
	p.recording[room] = true
	p.mu.Unlock()
}

func (p *Placement) Assign(room string) (live.Node, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if id, ok := p.rooms[room]; ok {
		if n := p.nodes[id]; n != nil && n.health.Up {
			return live.Node{ID: id, URL: n.cfg.URL}, true
		}
	}
	n := p.pick(p.recording[room], p.near[room])
	if n == nil {
		return live.Node{}, false
	}
	p.rooms[room] = n.cfg.ID
	// Counted at once, so that meetings started together don't all land on the same server before it reports.
	n.health.People += p.People
	n.health.Rooms++
	return live.Node{ID: n.cfg.ID, URL: n.cfg.URL}, true
}

// down takes a server out of use and returns the meetings that were on it. p.mu is held.
func (p *Placement) down(n *node, now time.Time, err error) []string {
	h := &n.health
	was := h.Up
	if h.Up || h.Since.IsZero() {
		h.Since = now
		p.Log.Warn("media server down", "server", n.cfg.ID, "error", err) // once, not at every check while it stays down
	}
	h.Up = false
	var moved []string
	for room, id := range p.rooms {
		if id == n.cfg.ID {
			delete(p.rooms, room)
			moved = append(moved, room)
			if n.lost == nil {
				n.lost = map[string]bool{}
			}
			n.lost[room] = true
		}
	}
	if was {
		p.tell(Happened{Server: n.cfg.ID, Name: n.cfg.Name, Kind: "down"})
	}
	if len(moved) > 0 {
		p.tell(Happened{Server: n.cfg.ID, Name: n.cfg.Name, Kind: "moved", Meetings: len(moved)})
	}
	return moved
}

// Suspect checks the room's server now, twice a second apart, because its people lost it. A server that answers
// neither is down at once; one that answers stays, and the people reconnect to it.
func (p *Placement) Suspect(room string) {
	p.mu.Lock()
	n := p.nodes[p.rooms[room]]
	p.mu.Unlock()
	if n == nil {
		return
	}
	s := n.cfg.Server
	go func() {
		var err error
		for try := range 2 {
			if try > 0 {
				time.Sleep(time.Second)
			}
			ctx, cancel := context.WithTimeout(context.Background(), checkWithin)
			_, err = s.Rooms(ctx)
			cancel()
			if err == nil {
				return
			}
		}
		p.mu.Lock()
		var moved []string
		if cur := p.nodes[s.ID]; cur != nil {
			cur.health.Failures, cur.health.Error = cur.health.Failures+2, err.Error()
			moved = p.down(cur, time.Now(), err)
		}
		p.mu.Unlock()
		if len(moved) > 0 && p.Moved != nil {
			p.Moved(moved)
		}
	}()
}

// Permit and Evict run beside the room: what is asked for last holds, and a server that doesn't answer delays nobody.
func (p *Placement) Permit(room, identity string, publish []string) {
	p.enforce(room, identity, publish)
}

// Evict takes someone off the room's server, and again until any token they hold has run out: a page that keeps
// its token could come back with it.
func (p *Placement) Evict(room, identity string) { p.enforce(room, identity, nil) }

func (p *Placement) enforce(room, identity string, publish []string) {
	key := room + "/" + identity
	p.mu.Lock()
	if p.holding == nil {
		p.holding = map[string][]string{}
	}
	_, busy := p.holding[key]
	p.holding[key] = publish
	p.mu.Unlock()
	if busy {
		return // the one at work sees the change
	}
	go func() {
		var done []string
		until := time.Now().Add(p.evictFor)
		evicting := false
		for {
			p.mu.Lock()
			want := p.holding[key]
			srv := p.nodes[p.rooms[room]]
			if srv == nil || want != nil && done != nil && slices.Equal(want, done) || time.Now().After(until) {
				delete(p.holding, key)
				p.mu.Unlock()
				return
			}
			s := srv.cfg.Server
			p.mu.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			var err error
			if want == nil {
				if !evicting {
					evicting, until = true, time.Now().Add(p.evictFor)
				}
				err = s.Remove(ctx, room, identity)
			} else {
				err = s.Allow(ctx, room, identity, want)
				if e := (*APIError)(nil); errors.As(err, &e) && e.Code == "not_found" {
					err = nil // not connected: their next token carries it
				}
				if err == nil {
					done = want
				}
			}
			cancel()
			if err != nil {
				p.Log.Warn("media server did not apply a change of rights", "room", room, "error", err)
				time.Sleep(time.Second)
			} else if want == nil {
				time.Sleep(p.evictEvery)
			}
		}
	}()
}

func (p *Placement) Release(room string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.rooms, room)
	delete(p.recording, room)
	delete(p.near, room)
}

// ServerByID is a server by its ID, and whether it records: a recording outlives its room while Egress finishes.
func (p *Placement) ServerByID(id string) (s *Server, records, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := p.nodes[id]
	if n == nil {
		return nil, false, false
	}
	c := n.cfg.Server
	return &c, n.cfg.Records, true
}

func (p *Placement) Token(n live.Node, room string, g live.Grant) (string, error) {
	p.mu.Lock()
	s := p.nodes[n.ID]
	p.mu.Unlock()
	if s == nil {
		return "", &APIError{Status: 404, Code: "not_found", Msg: "media server removed"}
	}
	return s.cfg.Server.Token(room, g)
}

// Server returns the server a room is on, for moderation and recording.
func (p *Placement) Server(room string) (*Server, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if n := p.nodes[p.rooms[room]]; n != nil {
		s := n.cfg.Server
		return &s, true
	}
	return nil, false
}

// Snapshot is every server with its health and the rooms Meet placed on it.
type Snapshot struct {
	Config NodeConfig
	Health Health
	Rooms  []string
}

func (p *Placement) Snapshot() []Snapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Snapshot, 0, len(p.nodes))
	for id, n := range p.nodes {
		s := Snapshot{Config: n.cfg, Health: n.health}
		for room, on := range p.rooms {
			if on == id {
				s.Rooms = append(s.Rooms, room)
			}
		}
		slices.Sort(s.Rooms)
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b Snapshot) int { return a.Config.Priority - b.Config.Priority })
	return out
}

// checkWithin is how long a server has to answer a check. A stopped server's address may drop packets rather than
// refuse them; waiting the API's full timeout made a failure take 37 s to notice (measured).
const checkWithin = 3 * time.Second

// Watch checks every server every interval. A server that fails two checks in a row is down, and its meetings
// are moved: their participants reconnect to another server (a pause, not a seamless move).
func (p *Placement) Watch(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		p.check(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (p *Placement) check(ctx context.Context) {
	p.mu.Lock()
	var servers []Server
	for _, n := range p.nodes {
		if n.cfg.State != Disabled {
			servers = append(servers, n.cfg.Server)
		}
	}
	p.mu.Unlock()
	type result struct {
		id    string
		rooms map[string]int
		err   error
	}
	results := make(chan result, len(servers))
	for _, s := range servers {
		go func() {
			c, cancel := context.WithTimeout(ctx, checkWithin)
			defer cancel()
			rooms, err := s.Rooms(c)
			results <- result{s.ID, rooms, err}
		}()
	}
	now := time.Now()
	var moved []string
	for range servers {
		res := <-results
		p.mu.Lock()
		n := p.nodes[res.id]
		if n == nil {
			p.mu.Unlock()
			continue
		}
		h := &n.health
		h.Checked = now
		if res.err != nil {
			h.Failures++
			h.Error = res.err.Error()
			// Down after two failures in a row, or at once when it has not answered since Meet started.
			if h.Failures >= 2 || !h.Up {
				moved = append(moved, p.down(n, now, res.err)...)
			}
		} else {
			if !h.Up {
				if !h.Since.IsZero() { // not the first time it is seen since Meet started
					p.tell(Happened{Server: n.cfg.ID, Name: n.cfg.Name, Kind: "up"})
				}
				h.Since = now
			}
			h.Up, h.Failures, h.Error = true, 0, ""
			h.Rooms, h.People = 0, 0
			for room, people := range res.rooms {
				if p.rooms[room] == res.id {
					delete(n.lost, room) // placed here again
				} else if n.cfg.Own || n.lost[room] {
					continue
				}
				h.Rooms++
				h.People += people
			}
			for room := range n.lost {
				if _, listed := res.rooms[room]; !listed {
					delete(n.lost, room)
				}
			}
			// Rooms placed here that the server does not know yet count as their first people.
			placed := 0
			for room, id := range p.rooms {
				if id != res.id {
					continue
				}
				placed++
				if _, ok := res.rooms[room]; !ok {
					h.People += p.People
				}
			}
			// A draining server without meetings may be restarted: said once.
			if empty := n.cfg.State == Draining && placed == 0 && h.Rooms == 0; !empty {
				delete(p.drained, res.id)
			} else if !p.drained[res.id] {
				p.drained[res.id] = true
				p.tell(Happened{Server: n.cfg.ID, Name: n.cfg.Name, Kind: "drained"})
			}
		}
		p.mu.Unlock()
	}
	if len(moved) > 0 && p.Moved != nil {
		p.Moved(moved)
	}
}
