package live

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Rules are what the hosts let everyone else do during the meeting. Hosts and co-hosts may always do all of it.
type Rules struct {
	Share     string `json:"share"` // everyone, hosts: who may share a screen
	Chat      string `json:"chat"`  // everyone, hosts, off: who may send chat messages
	Reactions bool   `json:"reactions"`
	// Unmute: people may turn their own microphone on. When off, only someone a host asked may; the server holds
	// everyone else's microphone off whatever their page sends.
	Unmute bool `json:"unmute"`
}

// DefaultRules are a meeting's rules when its settings say nothing else.
func DefaultRules() Rules {
	return Rules{Share: "everyone", Chat: "everyone", Reactions: true, Unmute: true}
}

func (r Rules) valid() bool {
	return (r.Share == "everyone" || r.Share == "hosts") && (r.Chat == "everyone" || r.Chat == "hosts" || r.Chat == "off")
}

// ChatView is one chat message, as everyone in the meeting sees it.
type ChatView struct {
	ID   int    `json:"id"`
	From string `json:"from"` // the participant's ID in this meeting
	Name string `json:"name"`
	Text string `json:"text"`
	At   int64  `json:"at"` // ms
	// Sealed is the message in a meeting encrypted end to end; Text is then empty.
	Sealed json.RawMessage `json:"sealed,omitempty"`
}

// Reactions are the approved six, by name; the page draws them.
var reactions = []string{"thumbs_up", "clap", "laugh", "heart", "celebrate", "surprised"}

// Limits on what the room keeps and accepts.
const (
	chatKept     = 200
	chatMaxRunes = 2000
	reactEvery   = 300 * time.Millisecond
	pollsMax     = 20
	questionMax  = 300
	optionMax    = 200
	optionsMax   = 10
)

// RoomState is what someone arriving needs besides the people: the rules, the chat so far and the polls.
type RoomState struct {
	Rules Rules      `json:"rules"`
	Chat  []ChatView `json:"chat"`
	Polls []PollView `json:"polls"`
	// Recording: everyone sees that the meeting is being recorded from the moment they come in.
	Recording RecordingView `json:"recording"`
	// Captions: whether they are on, so that someone who comes in while they are knows it (and sends speech).
	Captions CaptionsView `json:"captions"`
	// Watched: a supervisor watches; everyone sees who, also those who come in meanwhile.
	Watched *WatchView `json:"watched,omitempty"`
	// Guest, for a guest only: what the organization keeps from them.
	Guest *GuestLimits `json:"guest,omitempty"`
	// Spotlight is whom a host shows large to everyone: a participant's ID.
	Spotlight string `json:"spotlight,omitempty"`
}

type GuestLimits struct {
	NoChat  bool `json:"noChat,omitempty"`
	NoShare bool `json:"noShare,omitempty"`
}

type poll struct {
	id     int
	by     string // the host's participant ID
	draft  PollDraft
	votes  map[string][]int // per person (identity key): the options chosen
	names  map[string]string
	open   bool
	shared bool
}

// PollView is a poll as one person sees it: hosts always see the results, everyone else once they are shared.
type PollView struct {
	ID        int      `json:"id"`
	Question  string   `json:"question"`
	Options   []string `json:"options"`
	Multiple  bool     `json:"multiple"`
	Anonymous bool     `json:"anonymous"`
	Open      bool     `json:"open"`
	Shared    bool     `json:"shared"`
	Answered  int      `json:"answered"`
	Counts    []int    `json:"counts,omitempty"`
	// Voters: per option, who chose it. Hosts only, and never for an anonymous poll.
	Voters [][]string `json:"voters,omitempty"`
	Mine   []int      `json:"mine,omitempty"`
}

func (q *poll) view(p *Peer) PollView {
	v := PollView{ID: q.id, Question: q.draft.Question, Options: q.draft.Options, Multiple: q.draft.Multiple,
		Anonymous: q.draft.Anonymous, Open: q.open, Shared: q.shared, Answered: len(q.votes), Mine: q.votes[p.Who.key()]}
	if p.Who.Runs() || q.shared {
		v.Counts = make([]int, len(q.draft.Options))
		for _, c := range q.votes {
			for _, i := range c {
				v.Counts[i]++
			}
		}
	}
	if p.Who.Runs() && !q.draft.Anonymous {
		v.Voters = make([][]string, len(q.draft.Options))
		keys := make([]string, 0, len(q.votes))
		for k := range q.votes {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			for _, i := range q.votes[k] {
				v.Voters[i] = append(v.Voters[i], q.names[k])
			}
		}
	}
	return v
}

// state is the room's shared state for one person.
func (r *Room) state(p *Peer) RoomState {
	s := RoomState{Rules: r.rules, Chat: slices.Clone(r.chat), Polls: []PollView{}, Recording: r.rec.view,
		Captions: r.captionsView(p), Watched: r.Watched(), Spotlight: r.spotlight}
	if p.Who.Guest {
		s.Guest = &GuestLimits{NoChat: r.cfg.GuestsNoChat, NoShare: r.cfg.GuestsNoShare}
	}
	if s.Chat == nil {
		s.Chat = []ChatView{}
	}
	for _, q := range r.polls {
		s.Polls = append(s.Polls, q.view(p))
	}
	return s
}

// collaborate handles what the meeting's people do together: chat, hands, reactions, polls and the hosts'
// moderation of them. It reports whether the message was one of these.
func (r *Room) collaborate(p *Peer, m *In) bool {
	switch m.T {
	case "chat":
		r.say(p, m)
	case "react":
		r.react(p, m.Value)
	case "hand":
		up := m.On != nil && *m.On
		if (p.hand != 0) != up {
			p.hand = 0
			if up {
				p.hand = r.cfg.Now().UnixMilli()
			}
			r.broadcast("", out{T: "peer", Peer: ptr(p.view())})
		}
	case "vote":
		r.vote(p, m.PollID, m.Choices)
	case "lower", "lower_all", "mute", "mute_all", "ask_unmute", "rules", "poll_new", "poll_end", "poll_share", "spotlight":
		if !p.Who.Runs() {
			r.send(p, out{T: "refused", Reason: "not_host", ID: m.T})
			return true
		}
		r.host(p, m)
	default:
		return false
	}
	return true
}

func (r *Room) say(p *Peer, m *In) {
	if !p.Who.Runs() && r.rules.Chat != "everyone" {
		r.send(p, out{T: "refused", Reason: "chat_" + r.rules.Chat, ID: "chat"})
		return
	}
	if p.Who.Guest && r.cfg.GuestsNoChat {
		r.send(p, out{T: "refused", Reason: "chat_guests", ID: "chat"})
		return
	}
	if r.cfg.E2EE {
		r.saySealed(p, m.Sealed)
		return
	}
	text := strings.TrimSpace(m.Text)
	if text == "" || utf8.RuneCountInString(text) > chatMaxRunes || !utf8.ValidString(text) {
		r.send(p, out{T: "refused", Reason: "invalid", ID: "chat"})
		return
	}
	r.chatSeq++
	c := ChatView{ID: r.chatSeq, From: p.ID, Name: p.Who.Name, Text: text, At: r.cfg.Now().UnixMilli()}
	r.chat = append(r.chat, c)
	if len(r.chat) > chatKept {
		r.chat = slices.Delete(r.chat, 0, len(r.chat)-chatKept)
	}
	r.broadcast("", out{T: "chat", Extra: c})
	if r.cfg.Events != nil {
		r.cfg.Events.Said(p, text, r.cfg.Now())
	}
}

func (r *Room) react(p *Peer, what string) {
	if !slices.Contains(reactions, what) {
		return
	}
	if !p.Who.Runs() && !r.rules.Reactions {
		r.send(p, out{T: "refused", Reason: "reactions_off", ID: "react"})
		return
	}
	now := r.cfg.Now()
	if now.Sub(p.reacted) < reactEvery {
		return
	}
	p.reacted = now
	r.broadcast("", out{T: "react", From: p.ID, Extra: what})
}

func (r *Room) vote(p *Peer, id int, choices []int) {
	q := r.poll(id)
	if q == nil || !q.open {
		r.send(p, out{T: "refused", Reason: "poll_closed", ID: "vote"})
		return
	}
	choices = slices.Compact(slices.Sorted(slices.Values(choices)))
	if len(choices) == 0 || !q.draft.Multiple && len(choices) > 1 || choices[0] < 0 || choices[len(choices)-1] >= len(q.draft.Options) {
		r.send(p, out{T: "refused", Reason: "invalid", ID: "vote"})
		return
	}
	k := p.Who.key()
	q.votes[k] = choices
	q.names[k] = p.Who.Name
	// Results change with every vote: the hosts see them, the voter sees their own choice, everyone else once shared.
	for _, id := range r.order {
		o := r.peers[id]
		if o.Who.Runs() || o.Who.key() == k || q.shared {
			r.send(o, out{T: "poll", Extra: q.view(o)})
		}
	}
}

func (r *Room) poll(id int) *poll {
	for _, q := range r.polls {
		if q.id == id {
			return q
		}
	}
	return nil
}

func (r *Room) pollToAll(q *poll) {
	for _, id := range r.order {
		o := r.peers[id]
		r.send(o, out{T: "poll", Extra: q.view(o)})
	}
}

// host carries out a host's or co-host's request; the caller has checked that they run the meeting.
func (r *Room) host(p *Peer, m *In) {
	switch m.T {
	case "lower":
		if t := r.peers[m.ID]; t != nil && t.hand != 0 {
			t.hand = 0
			r.broadcast("", out{T: "peer", Peer: ptr(t.view())})
		}
	case "lower_all":
		for _, id := range r.order {
			if t := r.peers[id]; t.hand != 0 {
				t.hand = 0
				r.broadcast("", out{T: "peer", Peer: ptr(t.view())})
			}
		}
	case "mute":
		// Turning someone's microphone off is allowed; turning it on never is (ask_unmute asks them).
		if t := r.peers[m.ID]; t != nil && t != p {
			r.mute(t, p, "host")
		}
	case "mute_all":
		for _, id := range r.order {
			if t := r.peers[id]; t != p && !t.Who.Runs() {
				r.mute(t, p, "host")
			}
		}
	case "ask_unmute":
		t := r.peers[m.ID]
		if t == nil || t == p || t.media.Mic {
			return
		}
		// Being asked lets them turn it on even while the rules don't; it is still their choice.
		t.mayUnmute = true
		r.permit(t)
		r.send(t, out{T: "unmute_ask", From: p.ID})
	case "rules":
		if m.Rules == nil || !m.Rules.valid() || *m.Rules == r.rules {
			return
		}
		before := r.rules
		r.rules = *m.Rules
		if before.Unmute && !r.rules.Unmute {
			for _, id := range r.order {
				r.peers[id].mayUnmute = false
			}
		}
		for _, id := range r.order {
			r.permit(r.peers[id])
		}
		r.broadcast("", out{T: "rules", Extra: r.rules, From: p.ID})
		// Someone sharing who may no longer share stops.
		if r.rules.Share == "hosts" {
			for _, id := range r.order {
				if t := r.peers[id]; t.media.Screen && !r.mayShare(t) {
					t.media.Screen = false
					r.send(t, out{T: "stop_share", Reason: "share_hosts"})
					r.broadcast("", out{T: "peer", Peer: ptr(t.view())})
				}
			}
		}
	case "spotlight":
		// Someone shown large to everyone; "" ends it.
		if m.ID != "" && r.peers[m.ID] == nil || m.ID == r.spotlight {
			return
		}
		r.spotlight = m.ID
		r.broadcast("", out{T: "spotlight", ID: m.ID, From: p.ID})
	case "poll_new":
		if r.cfg.E2EE { // questions and answers would be readable here
			r.send(p, out{T: "refused", Reason: "e2ee", ID: m.T})
			return
		}
		d := m.Poll
		if d == nil || len(r.polls) >= pollsMax || !validPoll(d) {
			r.send(p, out{T: "refused", Reason: "invalid", ID: m.T})
			return
		}
		r.pollSeq++
		q := &poll{id: r.pollSeq, by: p.ID, draft: *d, votes: map[string][]int{}, names: map[string]string{}, open: true}
		q.draft.Question = strings.TrimSpace(d.Question)
		q.draft.Options = make([]string, len(d.Options))
		for i, o := range d.Options {
			q.draft.Options[i] = strings.TrimSpace(o)
		}
		r.polls = append(r.polls, q)
		r.pollToAll(q)
	case "poll_end":
		if q := r.poll(m.PollID); q != nil && q.open {
			q.open = false
			r.pollToAll(q)
		}
	case "poll_share":
		if q := r.poll(m.PollID); q != nil && !q.shared {
			q.shared = true
			r.pollToAll(q)
		}
	}
}

func validPoll(d *PollDraft) bool {
	q := strings.TrimSpace(d.Question)
	if q == "" || utf8.RuneCountInString(q) > questionMax || len(d.Options) < 2 || len(d.Options) > optionsMax {
		return false
	}
	for _, o := range d.Options {
		o = strings.TrimSpace(o)
		if o == "" || utf8.RuneCountInString(o) > optionMax {
			return false
		}
	}
	return true
}

// mute turns someone's microphone off: their page is told to, and the others see it off at once.
func (r *Room) mute(t, by *Peer, why string) {
	t.mayUnmute = false
	if !t.media.Mic {
		return
	}
	t.media.Mic = false
	r.permit(t) // held off while the rules keep microphones off
	r.send(t, out{T: "muted", From: by.ID, Reason: why})
	r.broadcast(t.ID, out{T: "peer", Peer: ptr(t.view())})
}

func (r *Room) mayShare(p *Peer) bool {
	return p.Who.Runs() || r.rules.Share != "hosts" && !(p.Who.Guest && r.cfg.GuestsNoShare)
}

// publishes is what someone may send to the media server now.
func (r *Room) publishes(p *Peer) []string {
	s := []string{"camera"}
	if p.Who.Runs() || r.rules.Unmute || p.mayUnmute || p.media.Mic {
		s = append(s, "microphone")
	}
	if r.mayShare(p) {
		s = append(s, "screen_share", "screen_share_audio")
	}
	return s
}

// permit tells the media server when what someone may send has changed.
func (r *Room) permit(p *Peer) {
	if p.granted == "" || r.mode.Mode != Server || p.Who.Role == RoleWatcher {
		return
	}
	s := r.publishes(p)
	if g := "receive " + strings.Join(s, " "); g != p.granted {
		p.granted = g
		r.cfg.Media.Permit(r.cfg.ID, p.ID, s)
	}
}

// mediaAllowed holds what someone's page reports to the rules: a microphone the rules keep off stays off, and a
// screen only hosts may share is not shared. It returns what the others are told.
func (r *Room) mediaAllowed(p *Peer, want MediaState) MediaState {
	if p.Who.Runs() {
		return want
	}
	if want.Mic && !p.media.Mic && !r.rules.Unmute && !p.mayUnmute {
		want.Mic = false
		r.send(p, out{T: "muted", Reason: "locked"})
	}
	if want.Screen && !r.mayShare(p) {
		want.Screen = false
		why := "share_hosts"
		if r.rules.Share != "hosts" {
			why = "share_guests"
		}
		r.send(p, out{T: "stop_share", Reason: why})
	}
	return want
}
