package live

import (
	"crypto/subtle"
	"time"
)

// Supervised viewing: someone the organization gave that role watches and hears a meeting without taking part. The
// room makes sure of what must always hold, whoever asks: everyone in the meeting is told who watches, before any
// picture or sound reaches them and for as long as they do; it is for a limited time; it is never possible in a
// meeting encrypted end to end; and the watcher can only receive. Who may watch, and the second person's approval,
// are Admin's (its internal/supervision).

// RoleWatcher is a supervisor's connection: not a participant.
const RoleWatcher Role = "watcher"

// WatchView is what everyone in the meeting sees.
type WatchView struct {
	Name     string `json:"name"`
	Approver string `json:"approver"`
	Until    int64  `json:"until"` // ms
}

type watch struct {
	view    WatchView
	user    string
	until   time.Time
	arrive  time.Time // they must have connected by then
	started time.Time
	peer    *Peer
}

// Watched is who watches the meeting now, or nil.
func (r *Room) Watched() *WatchView {
	if r.watch == nil {
		return nil
	}
	return ptr(r.watch.view)
}

// Watch lets one person watch from now, for no longer than d. It returns why that is not possible, or "".
func (r *Room) Watch(user, name, approver string, d time.Duration) string {
	switch {
	case r.cfg.E2EE:
		return "e2ee"
	case r.ended || r.cfg.Child > 0 || len(r.peers) == 0:
		return "ended"
	case r.watch != nil:
		return "already_watched"
	case user == "" || name == "" || d <= 0:
		return "invalid"
	}
	// Asked before anything changes: a meeting that can't be watched keeps its media as it is.
	if d := Decide(r.cfg.Policy, r.cfg.Chosen, Situation{People: len(r.peers), Guests: r.guests(), Current: r.mode.Mode,
		ServerReady: r.node != nil || r.cfg.Media.Available(), DirectBroke: r.broken}, Needs{Recording: r.needs.Recording, Supervision: true}); d.Mode != Server {
		return "server_unavailable"
	}
	now := r.cfg.Now()
	r.watch = &watch{view: WatchView{Name: name, Approver: approver, Until: now.Add(d).UnixMilli()}, user: user,
		until: now.Add(d), arrive: now.Add(time.Minute), started: now}
	// Told first: a meeting that then can't be moved to its server is told that it is over.
	r.broadcast("", out{T: "watched", Extra: r.watch.view})
	r.needs.Supervision = true
	r.reconsider("supervision")
	if r.watch == nil { // reconsider found no server after all
		return "server_unavailable"
	}
	r.note("watch_started", name, map[string]any{"approver": approver, "user": user})
	return ""
}

// StopWatch ends it: the watcher stopped, the time is up, the meeting ended.
func (r *Room) StopWatch(why string) {
	w := r.watch
	if w == nil {
		return
	}
	r.watch = nil
	if w.peer != nil {
		select {
		case w.peer.kick <- why:
		default:
		}
	}
	r.broadcast("", out{T: "watched", Reason: why, From: w.view.Name})
	r.note("watch_ended", w.view.Name, map[string]any{"user": w.user, "reason": why, "seconds": int(r.cfg.Now().Sub(w.started).Seconds())})
	if r.needs.Supervision && !r.ended {
		r.needs.Supervision = false
		if len(r.peers) > 0 {
			r.reconsider("supervision_ended")
		}
	}
}

// joinWatcher connects the watcher's page, and connects it again after a break.
func (r *Room) joinWatcher(q *joinReq) {
	w := r.watch
	if w == nil || w.user != q.who.User {
		q.reply <- Out{Refused: "not_allowed"}
		return
	}
	if w.peer != nil {
		select {
		case w.peer.kick <- "replaced":
		default:
		}
	}
	w.peer = &Peer{ID: "w" + token()[:11], Who: q.who, resume: token(), out: make(chan []byte, 512), kick: make(chan string, 1), caps: q.caps,
		joined: r.cfg.Now(), broken: map[string]bool{}}
	q.reply <- Out{Peer: w.peer, Send: w.peer.out, Kick: w.peer.kick}
	r.welcome(w.peer)
}

func (r *Room) watcher(p *Peer) bool { return r.watch != nil && r.watch.peer == p }

// watchTick ends watching that is over, or whose page never came or did not come back.
func (r *Room) watchTick(now time.Time) {
	w := r.watch
	switch {
	case w == nil:
	case !now.Before(w.until):
		r.StopWatch("time")
	case w.peer == nil && now.After(w.arrive):
		r.StopWatch("never_came")
	case w.peer != nil && !w.peer.away.IsZero() && now.Sub(w.peer.away) >= r.cfg.Grace:
		r.StopWatch("left")
	}
}

// watcherHears are the messages a watcher's page needs to show the meeting. Chat, polls and the rest are not theirs.
var watcherHears = map[string]bool{"join": true, "leave": true, "peer": true, "watched": true, "recording": true, "pong": true}

// WatchedBy reports whether this person watches the meeting now.
func (r *Room) WatchedBy(user string) bool { return r.watch != nil && r.watch.user == user }

// WatcherBy is the watcher whose last welcome carried this code.
func (r *Room) WatcherBy(resume string) (Identity, bool) {
	if w := r.watch; w != nil && w.peer != nil && subtle.ConstantTimeCompare([]byte(w.peer.resume), []byte(resume)) == 1 {
		return w.peer.Who, true
	}
	return Identity{}, false
}
