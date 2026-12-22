package live

// Caps is what a participant's browser reports about itself when it connects and again as it measures. The server
// can't check these figures; they only choose a host among people who are already in the meeting, and a host that
// can't keep up is replaced from its own and the others' quality reports (see Room.stats).
type Caps struct {
	Browser    string `json:"browser"`    // chrome, firefox, safari, other
	Mobile     bool   `json:"mobile"`     // a phone or tablet
	Cores      int    `json:"cores"`      // navigator.hardwareConcurrency
	UplinkKbps int    `json:"uplinkKbps"` // measured send capacity, 0 when not measured yet
	Reach      string `json:"reach"`      // public, cone, symmetric, relay, unknown (from the ICE candidates gathered)
	Battery    string `json:"battery"`    // charging, battery, unknown
	Forward    bool   `json:"forward"`    // the page proved it can send a received track on
	E2EE       bool   `json:"e2ee"`       // encoded transforms are available
	// Key is this page's public key for this visit, in a meeting encrypted end to end (secrecy.go).
	Key string `json:"key,omitempty"`
}

// HostPolicy is who may carry a meeting in host-device mode, from Admin.
type HostPolicy struct {
	MinCores      int  `json:"minCores"`
	MinUplinkKbps int  `json:"minUplinkKbps"`
	StreamKbps    int  `json:"streamKbps"` // what one forwarded video stream is budgeted at
	OnBattery     bool `json:"onBattery"`  // a laptop that is not charging may host
	Mobile        bool `json:"mobile"`     // phones and tablets may host
}

// HostNeedKbps is the upload a host needs for n people: its own video to n-1 people and every other person's video
// to the n-2 others, each stream re-encoded once per receiver (browsers can't send one encoding to many peers).
func HostNeedKbps(p HostPolicy, n int) int {
	if n < 2 {
		return 0
	}
	return (n - 1) * (n - 1) * p.StreamKbps
}

// hostScore says whether c may host n people, and how well: higher is better, 0 is not at all.
func hostScore(p HostPolicy, c Caps, n int) float64 {
	switch {
	case !c.Forward, c.Mobile && !p.Mobile, c.Battery == "battery" && !p.OnBattery, c.Cores < p.MinCores:
		return 0
	case c.Reach != "public" && c.Reach != "cone":
		// Everyone else must reach the host directly; a host behind a symmetric NAT or only through the relay
		// would put all of the meeting's media through the relay.
		return 0
	case c.UplinkKbps < p.MinUplinkKbps || c.UplinkKbps < HostNeedKbps(p, n):
		return 0
	}
	head := float64(c.UplinkKbps) / float64(max(HostNeedKbps(p, n), 1))
	return head * float64(min(c.Cores, 16))
}
