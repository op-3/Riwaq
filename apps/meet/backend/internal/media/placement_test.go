package media

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeLiveKit answers ListRooms while it is up, and hangs (as a stopped server's address does) while it is not.
type fakeLiveKit struct {
	up atomic.Bool
}

func (f *fakeLiveKit) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/twirp/livekit.RoomService/ListRooms" || r.Header.Get("Authorization") == "" {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	if !f.up.Load() {
		// Longer than a check waits, but bounded: the test server's Close waits for its handlers.
		select {
		case <-r.Context().Done():
		case <-time.After(checkWithin + time.Second):
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"rooms":[{"name":"m1","num_participants":3}]}`))
}

func TestPlacement(t *testing.T) {
	a, b := &fakeLiveKit{}, &fakeLiveKit{}
	a.up.Store(true)
	b.up.Store(true)
	sa, sb := httptest.NewServer(a), httptest.NewServer(b)
	defer sa.Close()
	defer sb.Close()
	var mu sync.Mutex
	var moved []string
	p := NewPlacement()
	p.Moved = func(rooms []string) { mu.Lock(); moved = append(moved, rooms...); mu.Unlock() }
	p.Set([]NodeConfig{
		{Server: Server{ID: "a", URL: "wss://a", API: sa.URL, Key: key, Secret: secret}, Name: "A", Priority: 1, MaxPeople: 50, State: Active},
		{Server: Server{ID: "b", URL: "wss://b", API: sb.URL, Key: key, Secret: secret}, Name: "B", Priority: 2, MaxPeople: 50, State: Active},
		{Server: Server{ID: "c", URL: "wss://c", API: sb.URL, Key: key, Secret: secret}, Name: "C", Priority: 0, MaxPeople: 0, State: Active},
	})
	ctx := context.Background()
	if p.Available() {
		t.Fatal("servers never checked are not used")
	}
	p.check(ctx)
	n, ok := p.Assign("m1")
	if !ok || n.ID != "a" {
		t.Fatalf("the lowest priority with a measured capacity first (c has none): %+v %v", n, ok)
	}
	// A stopped server: noticed within two short checks, not the API's full timeout.
	a.up.Store(false)
	start := time.Now()
	p.check(ctx)
	if len(moved) != 0 {
		t.Fatal("one failed check does not move meetings")
	}
	p.check(ctx)
	if took := time.Since(start); took > 2*checkWithin+time.Second {
		t.Fatalf("two checks took %v", took)
	}
	mu.Lock()
	if len(moved) != 1 || moved[0] != "m1" {
		t.Fatalf("moved: %v", moved)
	}
	moved = nil
	mu.Unlock()
	if n, _ := p.Assign("m1"); n.ID != "b" {
		t.Fatalf("the meeting goes to the server that answers: %+v", n)
	}
	// People lose b: checked at once, and moved when it does not answer.
	b.up.Store(false)
	p.Suspect("m1")
	deadline := time.Now().Add(3*checkWithin + 2*time.Second)
	for {
		mu.Lock()
		done := len(moved) == 1
		mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a suspected server that does not answer was not taken out of use")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if p.Available() {
		t.Fatal("no server answers")
	}
	// A server that answers when suspected stays.
	a.up.Store(true)
	p.check(ctx)
	p.Assign("m2")
	moved = nil
	p.Suspect("m2")
	time.Sleep(checkWithin + 500*time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(moved) != 0 || !p.Available() {
		t.Fatalf("a server that answers was taken out: %v", moved)
	}
}

// A media server that crashed and is back lists the meetings it had, with their people, and can't end them.
func TestLeftoverRoomsDontUseCapacity(t *testing.T) {
	for _, own := range []bool{true, false} {
		f := &fakeLiveKit{}
		f.up.Store(true)
		srv := httptest.NewServer(f)
		defer srv.Close()
		p := NewPlacement()
		p.Set([]NodeConfig{{Server: Server{ID: "a", URL: "wss://a", API: srv.URL, Key: key, Secret: secret}, Name: "A", MaxPeople: 4, State: Active, Own: own}})
		people := func() int { return p.Snapshot()[0].Health.People }
		p.check(t.Context())
		if want := map[bool]int{true: 0, false: 3}[own]; people() != want {
			t.Errorf("own %v: a room Meet did not place counts %d people, want %d", own, people(), want)
		}
		p.mu.Lock()
		p.rooms["m1"] = "a"
		p.mu.Unlock()
		p.check(t.Context())
		if people() != 3 {
			t.Errorf("own %v: the meeting's people: %d", own, people())
		}
		p.mu.Lock()
		p.down(p.nodes["a"], time.Now(), context.DeadlineExceeded)
		p.mu.Unlock()
		p.check(t.Context())
		if people() != 0 || !p.Available() {
			t.Errorf("own %v: a meeting that was moved off still counts %d people", own, people())
		}
		// Placed here again, it counts again.
		if _, ok := p.Assign("m1"); !ok {
			t.Fatal("not placed")
		}
		p.check(t.Context())
		if people() != 3 {
			t.Errorf("own %v: a meeting that came back counts %d people", own, people())
		}
	}
}

func TestOriginsForPages(t *testing.T) {
	p := NewPlacement()
	at := func(id, url, state string) NodeConfig {
		return NodeConfig{Server: Server{ID: id, URL: url}, State: state}
	}
	p.Set([]NodeConfig{at("a", "wss://media.example:7443/rtc?x=1", Active), at("b", "ws://10.0.0.5:7880", Maintenance), at("c", "wss://off.example", Disabled),
		at("d", "wss://media.example:7443", Draining), at("e", "wss://bad;script-src *", Active), at("f", "javascript:1", Active)})
	want := []string{"http://10.0.0.5:7880", "https://media.example:7443", "ws://10.0.0.5:7880", "wss://media.example:7443"}
	if got := p.Origins(); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
