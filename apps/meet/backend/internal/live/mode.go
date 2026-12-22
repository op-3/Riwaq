package live

import "slices"

// Mode is how a meeting's media travels.
type Mode string

const (
	// Direct: every participant sends to every other one (a mesh). Media never passes a Riwaq server, except a
	// relay (TURN) on the legs whose networks can't reach each other.
	Direct Mode = "direct"
	// Hosted: one participant's device receives everyone's media and sends it on to the others. Riwaq's own
	// capability, built in the browser (see the frontend's media/hosted.ts); off unless an administrator allows it.
	Hosted Mode = "host"
	// Server: the meeting's media server (LiveKit) forwards the media.
	Server Mode = "sfu"
)

// rank orders the modes by how much infrastructure they use. An automatic meeting never moves to a lower rank:
// moving costs everyone a pause, so a meeting that needed the server once keeps it.
func rank(m Mode) int {
	switch m {
	case Direct:
		return 1
	case Hosted:
		return 2
	case Server:
		return 3
	}
	return 0
}

// MediaPolicy is what the organization allows, from Admin.
type MediaPolicy struct {
	Allowed   []Mode `json:"allowed"`   // never empty: Admin refuses a policy that allows no mode
	Default   string `json:"default"`   // "auto" or one of the modes
	DirectMax int    `json:"directMax"` // the most people in a direct meeting
	HostMax   int    `json:"hostMax"`   // the most people a host device serves, itself included
}

func (p MediaPolicy) allows(m Mode) bool { return slices.Contains(p.Allowed, m) }

// Needs are what the meeting uses now that only the media server can do. (Live captions are not one: each page
// sends its own speech on its live connection, whatever the mode.)
type Needs struct {
	Recording   bool
	Supervision bool
}

func (n Needs) server() bool { return n.Recording || n.Supervision }

// Situation is the meeting as it is now.
type Situation struct {
	People      int  // in the room, not in the waiting room
	Guests      bool // someone from outside the organization is in the room
	Current     Mode // "" before the first media connection
	ServerReady bool // a media server is assigned and answers
	HostReady   bool // someone in the room can host (see hostScore)
	DirectBroke bool // two participants could not reach each other directly, even through the relay
}

// Decision is the mode to use, or why none can be.
type Decision struct {
	Mode   Mode   `json:"mode,omitempty"`
	Reason string `json:"reason"` // a code the page translates
}

// Decide picks the mode for a meeting. Chosen is the meeting's own setting ("auto" or a mode); a fixed mode that
// can't be used now is reported, never replaced by another one behind the organizer's back.
func Decide(p MediaPolicy, chosen string, s Situation, n Needs) Decision {
	if chosen == "" {
		chosen = p.Default
	}
	if chosen != "auto" {
		m := Mode(chosen)
		if !p.allows(m) {
			return Decision{Reason: "mode_not_allowed"}
		}
		return fixed(p, m, s, n)
	}
	// Never down while the current mode still works; when it stops working (its server is gone, its host left), any
	// mode that keeps the meeting going will do.
	floor := 0
	if s.Current != "" && fixed(p, s.Current, s, n).Mode != "" {
		floor = rank(s.Current)
	}
	try := func(m Mode) bool { return rank(m) >= floor && p.allows(m) }
	if n.server() {
		if try(Server) && s.ServerReady {
			return Decision{Server, "needs_server"}
		}
		return Decision{Reason: "server_needed_unavailable"}
	}
	if try(Direct) && s.People <= p.DirectMax && !s.DirectBroke && !(s.Guests && p.allows(Server) && s.ServerReady) {
		return Decision{Direct, "small"}
	}
	if try(Server) && s.ServerReady {
		return Decision{Server, "server"}
	}
	if try(Hosted) && s.People <= p.HostMax && s.HostReady {
		return Decision{Hosted, "server_unavailable"}
	}
	// Nothing better: everyone connects to everyone. Slower than the mode it replaces, but a meeting with media
	// rather than none (measured: without it, a meeting whose host device left had no media for a minute).
	if p.allows(Direct) && !s.DirectBroke && s.People <= max(p.DirectMax, p.HostMax) {
		return Decision{Direct, "direct_fallback"}
	}
	return Decision{Reason: "no_mode_possible"}
}

func fixed(p MediaPolicy, m Mode, s Situation, n Needs) Decision {
	switch {
	case m != Server && n.server():
		return Decision{Reason: "needs_server"}
	case m == Direct && s.People > p.DirectMax:
		return Decision{Reason: "too_many_for_direct"}
	case m == Direct && s.DirectBroke:
		return Decision{Reason: "direct_unreachable"}
	case m == Hosted && s.People > p.HostMax:
		return Decision{Reason: "too_many_for_host"}
	case m == Hosted && !s.HostReady && s.People > 1:
		return Decision{Reason: "no_host_device"}
	case m == Server && !s.ServerReady:
		return Decision{Reason: "server_unavailable"}
	}
	return Decision{m, "fixed"}
}
