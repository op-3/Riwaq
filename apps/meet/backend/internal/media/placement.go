package media

import (
	"context"
	"log/slog"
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
	// Records: Egress runs beside it and writes into Meet's recordings directory.
	Records bool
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
}

type node struct {
	cfg    NodeConfig
	health Health
}

// Placement keeps every meeting on one media server and chooses that server when the meeting first needs one:
// the active, answering server of lowest priority that has room, least loaded first. Members of one meeting are
// never spread over several servers.
type Placement struct {
	mu    sync.Mutex
	nodes map[string]*node
	rooms map[string]string // room -> server ID
	// recording: rooms that must go to a server that records, when they are placed
	recording map[string]bool
	// People is how many participants a new meeting is counted as, until the server reports its real number.
	People int
	// Moved is told about meetings whose server stopped answering or was put into maintenance.
	Moved func(rooms []string)
	Log   *slog.Logger
}

func NewPlacement() *Placement {
	return &Placement{nodes: map[string]*node{}, rooms: map[string]string{}, recording: map[string]bool{}, People: 2, Log: slog.Default()}
}

// Set replaces the list of servers (after an administrator changed it). Health already known is kept.
func (p *Placement) Set(cfgs []NodeConfig) {
	p.mu.Lock()
	defer p.mu.Unlock()
	next := map[string]*node{}
	for _, c := range cfgs {
		n := &node{cfg: c}
		if old := p.nodes[c.ID]; old != nil {
			n.health = old.health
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

func (p *Placement) pick(recording bool) *node {
	var best *node
	for _, n := range p.nodes {
		if !p.usable(n, p.People) || recording && !n.cfg.Records {
			continue
		}
		if best == nil || n.cfg.Priority < best.cfg.Priority ||
			n.cfg.Priority == best.cfg.Priority && float64(n.health.People)/float64(n.cfg.MaxPeople) < float64(best.health.People)/float64(best.cfg.MaxPeople) {
			best = n
		}
	}
	return best
}

func (p *Placement) Available() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pick(false) != nil
}

// CanRecord reports whether a server that records could take a meeting now.
func (p *Placement) CanRecord() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pick(true) != nil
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
	n := p.pick(p.recording[room])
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
	if h.Up || h.Since.IsZero() {
		h.Since = now
	}
	h.Up = false
	var moved []string
	for room, id := range p.rooms {
		if id == n.cfg.ID {
			delete(p.rooms, room)
			moved = append(moved, room)
		}
	}
	p.Log.Warn("media server down", "server", n.cfg.ID, "error", err)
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

func (p *Placement) Release(room string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.rooms, room)
	delete(p.recording, room)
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
				h.Since = now
			}
			h.Up, h.Failures, h.Error = true, 0, ""
			h.Rooms, h.People = len(res.rooms), 0
			for _, n := range res.rooms {
				h.People += n
			}
			// Rooms placed here that the server does not know yet count as their first people.
			for room, id := range p.rooms {
				if _, ok := res.rooms[room]; id == res.id && !ok {
					h.People += p.People
				}
			}
		}
		p.mu.Unlock()
	}
	if len(moved) > 0 && p.Moved != nil {
		p.Moved(moved)
	}
}
