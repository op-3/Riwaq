package live

import (
	"context"
	"slices"
	"testing"
	"time"
)

func supervisor() Identity { return Identity{User: "sup", Name: "Huda", Role: RoleWatcher} }

func watchRoom(r *Room, d time.Duration) (why string) {
	r.Do(func(r *Room) { why = r.Watch("sup", "Huda", "Salim", d) })
	return
}

// Everyone is told who watches before the watcher can connect, people who come later too, and when it is over.
func TestWatchingIsDisclosed(t *testing.T) {
	r, ev := room(t, Config{})
	a, _ := enter(t, r, host("a"), false)
	a.next("welcome")
	if o, ok := r.Join(context.Background(), supervisor(), Caps{}, "", false); ok || o.Refused != "not_allowed" {
		t.Fatalf("a watcher nobody allowed: %+v", o)
	}
	if why := watchRoom(r, time.Hour); why != "" {
		t.Fatal(why)
	}
	a.next("watched")
	// The wrong person doesn't get in with somebody else's approval.
	if _, ok := r.Join(context.Background(), Identity{User: "other", Name: "x", Role: RoleWatcher}, Caps{}, "", false); ok {
		t.Fatal("someone else watches")
	}
	w, why := enter(t, r, supervisor(), false)
	if why != "" {
		t.Fatal(why)
	}
	w.next("welcome")
	b, _ := enter(t, r, Identity{User: "b", Name: "b", Role: RoleMember}, false)
	b.next("welcome")
	r.Do(func(r *Room) {
		if s := r.state(r.peers[b.out.Peer.ID]); s.Watched == nil || s.Watched.Name != "Huda" || s.Watched.Approver != "Salim" {
			t.Errorf("someone who came later isn't told: %+v", s.Watched)
		}
		if len(r.peers) != 2 {
			t.Errorf("the watcher counts as a participant: %d", len(r.peers))
		}
		if r.mode.Mode != Server {
			t.Errorf("mode %s", r.mode.Mode)
		}
	})
	// A watcher's page can't act in the meeting.
	on := true
	r.Receive(w.out.Peer, &In{T: "hand", On: &on})
	r.Receive(w.out.Peer, &In{T: "chat", Text: "hello"})
	r.Receive(w.out.Peer, &In{T: "end"})
	r.Do(func(r *Room) {
		if r.ended || len(r.chat) != 0 {
			t.Error("a watcher acted in the meeting")
		}
	})
	r.Receive(w.out.Peer, &In{T: "leave"})
	a.next("watched")
	r.Do(func(r *Room) {
		if r.Watched() != nil || r.needs.Supervision {
			t.Error("still watched")
		}
	})
	if !ev.has("watch_started:Huda") || !ev.has("watch_ended:Huda") {
		t.Errorf("not noted: %v", ev.noted)
	}
	if got := ev.snapshot().joined; slices.Contains(got, "Huda") {
		t.Errorf("attendance lists the watcher: %v", got)
	}
}

func TestWatchingHasLimits(t *testing.T) {
	r, _ := room(t, Config{E2EE: true})
	enter(t, r, host("a"), false)
	if why := watchRoom(r, time.Hour); why != "e2ee" {
		t.Errorf("an encrypted meeting: %q", why)
	}
	r, _ = room(t, Config{Chosen: "direct"})
	enter(t, r, host("a"), false)
	if why := watchRoom(r, time.Hour); why != "server_unavailable" {
		t.Errorf("a meeting that is always direct: %q", why)
	}
	r.Do(func(r *Room) {
		if r.mode.Mode != Direct || r.mode.Epoch != 1 {
			t.Errorf("refusing changed the meeting: %+v", r.mode)
		}
	})
	r, _ = room(t, Config{})
	enter(t, r, host("a"), false)
	if why := watchRoom(r, 1500*time.Millisecond); why != "" {
		t.Fatal(why)
	}
	if why := watchRoom(r, time.Hour); why != "already_watched" {
		t.Errorf("twice: %q", why)
	}
	w, _ := enter(t, r, supervisor(), false)
	select {
	case why := <-w.out.Kick:
		if why != "time" {
			t.Errorf("ended with %q", why)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("watched past the time allowed")
	}
}

func TestMeter(t *testing.T) {
	m, at := &Meter{}, time.Now()
	say := func(after time.Duration, s Report) { at = at.Add(after); m.add(&s, at) }
	say(0, Report{Quality: "good"})
	say(2*time.Second, Report{Quality: "good", RTTms: 20})
	say(2*time.Second, Report{Quality: "poor", Cause: "local", RTTms: 200, LossPct: 10, Relayed: true})
	say(2*time.Second, Report{Quality: "fair", Cause: "<script>", RTTms: 50})
	say(time.Minute, Report{Quality: "poor", Cause: "local"}) // away meanwhile: not measured
	if m.Good != 2*time.Second || m.Poor != 2*time.Second || m.Fair != 2*time.Second || m.Relayed != 2*time.Second {
		t.Errorf("%+v", m)
	}
	if len(m.Causes) != 1 || m.Causes["local"] != 2*time.Second {
		t.Errorf("causes %v", m.Causes)
	}
	if rtt, loss, ok := m.Averages(); !ok || rtt != 90 || loss < 3.3 || loss > 3.4 {
		t.Errorf("averages %v %v %v", rtt, loss, ok)
	}
	if _, _, ok := (&Meter{}).Averages(); ok {
		t.Error("nothing measured has averages")
	}
}
