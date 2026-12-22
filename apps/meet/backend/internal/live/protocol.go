package live

import "encoding/json"

// In is a message from a participant's page. Which fields count depends on T.
type In struct {
	T string `json:"t"`
	// signal: a WebRTC description or candidate for another participant, passed on unread.
	To    string          `json:"to,omitempty"`
	Epoch int             `json:"epoch,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
	// caps, stats, media
	Caps   *Caps       `json:"caps,omitempty"`
	Stats  *Report     `json:"stats,omitempty"`
	Media  *MediaState `json:"media,omitempty"`
	Broken []string    `json:"broken,omitempty"` // direct: the participants this one could not reach at all
	Text   string      `json:"text,omitempty"`
	ID     string      `json:"id,omitempty"`
	Value  string      `json:"value,omitempty"`
	On     *bool       `json:"on,omitempty"`
	Poll   *PollDraft  `json:"poll,omitempty"` // poll_new
	PollID int         `json:"pollId,omitempty"`
	// vote: the options chosen, by index
	Choices []int `json:"choices,omitempty"`
	// Encrypted end to end: a chat message only the people in the meeting can read, and one sealed key per person.
	Sealed   json.RawMessage            `json:"sealed,omitempty"`
	Keys     map[string]json.RawMessage `json:"keys,omitempty"`
	Rules    *Rules                     `json:"rules,omitempty"`
	Breakout *BreakoutPlan              `json:"breakout,omitempty"` // breakout_open
	Rooms    []BreakoutIn               `json:"rooms,omitempty"`
}

// MediaState is what a participant sends: their own choice, not something anyone else can switch on.
type MediaState struct {
	Mic    bool `json:"mic"`
	Cam    bool `json:"cam"`
	Screen bool `json:"screen"`
}

// Report is a participant's summary of its own connections, measured by the page every few seconds.
type Report struct {
	Quality   string         `json:"quality"`         // good, fair, poor, lost: the participant's own network
	Cause     string         `json:"cause,omitempty"` // local, remote, device, server, relay
	SendKbps  int            `json:"sendKbps"`
	RecvKbps  int            `json:"recvKbps"`
	RTTms     int            `json:"rttMs"`
	LossPct   float64        `json:"lossPct"`
	Relayed   bool           `json:"relayed"`         // some of its media goes through the relay
	CPU       string         `json:"cpu,omitempty"`   // none, cpu, bandwidth: why its video is limited
	Width     int            `json:"width,omitempty"` // what it sends now
	Height    int            `json:"height,omitempty"`
	FPS       float64        `json:"fps,omitempty"`
	Freezes   int            `json:"freezes,omitempty"`    // since the last report, all received video
	Reconnect int            `json:"reconnects,omitempty"` // since it joined
	Legs      map[string]Leg `json:"legs,omitempty"`       // per remote participant (direct and host modes)
}

// Leg is one connection to another participant.
type Leg struct {
	State   string  `json:"state"` // connected, checking, disconnected, failed
	RTTms   int     `json:"rttMs"`
	LossPct float64 `json:"lossPct"`
	Kbps    int     `json:"kbps"` // received from them
	Relayed bool    `json:"relayed"`
}

// PollDraft is a poll a host asks; BreakoutIn is a breakout room a host opens.
type PollDraft struct {
	Question  string   `json:"question"`
	Options   []string `json:"options"`
	Multiple  bool     `json:"multiple"`
	Anonymous bool     `json:"anonymous"`
}

type BreakoutIn struct {
	Name   string   `json:"name"`   // "": pages show "Room n" in their own language
	People []string `json:"people"` // participant IDs in the main room
}

// ICEServer is a STUN or TURN server for the page's RTCPeerConnection.
type ICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

// PeerView is a participant as the others see them.
type PeerView struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Role    Role       `json:"role"`
	Guest   bool       `json:"guest"`
	Media   MediaState `json:"media"`
	Quality string     `json:"quality,omitempty"`
	Cause   string     `json:"cause,omitempty"`
	Hand    int64      `json:"hand,omitempty"` // when the hand went up (ms), for the order
	Joined  int64      `json:"joined"`
	Away    bool       `json:"away,omitempty"` // connection lost, waiting for them to come back
	Key     string     `json:"key,omitempty"`  // their public key, in a meeting encrypted end to end
}

// ModeView tells the pages how to connect. Epoch grows with every change; anything about an older epoch is stale.
type ModeView struct {
	Epoch  int    `json:"epoch"`
	Mode   Mode   `json:"mode,omitempty"`
	Reason string `json:"reason"`
	Host   string `json:"host,omitempty"` // host mode: the participant who carries the meeting
	// Host mode: what the host sends each video stream at, the budget it was chosen for (HostPolicy.StreamKbps).
	StreamKbps int `json:"streamKbps,omitempty"`
	// Server mode: where and with what to connect. The token is for this participant only.
	URL   string `json:"url,omitempty"`
	Token string `json:"token,omitempty"`
	E2EE  bool   `json:"e2ee,omitempty"`
}
