package live

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"time"
)

type Role string

const (
	RoleHost   Role = "host"
	RoleCohost Role = "cohost"
	RoleMember Role = "member"
	RoleGuest  Role = "guest"
)

// Identity is who a connection is, decided by the server when it issued the ticket.
type Identity struct {
	User    string // Riwaq ID; empty for a guest
	GuestID string // a guest's pass ID
	Name    string
	Role    Role
	Guest   bool
	Session string // the sign-in session they came with (session.Session.Key); empty for a guest
	// Network is the media server group their address belongs to (media.Placement.GroupOf); empty: none.
	Network string
}

// key is the same for every connection of one person.
func (w Identity) key() string {
	if w.User != "" {
		return w.User
	}
	return "guest:" + w.GuestID
}

// Runs is whether the person runs the meeting: its organizer or a co-host.
func (w Identity) Runs() bool { return w.Role == RoleHost || w.Role == RoleCohost }

// Events tells the rest of Meet what happened in a room, from the room's goroutine: it must not block for long.
type Events interface {
	Joined(p *Peer)                          // someone came into the meeting (not the waiting room); a resumed connection is not new
	Left(p *Peer, reason string)             // someone is out of the meeting for good
	Locked(on bool)                          // a host locked or unlocked the meeting
	Cohosts(users []string)                  // the people made co-host (or given the host's role) during the meeting
	Said(p *Peer, text string, at time.Time) // a chat message, kept with the meeting for the people who were in it
	// Noted is anything else worth finding again when someone looks into a problem: mode, lost, returned, admitted,
	// feature, quality, server_lost, host_changed, watch_started, watch_ended. name is whom it is about.
	Noted(kind, name string, data map[string]any)
	Measured(p *Peer)            // once a minute and before Left: the person's Meter has grown
	Ended(by string, why string) // the meeting ended for everyone: a host's ID or "", and why
}

// Node is a media server a meeting is placed on.
type Node struct {
	ID  string
	URL string // what the page connects to (wss://…)
}

// Media places meetings on media servers and issues their tokens.
type Media interface {
	// Assign returns the media server for the room, choosing one when there is none yet. It must not block for
	// long: it decides from what it already knows about the servers.
	Assign(room string) (Node, bool)
	// Available reports whether Assign would find a server now.
	Available() bool
	// Token lets one participant into the room on that server, with only the rights given.
	Token(node Node, room string, p Grant) (string, error)
	// Release tells the placement that the room has ended.
	Release(room string)
	// Suspect asks for the room's server to be checked now, because its people lost it. The placement decides;
	// a server that does not answer is taken out of use and its meetings moved (Moved).
	Suspect(room string)
	// Permit changes what someone already on the room's server may send. Evict takes them off it, for as long as the
	// token they were given could let them back in. Neither blocks. A page is told the same things, but only an honest
	// page follows; the server is what holds.
	Permit(room, identity string, publish []string)
	Evict(room, identity string)
}

// Grant is what a participant may do on the media server.
type Grant struct {
	Identity string
	Name     string
	Publish  []string // camera, microphone, screen_share, screen_share_audio; empty: receive only
	Hidden   bool
}

// Relay issues credentials for the STUN and TURN servers, for one participant.
type Relay interface {
	ICE(identity string) []ICEServer
}

type Config struct {
	ID      string // the room's name on the media server: random, never the meeting code
	Meeting string
	// Organizer is the meeting's organizer's Riwaq ID.
	Organizer string
	Chosen    string // the meeting's mode setting: auto or a mode
	E2EE      bool
	Policy    MediaPolicy
	Host      HostPolicy
	Media     Media
	Relay     Relay
	// Grace is how long a lost connection keeps its place before the others are told the person left.
	Grace time.Duration
	// Closed is called once, from the room's goroutine, when the last person has gone.
	Closed func()
	// The meeting's limits and rules: 0 means none.
	// Recorder records the meeting on its media server; nil: recording is not available. MayRecord is who may start
	// or stop it (the organization's policy and the meeting's settings).
	Recorder  Recorder
	MayRecord func(Identity) bool
	// Captioner recognizes speech for live captions; nil: captions are not available. CaptionLangs are the
	// languages that may be spoken (the first is where the meeting starts); MayCaption is who may turn them on.
	Captioner    Captioner
	CaptionLangs []string
	MayCaption   func(Identity) bool
	// Child is the number of a breakout room, made by the meeting's own room; 0 for the meeting's own room.
	Child int
	// A breakout room's: Help tells the meeting's hosts that someone in it asks for one of them; Breakouts is the
	// rooms as they were when it was made.
	Help      func()
	Breakouts *out
	// Gone tells the meeting's room that someone in a breakout room left the meeting or was removed from it.
	Gone func(who Identity, reason string)
	// Rules are what everyone may do when the meeting starts (the meeting's settings).
	Rules Rules
	// What the organization keeps from guests, whatever the meeting's rules let everyone do.
	GuestsNoChat, GuestsNoShare bool
	MaxPeople                   int
	MaxDuration                 time.Duration
	StartWithoutHost            bool
	Events                      Events
	Now                         func() time.Time
	Log                         *slog.Logger
}

type Peer struct {
	ID     string
	Who    Identity
	resume string
	out    chan []byte
	kick   chan string // tells the connection to close, with the reason
	caps   Caps
	media  MediaState
	report *Report
	meter  *Meter
	visit  string // the ID they first had: a stay in a breakout room gives a new one
	poor   int    // reports in a row in which this host could not keep up
	hand   int64
	// mayUnmute: a host asked this person to turn their microphone on while the rules keep microphones off.
	mayUnmute bool
	// granted is what the media server lets them send now (publishes); "" until they are given a token.
	granted string
	reacted time.Time
	// back: this connection is someone returning from a breakout room, was.
	back   bool
	was    int
	joined time.Time
	away   time.Time
	broken map[string]bool
	// waiting is why someone is not in the meeting yet: room (the waiting room) or host (no host has come).
	waiting string
	// lostServer is the epoch in which this person's page lost the media server.
	lostServer int
}

// Waiting reports whether the person is in the waiting room rather than the meeting.
func (p *Peer) Waiting() bool { return p.waiting != "" }

func (p *Peer) view() PeerView {
	v := PeerView{ID: p.ID, Name: p.Who.Name, Role: p.Who.Role, Guest: p.Who.Guest, Media: p.media,
		Hand: p.hand, Joined: p.joined.UnixMilli(), Away: !p.away.IsZero()}
	v.Key = p.caps.Key
	if p.report != nil {
		v.Quality, v.Cause = p.report.Quality, p.report.Cause
	}
	return v
}

// Out is a connection's side of a join: what to send, and the reason when the room closes it.
type Out struct {
	Peer *Peer
	Send <-chan []byte
	Kick <-chan string
	// Refused says why the room did not let the person in: locked, full, removed, ended.
	Refused string
}

type event struct {
	join *joinReq
	gone *Peer
	conn <-chan []byte
	msg  *In
	from *Peer
	ask  func(*Room)
}

type joinReq struct {
	who    Identity
	caps   Caps
	resume string
	wait   bool // the meeting's waiting room applies to this person
	reply  chan Out
}

// Room is one live meeting. All of its state belongs to one goroutine, so changes are seen in one order by all.
type Room struct {
	cfg    Config
	events chan event
	peers  map[string]*Peer
	order  []string // join order
	mode   ModeView
	needs  Needs
	// spotlight is whom a host shows large to everyone.
	spotlight string
	node      *Node
	told      string // the media server the last epoch named
	broken    bool
	// hostSince is when the current host device was given the meeting: its first reports, while everyone's
	// connections to it are being made, don't count against it.
	hostSince time.Time
	done      chan struct{}
	// The waiting room, people taken out of the meeting, and the meeting's own state.
	lobby      map[string]*Peer
	lobbyOrder []string
	removed    map[string]bool
	locked     bool
	used       bool
	suspected  int // the epoch in which the server was reported lost
	startedAt  time.Time
	warned     bool
	ended      bool
	// What the people share: rules, chat and polls (collaboration.go).
	rules   Rules
	chat    []ChatView
	chatSeq int
	polls   []*poll
	pollSeq int
	bo      *breakouts
	boView  *out // a breakout room's: the meeting's rooms as they are now
	rec     recording
	cap     captions
	watch   *watch
	// features used so far, and the minute the meters were last passed on.
	features map[string]bool
	metered  time.Time
}

func NewRoom(cfg Config) *Room {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Grace == 0 {
		cfg.Grace = 30 * time.Second
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if !cfg.Rules.valid() {
		cfg.Rules = DefaultRules()
	}
	r := &Room{cfg: cfg, events: make(chan event, 256), peers: map[string]*Peer{}, done: make(chan struct{}),
		lobby: map[string]*Peer{}, removed: map[string]bool{}, rules: cfg.Rules, boView: cfg.Breakouts}
	if len(cfg.CaptionLangs) > 0 {
		r.setCaptionLang(cfg.CaptionLangs[0])
	}
	go r.run()
	return r
}

// Join adds a connection. With a resume code from an earlier welcome, the same participant comes back. wait puts
// someone the waiting room applies to in it; the room itself decides about hosts, the lock and the limits.
func (r *Room) Join(ctx context.Context, who Identity, caps Caps, resume string, wait bool) (Out, bool) {
	req := &joinReq{who: who, caps: caps, resume: resume, wait: wait, reply: make(chan Out, 1)}
	select {
	case r.events <- event{join: req}:
	case <-r.done:
		return Out{}, false
	case <-ctx.Done():
		return Out{}, false
	}
	select {
	case o := <-req.reply:
		return o, o.Peer != nil
	case <-ctx.Done():
		return Out{}, false
	}
}

// Receive hands the room a message from a participant's page.
func (r *Room) Receive(p *Peer, m *In) {
	select {
	case r.events <- event{msg: m, from: p}:
	case <-r.done:
	}
}

// Lost tells the room that a participant's connection ended. A connection that a newer one already replaced
// changes nothing.
func (r *Room) Lost(o Out) {
	select {
	case r.events <- event{gone: o.Peer, conn: o.Send}:
	case <-r.done:
	}
}

// Do runs f in the room's goroutine: how the rest of Meet reads or changes a live meeting.
func (r *Room) Do(f func(*Room)) bool {
	ran := make(chan struct{})
	select {
	case r.events <- event{ask: func(r *Room) { f(r); close(ran) }}:
	case <-r.done:
		return false
	}
	select {
	case <-ran:
		return true
	case <-r.done:
		return false
	}
}

func (r *Room) Done() <-chan struct{} { return r.done }

// ID is the room's name on the media server.
func (r *Room) ID() string { return r.cfg.ID }

func (r *Room) run() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case e := <-r.events:
			switch {
			case e.join != nil:
				r.join(e.join)
			case e.msg != nil:
				if r.watcher(e.from) {
					switch e.msg.T {
					case "leave":
						r.StopWatch("left")
					case "ping":
						r.send(e.from, out{T: "pong"})
					}
				} else if r.peers[e.from.ID] == e.from {
					r.handle(e.from, e.msg)
				} else if r.lobby[e.from.ID] == e.from {
					r.handleWaiting(e.from, e.msg)
				}
			case e.gone != nil:
				r.lost(e.gone, e.conn)
			case e.ask != nil:
				e.ask(r)
			}
		case <-tick.C:
			r.expire()
		}
		// A meeting whose people are all in breakout rooms is still on.
		if len(r.peers) == 0 && len(r.lobby) == 0 && r.used && r.awayCount() == 0 {
			r.close()
			return
		}
	}
}

func (r *Room) started() bool { return r.mode.Epoch > 0 }

func (r *Room) close() {
	r.StopWatch("ended")
	if r.rec.view.State != "" {
		r.cfg.Recorder.Stop(r, "ended")
	}
	if r.node != nil {
		r.cfg.Media.Release(r.cfg.ID)
	}
	close(r.done)
	if r.cfg.Closed != nil {
		r.cfg.Closed()
	}
}

func token() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (r *Room) join(q *joinReq) {
	now := r.cfg.Now()
	if !r.cfg.E2EE {
		q.caps.Key = ""
	} else if !q.caps.E2EE || !publicKey(q.caps.Key) {
		q.reply <- Out{Refused: "no_e2ee"} // this browser can't take part in an encrypted meeting
		return
	}
	if q.who.Role == RoleWatcher {
		r.joinWatcher(q)
		return
	}
	r.used = true
	if q.resume != "" {
		if p := r.resumeWaiting(q); p != nil {
			return
		}
		for _, p := range r.peers {
			if p.resume == q.resume && p.Who.key() == q.who.key() && p.caps.Key == q.caps.Key {
				// The page came back: same participant, new connection. The old one is told to close.
				select {
				case p.kick <- "replaced":
				default:
				}
				p.out, p.kick = make(chan []byte, 512), make(chan string, 1)
				p.Who.Session = q.who.Session // they may have signed in again meanwhile
				if !p.away.IsZero() {
					p.meter.Reconnects++
					r.note("returned", p.Who.Name, map[string]any{"seconds": int(now.Sub(p.away).Seconds())})
				}
				p.away = time.Time{}
				p.caps = q.caps
				q.reply <- Out{Peer: p, Send: p.out, Kick: p.kick}
				r.welcome(p)
				r.broadcast(p.ID, out{T: "peer", Peer: ptr(p.view())})
				return
			}
		}
	}
	// Someone coming back from a breakout room was let in already: no lock, limit or waiting room again.
	before, was := r.back(q.who)
	back := before != nil
	// So was someone whose page was loaded again: their place is still kept (admit gives it up for the new one).
	known := back || len(r.lostOf(q.who)) > 0
	if why := r.refuse(q); why != "" && !known {
		q.reply <- Out{Refused: why}
		return
	}
	p := &Peer{ID: token()[:12], Who: q.who, resume: token(), out: make(chan []byte, 512), kick: make(chan string, 1),
		caps: q.caps, joined: now, broken: map[string]bool{}, back: back, was: was, meter: &Meter{}}
	p.visit = p.ID
	if back {
		p.visit, p.meter = before.visit, before.meter
	}
	if wait := r.waitFor(q); wait != "" && !known {
		r.toLobby(p, wait, q.reply)
		return
	}
	q.reply <- Out{Peer: p, Send: p.out, Kick: p.kick}
	r.admit(p)
}

// lostOf is where this person is still in the meeting, but without a connection.
func (r *Room) lostOf(who Identity) []*Peer {
	var lost []*Peer
	for _, id := range r.order {
		if p := r.peers[id]; p != nil && !p.away.IsZero() && p.Who.key() == who.key() {
			lost = append(lost, p)
		}
	}
	return lost
}

// admit brings someone into the meeting: from the door, or from the waiting room.
func (r *Room) admit(p *Peer) {
	p.waiting = ""
	p.joined = r.cfg.Now()
	if r.startedAt.IsZero() {
		r.startedAt = p.joined
	}
	for _, old := range r.lostOf(p.Who) {
		r.drop(old, "replaced") // the same person, not one more: nobody sees them twice, no mode counts them twice
	}
	r.peers[p.ID] = p
	r.order = append(r.order, p.ID)
	r.broadcast(p.ID, out{T: "join", Peer: ptr(p.view())})
	if !r.reconsider("join") {
		// The mode did not change: only the newcomer needs to be told how to connect.
		r.welcome(p)
	}
	// Back from a breakout room: still the same visit to the meeting.
	if r.cfg.Events != nil && !p.back {
		r.cfg.Events.Joined(p)
	}
	if p.Who.Runs() {
		r.hostArrived(p)
	}
	r.arrived(p)
	if r.boView != nil {
		r.send(p, *r.boView)
	}
}

// welcome tells one participant everything: who they are, who else is here and how to connect.
func (r *Room) welcome(p *Peer) {
	peers := make([]PeerView, 0, len(r.peers))
	for _, id := range r.order {
		if o := r.peers[id]; o != p {
			peers = append(peers, o.view())
		}
	}
	me := p.view()
	state := r.state(p)
	if p.Who.Role == RoleWatcher {
		// Only what the pictures need. Not the chat or the polls.
		state = RoomState{Rules: r.rules, Chat: []ChatView{}, Polls: []PollView{}, Recording: r.rec.view, Watched: state.Watched}
	}
	r.send(p, out{T: "welcome", Self: &me, Resume: p.resume, Peers: peers, Mode: ptr(r.modeFor(p)),
		ICE: r.cfg.Relay.ICE(p.ID), Extra: state})
}

func (r *Room) lost(p *Peer, conn <-chan []byte) {
	if r.watcher(p) {
		p.away = r.cfg.Now()
		return
	}
	if r.lobby[p.ID] == p && (<-chan []byte)(p.out) == conn {
		r.leaveLobby(p, "left") // nobody waits for someone who is waiting
		return
	}
	if r.peers[p.ID] != p || !p.away.IsZero() || (<-chan []byte)(p.out) != conn {
		return
	}
	p.away = r.cfg.Now()
	r.note("lost", p.Who.Name, nil)
	r.broadcast(p.ID, out{T: "peer", Peer: ptr(p.view())})
	if r.mode.Mode == Hosted && r.mode.Host == p.ID {
		// Nobody can wait for a host that is gone: everyone else lost their media with it.
		r.remove(p, "host_left")
	}
}

func (r *Room) expire() {
	now := r.cfg.Now()
	r.timeLimit(now)
	r.breakoutTick(now)
	r.watchTick(now)
	if r.started() && r.mode.Mode == "" && len(r.peers) > 0 {
		r.reconsider("available_again") // people were told that Meet keeps trying
	}
	if r.cfg.Events != nil && now.Sub(r.metered) >= time.Minute {
		r.metered = now
		for _, id := range r.order {
			r.cfg.Events.Measured(r.peers[id])
		}
	}
	for _, id := range slices.Clone(r.order) {
		if p := r.peers[id]; p != nil && !p.away.IsZero() && now.Sub(p.away) >= r.cfg.Grace {
			r.remove(p, "left")
		}
	}
}

// Remove takes a participant out of the meeting (left, removed by a host, the meeting ended).
func (r *Room) remove(p *Peer, reason string) {
	if r.peers[p.ID] != p {
		return
	}
	r.drop(p, reason)
	if len(r.peers) > 0 {
		r.reconsider(reason)
	}
}

// drop is remove without choosing again how the others connect.
func (r *Room) drop(p *Peer, reason string) {
	delete(r.peers, p.ID)
	r.order = r.without(p.ID)
	for _, o := range r.peers {
		delete(o.broken, p.ID)
	}
	r.captionsGone(p.ID)
	if r.spotlight == p.ID {
		r.spotlight = ""
		r.broadcast("", out{T: "spotlight"})
	}
	if p.granted != "" && r.mode.Mode == Server {
		r.cfg.Media.Evict(r.cfg.ID, p.ID)
	}
	select {
	case p.kick <- reason:
	default:
	}
	r.broadcast("", out{T: "leave", ID: p.ID, Reason: reason})
	if r.cfg.Gone != nil && (reason == "left" || reason == "removed" || reason == "no_access" || reason == "signed_out") {
		r.cfg.Gone(p.Who, reason)
	}
	if r.cfg.Events != nil {
		r.cfg.Events.Measured(p)
		r.cfg.Events.Left(p, reason)
	}
}

func (r *Room) guests() bool {
	for _, p := range r.peers {
		if p.Who.Guest {
			return true
		}
	}
	return false
}

// bestHost is the participant best able to carry the meeting now, or "".
func (r *Room) bestHost() string {
	n, best, score := len(r.peers), "", 0.0
	for _, id := range r.order {
		p := r.peers[id]
		if !p.away.IsZero() || p.poor >= 3 || p.struggling() {
			continue
		}
		if s := hostScore(r.cfg.Host, p.caps, n); s > score {
			best, score = id, s
		}
	}
	return best
}

// reconsider decides the mode again and, when it changes, tells everyone. It reports whether it told them.
func (r *Room) reconsider(why string) bool {
	var ready bool
	if r.node != nil {
		ready = true
	} else if slices.Contains(r.cfg.Policy.Allowed, Server) {
		ready = r.cfg.Media.Available()
	}
	host := r.bestHost()
	if r.mode.Mode == Hosted {
		if p := r.peers[r.mode.Host]; p != nil && p.away.IsZero() && (p.poor < 3 || host == "" && !ready) {
			// A working host is not replaced because someone better joined. A struggling one is kept when nobody
			// can do better and there is no server to move to: moving the meeting to another struggling device
			// costs everyone a reconnection and helps no one (measured: five people on one overloaded computer
			// moved host three times in five seconds).
			host = r.mode.Host
		}
	}
	d := Decide(r.cfg.Policy, r.cfg.Chosen, Situation{People: len(r.peers), Guests: r.guests(), Current: r.mode.Mode,
		ServerReady: ready, HostReady: host != "", DirectBroke: r.broken}, r.needs)
	next := ModeView{Epoch: r.mode.Epoch, Mode: d.Mode, Reason: d.Reason, E2EE: r.cfg.E2EE}
	if d.Mode == Hosted {
		next.Host, next.StreamKbps = host, r.cfg.Host.StreamKbps
		if host != r.mode.Host || r.mode.Mode != Hosted {
			r.hostSince = r.cfg.Now()
			if h := r.peers[host]; h != nil {
				h.poor = 0
			}
		}
	}
	if d.Mode == Server && r.node == nil {
		if m, ok := r.cfg.Media.(interface{ Near(room, group string) }); ok {
			m.Near(r.cfg.ID, r.network())
		}
		node, ok := r.cfg.Media.Assign(r.cfg.ID)
		if !ok {
			next = ModeView{Epoch: r.mode.Epoch, Reason: "server_unavailable", E2EE: r.cfg.E2EE}
		} else {
			r.node = &node
		}
	}
	if r.watch != nil && next.Mode != Server {
		// Watching never costs the meeting its media: without a server it ends, and the meeting goes on without.
		r.needs.Supervision = false
		r.StopWatch("server_lost")
		return r.reconsider(why)
	}
	server := ""
	if next.Mode == Server && r.node != nil {
		server = r.node.ID
	}
	if r.started() && next.Mode == r.mode.Mode && next.Host == r.mode.Host && server == r.told {
		// Only the reason changed (for instance more people, same mode): no one reconnects.
		r.mode.Reason = next.Reason
		return false
	}
	next.Epoch++
	r.mode, r.told = next, server
	r.cfg.Log.Info("meeting mode", "room", r.cfg.ID, "mode", next.Mode, "reason", next.Reason, "why", why, "people", len(r.peers), "epoch", next.Epoch)
	data := map[string]any{"mode": string(next.Mode), "reason": next.Reason, "why": why}
	if next.Mode == Server {
		data["server"] = server
	}
	carrier := ""
	if h := r.peers[next.Host]; h != nil {
		carrier = h.Who.Name
	}
	r.note("mode", carrier, data)
	for _, p := range r.peers {
		r.welcome(p)
	}
	if r.watch != nil && r.watch.peer != nil {
		r.welcome(r.watch.peer)
	}
	r.followRecording()
	return true
}

// modeFor adds what only this participant may see: their own token for the media server.
func (r *Room) modeFor(p *Peer) ModeView {
	v := r.mode
	if v.Mode == Server && r.node != nil {
		g := Grant{Identity: p.ID, Name: p.Who.Name, Publish: r.publishes(p)}
		if p.Who.Role == RoleWatcher {
			g.Publish, g.Hidden = nil, true // the media server lets them receive only; people learn of them from Meet
		}
		t, err := r.cfg.Media.Token(*r.node, r.cfg.ID, g)
		if err != nil {
			r.cfg.Log.Error("media server token", "error", err)
			return ModeView{Epoch: v.Epoch, Reason: "server_unavailable"}
		}
		v.URL, v.Token, p.granted = r.node.URL, t, "receive "+strings.Join(g.Publish, " ")
	}
	return v
}

func (r *Room) handle(p *Peer, m *In) {
	switch m.T {
	case "signal":
		r.signal(p, m)
	case "keys":
		r.passKeys(p, m.Keys)
	case "caps":
		if m.Caps != nil {
			key := p.caps.Key // stays the same for the whole visit: the others hold it
			p.caps = *m.Caps
			p.caps.Key = key
			if r.mode.Mode == "" || r.mode.Reason == "no_mode_possible" || r.mode.Reason == "no_host_device" {
				r.reconsider("caps")
			}
		}
	case "stats":
		r.stats(p, m.Stats)
	case "broken":
		// Only legs to people who are still here count, and only in direct mode.
		if r.mode.Mode != Direct || m.Epoch != r.mode.Epoch {
			return
		}
		for _, id := range m.Broken {
			if _, ok := r.peers[id]; ok && id != p.ID {
				p.broken[id] = true
				r.broken = true
			}
		}
		if r.broken {
			r.reconsider("direct_unreachable")
		}
	case "media":
		if m.Media != nil {
			p.media = r.mediaAllowed(p, *m.Media)
			if p.media.Screen {
				r.uses("share")
			}
			r.broadcast(p.ID, out{T: "peer", Peer: ptr(p.view())})
		}
	case "server_down":
		r.serverDown(p, m.Epoch)
	case "leave":
		r.remove(p, "left")
	case "back":
		// From a breakout room to the meeting's main room: still in the meeting.
		r.remove(p, "back")
	case "ping":
		r.send(p, out{T: "pong"})
	default:
		// An unknown message changes nothing.
		if !r.moderate(p, m) && !r.breakout(p, m) && !r.record(p, m) && !r.caption(p, m) {
			r.collaborate(p, m)
		}
	}
}

// signal passes a WebRTC message to one other participant, only where the mode has them connected: anyone in
// direct mode, the host and one other in host mode, nobody in server mode. The data is not read.
func (r *Room) signal(p *Peer, m *In) {
	to := r.peers[m.To]
	if to == nil || to == p || m.Epoch != r.mode.Epoch || len(m.Data) > 64<<10 {
		return
	}
	switch r.mode.Mode {
	case Direct:
	case Hosted:
		if p.ID != r.mode.Host && to.ID != r.mode.Host {
			return
		}
	default:
		return
	}
	r.send(to, out{T: "signal", From: p.ID, Epoch: m.Epoch, Data: m.Data})
}

func (r *Room) stats(p *Peer, s *Report) {
	if s == nil {
		return
	}
	before, was := "", ""
	if p.report != nil {
		before, was = p.report.Quality+p.report.Cause, p.report.Quality
	}
	p.report = s
	p.meter.add(s, r.cfg.Now())
	// Poor is noted, and its end; the small changes in between would only hide them.
	if bad := s.Quality == "poor" || s.Quality == "lost"; bad != (was == "poor" || was == "lost") {
		r.note("quality", p.Who.Name, map[string]any{"quality": s.Quality, "cause": s.Cause})
	}
	if s.Quality+s.Cause != before {
		r.broadcast(p.ID, out{T: "peer", Peer: ptr(p.view())})
	}
	if r.mode.Mode == Hosted && r.mode.Host == p.ID && r.cfg.Now().Sub(r.hostSince) >= HostSettle {
		// A host that can't keep up (its processor limits what it sends, or its own network is poor) is replaced
		// after three reports in a row; one bad moment is not enough.
		if p.struggling() {
			p.poor++
		} else {
			p.poor = 0
		}
		if p.poor >= 3 {
			r.reconsider("host_struggles") // nothing changes while nobody can do better
		}
	}
}

// HostSettle is how long a newly chosen host device has before its reports count against it.
const HostSettle = 10 * time.Second

// struggling is whether the participant's last report says its own device or network could not keep up: not when
// the trouble is someone else's (cause "remote").
func (p *Peer) struggling() bool {
	s := p.report
	return s != nil && (s.CPU == "cpu" || (s.Quality == "poor" || s.Quality == "lost") && s.Cause != "remote")
}

// serverDown counts the people whose page lost the media server in the current mode. Two of them (or everyone, in a
// meeting of one) are enough to have the server checked at once, rather than at its next regular check; one page
// with a bad network is not.
func (r *Room) serverDown(p *Peer, epoch int) {
	if r.mode.Mode != Server || epoch != r.mode.Epoch || r.node == nil || r.suspected == epoch {
		return
	}
	p.lostServer = epoch
	n := 0
	for _, q := range r.peers {
		if q.lostServer == epoch {
			n++
		}
	}
	if n >= min(2, len(r.peers)) {
		r.suspected = epoch
		r.cfg.Log.Warn("people lost the media server; checking it", "room", r.cfg.ID, "server", r.node.ID, "people", n)
		r.cfg.Media.Suspect(r.cfg.ID)
	}
}

// ServerLost moves the meeting off a media server that stopped answering or was taken out of service. Its people
// reconnect to another server when there is one; that is a pause, not a seamless move.
func (r *Room) ServerLost() {
	r.node = nil
	r.note("server_lost", "", nil)
	r.reconsider("server_lost")
}

// SetNeeds changes what the meeting uses (recording, captions, supervision), which may move it to the server.
func (r *Room) SetNeeds(n Needs) Decision {
	r.needs = n
	r.reconsider("needs")
	return Decision{r.mode.Mode, r.mode.Reason}
}

// Mode is the room's current mode.
func (r *Room) Mode() ModeView { return r.mode }

// Peers lists the participants in join order.
func (r *Room) Peers() []*Peer {
	out := make([]*Peer, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.peers[id])
	}
	return out
}

// Report is the participant's last quality report, or nil.
func (p *Peer) Report() *Report { return p.report }

type out struct {
	T      string          `json:"t"`
	Self   *PeerView       `json:"self,omitempty"`
	Resume string          `json:"resume,omitempty"`
	Peers  []PeerView      `json:"peers,omitempty"`
	Peer   *PeerView       `json:"peer,omitempty"`
	Mode   *ModeView       `json:"mode,omitempty"`
	ICE    []ICEServer     `json:"ice,omitempty"`
	ID     string          `json:"id,omitempty"`
	From   string          `json:"from,omitempty"`
	Epoch  int             `json:"epoch,omitempty"`
	Data   json.RawMessage `json:"data,omitempty"`
	Reason string          `json:"reason,omitempty"`
	Extra  any             `json:"x,omitempty"`
}

func ptr[T any](v T) *T { return &v }

// without is the join order less one participant.
func (r *Room) without(id string) []string {
	return slices.DeleteFunc(r.order, func(o string) bool { return o == id })
}

// send queues a message for one participant. A page that does not read its messages is cut off rather than
// allowed to hold the room's memory.
func (r *Room) send(p *Peer, v any) {
	if !p.away.IsZero() {
		return
	}
	b, err := json.Marshal(v)
	if err != nil {
		r.cfg.Log.Error("encoding a message", "error", err)
		return
	}
	select {
	case p.out <- b:
	default:
		select {
		case p.kick <- "too_slow":
		default:
		}
	}
}

func (r *Room) broadcast(except string, v any) {
	for _, id := range r.order {
		if id != except {
			r.send(r.peers[id], v)
		}
	}
	if m, ok := v.(out); ok && r.watch != nil && r.watch.peer != nil && watcherHears[m.T] {
		r.send(r.watch.peer, v)
	}
}

// network is the media server group most people here belong to.
func (r *Room) network() string {
	n, best := map[string]int{}, ""
	for _, id := range r.order { // in join order, so that a tie always falls the same way
		g := r.peers[id].Who.Network
		if n[g]++; n[g] > n[best] || best == "" && g != "" && n[g] == n[best] {
			best = g
		}
	}
	return best
}
