package live

import (
	"fmt"
	"slices"
	"sync"
	"testing"
)

type fakeRecorder struct {
	mu     sync.Mutex
	starts []string
	stops  []string
}

func (f *fakeRecorder) Start(_ *Room, n Node, by Identity, part int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts = append(f.starts, fmt.Sprintf("%s:%s:%d", n.ID, by.Name, part))
}

func (f *fakeRecorder) Stop(_ *Room, why string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops = append(f.stops, why)
}

func (f *fakeRecorder) seen() ([]string, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.starts), slices.Clone(f.stops)
}

func recordingOf(v map[string]any) map[string]any { return v["x"].(map[string]any) }

func TestRecording(t *testing.T) {
	rec := &fakeRecorder{}
	r, _ := room(t, Config{StartWithoutHost: true, Organizer: "h", Recorder: rec, MayRecord: func(who Identity) bool { return who.Runs() }})
	media := r.cfg.Media.(*fakeMedia)
	h, _ := enter(t, r, host("h"), false)
	if st := h.next("welcome")["x"].(map[string]any)["recording"].(map[string]any); st["state"] != "" {
		t.Fatalf("recording before anyone started it: %v", st)
	}
	a, _ := enter(t, r, user("a"), false)
	a.next("welcome")
	yes, no := true, false

	r.Receive(a.out.Peer, &In{T: "record", On: &yes})
	if ref := a.next("refused"); ref["reason"] != "not_allowed" {
		t.Fatalf("a member started a recording: %v", ref)
	}
	// The host starts it: the meeting moves to the media server and everyone is told, before anything is recorded.
	r.Receive(h.out.Peer, &In{T: "record", On: &yes})
	if st := recordingOf(a.until("recording", first)); st["state"] != "starting" || st["by"] != "h" {
		t.Fatalf("told: %v", st)
	}
	r.Do(func(r *Room) {
		if r.Mode().Mode != Server {
			t.Errorf("mode while recording: %v", r.Mode())
		}
	})
	if s, _ := rec.seen(); !slices.Equal(s, []string{"n1:h:1"}) {
		t.Fatalf("starts: %v", s)
	}
	r.Do(func(r *Room) { r.Recorded(1, "recording", "") })
	if st := recordingOf(a.until("recording", first)); st["state"] != "recording" {
		t.Fatalf("running: %v", st)
	}
	// Someone coming in sees it from the start.
	b, _ := enter(t, r, user("b"), false)
	if st := b.next("welcome")["x"].(map[string]any)["recording"].(map[string]any); st["state"] != "recording" {
		t.Fatalf("a newcomer: %v", st)
	}

	// The server is lost: the meeting moves, and a second part is recorded there. The first part's end is news of
	// nothing.
	media.mu.Lock()
	media.node = "n2"
	media.mu.Unlock()
	r.Do(func(r *Room) { r.ServerLost() })
	r.Do(func(r *Room) { r.Recorded(1, "", "failed") })
	if s, _ := rec.seen(); !slices.Equal(s, []string{"n1:h:1", "n2:h:2"}) {
		t.Fatalf("after the move: %v", s)
	}
	r.Do(func(r *Room) {
		if r.Recording().State != "starting" {
			t.Errorf("after the move: %v", r.Recording())
		}
	})
	r.Do(func(r *Room) { r.Recorded(2, "recording", "") })

	// The host stops it.
	r.Receive(h.out.Peer, &In{T: "record", On: &no})
	if st := a.until("recording", func(v map[string]any) bool { return recordingOf(v)["state"] == "" }); st["reason"] != "stopped" {
		t.Fatalf("stopped: %v", st)
	}
	// A part that fails where the meeting is stops the recording, and everyone sees why.
	r.Receive(h.out.Peer, &In{T: "record", On: &yes})
	a.until("recording", func(v map[string]any) bool { return recordingOf(v)["state"] == "starting" })
	r.Do(func(r *Room) { r.Recorded(r.rec.part, "", "failed") })
	if st := a.until("recording", func(v map[string]any) bool { return recordingOf(v)["state"] == "" }); st["reason"] != "failed" {
		t.Fatalf("failed: %v", st)
	}
	// Ending the meeting ends its recording.
	r.Receive(h.out.Peer, &In{T: "record", On: &yes})
	a.until("recording", func(v map[string]any) bool { return recordingOf(v)["state"] == "starting" })
	r.Receive(h.out.Peer, &In{T: "end"})
	r.Do(func(*Room) {})
	if _, stops := rec.seen(); len(stops) != 3 || stops[0] != "stopped" || stops[2] != "ended_by_host" {
		t.Fatalf("stops: %v", stops)
	}
}

func TestNoRecordingWhereItCantBe(t *testing.T) {
	yes := true
	for name, cfg := range map[string]Config{
		"encrypted":   {E2EE: true, Recorder: &fakeRecorder{}},
		"no recorder": {},
		"breakout":    {Child: 1, Recorder: &fakeRecorder{}},
	} {
		cfg.StartWithoutHost, cfg.MayRecord = true, func(Identity) bool { return true }
		r, _ := room(t, cfg)
		h, _ := enter(t, r, host("h"), false)
		h.next("welcome")
		r.Receive(h.out.Peer, &In{T: "record", On: &yes})
		want := map[string]string{"encrypted": "e2ee", "no recorder": "recording_unavailable", "breakout": "recording_unavailable"}[name]
		if ref := h.next("refused"); ref["reason"] != want {
			t.Errorf("%s: %v", name, ref)
		}
	}
	// No server to move to: refused, and the meeting stays as it was.
	r, _ := room(t, Config{StartWithoutHost: true, Recorder: &fakeRecorder{}, MayRecord: func(Identity) bool { return true }})
	r.cfg.Media.(*fakeMedia).up = false
	h, _ := enter(t, r, host("h"), false)
	h.next("welcome")
	r.Receive(h.out.Peer, &In{T: "record", On: &yes})
	if ref := h.next("refused"); ref["reason"] != "server_unavailable" {
		t.Fatalf("no server: %v", ref)
	}
}
