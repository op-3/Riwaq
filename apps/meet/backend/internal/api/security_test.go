package api

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"riwaq/meet/internal/meetings"
	"riwaq/meet/internal/policy"
)

// syncBuffer collects log lines from many goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func (w *world) meeting(t *testing.T, by string, more map[string]any) (id, code string) {
	t.Helper()
	in := map[string]any{"kind": "instant", "title": "Quarterly numbers", "access": "invited", "waitingRoom": "off",
		"invite": []map[string]any{{"userId": omar}}, "settings": map[string]any{"share": "everyone", "chat": "everyone", "reactions": true}}
	for k, v := range more {
		in[k] = v
	}
	a := w.send(by, "POST", "/api/v1/meetings", in)
	if a.status != 201 {
		t.Fatalf("create: %d %s", a.status, a.body)
	}
	return a.json()["id"].(string), a.json()["code"].(string)
}

func (w *world) ticket(t *testing.T, user, session, code string) string {
	t.Helper()
	req, _ := http.NewRequest("POST", w.url+"/api/v1/join/"+code+"/ticket", nil)
	req.Header.Set("Origin", w.url)
	req.Header.Set("X-Riwaq-Request", "1")
	req.Header.Set("X-Test-User", user)
	req.Header.Set("X-Test-Session", session)
	res, err := w.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 {
		t.Fatalf("ticket: %d %s", res.StatusCode, b)
	}
	return answer{res.StatusCode, b}.json()["ticket"].(string)
}

// dial opens a live connection as a browser page at origin would.
func (w *world) dial(t *testing.T, ticket, origin string) (*conn, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(w.ctx, 10*time.Second)
	defer cancel()
	c, res, err := websocket.Dial(ctx, strings.Replace(w.url, "http", "ws", 1)+"/api/v1/live?ticket="+ticket,
		&websocket.DialOptions{HTTPHeader: http.Header{"Origin": {origin}}})
	if err != nil {
		if res == nil {
			t.Fatal(err)
		}
		return nil, res.StatusCode
	}
	t.Cleanup(func() { c.CloseNow() })
	return &conn{t, c}, 101
}

func (w *world) policy(t *testing.T, change func(*policy.Policy)) {
	t.Helper()
	p := policy.Default()
	change(&p)
	if err := w.svc.SaveSetting(w.ctx, nil, "policy", p); err != nil {
		t.Fatal(err)
	}
}

func TestSecurity(t *testing.T) {
	logs := &syncBuffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	w := start(t)
	id, code := w.meeting(t, noura, nil)
	hello := map[string]any{"t": "hello", "caps": map[string]any{}}
	var secrets []string // what must never be in a log or in the audit trail

	t.Run("a room is closed to who isn't invited, and says nothing about itself", func(t *testing.T) {
		for _, user := range []string{salma, outside, ""} {
			if a := w.send(user, "POST", "/api/v1/join/"+code+"/ticket", nil); a.status == 200 {
				t.Errorf("%q got a ticket", user)
			}
			a := w.send(user, "GET", "/api/v1/join/"+code, nil)
			for _, private := range []string{"Quarterly", "Noura", id} {
				if strings.Contains(string(a.body), private) {
					t.Errorf("the door told %q: %s", user, a.body)
				}
			}
			if a := w.send(user, "GET", "/api/v1/join/"+code+"/probe", nil); a.status != 404 {
				t.Errorf("%q used the connection check: %d", user, a.status)
			}
		}
		for _, path := range []string{"/api/v1/meetings/" + id, "/api/v1/meetings/" + id + "/recording-space"} {
			if a := w.send(salma, "GET", path, nil); a.status != 404 {
				t.Errorf("GET %s: %d", path, a.status)
			}
		}
		if a := w.send(salma, "DELETE", "/api/v1/meetings/"+id, nil); a.status != 404 {
			t.Errorf("DELETE: %d", a.status)
		}
	})

	t.Run("a ticket works once, for a minute, from Riwaq's own pages", func(t *testing.T) {
		k := w.ticket(t, noura, "s1", code)
		secrets = append(secrets, k)
		if c, status := w.dial(t, k, "https://evil.example"); c != nil {
			t.Fatal("another site's page opened a live connection")
		} else if status != 403 {
			t.Errorf("another site: %d", status)
		}
		if c, _ := w.dial(t, k, w.url); c != nil {
			t.Error("a ticket another site used up still works")
		}
		k = w.ticket(t, noura, "s1", code)
		secrets = append(secrets, k)
		first, _ := w.dial(t, k, w.url)
		first.write(hello)
		first.next("welcome")
		if _, status := w.dial(t, k, w.url); status != 401 {
			t.Errorf("used twice: %d", status)
		}
		late := w.ticket(t, noura, "s1", code)
		w.rooms.Tickets.Now = func() time.Time { return time.Now().Add(61 * time.Second) }
		_, status := w.dial(t, late, w.url)
		w.rooms.Tickets.Now = time.Now
		if status != 401 {
			t.Errorf("after a minute: %d", status)
		}
		for _, bad := range []string{"", "x", strings.Repeat("a", 5000)} {
			if _, status := w.dial(t, bad, w.url); status != 401 {
				t.Errorf("made-up ticket: %d", status)
			}
		}
		first.write(map[string]any{"t": "leave"})
	})

	t.Run("other sites can't act for someone", func(t *testing.T) {
		for name, set := range map[string]func(http.Header){
			"another origin": func(h http.Header) { h.Set("Origin", "https://evil.example"); h.Set("X-Riwaq-Request", "1") },
			"no origin":      func(h http.Header) { h.Set("X-Riwaq-Request", "1") },
			"a plain form":   func(h http.Header) { h.Set("Origin", w.url); h.Set("Content-Type", "text/plain") },
		} {
			for _, path := range []string{"/api/v1/meetings", "/api/v1/join/" + code + "/ticket", "/api/v1/join/" + code + "/guest"} {
				req, _ := http.NewRequest("POST", w.url+path, strings.NewReader(`{"kind":"instant","title":"x","name":"x"}`))
				req.Header.Set("X-Test-User", noura)
				set(req.Header)
				res, err := w.client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				res.Body.Close()
				if res.StatusCode != 403 {
					t.Errorf("%s, %s: %d", name, path, res.StatusCode)
				}
			}
		}
	})

	t.Run("a guest is held to one meeting", func(t *testing.T) {
		w.policy(t, func(p *policy.Policy) { p.GuestsWait = false })
		open := map[string]any{"access": "invited_and_guests", "waitingRoom": "off"}
		_, one := w.meeting(t, noura, open)
		_, two := w.meeting(t, noura, open)
		if a := w.send("", "POST", "/api/v1/join/"+one+"/guest", map[string]any{"name": "Visitor"}); a.status != 201 {
			t.Fatalf("guest: %d %s", a.status, a.body)
		}
		if d := w.send("", "GET", "/api/v1/join/"+one, nil).json(); d["as"] != "guest" {
			t.Fatalf("their meeting: %v", d)
		}
		if d := w.send("", "GET", "/api/v1/join/"+two, nil).json(); d["as"] != "signed_out" {
			t.Fatalf("another meeting: %v", d)
		}
		// The pass itself, moved to the other meeting's cookie.
		var pass string
		req, _ := http.NewRequest("GET", w.url+"/api/v1/join/"+one, nil)
		for _, c := range w.client.Jar.Cookies(req.URL) {
			if strings.HasPrefix(c.Name, "riwaq_meet_guest_") {
				pass = c.Value
			}
		}
		if pass == "" {
			t.Fatal("no pass")
		}
		secrets = append(secrets, pass)
		req, _ = http.NewRequest("POST", w.url+"/api/v1/join/"+two+"/ticket", nil)
		req.Header.Set("Origin", w.url)
		req.Header.Set("X-Riwaq-Request", "1")
		req.AddCookie(&http.Cookie{Name: guestCookie(two), Value: pass})
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 401 {
			t.Fatalf("a pass opened another meeting: %d", res.StatusCode)
		}
		for _, path := range []string{"/me", "/people", "/meetings", "/history", "/recordings", "/preferences"} {
			if a := w.send("", "GET", "/api/v1"+path, nil); a.status != 401 {
				t.Errorf("a guest read %s: %d", path, a.status)
			}
		}
		// What a guest is told about the people there: nothing but names.
		host := w.join(noura, one)
		host.next("welcome")
		k := w.ticket(t, "", "", one)
		g, _ := w.dial(t, k, w.url)
		g.write(hello)
		peer := g.next("welcome")["peers"].([]any)[0].(map[string]any)
		for f, v := range peer {
			if s, ok := v.(string); ok && (strings.Contains(s, noura) || strings.Contains(s, "@")) {
				t.Errorf("a guest was told %s: %v", f, v)
			}
		}
		w.client.Jar, _ = cookiejar.New(nil)
		host.write(map[string]any{"t": "end"})
	})

	t.Run("a participant can't act as a host, or as someone else", func(t *testing.T) {
		host, member := w.join(noura, code), w.join(omar, code)
		hid := host.next("welcome")["self"].(map[string]any)["id"]
		wel := member.next("welcome")
		mid := wel["self"].(map[string]any)["id"]
		for _, m := range []map[string]any{
			{"t": "remove", "id": hid}, {"t": "role", "id": mid, "value": "host"}, {"t": "role", "id": hid, "value": "member"}, {"t": "lock", "on": true}, {"t": "end"},
			{"t": "admit_all"}, {"t": "mute", "id": hid}, {"t": "record", "on": true}, {"t": "rules", "rules": map[string]any{"chat": "off"}},
			{"t": "poll_new", "poll": map[string]any{"question": "?", "options": []string{"a", "b"}}},
			{"t": "breakout_open", "breakout": map[string]any{"rooms": []any{map[string]any{}}}},
		} {
			member.write(m)
			if r := member.next("refused"); r["id"] != m["t"] && r["id"] != nil {
				t.Errorf("%v: %v", m["t"], r)
			}
		}
		// What they claim about themselves is not believed.
		member.write(map[string]any{"t": "chat", "text": "hi", "from": hid, "self": map[string]any{"role": "host"}})
		if c := host.next("chat")["x"].(map[string]any); c["from"] != mid || c["name"] != "Omar" {
			t.Fatalf("chat as someone else: %v", c)
		}
		// Broken, unknown and misdirected messages change nothing.
		for _, raw := range []string{"", "{", "null", "[]", `{"t":5}`, `{"t":"signal","to":"nobody","epoch":1,"data":{}}`, `{"t":"signal","to":"` + mid.(string) + `","epoch":-1}`,
			`{"t":"welcome"}`, `{"t":"caps","caps":null}`, `{"t":"media"}`, `{"t":"stats"}`, `{"t":"vote","pollId":9,"choices":[1,2,3]}`, `{"t":"react","value":"<script>"}`, `{"t":"keys","keys":{"x":1}}`} {
			if err := member.c.Write(w.ctx, websocket.MessageText, []byte(raw)); err != nil {
				t.Fatalf("%q: %v", raw, err)
			}
		}
		if err := member.c.Write(w.ctx, websocket.MessageBinary, []byte{1, 2, 3}); err != nil {
			t.Fatal(err)
		}
		member.write(map[string]any{"t": "chat", "text": "still here"})
		for {
			if c := host.next("chat")["x"].(map[string]any); c["text"] == "still here" {
				break
			}
		}
		if s, _ := w.rooms.Running(w.ctx), 0; len(s) != 1 || s[0].People != 2 {
			t.Fatalf("the meeting changed: %+v", s)
		}
		host.write(map[string]any{"t": "leave"})
		member.write(map[string]any{"t": "leave"})
	})

	t.Run("losing access ends it inside a meeting too", func(t *testing.T) {
		host := w.join(noura, code)
		host.next("welcome")
		dial := func(session string) *conn {
			c, _ := w.dial(t, w.ticket(t, omar, session, code), w.url)
			c.write(hello)
			c.next("welcome")
			return c
		}
		// Signed out: the pages of that session leave, and a ticket it had is gone; another session stays.
		one, two, unused := dial("s-one"), dial("s-two"), w.ticket(t, omar, "s-one", code)
		w.rooms.SessionsEnded([]string{"s-one"})
		if why := one.closed(); why != "signed_out" {
			t.Fatalf("the session that ended: %q", why)
		}
		if _, status := w.dial(t, unused, w.url); status != 401 {
			t.Errorf("its unused ticket: %d", status)
		}
		if err := w.rooms.CheckAccess(w.ctx); err != nil {
			t.Fatal(err)
		}
		two.write(map[string]any{"t": "chat", "text": "I stay"})
		two.next("chat")
		// Suspended: out of every meeting.
		w.feed.add("user", omar, `{"id":"`+omar+`","firstName":"Omar","email":"omar@org.example","status":"suspended","lang":"en"}`)
		if _, err := w.reader.Step(w.ctx); err != nil {
			t.Fatal(err)
		}
		if err := w.rooms.CheckAccess(w.ctx); err != nil {
			t.Fatal(err)
		}
		if why := two.closed(); why != "no_access" {
			t.Fatalf("suspended: %q", why)
		}
		if a := w.send(omar, "POST", "/api/v1/join/"+code+"/ticket", nil); a.status != 403 {
			t.Errorf("a suspended person's ticket: %d", a.status)
		}
		w.feed.add("user", omar, `{"id":"`+omar+`","firstName":"Omar","email":"omar@org.example","status":"active","lang":"en"}`)
		if _, err := w.reader.Step(w.ctx); err != nil {
			t.Fatal(err)
		}
		host.write(map[string]any{"t": "leave"})
	})

	t.Run("turning Meet off warns the meetings that run, then ends them", func(t *testing.T) {
		host := w.join(noura, code)
		host.next("welcome")
		state := func(s string) {
			t.Helper()
			w.feed.add("app", "meet", `{"id":"meet","state":"`+s+`","core":false,"url":"/meet/"}`)
			if _, err := w.reader.Step(w.ctx); err != nil {
				t.Fatal(err)
			}
			if err := w.rooms.CheckAccess(w.ctx); err != nil {
				t.Fatal(err)
			}
		}
		notice := func() float64 {
			t.Helper()
			for {
				if m := host.next("notice"); m["reason"] == "closing" {
					at, _ := m["x"].(float64)
					return at
				}
			}
		}
		state("maintenance")
		if left := time.Until(time.UnixMilli(int64(notice()))); left < 4*time.Minute || left > 5*time.Minute {
			t.Errorf("the notice says %s", left)
		}
		// Nobody comes in, and those inside go on.
		if a := w.send(omar, "POST", "/api/v1/join/"+code+"/ticket", nil); a.status != 403 && a.status != 503 {
			t.Errorf("a ticket while off: %d", a.status)
		}
		host.write(map[string]any{"t": "chat", "text": "still going"})
		host.next("chat")
		// On again: nothing happens to them.
		state("on")
		if at := notice(); at != 0 {
			t.Errorf("the notice was not taken back: %v", at)
		}
		state("off")
		notice()
		w.svc.Now = func() time.Time { return time.Now().Add(meetings.Notice + time.Second) }
		defer func() { w.svc.Now = nil }()
		if err := w.rooms.CheckAccess(w.ctx); err != nil {
			t.Fatal(err)
		}
		if why := host.closed(); why != "ended_by_admin" {
			t.Errorf("after the notice: %q", why)
		}
		w.svc.Now = nil
		state("on")
	})

	t.Run("the organization's encryption rule can't be avoided", func(t *testing.T) {
		create := func(user string, e2ee bool) answer {
			return w.send(user, "POST", "/api/v1/meetings", map[string]any{"kind": "instant", "title": "E", "access": "invited", "waitingRoom": "off", "e2ee": e2ee,
				"invite": []map[string]any{{"userId": omar}}, "settings": map[string]any{"record": true, "captions": true, "chat": "everyone", "share": "everyone"}})
		}
		w.policy(t, func(p *policy.Policy) { p.E2EE = "off" })
		if a := create(noura, true); a.status != 422 {
			t.Errorf("off, asked for: %d %s", a.status, a.body)
		}
		w.policy(t, func(p *policy.Policy) { p.E2EE = "required" })
		a := create(noura, false)
		m := a.json()
		if a.status != 201 || m["e2ee"] != true {
			t.Fatalf("required, not asked for: %d %s", a.status, a.body)
		}
		if set := m["settings"].(map[string]any); set["record"] == true || set["captions"] == true {
			t.Errorf("an encrypted meeting may be recorded or captioned: %v", set)
		}
		change := map[string]any{"title": "E", "access": "invited", "waitingRoom": "off", "e2ee": false, "version": m["version"], "settings": m["settings"]}
		if a := w.send(noura, "PATCH", "/api/v1/meetings/"+m["id"].(string), change); a.status == 200 && a.json()["e2ee"] != true {
			t.Errorf("turned off afterwards: %s", a.body)
		}
		// Joining it needs a page that encrypts.
		c, _ := w.dial(t, w.ticket(t, noura, "", m["code"].(string)), w.url)
		c.write(hello)
		if why := c.closed(); why != "no_e2ee" {
			t.Errorf("a page without encryption: %q", why)
		}
		// For a group: only its members' meetings.
		w.policy(t, func(p *policy.Policy) { p.E2EE = "available"; p.E2EEGroups = []string{team} })
		if m := create(noura, false).json(); m["e2ee"] != true {
			t.Errorf("a member of the group: %v", m)
		}
		// Not while people are in it: they hold keys, or don't.
		w.policy(t, func(*policy.Policy) {})
		m = create(noura, false).json()
		in := w.join(noura, m["code"].(string))
		in.next("welcome")
		change = map[string]any{"title": "E", "access": "invited", "waitingRoom": "off", "e2ee": true, "version": m["version"], "settings": m["settings"]}
		if a := w.send(noura, "PATCH", "/api/v1/meetings/"+m["id"].(string), change); a.status != 422 || !strings.Contains(string(a.body), `"e2ee":"live"`) {
			t.Errorf("changed while running: %d %s", a.status, a.body)
		}
		in.write(map[string]any{"t": "end"})
	})

	t.Run("the audit trail names who did it, and holds no secrets", func(t *testing.T) {
		var forged, missing int
		if err := w.pool.QueryRow(w.ctx, `SELECT count(*) FILTER (WHERE action LIKE '%meeting_created' AND actor_id::text <> $1),
			count(*) FILTER (WHERE action LIKE '%meeting_created' AND actor_id IS NULL) FROM audit_outbox`, noura).Scan(&forged, &missing); err != nil {
			t.Fatal(err)
		}
		if forged+missing != 0 {
			t.Errorf("created by someone else: %d, by nobody: %d", forged, missing)
		}
		var n int
		var trail string
		if err := w.pool.QueryRow(w.ctx, `SELECT count(*), coalesce(string_agg(action || ' ' || name || ' ' || data::text, E'\n'), '') FROM audit_outbox`).Scan(&n, &trail); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"meeting_created", "meeting_started", "guest_pass"} {
			if !strings.Contains(trail, want) {
				t.Errorf("no %s among %d events", want, n)
			}
		}
		if len(secrets) < 3 {
			t.Fatal("the earlier parts left nothing to look for")
		}
		for _, s := range append(secrets, secret) {
			if strings.Contains(trail, s) {
				t.Error("a secret is in the audit trail")
			}
			if strings.Contains(logs.String(), s) {
				t.Error("a secret is in the log")
			}
		}
		if !strings.Contains(logs.String(), "/api/v1/live") {
			t.Fatal("requests were not logged, so their absence of secrets proves nothing")
		}
	})
}
