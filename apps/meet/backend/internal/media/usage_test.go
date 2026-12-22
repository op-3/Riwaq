package media

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

// A server's use is the difference between two readings; a restart or an unreadable page gives none.
func TestUsage(t *testing.T) {
	cpu, in, start, status := 10.0, 1000.0, 1.0, 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		fmt.Fprintf(w, "# HELP x y\nprocess_cpu_seconds_total %g\nprocess_resident_memory_bytes 5e+07\ngo_sched_gomaxprocs_threads 4\n"+
			"process_network_receive_bytes_total %g\nprocess_network_transmit_bytes_total 500\nprocess_start_time_seconds %g\nlivekit_room_total{a=\"b\"} 3\n", cpu, in, start)
	}))
	defer srv.Close()
	at := time.Now()
	read := func(after time.Duration) counters {
		c, err := readCounters(context.Background(), nil, srv.URL, at.Add(after))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	first := read(0)
	if u := first.since(counters{}); u != nil {
		t.Fatalf("one reading is not a measurement: %+v", u)
	}
	cpu, in = 20, 11000
	second := read(10 * time.Second)
	u := second.since(first)
	if u == nil || u.CPUPct != 25 || u.InBps != 8000 || u.OutBps != 0 || u.MemoryBytes != 50_000_000 {
		t.Fatalf("got %+v", u)
	}
	start, cpu = 2, 30
	if u := read(20 * time.Second).since(second); u != nil {
		t.Fatalf("a restart between readings: %+v", u)
	}
	p := NewPlacement()
	p.Set([]NodeConfig{{Server: Server{ID: "a"}, Metrics: srv.URL, State: Active}})
	p.measure(context.Background())
	cpu++
	time.Sleep(5 * time.Millisecond)
	p.measure(context.Background())
	if p.Snapshot()[0].Health.Usage == nil {
		t.Fatal("not measured")
	}
	status = 500
	p.measure(context.Background())
	if p.Snapshot()[0].Health.Usage != nil {
		t.Fatal("an old figure is shown as today's")
	}
}

func TestChoosingServers(t *testing.T) {
	p := NewPlacement()
	add := func(id, group string, priority, people int) NodeConfig {
		return NodeConfig{Server: Server{ID: id}, Group: group, Priority: priority, MaxPeople: 100, State: Active}
	}
	p.Set([]NodeConfig{add("m1", "Muscat", 5, 0), add("m2", "Muscat", 9, 0), add("s1", "Salalah", 1, 0), add("x", "", 7, 0)})
	load := func(id string, people int, up bool) { p.nodes[id].health = Health{Up: up, People: people} }
	load("m1", 40, true)
	load("m2", 20, true)
	load("s1", 30, true)
	load("x", 0, true)
	groups := []Group{{Name: "Muscat", Networks: []netip.Prefix{netip.MustParsePrefix("10.10.0.0/16")}, Fallback: "Salalah", Others: true},
		{Name: "Salalah", Networks: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("10.40.0.0/16")}, Fallback: "Muscat"}}
	want := func(how, near, id string) {
		t.Helper()
		p.Choose(how, groups)
		if n := p.pick(false, near); n == nil || n.cfg.ID != id {
			t.Fatalf("%s near %q: got %+v, want %s", how, near, n, id)
		}
	}
	want(Least, "Muscat", "x")
	want(Fixed, "Muscat", "s1")
	want(Closest, "Muscat", "m2") // the least busy of the group, not the least busy of all
	want(Closest, "Salalah", "s1")
	want(Closest, "", "x")
	load("m1", 99, true) // no room for a meeting's first two people
	load("m2", 0, false)
	want(Closest, "Muscat", "s1") // the fallback
	load("s1", 100, true)
	want(Closest, "Muscat", "x") // and then anything rather than nothing
	for addr, group := range map[string]string{"10.10.1.1": "Muscat", "10.40.0.9": "Salalah", "10.99.0.1": "Salalah", "8.8.8.8": "Muscat", "::ffff:10.40.0.9": "Salalah"} {
		if g := p.GroupOf(netip.MustParseAddr(addr), false); g != group {
			t.Errorf("%s: %q, want %q", addr, g, group)
		}
	}
	if g := p.GroupOf(netip.MustParseAddr("10.40.0.9"), true); g != "Muscat" {
		t.Errorf("a guest on an office network: %q", g)
	}
}
