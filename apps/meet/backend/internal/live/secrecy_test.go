package live

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func pageKey(b byte) string {
	k := make([]byte, publicKeyBytes)
	k[0], k[1] = 4, b
	return base64.StdEncoding.EncodeToString(k)
}

func secretRoom(t *testing.T) *Room {
	t.Helper()
	return NewRoom(Config{ID: "r", Policy: all, Host: HostPolicy{MinCores: 2, MinUplinkKbps: 1000, StreamKbps: 500},
		Media: &fakeMedia{}, Relay: fakeRelay{}, Grace: 2 * time.Second, StartWithoutHost: true, Now: time.Now, E2EE: true,
		MayRecord: func(Identity) bool { return true }})
}

func refusedWith(t *testing.T, m *member, id, reason string) {
	t.Helper()
	if v := m.next("refused"); v["id"] != id || v["reason"] != reason {
		t.Fatalf("got %v, want %s refused with %s", v, id, reason)
	}
}

func TestEncryptedMeetingNeedsAKey(t *testing.T) {
	r := secretRoom(t)
	for name, c := range map[string]Caps{
		"no support":       {Key: pageKey(1)},
		"no key":           {E2EE: true},
		"not base64":       {E2EE: true, Key: "%%%"},
		"wrong length":     {E2EE: true, Key: base64.StdEncoding.EncodeToString([]byte{4, 1, 2})},
		"compressed point": {E2EE: true, Key: base64.StdEncoding.EncodeToString(append([]byte{2}, make([]byte, publicKeyBytes-1)...))},
	} {
		if o, _ := r.Join(context.Background(), Identity{Name: "x", Role: RoleMember, User: "x"}, c, "", false); o.Refused != "no_e2ee" {
			t.Errorf("%s: got %q, want no_e2ee", name, o.Refused)
		}
	}
}

func TestEncryptedMeetingPassesOnlySealedThings(t *testing.T) {
	r := secretRoom(t)
	h, ok := r.Join(context.Background(), Identity{Name: "h", Role: RoleHost, User: "h"}, Caps{E2EE: true, Key: pageKey(1)}, "", false)
	if !ok {
		t.Fatal("host refused")
	}
	host := &member{t: t, out: h}
	host.next("welcome")
	b := join(t, r, "b", Caps{E2EE: true, Key: pageKey(2)})
	w := b.next("welcome")
	if k := w["peers"].([]any)[0].(map[string]any)["key"]; k != pageKey(1) {
		t.Fatalf("the host's public key was not passed on: %v", k)
	}

	// The key can't be swapped during the visit.
	r.Receive(b.out.Peer, &In{T: "caps", Caps: &Caps{E2EE: true, Key: pageKey(9)}})
	// A sealed key reaches the one person it is for, and nobody gets one from themselves or for a stranger.
	r.Receive(b.out.Peer, &In{T: "keys", Keys: map[string]json.RawMessage{
		h.Peer.ID: json.RawMessage(`"for the host"`), b.out.Peer.ID: json.RawMessage(`"me"`), "nobody": json.RawMessage(`"x"`)}})
	if v := host.next("key"); v["from"] != b.out.Peer.ID || v["data"] != "for the host" {
		t.Fatalf("sealed key: %v", v)
	}

	// Chat in clear is refused, even from the host; sealed chat passes and is not kept.
	r.Receive(h.Peer, &In{T: "chat", Text: "in clear"})
	refusedWith(t, host, "chat", "invalid")
	r.Receive(h.Peer, &In{T: "chat", Sealed: json.RawMessage(`"` + strings.Repeat("x", sealedMax) + `"`)})
	refusedWith(t, host, "chat", "invalid")
	r.Receive(h.Peer, &In{T: "chat", Sealed: json.RawMessage(`{"d":"abc"}`)})
	c := b.next("chat")["x"].(map[string]any)
	if c["text"] != "" || c["sealed"].(map[string]any)["d"] != "abc" {
		t.Fatalf("sealed chat: %v", c)
	}
	r.Receive(h.Peer, &In{T: "poll_new", Poll: &PollDraft{Question: "q", Options: []string{"a", "b"}}})
	refusedWith(t, host, "poll_new", "e2ee")
	r.Receive(h.Peer, &In{T: "breakout_say", Text: "hello"})
	refusedWith(t, host, "breakout_say", "e2ee")
	on := true
	r.Receive(h.Peer, &In{T: "record", On: &on})
	refusedWith(t, host, "record", "e2ee")
	r.Receive(h.Peer, &In{T: "captions", On: &on})
	refusedWith(t, host, "captions", "e2ee")

	late := join(t, r, "c", Caps{E2EE: true, Key: pageKey(3)})
	lw := late.next("welcome")
	if n := len(lw["x"].(map[string]any)["chat"].([]any)); n != 0 {
		t.Fatalf("someone who came later was given %d messages", n)
	}
	for _, p := range lw["peers"].([]any) {
		if v := p.(map[string]any); v["name"] == "b" && v["key"] != pageKey(2) {
			t.Fatal("a page changed its key during the visit")
		}
	}
}

func TestResumingAnEncryptedMeetingNeedsTheSameKey(t *testing.T) {
	r := secretRoom(t)
	a := join(t, r, "a", Caps{E2EE: true, Key: pageKey(1)})
	resume, _ := a.next("welcome")["resume"].(string)
	if resume == "" {
		t.Fatal("no resume token")
	}
	o, ok := r.Join(context.Background(), Identity{Name: "a", Role: RoleMember, User: "a"}, Caps{E2EE: true, Key: pageKey(2)}, resume, false)
	if !ok || o.Peer.ID == a.out.Peer.ID {
		t.Fatal("another key took over a participant")
	}
}

func TestOrdinaryMeetingIgnoresKeys(t *testing.T) {
	r := newRoom(t, &fakeMedia{}, all)
	join(t, r, "a", Caps{E2EE: true, Key: pageKey(1)}).next("welcome")
	w := join(t, r, "b", Caps{}).next("welcome")
	if k := w["peers"].([]any)[0].(map[string]any)["key"]; k != nil {
		t.Fatalf("a key was passed on: %v", k)
	}
}
