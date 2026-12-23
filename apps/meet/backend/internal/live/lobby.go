package live

import (
	"maps"
	"slices"
	"time"
)

// The waiting room and what hosts do to run a meeting. Hosts and co-hosts come in at once; everyone else may
// wait: in the waiting room, until a host admits them, or until a host has come, when the organization does not
// let meetings start without one. Nobody waiting is in the meeting: they don't count for its mode and receive
// nothing from it.

// WaitingView is someone in the waiting room, as hosts see them.
type WaitingView struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Guest  bool   `json:"guest"`
	Reason string `json:"reason"` // room, host
	Since  int64  `json:"since"`
}

// refuse says why someone can't come in now, or "".
func (r *Room) refuse(q *joinReq) string {
	switch {
	case r.ended:
		return "ended"
	case r.removed[q.who.key()]:
		return "removed"
	case q.who.Runs():
		return ""
	case r.locked:
		return "locked"
	case r.cfg.MaxPeople > 0 && len(r.peers)+len(r.lobby) >= r.cfg.MaxPeople:
		return "full"
	}
	return ""
}

// waitFor says what someone has to wait for, or "".
func (r *Room) waitFor(q *joinReq) string {
	switch {
	case q.who.Runs():
		return ""
	case q.wait:
		return "room"
	case !r.cfg.StartWithoutHost && !r.hostPresent():
		return "host"
	}
	return ""
}

func (r *Room) hostPresent() bool {
	for _, p := range r.peers {
		if p.Who.Runs() && p.away.IsZero() {
			return true
		}
	}
	return false
}

func (r *Room) toLobby(p *Peer, why string, reply chan Out) {
	p.waiting = why
	p.joined = r.cfg.Now()
	r.lobby[p.ID] = p
	r.lobbyOrder = append(r.lobbyOrder, p.ID)
	reply <- Out{Peer: p, Send: p.out, Kick: p.kick}
	r.send(p, out{T: "waiting", Reason: why, Resume: p.resume, Self: ptr(p.view())})
	r.tellHosts()
}

// resumeWaiting gives someone waiting their place back after their page reconnected.
func (r *Room) resumeWaiting(q *joinReq) *Peer {
	for _, p := range r.lobby {
		if p.resume == q.resume && p.Who.key() == q.who.key() && p.caps.Key == q.caps.Key {
			select {
			case p.kick <- "replaced":
			default:
			}
			p.out, p.kick = make(chan []byte, 64), make(chan string, 1)
			p.Who.Session = q.who.Session
			q.reply <- Out{Peer: p, Send: p.out, Kick: p.kick}
			r.send(p, out{T: "waiting", Reason: p.waiting, Resume: p.resume, Self: ptr(p.view())})
			return p
		}
	}
	return nil
}

func (r *Room) handleWaiting(p *Peer, m *In) {
	switch m.T {
	case "leave":
		r.leaveLobby(p, "left")
	case "ping":
		r.send(p, out{T: "pong"})
	case "caps":
		if m.Caps != nil {
			key := p.caps.Key
			p.caps = *m.Caps
			p.caps.Key = key
		}
	}
}

func (r *Room) leaveLobby(p *Peer, reason string) {
	if r.lobby[p.ID] != p {
		return
	}
	delete(r.lobby, p.ID)
	r.lobbyOrder = slices.DeleteFunc(r.lobbyOrder, func(id string) bool { return id == p.ID })
	select {
	case p.kick <- reason:
	default:
	}
	r.tellHosts()
}

// Waiting lists the waiting room in the order people arrived.
func (r *Room) Waiting() []WaitingView {
	out := make([]WaitingView, 0, len(r.lobbyOrder))
	for _, id := range r.lobbyOrder {
		p := r.lobby[id]
		out = append(out, WaitingView{ID: p.ID, Name: p.Who.Name, Guest: p.Who.Guest, Reason: p.waiting, Since: p.joined.UnixMilli()})
	}
	return out
}

// tellHosts sends hosts and co-hosts the waiting room as it is now.
func (r *Room) tellHosts() {
	w := r.Waiting()
	for _, id := range r.order {
		if p := r.peers[id]; p.Who.Runs() {
			r.send(p, out{T: "lobby", Extra: w})
		}
	}
}

// hostArrived lets in everyone who waited only for a host.
func (r *Room) hostArrived(host *Peer) {
	for _, id := range slices.Clone(r.lobbyOrder) {
		if p := r.lobby[id]; p != nil && p.waiting == "host" {
			r.letIn(p)
		}
	}
	r.send(host, out{T: "lobby", Extra: r.Waiting()})
}

func (r *Room) letIn(p *Peer) {
	delete(r.lobby, p.ID)
	r.lobbyOrder = slices.DeleteFunc(r.lobbyOrder, func(id string) bool { return id == p.ID })
	r.admit(p)
}

// moderate handles what hosts and co-hosts do. It reports whether the message was one of these.
func (r *Room) moderate(p *Peer, m *In) bool {
	switch m.T {
	case "admit", "admit_all", "deny", "lock", "end", "remove", "role":
	default:
		return false
	}
	if !p.Who.Runs() {
		r.send(p, out{T: "refused", Reason: "not_host", ID: m.T})
		return true
	}
	switch m.T {
	case "admit":
		if w := r.lobby[m.ID]; w != nil {
			if r.cfg.MaxPeople > 0 && len(r.peers) >= r.cfg.MaxPeople {
				r.send(p, out{T: "refused", Reason: "full", ID: m.T})
				return true
			}
			r.letIn(w)
			r.note("admitted", w.Who.Name, map[string]any{"by": p.Who.Name, "guest": w.Who.Guest})
			r.tellHosts()
		}
	case "admit_all":
		for _, id := range slices.Clone(r.lobbyOrder) {
			if r.cfg.MaxPeople > 0 && len(r.peers) >= r.cfg.MaxPeople {
				r.send(p, out{T: "refused", Reason: "full", ID: m.T})
				break
			}
			w := r.lobby[id]
			r.letIn(w)
			r.note("admitted", w.Who.Name, map[string]any{"by": p.Who.Name, "guest": w.Who.Guest})
		}
		r.tellHosts()
	case "deny":
		if w := r.lobby[m.ID]; w != nil {
			r.leaveLobby(w, "denied")
		}
	case "lock":
		on := m.On != nil && *m.On
		if r.locked != on {
			r.locked = on
			r.broadcast("", out{T: "locked", Extra: on, From: p.ID})
			if r.cfg.Events != nil {
				r.cfg.Events.Locked(on)
			}
		}
	case "end":
		r.End(p.Who.User, "ended_by_host")
	case "remove":
		t := r.peers[m.ID]
		// A co-host can't remove the organizer; nobody removes themselves this way.
		if t == nil || t == p || t.Who.Role == RoleHost && p.Who.Role != RoleHost {
			return true
		}
		r.removed[t.Who.key()] = true
		r.remove(t, "removed")
	case "role":
		t := r.peers[m.ID]
		want := Role(m.Value)
		if t == nil || t == p || t.Who.Guest || t.Who.Role == RoleHost || t.Who.Role == want {
			return true
		}
		switch want {
		case RoleCohost, RoleMember:
		case RoleHost:
			// Only the host hands the meeting over; they stay on as a co-host.
			if p.Who.Role != RoleHost {
				r.send(p, out{T: "refused", Reason: "not_host", ID: m.T})
				return true
			}
			p.Who.Role = RoleCohost
			r.broadcast("", out{T: "peer", Peer: ptr(p.view())})
		default:
			return true
		}
		before := t.Who.Runs()
		t.Who.Role = want
		r.permit(t)
		r.broadcast("", out{T: "peer", Peer: ptr(t.view())})
		if t.Who.Runs() != before {
			if t.Who.Runs() {
				r.send(t, out{T: "lobby", Extra: r.Waiting()})
			}
			// Results only hosts see become theirs, or stop being.
			for _, q := range r.polls {
				r.send(t, out{T: "poll", Extra: q.view(t)})
			}
		}
		if r.cfg.Events != nil {
			// Everyone running the meeting who is not its organizer, so they come back with that role.
			var users []string
			for _, id := range r.order {
				if q := r.peers[id]; q.Who.Runs() && q.Who.User != "" && q.Who.User != r.cfg.Organizer {
					users = append(users, q.Who.User)
				}
			}
			r.cfg.Events.Cohosts(users)
		}
	}
	return true
}

// End ends the meeting for everyone, waiting room included. by is the host who ended it, or "".
func (r *Room) End(by, why string) {
	if r.ended {
		return
	}
	r.ended = true
	r.endBreakouts(by, why)
	r.StopWatch("ended")
	if r.rec.view.State != "" {
		r.cfg.Recorder.Stop(r, why)
		r.rec = recording{}
	}
	for _, id := range slices.Clone(r.lobbyOrder) {
		r.leaveLobby(r.lobby[id], "ended")
	}
	for _, id := range slices.Clone(r.order) {
		p := r.peers[id]
		delete(r.peers, id)
		r.captionsGone(id)
		select {
		case p.kick <- why:
		default:
		}
		if r.cfg.Events != nil {
			r.cfg.Events.Measured(p)
			r.cfg.Events.Left(p, why)
		}
	}
	r.order = nil
	// People in the breakout rooms leave the meeting too: their page's own goodbye comes too late to count.
	if r.bo != nil {
		for k, p := range r.bo.away {
			delete(r.bo.away, k)
			delete(r.bo.where, k)
			if r.cfg.Events != nil {
				r.cfg.Events.Measured(p)
				r.cfg.Events.Left(p, why)
			}
		}
	}
	// Last: what the people did in it is recorded first.
	if r.cfg.Events != nil {
		r.cfg.Events.Ended(by, why)
	}
}

// timeLimit warns ten minutes before the longest meeting the organization allows, and ends it then.
func (r *Room) timeLimit(now time.Time) {
	if r.cfg.MaxDuration <= 0 || r.startedAt.IsZero() || r.ended {
		return
	}
	end := r.startedAt.Add(r.cfg.MaxDuration)
	left := end.Sub(now)
	if left <= 10*time.Minute && !r.warned {
		r.warned = true
		r.broadcast("", out{T: "notice", Reason: "time_limit_soon", Extra: end.UnixMilli()})
	}
	if left <= 0 {
		r.End("", "time_limit")
	}
}

// Closing tells everybody when the meeting will be ended for a reason outside it, or, with the zero time, that it won't.
func (r *Room) Closing(at time.Time) {
	until := int64(0)
	if !at.IsZero() {
		until = at.UnixMilli()
	}
	r.broadcast("", out{T: "notice", Reason: "closing", Extra: until})
	if r.bo != nil {
		for _, c := range r.bo.children {
			go c.Do(func(c *Room) { c.Closing(at) })
		}
	}
}

// Locked is whether hosts locked the meeting.
func (r *Room) Locked() bool { return r.locked }

// Restore sets what a restart of Meet would otherwise lose: the lock.
func (r *Room) Restore(locked bool) { r.locked = locked }

// Count is how many people are in the meeting, and how many wait.
func (r *Room) Count() (in, waiting int) { return len(r.peers), len(r.lobby) }

// StartedAt is when the first person came in, or zero.
func (r *Room) StartedAt() time.Time { return r.startedAt }

// Expel closes the connections of people who may no longer be here, in the room, its waiting room and its breakout
// rooms. why gives the reason for someone, or "" to let them stay; it is asked on the room's goroutine.
func (r *Room) Expel(why func(Identity) string) {
	for _, p := range slices.Collect(maps.Values(r.peers)) {
		if w := why(p.Who); w != "" {
			r.remove(p, w)
		}
	}
	for _, p := range slices.Collect(maps.Values(r.lobby)) {
		if w := why(p.Who); w != "" {
			r.leaveLobby(p, w)
		}
	}
	if w := r.watch; w != nil && w.peer != nil && why(w.peer.Who) != "" {
		r.StopWatch("no_access")
	}
	if r.bo != nil {
		for _, c := range r.bo.children {
			go c.Do(func(c *Room) { c.Expel(why) })
		}
	}
}
