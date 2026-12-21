package live

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// none fails if a message of the type arrives within a short while.
func (m *member) none(typ string) {
	m.t.Helper()
	deadline := time.After(300 * time.Millisecond)
	for {
		select {
		case b := <-m.out.Send:
			var v map[string]any
			_ = json.Unmarshal(b, &v)
			if v["t"] == typ {
				m.t.Fatalf("unexpected %q: %v", typ, v)
			}
		case <-deadline:
			return
		}
	}
}

func on(b bool) *bool { return &b }

// until returns the first message of the type that matches, skipping older ones still queued.
func (m *member) until(typ string, ok func(map[string]any) bool) map[string]any {
	m.t.Helper()
	for {
		if v := m.next(typ); ok(v) {
			return v
		}
	}
}

func peerNamed(name string, ok func(map[string]any) bool) func(map[string]any) bool {
	return func(v map[string]any) bool {
		p := v["peer"].(map[string]any)
		return p["name"] == name && ok(p)
	}
}

func mic(p map[string]any) any { return p["media"].(map[string]any)["mic"] }

// meeting starts a room with a host and two members, everyone welcomed.
func meeting(t *testing.T, rules Rules) (*Room, *recorder, *member, *member, *member) {
	t.Helper()
	r, ev := room(t, Config{StartWithoutHost: true, Rules: rules, Organizer: "h"})
	h, _ := enter(t, r, host("h"), false)
	h.next("welcome")
	a, _ := enter(t, r, user("a"), false)
	a.next("welcome")
	b, _ := enter(t, r, guest("b"), false)
	b.next("welcome")
	return r, ev, h, a, b
}

func TestChat(t *testing.T) {
	r, ev, h, a, b := meeting(t, DefaultRules())
	r.Receive(a.out.Peer, &In{T: "chat", Text: "  hello  "})
	for _, m := range []*member{h, a, b} {
		if c := m.next("chat")["x"].(map[string]any); c["text"] != "hello" || c["name"] != "a" {
			t.Fatalf("chat: %v", c)
		}
	}
	r.Receive(a.out.Peer, &In{T: "chat", Text: "   "})
	if ref := a.next("refused"); ref["reason"] != "invalid" {
		t.Fatalf("an empty message: %v", ref)
	}
	r.Receive(a.out.Peer, &In{T: "chat", Text: strings.Repeat("x", chatMaxRunes+1)})
	if ref := a.next("refused"); ref["reason"] != "invalid" {
		t.Fatalf("a long message: %v", ref)
	}
	// Someone arriving later sees what was said.
	c, _ := enter(t, r, user("c"), false)
	if st := c.next("welcome")["x"].(map[string]any); len(st["chat"].([]any)) != 1 {
		t.Fatalf("chat so far: %v", st)
	}
	// Chat only for hosts: the host still can, others are refused.
	r.Receive(h.out.Peer, &In{T: "rules", Rules: &Rules{Share: "everyone", Chat: "hosts", Reactions: true, Unmute: true}})
	b.next("rules")
	r.Receive(b.out.Peer, &In{T: "chat", Text: "may I?"})
	if ref := b.next("refused"); ref["reason"] != "chat_hosts" {
		t.Fatalf("a guest with chat for hosts: %v", ref)
	}
	r.Receive(h.out.Peer, &In{T: "chat", Text: "yes"})
	b.next("chat")
	r.Do(func(*Room) {})
	if got := ev.saidSoFar(); len(got) != 2 || got[0] != "a:hello" || got[1] != "h:yes" {
		t.Fatalf("kept: %v", got)
	}
}

func (e *recorder) saidSoFar() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string{}, e.said...)
}

func TestReactionsAndHands(t *testing.T) {
	r, _, h, a, b := meeting(t, DefaultRules())
	r.Receive(a.out.Peer, &In{T: "react", Value: "clap"})
	if x := b.next("react"); x["x"] != "clap" || x["from"] != a.out.Peer.ID {
		t.Fatalf("reaction: %v", x)
	}
	// Anything but the six is ignored, and so is a burst.
	r.Receive(a.out.Peer, &In{T: "react", Value: "<script>"})
	r.Receive(a.out.Peer, &In{T: "react", Value: "heart"})
	b.none("react")
	// Reactions off.
	r.Receive(h.out.Peer, &In{T: "rules", Rules: &Rules{Share: "everyone", Chat: "everyone", Reactions: false, Unmute: true}})
	a.next("rules")
	time.Sleep(reactEvery)
	r.Receive(a.out.Peer, &In{T: "react", Value: "heart"})
	if ref := a.next("refused"); ref["reason"] != "reactions_off" {
		t.Fatalf("reaction while off: %v", ref)
	}
	// Hands: raised by oneself, lowered by oneself or a host; a member can't lower someone else's.
	r.Receive(b.out.Peer, &In{T: "hand", On: on(true)})
	if p := h.next("peer")["peer"].(map[string]any); p["hand"] == nil {
		t.Fatalf("hand: %v", p)
	}
	r.Receive(a.out.Peer, &In{T: "lower", ID: b.out.Peer.ID})
	if ref := a.next("refused"); ref["reason"] != "not_host" {
		t.Fatalf("a member lowered a hand: %v", ref)
	}
	r.Receive(h.out.Peer, &In{T: "lower", ID: b.out.Peer.ID})
	b.until("peer", peerNamed("b", func(p map[string]any) bool { return p["hand"] == nil }))
}

func TestMicrophonesAreNeverTurnedOnForSomeone(t *testing.T) {
	r, _, h, a, b := meeting(t, DefaultRules())
	r.Receive(a.out.Peer, &In{T: "media", Media: &MediaState{Mic: true}})
	h.next("peer")
	// A host turns it off: the person's page is told, the others see it off.
	r.Receive(h.out.Peer, &In{T: "mute", ID: a.out.Peer.ID})
	if m := a.next("muted"); m["reason"] != "host" {
		t.Fatalf("muted: %v", m)
	}
	b.until("peer", peerNamed("a", func(p map[string]any) bool { return mic(p) == false }))
	// Nothing turns it on but the person: asking only asks.
	r.Receive(h.out.Peer, &In{T: "ask_unmute", ID: a.out.Peer.ID})
	if x := a.next("unmute_ask"); x["from"] != h.out.Peer.ID {
		t.Fatalf("asked: %v", x)
	}
	b.none("peer")
	// Microphones held off: a page that turns one on anyway is told no, and the others never see it on.
	r.Receive(h.out.Peer, &In{T: "rules", Rules: &Rules{Share: "everyone", Chat: "everyone", Reactions: true, Unmute: false}})
	b.next("rules")
	r.Receive(b.out.Peer, &In{T: "media", Media: &MediaState{Mic: true, Cam: true}})
	if m := b.next("muted"); m["reason"] != "locked" {
		t.Fatalf("held off: %v", m)
	}
	if p := a.until("peer", peerNamed("b", func(p map[string]any) bool { return true }))["peer"].(map[string]any); mic(p) != false || p["media"].(map[string]any)["cam"] != true {
		t.Fatalf("a held microphone shown on: %v", p)
	}
	// Someone a host asked may, and it is their own page that turns it on.
	r.Receive(h.out.Peer, &In{T: "ask_unmute", ID: b.out.Peer.ID})
	b.next("unmute_ask")
	r.Receive(b.out.Peer, &In{T: "media", Media: &MediaState{Mic: true, Cam: true}})
	a.until("peer", peerNamed("b", func(p map[string]any) bool { return mic(p) == true }))
	// Mute everyone mutes all but those who run the meeting.
	r.Receive(h.out.Peer, &In{T: "media", Media: &MediaState{Mic: true}})
	r.Receive(h.out.Peer, &In{T: "mute_all"})
	b.next("muted")
	h.none("muted")
}

func TestScreenOnlyForHosts(t *testing.T) {
	r, _, h, a, _ := meeting(t, DefaultRules())
	r.Receive(a.out.Peer, &In{T: "media", Media: &MediaState{Screen: true}})
	h.next("peer")
	// Sharing restricted while a member shares: they stop.
	r.Receive(h.out.Peer, &In{T: "rules", Rules: &Rules{Share: "hosts", Chat: "everyone", Reactions: true, Unmute: true}})
	if s := a.next("stop_share"); s["reason"] != "share_hosts" {
		t.Fatalf("stop: %v", s)
	}
	r.Receive(a.out.Peer, &In{T: "media", Media: &MediaState{Screen: true}})
	a.next("stop_share")
	// A host may.
	r.Receive(h.out.Peer, &In{T: "media", Media: &MediaState{Screen: true}})
	if p := a.next("peer")["peer"].(map[string]any); p["id"] != h.out.Peer.ID || p["media"].(map[string]any)["screen"] != true {
		t.Fatalf("host sharing: %v", p)
	}
	// Invalid rules change nothing.
	r.Receive(h.out.Peer, &In{T: "rules", Rules: &Rules{Share: "nobody", Chat: "everyone"}})
	a.none("rules")
}

func TestPolls(t *testing.T) {
	r, _, h, a, b := meeting(t, DefaultRules())
	r.Receive(a.out.Peer, &In{T: "poll_new", Poll: &PollDraft{Question: "Q", Options: []string{"x", "y"}}})
	if ref := a.next("refused"); ref["reason"] != "not_host" {
		t.Fatalf("a member asked a poll: %v", ref)
	}
	r.Receive(h.out.Peer, &In{T: "poll_new", Poll: &PollDraft{Question: "Q", Options: []string{"only one"}}})
	if ref := h.next("refused"); ref["reason"] != "invalid" {
		t.Fatalf("one option: %v", ref)
	}
	r.Receive(h.out.Peer, &In{T: "poll_new", Poll: &PollDraft{Question: " When? ", Options: []string{"March", "April", "Later"}}})
	pa := a.next("poll")["x"].(map[string]any)
	id := int(pa["id"].(float64))
	if pa["question"] != "When?" || pa["counts"] != nil {
		t.Fatalf("a member's view of a new poll: %v", pa)
	}
	h.next("poll")
	b.next("poll")
	// Votes: one per person, changed by voting again; the voter sees their choice, the host the results.
	r.Receive(a.out.Peer, &In{T: "vote", PollID: id, Choices: []int{0}})
	if mine := a.next("poll")["x"].(map[string]any); mine["mine"].([]any)[0] != float64(0) || mine["counts"] != nil {
		t.Fatalf("voter's view: %v", mine)
	}
	h.next("poll")
	r.Receive(a.out.Peer, &In{T: "vote", PollID: id, Choices: []int{1}})
	a.next("poll")
	hv := h.next("poll")["x"].(map[string]any)
	if hv["answered"] != float64(1) || hv["counts"].([]any)[1] != float64(1) || hv["counts"].([]any)[0] != float64(0) {
		t.Fatalf("host's view after a changed vote: %v", hv)
	}
	if v := hv["voters"].([]any)[1].([]any); v[0] != "a" {
		t.Fatalf("voters: %v", hv)
	}
	b.none("poll") // others are not told of each vote
	// Two options in a single-choice poll, or one out of range: refused.
	r.Receive(b.out.Peer, &In{T: "vote", PollID: id, Choices: []int{0, 1}})
	b.next("refused")
	r.Receive(b.out.Peer, &In{T: "vote", PollID: id, Choices: []int{3}})
	b.next("refused")
	// Shared: everyone sees the results. Ended: no more votes.
	r.Receive(h.out.Peer, &In{T: "poll_share", PollID: id})
	if bv := b.next("poll")["x"].(map[string]any); bv["counts"] == nil || bv["voters"] != nil {
		t.Fatalf("shared results: %v", bv)
	}
	r.Receive(h.out.Peer, &In{T: "poll_end", PollID: id})
	b.next("poll")
	r.Receive(b.out.Peer, &In{T: "vote", PollID: id, Choices: []int{2}})
	if ref := b.next("refused"); ref["reason"] != "poll_closed" {
		t.Fatalf("vote after the end: %v", ref)
	}
	// An anonymous poll never names voters, not even to hosts.
	r.Receive(h.out.Peer, &In{T: "poll_new", Poll: &PollDraft{Question: "Anon", Options: []string{"a", "b"}, Anonymous: true}})
	id2 := int(a.until("poll", func(v map[string]any) bool { return v["x"].(map[string]any)["question"] == "Anon" })["x"].(map[string]any)["id"].(float64))
	r.Receive(a.out.Peer, &In{T: "vote", PollID: id2, Choices: []int{0}})
	for {
		hv := h.next("poll")["x"].(map[string]any)
		if int(hv["id"].(float64)) == id2 && hv["answered"] == float64(1) {
			if hv["voters"] != nil {
				t.Fatalf("anonymous poll named voters: %v", hv)
			}
			break
		}
	}
}

func TestHandOver(t *testing.T) {
	r, ev, h, a, b := meeting(t, DefaultRules())
	r.Receive(a.out.Peer, &In{T: "role", ID: b.out.Peer.ID, Value: "host"})
	if ref := a.next("refused"); ref["reason"] != "not_host" {
		t.Fatalf("a member handed over: %v", ref)
	}
	// A guest can't be made host.
	r.Receive(h.out.Peer, &In{T: "role", ID: b.out.Peer.ID, Value: "host"})
	a.none("peer")
	r.Receive(h.out.Peer, &In{T: "role", ID: a.out.Peer.ID, Value: "host"})
	roles := map[string]string{}
	for len(roles) < 2 {
		p := b.next("peer")["peer"].(map[string]any)
		roles[p["name"].(string)] = p["role"].(string)
	}
	if roles["h"] != "cohost" || roles["a"] != "host" {
		t.Fatalf("roles after handing over: %v", roles)
	}
	// The new host may now do what hosts do; co-hosts that are not the organizer are remembered.
	r.Receive(a.out.Peer, &In{T: "lock", On: on(true)})
	b.next("locked")
	r.Do(func(*Room) {})
	if c := ev.snapshot().cohost; len(c) == 0 || len(c[len(c)-1]) != 1 || c[len(c)-1][0] != "a" {
		t.Fatalf("remembered: %v", c)
	}
}
