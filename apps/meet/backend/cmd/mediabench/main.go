// Command mediabench serves Meet's live rooms without sign-in, for the media test harness (tests/media). It runs the
// same room, mode, placement and relay code as Meet, with tickets anyone can ask for. It is a test tool: it is not
// built into any image and must never face a real network.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"riwaq/meet/internal/live"
	"riwaq/meet/internal/media"
)

func main() {
	listen := flag.String("listen", ":8086", "address")
	static := flag.String("static", "", "the test page's directory")
	lkURL := flag.String("livekit-url", "", "media server address for pages (ws://…); empty: no server mode")
	lkAPI := flag.String("livekit-api", "", "media server API (http://…)")
	lkMetrics := flag.String("livekit-metrics", "", "where the media server's own figures are read; empty: they are not")
	second := flag.String("second", "", "a second, independent media server with the same key: url,api,figures")
	key, secret := flag.String("key", "", "media server API key"), flag.String("secret", "", "media server API secret")
	turn := flag.String("turn", "", "relay addresses, comma separated (stun:…, turn:…)")
	turnSecret := flag.String("turn-secret", "", "relay shared secret")
	recordings := flag.String("recordings", "", "the recordings directory as Egress sees it; empty: no recording")
	flag.Parse()
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	place := media.NewPlacement()
	if *lkURL != "" {
		cfgs := []media.NodeConfig{{Server: media.Server{ID: "local", URL: *lkURL, API: *lkAPI, Key: *key, Secret: *secret}, Name: "local", Priority: 1, MaxPeople: 1000, State: media.Active, Metrics: *lkMetrics}}
		if p := strings.Split(*second, ","); len(p) == 3 {
			cfgs = append(cfgs, media.NodeConfig{Server: media.Server{ID: "second", URL: p[0], API: p[1], Key: *key, Secret: *secret}, Name: "second", Priority: 2, MaxPeople: 1000, State: media.Active, Metrics: p[2]})
		}
		place.Set(cfgs)
		place.Choose(media.Fixed, nil) // the first one while it can: a scenario knows where its meeting is
		place.Tell = func(h media.Happened) { log.Info("server", "id", h.Server, "what", h.Kind, "meetings", h.Meetings) }
	}
	b := &bench{rooms: map[string]*live.Room{}, place: place, log: log, recordings: *recordings, egress: map[string]string{}}
	place.Moved = func(rooms []string) {
		for _, name := range rooms {
			if r := b.get(strings.TrimPrefix(name, "bench-")); r != nil {
				r.Do(func(r *live.Room) { r.ServerLost() })
			}
		}
	}
	// As often as Meet does, so that what a scenario measures is what people get.
	go place.Watch(contextBackground(), 5*time.Second)
	go place.WatchUsage(contextBackground(), 5*time.Second)
	var servers []media.RelayServer
	if *turn != "" {
		servers = append(servers, media.RelayServer{URLs: strings.Split(*turn, ","), Secret: *turnSecret})
	}
	b.relays = &media.Relays{Servers: servers}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ticket", b.ticket)
	mux.HandleFunc("GET /live", b.live)
	mux.HandleFunc("/probe", live.Probe)
	mux.HandleFunc("GET /rooms/{room}", b.room)
	mux.HandleFunc("POST /rooms/{room}/needs", b.needs)
	mux.HandleFunc("POST /rooms/{room}/record", b.record)
	mux.HandleFunc("GET /rooms/{room}/record", b.recordState)
	mux.HandleFunc("GET /servers", b.servers)
	mux.HandleFunc("POST /servers/{id}/state", b.state)
	mux.HandleFunc("GET /relays/test", func(w http.ResponseWriter, r *http.Request) {
		out := []media.RelayResult{}
		for _, s := range servers {
			out = append(out, s.Test(r.Context())...)
		}
		writeJSON(w, out)
	})
	if *static != "" {
		mux.Handle("/", http.FileServer(http.Dir(*static)))
	}
	log.Info("mediabench", "listen", *listen, "server", *lkURL != "")
	if err := http.ListenAndServe(*listen, mux); err != nil {
		log.Error("stopped", "error", err)
		os.Exit(1)
	}
}

type bench struct {
	mu      sync.Mutex
	rooms   map[string]*live.Room
	place   *media.Placement
	relays  *media.Relays
	tickets live.Tickets
	log     *slog.Logger
	// recordings: Egress's directory; egress: room → its recording
	recordings string
	egress     map[string]string
}

func (b *bench) get(name string) *live.Room {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rooms[name]
}

func atoi(s string, d int) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return d
}

// ticket: GET /ticket?room=r&name=n[&mode=auto|direct|host|sfu&allowed=direct,host,sfu&directMax=2&hostMax=5&streamKbps=600]
func (b *bench) ticket(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	name := q.Get("room")
	if name == "" {
		http.Error(w, "room", 400)
		return
	}
	b.mu.Lock()
	room := b.rooms[name]
	if room == nil {
		var allowed []live.Mode
		for _, m := range strings.Split(q.Get("allowed"), ",") {
			if m != "" {
				allowed = append(allowed, live.Mode(m))
			}
		}
		if len(allowed) == 0 {
			allowed = []live.Mode{live.Direct, live.Hosted, live.Server}
		}
		cfg := live.Config{ID: "bench-" + name, Meeting: name, Chosen: q.Get("mode"),
			Policy: live.MediaPolicy{Allowed: allowed, Default: "auto", DirectMax: atoi(q.Get("directMax"), 2), HostMax: atoi(q.Get("hostMax"), 5)},
			Host:   live.HostPolicy{MinCores: atoi(q.Get("minCores"), 2), MinUplinkKbps: atoi(q.Get("minUplink"), 1000), StreamKbps: atoi(q.Get("streamKbps"), 600), OnBattery: true},
			Media:  b.place, Relay: b.relays, Grace: time.Duration(atoi(q.Get("grace"), 30)) * time.Second, Log: b.log,
			StartWithoutHost: true}
		cfg.Closed = func() {
			b.mu.Lock()
			delete(b.rooms, name)
			b.mu.Unlock()
		}
		room = live.NewRoom(cfg)
		b.rooms[name] = room
	}
	b.mu.Unlock()
	k := b.tickets.Issue(room, live.Identity{Name: q.Get("name"), User: "bench:" + q.Get("name"), Role: live.RoleMember}, false)
	scheme := "ws"
	if r.TLS != nil {
		scheme = "wss"
	}
	writeJSON(w, map[string]string{"url": scheme + "://" + r.Host + "/live?ticket=" + k})
}

func (b *bench) live(w http.ResponseWriter, r *http.Request) {
	t, ok := b.tickets.Use(r.URL.Query().Get("ticket"))
	if !ok {
		http.Error(w, "ticket", http.StatusForbidden)
		return
	}
	if err := live.Serve(w, r, t); err != nil {
		b.log.Warn("live", "error", err)
	}
}

// room: the room's mode and every participant's last report, for the harness to record.
func (b *bench) room(w http.ResponseWriter, r *http.Request) {
	room := b.get(r.PathValue("room"))
	if room == nil {
		http.Error(w, "no room", 404)
		return
	}
	type peer struct {
		ID     string       `json:"id"`
		Name   string       `json:"name"`
		Report *live.Report `json:"report,omitempty"`
	}
	var out struct {
		Mode  live.ModeView `json:"mode"`
		Peers []peer        `json:"peers"`
	}
	room.Do(func(r *live.Room) {
		out.Mode = r.Mode()
		out.Mode.Token = ""
		for _, p := range r.Peers() {
			out.Peers = append(out.Peers, peer{p.ID, p.Who.Name, p.Report()})
		}
	})
	writeJSON(w, out)
}

// needs: POST /rooms/r/needs?recording=1 — what the meeting uses, to test moves to the server.
func (b *bench) needs(w http.ResponseWriter, r *http.Request) {
	room := b.get(r.PathValue("room"))
	if room == nil {
		http.Error(w, "no room", 404)
		return
	}
	q := r.URL.Query()
	var d live.Decision
	room.Do(func(r *live.Room) {
		d = r.SetNeeds(live.Needs{Recording: q.Get("recording") == "1", Supervision: q.Get("supervision") == "1"})
	})
	writeJSON(w, d)
}

// record: POST /rooms/r/record?on=1|0 — records the room with Egress, as Meet does: the meeting moves to the media
// server first, then Egress records it into <recordings>/<room>.mp4.
func (b *bench) record(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("room")
	room := b.get(name)
	if room == nil || b.recordings == "" {
		http.Error(w, "no room or no recording", 404)
		return
	}
	ctx := r.Context()
	if r.URL.Query().Get("on") != "1" {
		b.mu.Lock()
		id := b.egress[name]
		b.mu.Unlock()
		srv, ok := b.place.Server(room.ID())
		if !ok || id == "" {
			http.Error(w, "not recording", http.StatusConflict)
			return
		}
		info, err := srv.StopRecording(ctx, id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, info)
		return
	}
	room.Do(func(r *live.Room) { r.SetNeeds(live.Needs{Recording: true}) })
	var srv *media.Server
	for i := 0; i < 30; i++ {
		var mode live.ModeView
		room.Do(func(r *live.Room) { mode = r.Mode() })
		if s, ok := b.place.Server(room.ID()); ok && mode.Mode == live.Server {
			srv = s
			break
		}
		time.Sleep(time.Second)
	}
	if srv == nil {
		http.Error(w, "the meeting did not move to the server", http.StatusGatewayTimeout)
		return
	}
	// As Meet does: the people are still connecting to the server, so Egress is asked again for a while.
	var info media.EgressInfo
	var err error
	for i := 0; i < 20; i++ {
		if info, err = srv.Record(ctx, room.ID(), b.recordings+"/"+name+".mp4"); err == nil {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	b.mu.Lock()
	b.egress[name] = info.ID
	b.mu.Unlock()
	writeJSON(w, info)
}

// recordState: GET /rooms/r/record — Egress's state of the room's recording.
func (b *bench) recordState(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("room")
	b.mu.Lock()
	id := b.egress[name]
	b.mu.Unlock()
	srv, _, ok := b.place.ServerByID("local")
	if !ok || id == "" {
		http.Error(w, "not recorded", 404)
		return
	}
	info, found, err := srv.Recording(r.Context(), id)
	if err != nil || !found {
		http.Error(w, fmt.Sprint("not found ", err), 404)
		return
	}
	writeJSON(w, info)
}

// servers: every media server as Meet sees it.
func (b *bench) servers(w http.ResponseWriter, _ *http.Request) {
	type server struct {
		ID     string       `json:"id"`
		State  string       `json:"state"`
		Health media.Health `json:"health"`
		Rooms  []string     `json:"rooms"`
	}
	out := []server{}
	for _, s := range b.place.Snapshot() {
		out = append(out, server{s.Config.ID, s.Config.State, s.Health, s.Rooms})
	}
	writeJSON(w, out)
}

// state: POST /servers/second/state?to=draining — what an administrator sets.
func (b *bench) state(w http.ResponseWriter, r *http.Request) {
	var cfgs []media.NodeConfig
	for _, s := range b.place.Snapshot() {
		if s.Config.ID == r.PathValue("id") {
			s.Config.State = r.URL.Query().Get("to")
		}
		cfgs = append(cfgs, s.Config)
	}
	b.place.Set(cfgs)
	b.servers(w, r)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func contextBackground() context.Context { return context.Background() }
