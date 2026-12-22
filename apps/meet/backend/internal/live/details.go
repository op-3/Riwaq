package live

import "time"

// PersonDetails is one person in a meeting as administrators see them: their connection, never what they say.
type PersonDetails struct {
	User      string     `json:"user,omitempty"`
	Name      string     `json:"name"`
	Role      Role       `json:"role"`
	Guest     bool       `json:"guest"`
	Media     MediaState `json:"media"`
	Since     time.Time  `json:"since"`
	Away      bool       `json:"away"` // the connection is lost now
	Hosting   bool       `json:"hosting"`
	Breakout  int        `json:"breakout,omitempty"` // in this breakout room; nothing is measured there
	Network   string     `json:"network,omitempty"`
	Reconnect int        `json:"reconnects"`
	Report    *Report    `json:"report,omitempty"` // none yet: not measured
}

// Details are a meeting's people and connections now.
type Details struct {
	Mode      ModeView        `json:"mode"`
	Server    string          `json:"server,omitempty"` // the media server's ID
	Recording string          `json:"recording,omitempty"`
	Captions  bool            `json:"captions"`
	Watched   *WatchView      `json:"watched,omitempty"`
	People    []PersonDetails `json:"people"`
}

// Details must be called on the room's goroutine (Do).
func (r *Room) Details() Details {
	d := Details{Mode: r.mode, Recording: r.rec.view.State, Captions: len(r.cap.viewers) > 0, Watched: r.Watched(), People: []PersonDetails{}}
	d.Mode.Token, d.Mode.URL = "", ""
	if r.node != nil {
		d.Server = r.node.ID
	}
	view := func(p *Peer) PersonDetails {
		return PersonDetails{User: p.Who.User, Name: p.Who.Name, Role: p.Who.Role, Guest: p.Who.Guest, Media: p.media, Since: p.joined,
			Away: !p.away.IsZero(), Hosting: r.mode.Mode == Hosted && r.mode.Host == p.ID, Network: p.Who.Network, Reconnect: p.meter.Reconnects}
	}
	for _, id := range r.order {
		v := view(r.peers[id])
		if rep := r.peers[id].report; rep != nil {
			c := *rep
			c.Legs = nil
			v.Report = &c
		}
		d.People = append(d.People, v)
	}
	if r.bo != nil {
		for k, p := range r.bo.away {
			v := view(p)
			v.Breakout, v.Away, v.Hosting, v.Media = r.bo.where[k], false, false, MediaState{}
			d.People = append(d.People, v)
		}
	}
	return d
}
