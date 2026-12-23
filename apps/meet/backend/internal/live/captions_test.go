package live

import (
	"slices"
	"sync"
	"testing"
)

type fakeCaptioner struct {
	mu     sync.Mutex
	ready  bool
	speech []string // "from:lang:bytes"
	silent []string
}

func (f *fakeCaptioner) Speech(_ *Room, from, lang string, pcm []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.speech = append(f.speech, from+":"+lang+":"+string(pcm))
}

func (f *fakeCaptioner) Silent(_ *Room, from string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.silent = append(f.silent, from)
}

func (f *fakeCaptioner) Ready(string) bool { f.mu.Lock(); defer f.mu.Unlock(); return f.ready }

func (f *fakeCaptioner) seen() ([]string, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.speech), slices.Clone(f.silent)
}

func capsOf(v map[string]any) map[string]any { return v["x"].(map[string]any) }

func TestCaptions(t *testing.T) {
	f := &fakeCaptioner{ready: true}
	r, _ := room(t, Config{StartWithoutHost: true, Organizer: "h", Captioner: f, CaptionLangs: []string{"ar", "en"},
		MayCaption: func(who Identity) bool { return !who.Guest }})
	h, _ := enter(t, r, host("h"), false)
	if c := h.next("welcome")["x"].(map[string]any)["captions"].(map[string]any); c["offered"] != true || c["on"] != false || c["lang"] != "ar" {
		t.Fatalf("welcome: %v", c)
	}
	a, _ := enter(t, r, user("a"), false)
	a.next("welcome")
	g, _ := enter(t, r, guest("g"), false)
	if c := g.next("welcome")["x"].(map[string]any)["captions"].(map[string]any); c["offered"] != false {
		t.Fatalf("offered to a guest the policy leaves out: %v", c)
	}

	// Speech before anyone sees captions goes nowhere.
	r.Speech(h.out.Peer.ID, []byte("early"))
	r.Receive(g.out.Peer, &In{T: "captions", On: on(true)})
	if ref := g.next("refused"); ref["reason"] != "not_allowed" {
		t.Fatalf("guest: %v", ref)
	}
	// a turns captions on: everyone is told they are on, a sees them as theirs.
	r.Receive(a.out.Peer, &In{T: "captions", On: on(true)})
	if c := capsOf(h.until("captions", first)); c["on"] != true || c["mine"] != false {
		t.Fatalf("told the host: %v", c)
	}
	if c := capsOf(g.until("captions", first)); c["on"] != true {
		t.Fatalf("told the guest: %v", c)
	}
	if c := capsOf(a.until("captions", first)); c["mine"] != true {
		t.Fatalf("told a: %v", c)
	}
	r.Speech(h.out.Peer.ID, []byte("hello"))
	if s, _ := f.seen(); !slices.Equal(s, []string{h.out.Peer.ID + ":ar:hello"}) {
		t.Fatalf("speech: %v", s)
	}
	// Text goes to the people who see captions, not to the others.
	r.Do(func(r *Room) { r.Captioned(h.out.Peer.ID, 0, "مرحبا", true) })
	if c := a.next("caption"); c["from"] != h.out.Peer.ID || capsOf(c)["text"] != "مرحبا" || capsOf(c)["final"] != true {
		t.Fatalf("caption: %v", c)
	}
	h.none("caption")
	r.Do(func(r *Room) { r.CaptionsProblem("captions_behind") })
	if n := a.next("notice"); n["reason"] != "captions_behind" {
		t.Fatalf("notice: %v", n)
	}

	// Only a host changes the language spoken; streams start again in it.
	r.Receive(a.out.Peer, &In{T: "caption_lang", Value: "en"})
	if ref := a.next("refused"); ref["reason"] != "not_host" {
		t.Fatalf("a member changed the language: %v", ref)
	}
	r.Receive(h.out.Peer, &In{T: "caption_lang", Value: "fr"})
	if ref := h.next("refused"); ref["reason"] != "invalid" {
		t.Fatalf("a language the policy doesn't allow: %v", ref)
	}
	r.Receive(h.out.Peer, &In{T: "caption_lang", Value: "en"})
	if c := capsOf(a.until("captions", func(v map[string]any) bool { return capsOf(v)["lang"] == "en" })); c["on"] != true {
		t.Fatalf("language: %v", c)
	}
	r.Speech(h.out.Peer.ID, []byte("hi"))
	if s, _ := f.seen(); s[len(s)-1] != h.out.Peer.ID+":en:hi" {
		t.Fatalf("speech after the change: %v", s)
	}

	// a turns them off: nobody sees captions, speech stops going anywhere, every stream ends.
	r.Receive(a.out.Peer, &In{T: "captions", On: on(false)})
	if c := capsOf(h.until("captions", func(v map[string]any) bool { return capsOf(v)["on"] == false })); c["mine"] != false {
		t.Fatalf("off: %v", c)
	}
	before, _ := f.seen()
	r.Speech(h.out.Peer.ID, []byte("late"))
	if s, silent := f.seen(); len(s) != len(before) || !slices.Contains(silent, h.out.Peer.ID) {
		t.Fatalf("after off: %v %v", s, silent)
	}
}

// With end-to-end encryption the server must not hear anyone: captions are never offered or turned on.
func TestCaptionsNotWithE2EE(t *testing.T) {
	f := &fakeCaptioner{ready: true}
	r, _ := room(t, Config{StartWithoutHost: true, Organizer: "h", E2EE: true, Captioner: f, CaptionLangs: []string{"ar"}})
	h, _ := enter(t, r, host("h"), false)
	if c := h.next("welcome")["x"].(map[string]any)["captions"].(map[string]any); c["offered"] != false {
		t.Fatalf("offered with E2EE: %v", c)
	}
	r.Receive(h.out.Peer, &In{T: "captions", On: on(true)})
	if ref := h.next("refused"); ref["reason"] != "e2ee" {
		t.Fatalf("refused: %v", ref)
	}
	r.Speech(h.out.Peer.ID, []byte("x"))
	if s, _ := f.seen(); len(s) != 0 {
		t.Fatalf("speech passed on: %v", s)
	}
}

// When the service is not ready, captions are refused rather than shown as on with nothing coming.
func TestCaptionsServiceDown(t *testing.T) {
	f := &fakeCaptioner{}
	r, _ := room(t, Config{StartWithoutHost: true, Organizer: "h", Captioner: f, CaptionLangs: []string{"ar"}})
	h, _ := enter(t, r, host("h"), false)
	h.next("welcome")
	r.Receive(h.out.Peer, &In{T: "captions", On: on(true)})
	if ref := h.next("refused"); ref["reason"] != "captions_unavailable" {
		t.Fatalf("refused: %v", ref)
	}
	// The service is ready later: the people already in the meeting are told.
	f.mu.Lock()
	f.ready = true
	f.mu.Unlock()
	r.Do((*Room).CaptionsChanged)
	if x := capsOf(h.next("captions")); x["offered"] != true {
		t.Fatalf("captions: %v", x)
	}
}

// Someone who leaves no longer sees captions; when nobody does, they are off for everyone.
func TestCaptionsViewerLeaves(t *testing.T) {
	f := &fakeCaptioner{ready: true}
	r, _ := room(t, Config{StartWithoutHost: true, Organizer: "h", Captioner: f, CaptionLangs: []string{"ar"}})
	h, _ := enter(t, r, host("h"), false)
	h.next("welcome")
	a, _ := enter(t, r, user("a"), false)
	a.next("welcome")
	r.Receive(a.out.Peer, &In{T: "captions", On: on(true)})
	capsOf(h.until("captions", func(v map[string]any) bool { return capsOf(v)["on"] == true }))
	r.Receive(a.out.Peer, &In{T: "leave"})
	h.until("captions", func(v map[string]any) bool { return capsOf(v)["on"] == false })
}
