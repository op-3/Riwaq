package live

import (
	"slices"
	"testing"
	"time"
)

func (f *fakeMedia) seen() (permits, evicted []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.permits), slices.Clone(f.evicted)
}

// What a page is told, the media server is told too: a page that doesn't listen gains nothing by it.
func TestTheMediaServerHoldsTheRules(t *testing.T) {
	f := &fakeMedia{up: true}
	r := NewRoom(Config{ID: "r", StartWithoutHost: true, Rules: DefaultRules(), Organizer: "h", Media: f, Relay: fakeRelay{}, GuestsNoShare: true,
		Policy: MediaPolicy{Allowed: []Mode{Server}, Default: "sfu"}, Grace: time.Second})
	h, _ := enter(t, r, host("h"), false)
	h.next("welcome")
	a, _ := enter(t, r, user("a"), false)
	a.next("welcome")
	g, _ := enter(t, r, guest("g"), false)
	g.next("welcome")

	// Sharing only for hosts, microphones held off: the member loses both, the guest (who never could share) the microphone.
	r.Receive(h.out.Peer, &In{T: "rules", Rules: &Rules{Share: "hosts", Chat: "everyone", Reactions: true, Unmute: false}})
	a.next("rules")
	// Asked to speak: the microphone comes back for that person.
	r.Receive(h.out.Peer, &In{T: "ask_unmute", ID: g.out.Peer.ID})
	g.next("unmute_ask")
	// Made a co-host: everything.
	r.Receive(h.out.Peer, &In{T: "role", ID: a.out.Peer.ID, Value: "cohost"})
	a.until("peer", func(v map[string]any) bool { return v["peer"].(map[string]any)["role"] == "cohost" })
	all := "camera microphone screen_share screen_share_audio"
	permits, _ := f.seen()
	if want := []string{a.out.Peer.ID + ":camera", g.out.Peer.ID + ":camera", g.out.Peer.ID + ":camera microphone", a.out.Peer.ID + ":" + all}; !slices.Equal(permits, want) {
		t.Fatalf("permits %v, want %v", permits, want)
	}
	// Removed by a host: taken off the media server, not only told.
	r.Receive(h.out.Peer, &In{T: "remove", ID: g.out.Peer.ID})
	h.next("leave")
	if _, out := f.seen(); !slices.Equal(out, []string{g.out.Peer.ID}) {
		t.Fatalf("taken off the server: %v", out)
	}
}

func TestWhatTheOrganizationKeepsFromGuests(t *testing.T) {
	r, _ := room(t, Config{StartWithoutHost: true, Rules: DefaultRules(), Organizer: "h", GuestsNoChat: true, GuestsNoShare: true})
	h, _ := enter(t, r, host("h"), false)
	h.next("welcome")
	g, _ := enter(t, r, guest("g"), false)
	x := g.next("welcome")["x"].(map[string]any)["guest"].(map[string]any)
	if x["noChat"] != true || x["noShare"] != true {
		t.Fatalf("a guest's page is told: %v", x)
	}
	r.Receive(g.out.Peer, &In{T: "chat", Text: "hello"})
	if m := g.next("refused"); m["reason"] != "chat_guests" {
		t.Fatalf("refused: %v", m)
	}
	r.Receive(g.out.Peer, &In{T: "media", Media: &MediaState{Screen: true}})
	if m := g.next("stop_share"); m["reason"] != "share_guests" {
		t.Fatalf("stopped: %v", m)
	}
	h.none("chat")
	// Members are not guests.
	a, _ := enter(t, r, user("a"), false)
	a.next("welcome")
	r.Receive(a.out.Peer, &In{T: "chat", Text: "hello"})
	h.next("chat")
}

func TestSpotlight(t *testing.T) {
	r, _, h, a, b := meeting(t, DefaultRules())
	r.Receive(a.out.Peer, &In{T: "spotlight", ID: b.out.Peer.ID})
	if m := a.next("refused"); m["reason"] != "not_host" {
		t.Fatalf("a member: %v", m)
	}
	r.Receive(h.out.Peer, &In{T: "spotlight", ID: b.out.Peer.ID})
	if m := a.next("spotlight"); m["id"] != b.out.Peer.ID {
		t.Fatalf("spotlight: %v", m)
	}
	// Someone who comes later sees it too, and it ends when the person leaves.
	c, _ := enter(t, r, user("c"), false)
	if x := c.next("welcome")["x"].(map[string]any); x["spotlight"] != b.out.Peer.ID {
		t.Fatalf("welcome: %v", x)
	}
	r.Receive(b.out.Peer, &In{T: "leave"})
	if m := c.next("spotlight"); m["id"] != nil {
		t.Fatalf("still in the spotlight: %v", m)
	}
}
