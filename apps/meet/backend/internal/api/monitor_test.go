package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"riwaq/common/seal"
	"riwaq/meet/internal/db"
	"riwaq/meet/internal/media"
	"riwaq/meet/internal/meetings"
)

// private is Admin's side of Meet's private listener.
type private struct {
	w    *world
	url  string
	load int
}

func (w *world) private() *private {
	box, err := seal.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("k"), 32)))
	if err != nil {
		w.t.Fatal(err)
	}
	p := &private{w: w}
	reload := func(ctx context.Context) error {
		p.load++
		how, groups, err := meetings.Balancing(ctx, db.New(w.pool))
		if err == nil {
			w.place.Choose(how, groups)
		}
		if set, err := meetings.Builtin(ctx, db.New(w.pool)); err == nil {
			for _, s := range w.place.Snapshot() {
				if s.Config.ID == meetings.BuiltinID {
					w.place.Set([]media.NodeConfig{set.Apply(s.Config)})
				}
			}
		}
		return err
	}
	ts := httptest.NewServer(Internal(w.svc, w.place, &media.LiveRelays{}, box, secret, reload))
	w.t.Cleanup(ts.Close)
	p.url = ts.URL
	return p
}

func (p *private) send(method, path string, v any) answer {
	p.w.t.Helper()
	var body io.Reader
	if v != nil {
		b, _ := json.Marshal(v)
		body = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, p.url+"/internal/v1"+path, body)
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("X-Riwaq-Actor", salma)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		p.w.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return answer{res.StatusCode, b}
}

// withServer gives the world a media server that answers.
func withServer(t *testing.T) func(*meetings.Rooms, *media.Placement) {
	lk := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"rooms":[]}`)) }))
	t.Cleanup(lk.Close)
	return func(_ *meetings.Rooms, p *media.Placement) {
		p.Set([]media.NodeConfig{{Server: media.Server{ID: "builtin", URL: "wss://media.test", API: lk.URL, Key: "k", Secret: secret},
			Name: "Built-in", Priority: 100, MaxPeople: 100, State: media.Active}})
		ctx, stop := context.WithCancel(context.Background())
		t.Cleanup(stop)
		go p.Watch(ctx, 100*time.Millisecond)
		for range 100 {
			if p.Available() {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("the media server never came up")
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 100 {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("never happened: %s", what)
}

// The media server installed with Meet is limited, drained and put to work again like any other; its address and key
// are the installation's.
func TestBuiltinServer(t *testing.T) {
	w := start(t, withServer(t))
	p := w.private()
	get := func() media.NodeConfig { return w.place.Snapshot()[0].Config }
	if a := p.send("POST", "/groups", map[string]any{"name": "Muscat"}); a.status != 204 {
		t.Fatalf("group: %d %s", a.status, a.body)
	}
	if a := p.send("PUT", "/servers/builtin", map[string]any{"name": "x", "url": "wss://elsewhere.test", "group": "Muscat", "priority": 5, "maxPeople": 40}); a.status != 200 {
		t.Fatalf("change: %d %s", a.status, a.body)
	}
	if c := get(); c.MaxPeople != 40 || c.Priority != 5 || c.Group != "Muscat" || c.URL != "wss://media.test" || c.Name != "Built-in" {
		t.Fatalf("after the change: %+v", c)
	}
	if a := p.send("PUT", "/servers/builtin", map[string]any{"maxPeople": 0}); a.status != 422 {
		t.Fatalf("no limit: %d", a.status)
	}
	if a := p.send("PUT", "/servers/builtin/state", map[string]any{"state": "draining"}); a.status != 204 || get().State != media.Draining || get().MaxPeople != 40 {
		t.Fatalf("drain: %d %+v", a.status, get())
	}
	if w.place.Available() {
		t.Fatal("a drained server takes new meetings")
	}
	if a := p.send("PUT", "/servers/builtin/state", map[string]any{"state": "active"}); a.status != 204 || get().State != media.Active {
		t.Fatalf("activate: %d", a.status)
	}
	if a := p.send("POST", "/servers/builtin/test", nil); a.status != 200 || !strings.Contains(string(a.body), `"ok":true`) {
		t.Fatalf("test: %d %s", a.status, a.body)
	}
	if a := p.send("DELETE", "/servers/builtin", nil); a.status != 404 {
		t.Fatalf("remove: %d", a.status)
	}
	groups, err := db.New(w.pool).ListGroups(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if a := p.send("DELETE", "/groups/"+groups[0].ID.String(), nil); a.status != 204 || get().Group != "" {
		t.Fatalf("after its group is gone: %d %+v", a.status, get())
	}
}

// A supervisor watches: the meeting is told, attendance doesn't list them, the audit log does, and the report shows
// what really happened.
func TestSupervisedMeeting(t *testing.T) {
	w := start(t, withServer(t))
	p := w.private()
	id, code := w.meeting(t, noura, nil)
	n := w.join(noura, code)
	n.next("welcome")

	watch := map[string]any{"user": salma, "name": "Salma", "approver": "Omar", "seconds": 60}
	if a := p.send("POST", "/live/"+id+"/watch", map[string]any{"user": salma, "name": "Salma", "approver": " ", "seconds": 60}); a.status != 422 {
		t.Fatalf("without an approver's name: %d %s", a.status, a.body)
	}
	a := p.send("POST", "/live/"+id+"/watch", watch)
	if a.status != 200 {
		t.Fatalf("watch: %d %s", a.status, a.body)
	}
	said := n.next("watched")["x"].(map[string]any)
	if said["name"] != "Salma" || said["approver"] != "Omar" {
		t.Fatalf("the meeting was told %v", said)
	}
	u, _ := url.Parse(a.json()["url"].(string))
	if !strings.HasSuffix(u.Path, "/watch") || u.RawQuery != "" || u.Fragment == "" {
		t.Fatalf("the ticket must be in the fragment only: %s", u)
	}
	sup, status := w.dial(t, u.Fragment, w.url)
	if sup == nil {
		t.Fatalf("the watcher was refused: %d", status)
	}
	sup.write(map[string]any{"t": "hello", "caps": map[string]any{}})
	hello := sup.next("welcome")
	if _, status := w.dial(t, u.Fragment, w.url); status == 101 {
		t.Fatal("the ticket worked twice")
	}
	x := hello["x"].(map[string]any)
	if x["watched"] == nil || len(x["chat"].([]any)) != 0 {
		t.Fatalf("the watcher's state: %v", x)
	}
	// A broken connection comes back with the code of the last welcome, and with nothing else.
	if a := w.send("", "POST", "/api/v1/watch/again", map[string]any{"resume": strings.Repeat("0", 32)}); a.status != 404 {
		t.Fatalf("a made-up code: %d", a.status)
	}
	if a := w.send("", "POST", "/api/v1/watch/again", map[string]any{"resume": hello["resume"]}); a.status != 200 {
		t.Fatalf("coming back: %d %s", a.status, a.body)
	}
	if d := p.send("GET", "/live/"+id, nil).json(); d["watched"] != true || d["people"].(float64) != 1 || d["organizer"] != "Noura" {
		t.Fatalf("details: %v", d)
	}
	if a := p.send("DELETE", "/live/"+id+"/watch/"+omar, nil); a.status != 404 {
		t.Fatalf("stopped for someone who doesn't watch: %d", a.status)
	}
	if a := p.send("DELETE", "/live/"+id+"/watch/"+salma, nil); a.status != 204 {
		t.Fatalf("stop: %d %s", a.status, a.body)
	}
	if why := sup.closed(); why != "stopped" {
		t.Fatalf("closed with %q", why)
	}
	if m := n.next("watched"); m["x"] != nil || m["from"] != "Salma" {
		t.Fatalf("the end was told as %v", m)
	}

	// Measured figures only: nothing before two reports, then what the page said.
	for range 3 {
		n.write(map[string]any{"t": "stats", "stats": map[string]any{"quality": "poor", "cause": "local", "rttMs": 100, "lossPct": 5}})
		time.Sleep(600 * time.Millisecond)
	}
	n.write(map[string]any{"t": "leave"})
	from, until := url.QueryEscape(time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)), url.QueryEscape(time.Now().Add(time.Minute).UTC().Format(time.RFC3339))
	var rep meetings.Report
	eventually(t, "the meeting's report", func() bool {
		a := p.send("GET", "/reports?from="+from+"&until="+until, nil)
		if a.status != 200 {
			t.Fatalf("report: %d %s", a.status, a.body)
		}
		rep = meetings.Report{}
		_ = json.Unmarshal(a.body, &rep)
		return rep.Meetings.Count == 1 && rep.Quality.PoorS > 0
	})
	if rep.Meetings.People != 1 || rep.Quality.GoodS != 0 || rep.Quality.Causes["local"] == 0 || rep.Quality.RTTms == nil || *rep.Quality.RTTms != 100 {
		t.Fatalf("report: %+v", rep)
	}
	var sup2, started, ended int
	if err := w.pool.QueryRow(w.ctx, `SELECT (SELECT count(*) FROM attendance WHERE user_id = $1),
		(SELECT count(*) FROM audit_outbox WHERE action = 'meet.watch_started' AND actor_id = $1),
		(SELECT count(*) FROM audit_outbox WHERE action = 'meet.watch_ended' AND data->>'reason' = 'stopped')`, salma).Scan(&sup2, &started, &ended); err != nil {
		t.Fatal(err)
	}
	if sup2 != 0 || started != 1 || ended != 1 {
		t.Fatalf("attendance %d, audited %d and %d", sup2, started, ended)
	}
	if a := p.send("GET", "/overview", nil); a.status != 200 || a.json()["meetingsToday"].(float64) != 1 {
		t.Fatalf("overview: %d %s", a.status, a.body)
	}
}

// Someone back from a breakout room is still in the same visit, which ends when they leave.
func TestAttendanceAfterBreakout(t *testing.T) {
	w := start(t)
	_, code := w.meeting(t, noura, nil)
	n := w.join(noura, code)
	n.next("welcome")
	o := w.join(omar, code)
	o.next("welcome")
	n.write(map[string]any{"t": "breakout_open", "breakout": map[string]any{"rooms": []map[string]any{{"name": "A"}}, "choose": true, "canReturn": true}})
	o.next("breakouts")
	b := w.joinAt(omar, code, "?breakout=1")
	b.next("welcome")
	o.write(map[string]any{"t": "move", "value": "1"})
	_ = o.closed()
	b.write(map[string]any{"t": "back"})
	back := w.join(omar, code)
	back.next("welcome")
	back.write(map[string]any{"t": "leave"})
	eventually(t, "the visit's end", func() bool {
		var all, open int
		if err := w.pool.QueryRow(w.ctx, `SELECT count(*), count(*) FILTER (WHERE left_at IS NULL) FROM attendance WHERE user_id = $1`, omar).Scan(&all, &open); err != nil {
			t.Fatal(err)
		}
		return all == 1 && open == 0
	})
}

func TestServerGroups(t *testing.T) {
	w := start(t, withServer(t))
	p := w.private()
	muscat := map[string]any{"name": "Muscat", "networks": []string{"10.10.1.7/16"}, "others": true}
	if a := p.send("POST", "/groups", muscat); a.status != 204 || p.load != 1 {
		t.Fatalf("create: %d %s, applied %d times", a.status, a.body, p.load)
	}
	if a := p.send("POST", "/groups", muscat); a.status != 422 {
		t.Fatalf("the same name twice: %d", a.status)
	}
	if a := p.send("POST", "/groups", map[string]any{"name": "Bad", "networks": []string{"10.10.1"}}); a.status != 422 {
		t.Fatalf("not a network: %d", a.status)
	}
	type view struct {
		How    string
		Groups []groupView
	}
	get := func() (v view) {
		_ = json.Unmarshal(p.send("GET", "/balancing", nil).body, &v)
		return
	}
	first := get()
	if first.How != "closest" || len(first.Groups) != 1 || first.Groups[0].Networks[0] != "10.10.0.0/16" {
		t.Fatalf("%+v", first)
	}
	if a := p.send("POST", "/groups", map[string]any{"name": "Salalah", "networks": []string{"10.40.0.0/16"}, "fallback": first.Groups[0].ID, "others": true}); a.status != 204 {
		t.Fatalf("second: %d %s", a.status, a.body)
	}
	others := 0
	for _, g := range get().Groups {
		if g.Others {
			others++
		}
	}
	if others != 1 {
		t.Fatalf("%d groups for everyone else", others)
	}
	srv := map[string]any{"name": "m1", "url": "wss://m1.test", "apiUrl": "http://m1:7880", "apiKey": "k", "apiSecret": secret, "group": "Muscat", "maxPeople": 50}
	if a := p.send("POST", "/servers", srv); a.status != 201 {
		t.Fatalf("server: %d %s", a.status, a.body)
	}
	if a := p.send("POST", "/servers", srv); a.status != 422 {
		t.Fatalf("a server's name twice: %d", a.status)
	}
	if a := p.send("DELETE", "/groups/"+first.Groups[0].ID.String(), nil); a.status != 204 {
		t.Fatalf("delete: %d %s", a.status, a.body)
	}
	list := string(p.send("GET", "/servers", nil).body)
	if strings.Contains(list, `"group":"Muscat"`) || strings.Contains(list, secret) {
		t.Fatalf("servers: %s", list)
	}
	if a := p.send("PUT", "/balancing", map[string]any{"how": "fixed"}); a.status != 204 || get().How != "fixed" {
		t.Fatalf("how: %d", a.status)
	}
}
