package live

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Breakout rooms: a host splits the meeting into smaller rooms for a while. Each is a room of its own (media, chat),
// made when its first person arrives. Someone moving out of the main room keeps their place in it: they are still
// in the meeting for attendance, and come back to the same visit.

// BreakoutPlan is what a host asks for.
type BreakoutPlan struct {
	Rooms     []BreakoutIn `json:"rooms"`
	Choose    bool         `json:"choose"`    // people choose their room; Rooms' People are then empty
	CanReturn bool         `json:"canReturn"` // people may come back to the main room before the rooms close
	Minutes   int          `json:"minutes"`   // the rooms close by themselves after this; 0: when a host closes them
}

// BreakoutView is the rooms as everyone sees them.
type BreakoutView struct {
	Open      bool               `json:"open"`
	Rooms     []BreakoutRoomView `json:"rooms"`
	Choose    bool               `json:"choose"`
	CanReturn bool               `json:"canReturn"`
	Closes    int64              `json:"closes,omitempty"` // ms
}

type BreakoutRoomView struct {
	N        int      `json:"n"`
	Name     string   `json:"name"`
	Assigned []string `json:"assigned"` // participant IDs in the main room the host put here
	Here     []string `json:"here"`     // names of the people in it now
	Help     bool     `json:"help"`     // someone in it asked for a host
}

const (
	breakoutRoomsMax = 50
	breakoutNameMax  = 60
	breakoutMinutes  = 240
)

type breakouts struct {
	open      bool
	names     []string
	assign    map[string]int // identity key → room (from 1)
	ids       map[string]int // participant ID in the main room → room, for the hosts' view
	choose    bool
	canReturn bool
	closes    time.Time
	help      map[int]bool
	children  map[int]*Room
	// People who moved out of the main room, by identity key, with the room they went to.
	away  map[string]*Peer
	where map[string]int
	// After the rooms closed, people who never came back are counted as gone.
	closedAt time.Time
}

// childEvents are a breakout room's events: attendance belongs to the meeting, chat is kept with it.
type childEvents struct{ parent Events }

func (childEvents) Joined(*Peer)                         {}
func (childEvents) Left(*Peer, string)                   {}
func (childEvents) Locked(bool)                          {}
func (childEvents) Cohosts([]string)                     {}
func (childEvents) Ended(string, string)                 {}
func (childEvents) Noted(string, string, map[string]any) {}
func (childEvents) Measured(*Peer)                       {}
func (e childEvents) Said(p *Peer, text string, at time.Time) {
	if e.parent != nil {
		e.parent.Said(p, text, at)
	}
}

func (r *Room) breakoutView() BreakoutView {
	b := r.bo
	v := BreakoutView{Open: b.open, Choose: b.choose, CanReturn: b.canReturn, Rooms: []BreakoutRoomView{}}
	if !b.closes.IsZero() {
		v.Closes = b.closes.UnixMilli()
	}
	for i, name := range b.names {
		rv := BreakoutRoomView{N: i + 1, Name: name, Assigned: []string{}, Here: []string{}, Help: b.help[i+1]}
		for id, n := range b.ids {
			if n == i+1 {
				rv.Assigned = append(rv.Assigned, id)
			}
		}
		for k, n := range b.where {
			if n == i+1 {
				rv.Here = append(rv.Here, b.away[k].Who.Name)
			}
		}
		v.Rooms = append(v.Rooms, rv)
	}
	return v
}

// tellBreakouts sends the rooms as they are now to everyone: the main room and every breakout room.
func (r *Room) tellBreakouts() {
	m := out{T: "breakouts", Extra: r.breakoutView()}
	r.broadcast("", m)
	for _, c := range r.bo.children {
		go c.Do(func(c *Room) {
			c.boView = &m
			c.broadcast("", m)
		})
	}
}

// breakout handles the hosts' requests about breakout rooms, people's moves between rooms and calls for help. It
// reports whether the message was one of these.
func (r *Room) breakout(p *Peer, m *In) bool {
	switch m.T {
	case "move":
		r.move(p, m.Value)
		return true
	case "help":
		// From a breakout room: the meeting's hosts see that this room asks for one of them.
		if r.cfg.Help == nil {
			r.send(p, out{T: "refused", Reason: "invalid", ID: m.T})
		} else {
			r.cfg.Help()
			r.send(p, out{T: "help"})
		}
		return true
	case "breakout_open", "breakout_close", "breakout_say", "breakout_time":
	default:
		return false
	}
	if !p.Who.Runs() {
		r.send(p, out{T: "refused", Reason: "not_host", ID: m.T})
		return true
	}
	if r.cfg.Child > 0 {
		r.send(p, out{T: "refused", Reason: "invalid", ID: m.T})
		return true
	}
	open := r.bo != nil && r.bo.open
	switch m.T {
	case "breakout_open":
		if open || !r.openBreakouts(m.Breakout) {
			r.send(p, out{T: "refused", Reason: "invalid", ID: m.T})
		}
	case "breakout_close":
		r.closeBreakouts()
	case "breakout_time":
		add, err := strconv.Atoi(m.Value)
		if !open || r.bo.closes.IsZero() || err != nil || add < 1 ||
			r.bo.closes.Add(time.Duration(add)*time.Minute).Sub(r.cfg.Now()) > breakoutMinutes*time.Minute {
			r.send(p, out{T: "refused", Reason: "invalid", ID: m.T})
			return true
		}
		r.bo.closes = r.bo.closes.Add(time.Duration(add) * time.Minute)
		r.tellBreakouts()
	case "breakout_say":
		if r.cfg.E2EE { // it would be readable here
			r.send(p, out{T: "refused", Reason: "e2ee", ID: m.T})
			return true
		}
		// To every room, or to one (Value is its number).
		text := strings.TrimSpace(m.Text)
		to := 0
		if m.Value != "" {
			to, _ = strconv.Atoi(m.Value)
		}
		if !open || text == "" || utf8.RuneCountInString(text) > chatMaxRunes || to < 0 || to > len(r.bo.names) {
			r.send(p, out{T: "refused", Reason: "invalid", ID: m.T})
			return true
		}
		say := out{T: "announce", From: p.ID, Extra: map[string]any{"name": p.Who.Name, "text": text, "room": to}}
		r.send(p, say)
		for n, c := range r.bo.children {
			if to == 0 || to == n {
				go c.Do(func(c *Room) { c.broadcast("", say) })
			}
		}
	}
	return true
}

func (r *Room) openBreakouts(plan *BreakoutPlan) bool {
	if plan == nil || len(plan.Rooms) == 0 || len(plan.Rooms) > breakoutRoomsMax || plan.Minutes < 0 || plan.Minutes > breakoutMinutes {
		return false
	}
	b := &breakouts{open: true, assign: map[string]int{}, ids: map[string]int{}, choose: plan.Choose, canReturn: plan.CanReturn,
		help: map[int]bool{}, children: map[int]*Room{}, away: map[string]*Peer{}, where: map[string]int{}}
	if r.bo != nil {
		// People who never came back from an earlier round are still away.
		b.away, b.where = r.bo.away, r.bo.where
	}
	for i, br := range plan.Rooms {
		name := strings.TrimSpace(br.Name)
		if utf8.RuneCountInString(name) > breakoutNameMax {
			return false
		}
		b.names = append(b.names, name)
		for _, id := range br.People {
			t := r.peers[id]
			if t == nil || b.ids[id] != 0 || plan.Choose {
				return false
			}
			b.ids[id] = i + 1
			b.assign[t.Who.key()] = i + 1
		}
	}
	if plan.Minutes > 0 {
		b.closes = r.cfg.Now().Add(time.Duration(plan.Minutes) * time.Minute)
	}
	r.bo = b
	r.uses("breakout")
	r.tellBreakouts()
	for id, n := range b.ids {
		r.send(r.peers[id], out{T: "breakout", Extra: map[string]any{"room": n, "go": true}})
	}
	return true
}

// Breakout is the room a person may go to now: their own, any when people choose, any for those running the
// meeting. It is safe to call from any goroutine.
func (r *Room) Breakout(who Identity, n int) (*Room, string) {
	var child *Room
	why := "ended"
	r.Do(func(r *Room) {
		b := r.bo
		switch {
		case b == nil || !b.open || n < 1 || n > len(b.names):
			why = "no_breakout"
			return
		case !r.inRoom(who) && b.away[who.key()] == nil:
			// Only from the main room, or again from a breakout room (a page reconnecting): nobody skips the
			// waiting room, a lock or a removal this way.
			why = "not_here"
			return
		case !who.Runs() && !b.choose && b.assign[who.key()] != n:
			why = "not_yours"
			return
		}
		why = ""
		if who.Runs() && b.help[n] {
			// A host is on the way.
			delete(b.help, n)
			r.tellBreakouts()
		}
		if child = b.children[n]; child != nil {
			return
		}
		cfg := r.cfg
		cfg.ID = fmt.Sprintf("%s-b%d", r.cfg.ID, n)
		cfg.Events = childEvents{parent: r.cfg.Events}
		cfg.Child, cfg.StartWithoutHost, cfg.MaxDuration, cfg.Rules = n, true, 0, r.rules
		var made *Room
		cfg.Help = func() {
			go r.Do(func(r *Room) {
				if r.bo != nil && r.bo.open && r.bo.children[n] == made && !r.bo.help[n] {
					r.bo.help[n] = true
					r.tellBreakouts()
				}
			})
		}
		cfg.Closed = func() {
			// The main room forgets a breakout room that closed; it is made again if someone goes back to it.
			go r.Do(func(r *Room) {
				if r.bo != nil && r.bo.children[n] == made {
					delete(r.bo.children, n)
				}
			})
		}
		cfg.Gone = func(who Identity, reason string) {
			go r.Do(func(r *Room) { r.goneFromBreakout(who, reason) })
		}
		cfg.Breakouts = &out{T: "breakouts", Extra: r.breakoutView()}
		made = NewRoom(cfg)
		child = made
		b.children[n] = child
	})
	return child, why
}

func (r *Room) inRoom(who Identity) bool {
	for _, p := range r.peers {
		if p.Who.key() == who.key() {
			return true
		}
	}
	return false
}

// move: someone's page is in a breakout room now, and leaves the main room while keeping their place in it.
func (r *Room) move(p *Peer, room string) {
	b := r.bo
	n, err := strconv.Atoi(room)
	if err != nil || b == nil || !b.open || n < 1 || n > len(b.names) || !p.Who.Runs() && !b.choose && b.assign[p.Who.key()] != n {
		r.send(p, out{T: "refused", Reason: "invalid", ID: "move"})
		return
	}
	k := p.Who.key()
	b.away[k], b.where[k] = p, n
	delete(r.peers, p.ID)
	r.captionsGone(p.ID)
	r.order = r.without(p.ID)
	for _, o := range r.peers {
		delete(o.broken, p.ID)
	}
	select {
	case p.kick <- "moved":
	default:
	}
	r.broadcast("", out{T: "leave", ID: p.ID, Reason: "breakout"})
	r.tellBreakouts()
	if len(r.peers) > 0 {
		r.reconsider("breakout")
	}
}

// goneFromBreakout: someone in a breakout room left the meeting, or a host there removed them.
func (r *Room) goneFromBreakout(who Identity, reason string) {
	if r.bo == nil || r.bo.away[who.key()] == nil {
		return // they are back already
	}
	p := r.bo.away[who.key()]
	delete(r.bo.away, who.key())
	delete(r.bo.where, who.key())
	if reason == "removed" {
		r.removed[who.key()] = true
	}
	if r.cfg.Events != nil {
		r.cfg.Events.Measured(p)
		r.cfg.Events.Left(p, reason)
	}
	if r.bo.open {
		r.tellBreakouts()
	}
}

// back is who someone joining was here before a stay in a breakout room, when they come back from one and so are not
// new to the meeting, and which room that was.
func (r *Room) back(who Identity) (*Peer, int) {
	if r.bo == nil || r.bo.away[who.key()] == nil {
		return nil, 0
	}
	before := r.bo.away[who.key()]
	was := r.bo.where[who.key()]
	delete(r.bo.away, who.key())
	delete(r.bo.where, who.key())
	if r.bo.open {
		r.tellBreakouts()
	}
	return before, was
}

// arrived tells someone who came into the main room about the breakout rooms: which is theirs, and whether to go
// there now (they came back while the rooms don't allow it: a page that was reloaded).
func (r *Room) arrived(p *Peer) {
	b := r.bo
	if b == nil || !b.open {
		return
	}
	r.send(p, out{T: "breakouts", Extra: r.breakoutView()})
	n := b.assign[p.Who.key()]
	if n == 0 {
		n = p.was
	}
	if n > 0 {
		r.send(p, out{T: "breakout", Extra: map[string]any{"room": n, "go": p.back && !b.canReturn && !p.Who.Runs()}})
	}
}

// closeBreakouts ends every breakout room: their pages come back to the main room.
func (r *Room) closeBreakouts() {
	b := r.bo
	if b == nil || !b.open {
		return
	}
	b.open = false
	b.closedAt = r.cfg.Now()
	for _, c := range b.children {
		go c.Do(func(c *Room) { c.End("", "breakout_closed") })
	}
	b.children = map[int]*Room{}
	r.broadcast("", out{T: "breakouts", Extra: r.breakoutView()})
}

// breakoutTick closes the rooms when their time is up, and lets go of people who never came back.
func (r *Room) breakoutTick(now time.Time) {
	b := r.bo
	if b == nil {
		return
	}
	if b.open && !b.closes.IsZero() && !now.Before(b.closes) {
		r.closeBreakouts()
	}
	if !b.open && now.Sub(b.closedAt) >= 2*r.cfg.Grace {
		for k, p := range b.away {
			if r.cfg.Events != nil {
				r.cfg.Events.Measured(p)
				r.cfg.Events.Left(p, "left")
			}
			delete(b.away, k)
			delete(b.where, k)
		}
		r.bo = nil
	}
}

// endBreakouts ends the breakout rooms with the meeting.
func (r *Room) endBreakouts(by, why string) {
	if r.bo == nil {
		return
	}
	for _, c := range r.bo.children {
		go c.Do(func(c *Room) { c.End(by, why) })
	}
	r.bo.children = map[int]*Room{}
	r.bo.open = false
}

// ChildServerLost passes a lost media server on to the breakout room placed on it. Call it from Do.
func (r *Room) ChildServerLost(id string) {
	if r.bo == nil {
		return
	}
	for _, c := range r.bo.children {
		if c.ID() == id {
			go c.Do(func(c *Room) { c.ServerLost() })
		}
	}
}

// awayCount is how many people are in breakout rooms, still in the meeting.
func (r *Room) awayCount() int {
	if r.bo == nil {
		return 0
	}
	return len(r.bo.away)
}
