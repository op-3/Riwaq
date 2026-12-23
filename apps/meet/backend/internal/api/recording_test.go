package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/meet/internal/media"
	"riwaq/meet/internal/meetings"
)

// fakeEgress is a media server with Egress beside it: a recording writes a file into the shared directory, and is
// complete once stopped.
type fakeEgress struct {
	dir     string
	mu      sync.Mutex
	started int
	stopped bool
	broken  bool // the server doesn't answer about recordings
	file    string
}

const recordedSize = 20<<20 + 12345 // three of Drive's 8 MiB parts

func (f *fakeEgress) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") == "" {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var in struct {
		Room  string `json:"room_name"`
		Files []struct {
			Type string `json:"file_type"`
			Path string `json:"filepath"`
		} `json:"file_outputs"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	info := func() map[string]any {
		status := "EGRESS_ACTIVE"
		if f.stopped {
			status = "EGRESS_COMPLETE"
		}
		return map[string]any{"egress_id": "EG_1", "room_name": in.Room, "status": status,
			"file_results": []map[string]any{{"filename": f.file, "size": "20983865", "duration": "61000000000"}}}
	}
	switch path.Base(r.URL.Path) {
	case "ListRooms":
		_, _ = w.Write([]byte(`{"rooms":[]}`))
	case "StartRoomCompositeEgress":
		f.started++
		f.stopped = false
		if len(in.Files) != 1 || in.Files[0].Type != "MP4" || !strings.HasPrefix(in.Files[0].Path, "/recordings/") {
			http.Error(w, `{"code":"invalid_argument"}`, 400)
			return
		}
		f.file = in.Files[0].Path
		data := make([]byte, recordedSize)
		for i := range data {
			data[i] = byte(i % 251)
		}
		_ = os.WriteFile(filepath.Join(f.dir, path.Base(f.file)), data, 0o600)
		m := info()
		m["status"] = "EGRESS_STARTING"
		_ = json.NewEncoder(w).Encode(m)
	case "StopEgress":
		f.stopped = true
		_ = json.NewEncoder(w).Encode(info())
	case "ListEgress":
		if f.broken {
			http.Error(w, `{"code":"unavailable"}`, http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{info()}})
	default:
		_, _ = w.Write([]byte(`{}`))
	}
}

// fakeDrive is Drive's private listener for Meet. refuse: Drive says the owner can't use it, once.
type fakeDrive struct {
	mu      sync.Mutex
	refuse  bool
	parts   map[int]int
	name    string
	folder  string
	owner   string
	viewers []string
	trashed bool
	item    uuid.UUID
}

func (d *fakeDrive) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer meet-secret" {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.owner = r.URL.Query().Get("owner")
	p := strings.TrimPrefix(r.URL.Path, "/internal/v1/meet")
	upload := "019a0000-0000-7000-8000-0000000000aa"
	switch {
	case r.Method == "POST" && p == "/uploads":
		if d.refuse {
			d.refuse = false
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"status":403,"code":"no_drive"}`))
			return
		}
		var in struct {
			Folder, Name string
			Size         int64
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		d.folder, d.name, d.parts = in.Folder, in.Name, map[int]int{}
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": upload, "partSize": 8 << 20, "parts": int((in.Size + 8<<20 - 1) / (8 << 20)), "received": []int{}})
	case r.Method == "PUT" && strings.HasPrefix(p, "/uploads/"+upload+"/parts/"):
		b, _ := io.ReadAll(r.Body)
		sum := sha256.Sum256(b)
		if r.Header.Get("X-Riwaq-Checksum") != base64.StdEncoding.EncodeToString(sum[:]) {
			http.Error(w, `{"code":"checksum"}`, http.StatusUnprocessableEntity)
			return
		}
		n, _ := strconv.Atoi(path.Base(p))
		d.parts[n] = len(b)
		w.WriteHeader(204)
	case r.Method == "POST" && p == "/uploads/"+upload+"/complete":
		total := 0
		for _, k := range d.parts {
			total += k
		}
		if total != recordedSize || len(d.parts) != 3 {
			http.Error(w, `{"code":"incomplete"}`, http.StatusConflict)
			return
		}
		d.item = uuid.New()
		_ = json.NewEncoder(w).Encode(map[string]any{"id": d.item})
	case r.Method == "POST" && strings.HasSuffix(p, "/access"):
		var in struct{ Viewers []string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		d.viewers = in.Viewers
		_, _ = w.Write([]byte(`{"link":null}`))
	case r.Method == "GET" && p == "/storage":
		_, _ = w.Write([]byte(`{"quota":1073741824,"used":73741824,"organizationFull":false}`))
	case r.Method == "GET" && strings.HasPrefix(p, "/items/"):
		_ = json.NewEncoder(w).Encode(map[string]any{"id": d.item, "trashed": d.trashed})
	case r.Method == "DELETE" && strings.HasPrefix(p, "/items/"):
		d.trashed = true
		_ = json.NewEncoder(w).Encode(map[string]any{})
	default:
		http.Error(w, `{"code":"not_found"}`, 404)
	}
}

// Recording, from the button to Drive: only a host may start it; the meeting moves to the media server; everyone is
// told; the finished file goes into the organizer's Drive, given to the meeting's people; a refusal from Drive keeps
// the file for another try; the list shows it to those the organization's rule allows; its owner deletes it.
func TestRecordingIntoDrive(t *testing.T) {
	dir := t.TempDir()
	eg := &fakeEgress{dir: dir}
	lk := httptest.NewServer(eg)
	t.Cleanup(lk.Close)
	drive := &fakeDrive{refuse: true}
	dv := httptest.NewServer(drive)
	t.Cleanup(dv.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	w := start(t, func(rooms *meetings.Rooms, place *media.Placement) {
		place.Set([]media.NodeConfig{{Server: media.Server{ID: "builtin", URL: "ws://media.test", API: lk.URL, Key: "k", Secret: "a-media-secret-of-at-least-32-chars"},
			Name: "builtin", MaxPeople: 50, State: media.Active, Records: true}})
		go place.Watch(ctx, 200*time.Millisecond)
		rooms.Recordings = &meetings.Recordings{Service: rooms.Service, Place: place, Drive: &meetings.Drive{URL: dv.URL, Secret: "meet-secret"},
			Dir: dir, EgressDir: "/recordings", GiveUp: 2 * time.Second}
		go rooms.Recordings.Run(ctx)
	})
	a := w.send(noura, "POST", "/api/v1/meetings", map[string]any{"kind": "instant", "title": "Design: sync/plan", "access": "invited", "waitingRoom": "off",
		"invite": []map[string]any{{"userId": omar}}, "settings": map[string]any{"share": "everyone", "chat": "everyone", "record": true}})
	if a.status != 201 {
		t.Fatalf("create: %d %s", a.status, a.body)
	}
	m := a.json()
	id, code := m["id"].(string), m["code"].(string)
	// The door offers recording: to hosts, under the organization's rules.
	door := w.send(noura, "GET", "/api/v1/join/"+code, nil).json()
	if rec, _ := door["recording"].(map[string]any); rec["hosts"] != true || rec["me"] != false || rec["access"] != "meeting" || rec["months"] != float64(12) {
		t.Fatalf("door's recording: %v", door["recording"])
	}
	if a := w.send(omar, "GET", "/api/v1/meetings/"+id+"/recording-space", nil); a.status != 404 {
		t.Fatalf("someone else saw the organizer's space: %d", a.status)
	}
	if sp := w.send(noura, "GET", "/api/v1/meetings/"+id+"/recording-space", nil).json(); sp["used"] != float64(73741824) || sp["hours"] != nil {
		t.Fatalf("space before any recording: %v", sp)
	}
	host := w.join(noura, code)
	host.next("welcome")
	guest := w.join(omar, code)
	guest.next("welcome")

	guest.write(map[string]any{"t": "record", "on": true})
	if r := guest.next("refused"); r["reason"] != "not_allowed" {
		t.Fatalf("a member started a recording: %v", r)
	}
	host.write(map[string]any{"t": "record", "on": true})
	state := func(c *conn, want string) map[string]any {
		t.Helper()
		for {
			msg := c.next("recording")
			if msg["x"].(map[string]any)["state"] == want {
				return msg
			}
		}
	}
	state(guest, "starting")
	state(guest, "recording") // Egress reports it active
	eg.mu.Lock()
	started := eg.started
	eg.mu.Unlock()
	if started != 1 {
		t.Fatalf("Egress asked %d times", started)
	}
	host.write(map[string]any{"t": "record", "on": false})
	if msg := state(guest, ""); msg["reason"] != "stopped" {
		t.Fatalf("stopped: %v", msg)
	}

	list := func(user string) []map[string]any {
		t.Helper()
		a := w.send(user, "GET", "/api/v1/recordings?meeting="+id, nil)
		if a.status != 200 {
			t.Fatalf("recordings for %s: %d %s", user, a.status, a.body)
		}
		var v struct{ Items []map[string]any }
		_ = json.Unmarshal(a.body, &v)
		return v.Items
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(30 * time.Second); !ok(); time.Sleep(250 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("waited for %s", what)
			}
		}
	}
	// Drive refuses once (the organizer can't use it): failed, with the file kept for another try.
	until("Drive's refusal", func() bool { l := list(noura); return len(l) == 1 && l[0]["state"] == "failed" })
	r := list(noura)[0]
	if r["reason"] != "no_drive" || r["retry"] != true || r["durationMs"] != float64(61000) || r["size"] != float64(recordedSize) {
		t.Fatalf("failed recording: %v", r)
	}
	rid := r["id"].(string)
	if a := w.send(omar, "POST", "/api/v1/recordings/"+rid+"/retry", nil); a.status != 404 {
		t.Fatalf("someone else retried it: %d", a.status)
	}
	if a := w.send(noura, "POST", "/api/v1/recordings/"+rid+"/retry", nil); a.status != 200 || a.json()["state"] != "processing" {
		t.Fatalf("retry: %d %s", a.status, a.body)
	}
	until("the recording in Drive", func() bool { l := list(noura); return len(l) == 1 && l[0]["state"] == "completed" })
	r = list(noura)[0]
	drive.mu.Lock()
	if drive.owner != noura || drive.folder != "Meet recordings" || !strings.HasPrefix(drive.name, "Design  sync plan ") && !strings.HasPrefix(drive.name, "Design sync plan ") ||
		!strings.HasSuffix(drive.name, ".mp4") || len(drive.viewers) != 2 || r["open"] != "/drive/?open="+drive.item.String() {
		t.Fatalf("in Drive: owner %s folder %q name %q viewers %v; open %v", drive.owner, drive.folder, drive.name, drive.viewers, r["open"])
	}
	drive.mu.Unlock()
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("the file stayed in Meet's directory: %v", entries)
	}
	// Now there is a measured rate: 20983865 bytes in 61 s, so the 10^9 bytes left hold about 0.81 hours.
	if sp := w.send(noura, "GET", "/api/v1/meetings/"+id+"/recording-space", nil).json(); sp["hours"] == nil || sp["hours"].(float64) < 0.80 || sp["hours"].(float64) > 0.82 {
		t.Fatalf("space after a recording: %v", sp)
	}
	// Who sees it: the meeting's people (the organization's rule by default), not others.
	if l := list(omar); len(l) != 1 || l[0]["mine"] != false {
		t.Fatalf("an invitee's list: %v", l)
	}
	if l := list(salma); len(l) != 0 {
		t.Fatalf("someone not in the meeting sees it: %v", l)
	}
	// Gone from Drive: unavailable, with nothing to open.
	drive.mu.Lock()
	drive.trashed = true
	drive.mu.Unlock()
	if l := list(noura); l[0]["state"] != "unavailable" || l[0]["open"] != nil {
		t.Fatalf("in Drive's trash: %v", l[0])
	}
	if a := w.send(omar, "DELETE", "/api/v1/recordings/"+rid, nil); a.status != 404 {
		t.Fatalf("an invitee deleted it: %d", a.status)
	}
	if a := w.send(noura, "DELETE", "/api/v1/recordings/"+rid, nil); a.status != 204 {
		t.Fatalf("delete: %d %s", a.status, a.body)
	}
	if l := list(noura); len(l) != 0 {
		t.Fatalf("deleted, still listed: %v", l)
	}
	// The media server stops answering about the next recording: after a while it is failed, and everyone is told why.
	eg.mu.Lock()
	eg.broken = true
	eg.mu.Unlock()
	host.write(map[string]any{"t": "record", "on": true})
	state(guest, "starting")
	if msg := state(guest, ""); msg["reason"] != "server_gone" {
		t.Fatalf("a server that stopped answering: %v", msg)
	}
	until("the failed part", func() bool {
		l := list(noura)
		return len(l) == 1 && l[0]["state"] == "failed" && l[0]["reason"] == "server_gone"
	})

	var audits int
	if err := w.pool.QueryRow(w.ctx, `SELECT count(*) FROM audit_outbox WHERE action IN ('meet.recording.started','meet.recording.stopped','meet.recording.failed','meet.recording.saved','meet.recording.deleted')`).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 7 { // the second recording: started, failed
		t.Fatalf("audit events: %d", audits)
	}
}
