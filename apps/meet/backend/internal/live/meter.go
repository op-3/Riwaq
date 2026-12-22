package live

import (
	"slices"
	"time"
)

// Meter adds up what one person's page reported during a visit: how long their connection was good, fair or poor,
// and why it wasn't.
type Meter struct {
	Good, Fair, Poor, Relayed time.Duration
	Causes                    map[string]time.Duration // the time not good, by cause
	Reconnects                int
	rtt, loss                 float64 // weighted by time
	last                      time.Time
}

// causes a page may report; anything else is counted without one.
var causes = []string{"local", "remote", "device", "server", "relay"}

// A page reports every two seconds. A longer silence is not measured time: the connection was away.
const reportGap = 10 * time.Second

func (m *Meter) add(s *Report, now time.Time) {
	d := now.Sub(m.last)
	first := m.last.IsZero()
	m.last = now
	if first || d <= 0 || d > reportGap {
		return
	}
	switch s.Quality {
	case "good":
		m.Good += d
	case "fair":
		m.Fair += d
	case "poor", "lost":
		m.Poor += d
	default:
		return
	}
	if s.Quality != "good" && slices.Contains(causes, s.Cause) {
		if m.Causes == nil {
			m.Causes = map[string]time.Duration{}
		}
		m.Causes[s.Cause] += d
	}
	if s.Relayed {
		m.Relayed += d
	}
	m.rtt += float64(max(s.RTTms, 0)) * d.Seconds()
	m.loss += min(max(s.LossPct, 0), 100) * d.Seconds()
}

// Measured is how much of the visit was measured.
func (m *Meter) Measured() time.Duration { return m.Good + m.Fair + m.Poor }

// Averages are the round trip (ms) and loss (%) over the measured time; ok is false when nothing was measured.
func (m *Meter) Averages() (rtt, loss float64, ok bool) {
	s := m.Measured().Seconds()
	if s == 0 {
		return 0, 0, false
	}
	return m.rtt / s, m.loss / s, true
}

// Meter is what was measured of the person's visit so far.
func (p *Peer) Meter() *Meter { return p.meter }

// Visit is the person's visit to the meeting: the same after a stay in a breakout room, when ID is new.
func (p *Peer) Visit() string { return p.visit }

// note tells what happened in the meeting to whoever looks for the reason of a problem later.
func (r *Room) note(kind, name string, data map[string]any) {
	if r.cfg.Events != nil {
		r.cfg.Events.Noted(kind, name, data)
	}
}

// uses notes the first use of a feature: share, recording, captions, breakout.
func (r *Room) uses(feature string) {
	if r.features[feature] {
		return
	}
	if r.features == nil {
		r.features = map[string]bool{}
	}
	r.features[feature] = true
	r.note("feature", "", map[string]any{"feature": feature})
}
