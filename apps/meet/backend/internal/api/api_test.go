package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/common/directory"
	"riwaq/common/pg"
	"riwaq/common/session"
	"riwaq/common/testkit"
	"riwaq/meet/internal/limit"
	"riwaq/meet/internal/live"
	"riwaq/meet/internal/media"
	"riwaq/meet/internal/meetings"
	"riwaq/meet/migrations"
)

const (
	noura   = "01900000-0000-7000-8000-000000000001" // organizes
	omar    = "01900000-0000-7000-8000-000000000002" // invited
	salma   = "01900000-0000-7000-8000-000000000003" // in the organization, not invited
	outside = "01900000-0000-7000-8000-000000000004" // not allowed to use Meet
	team    = "01900000-0000-7000-8000-0000000000a2"
	secret  = "a-secret-of-at-least-thirty-two-characters"
)

// feed is Admin's directory feed as Meet reads it.
type feed struct {
	mu      sync.Mutex
	changes []directory.Change
}

func (f *feed) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+secret {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	out := map[string]any{"changes": []directory.Change{}, "next": after, "more": false}
	var list []directory.Change
	for _, c := range f.changes {
		if c.Seq > after {
			list = append(list, c)
			out["next"] = c.Seq
		}
	}
	if list != nil {
		out["changes"] = list
	}
	_ = json.NewEncoder(w).Encode(out)
}

func (f *feed) add(entity, id, data string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.changes = append(f.changes, directory.Change{Seq: int64(len(f.changes) + 1), Entity: entity, ID: id, Data: json.RawMessage(data)})
}

type world struct {
	t      *testing.T
	ctx    context.Context
	url    string
	pool   *pgxpool.Pool
	client *http.Client // keeps a guest's cookies
	svc    *meetings.Service
	rooms  *meetings.Rooms
	place  *media.Placement
	feed   *feed
	reader *directory.Reader
}

// start runs Meet against a fresh database; with, if given, adds to its meeting rooms (a media server, recording).
// testPages serves the built pages, for browser tests (browser_test.go).
var testPages func(connect func() []string) http.Handler

func start(t *testing.T, with ...func(*meetings.Rooms, *media.Placement)) *world {
	ctx := context.Background()
	url := testkit.Postgres(t)
	owner, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.Close)
	if _, err := owner.Exec(ctx, `CREATE ROLE riwaq_meet_app LOGIN PASSWORD 'app'`); err != nil {
		t.Fatal(err)
	}
	if err := pg.Migrate(ctx, url, migrations.FS); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, strings.Replace(url, "postgres:test@", "riwaq_meet_app:app@", 1))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	f := &feed{}
	for id, first := range map[string]string{noura: "Noura", omar: "Omar", salma: "Salma", outside: "Fahad"} {
		f.add("user", id, `{"id":"`+id+`","firstName":"`+first+`","email":"`+strings.ToLower(first)+`@org.example","status":"active","lang":"en"}`)
	}
	f.add("group", team, `{"id":"`+team+`","name":"Team","kind":"manual"}`)
	f.add("membership", team, `{"groupId":"`+team+`","members":[{"userId":"`+noura+`"},{"userId":"`+omar+`"},{"userId":"`+salma+`"}]}`)
	f.add("app", "meet", `{"id":"meet","state":"on","core":false,"url":"/meet/"}`)
	f.add("app", "drive", `{"id":"drive","state":"on","core":false,"url":"/drive/"}`)
	f.add("access", "meet", `{"appId":"meet","groups":[{"groupId":"`+team+`","allow":true}],"people":[]}`)
	admin := httptest.NewServer(f)
	t.Cleanup(admin.Close)
	reader := &directory.Reader{Copy: directory.NewCopy(), Pool: pool, Feed: admin.URL, Secret: secret}
	for more := true; more; {
		if more, err = reader.Step(ctx); err != nil {
			t.Fatal(err)
		}
	}
	svc := &meetings.Service{Pool: pool, Directory: reader.Copy, PublicURL: "http://meet.test"}
	place := media.NewPlacement() // no media server: meetings of two connect directly
	rooms := &meetings.Rooms{Service: svc, Media: place, Relay: &media.LiveRelays{}, Tickets: &live.Tickets{}, Log: slog.Default()}
	svc.Rooms = rooms
	for _, add := range with {
		add(rooms, place)
	}
	w := &world{t: t, ctx: ctx, pool: pool, svc: svc, rooms: rooms, place: place, feed: f, reader: reader}
	var static http.Handler
	if testPages != nil {
		static = testPages(place.Origins)
	}
	srv := &Server{Directory: reader, Meetings: svc, Tickets: rooms.Tickets, Limits: &limit.Limiter{Off: true}, Static: static, Ready: func(context.Context) error { return nil },
		Visitor: func(r *http.Request) (string, string) {
			return r.Header.Get("X-Test-User"), r.Header.Get("X-Test-Session")
		},
		Auth: func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
				user := r.Header.Get("X-Test-User")
				if user == "" {
					http.Error(rw, "signed out", http.StatusUnauthorized)
					return
				}
				next.ServeHTTP(rw, r.WithContext(session.NewContext(r.Context(), &session.Session{UserID: user})))
			})
		}}
	ts := httptest.NewServer(nil)
	srv.PublicURL = ts.URL // the same origin the pages would have
	ts.Config.Handler = srv.Handler()
	t.Cleanup(ts.Close)
	jar, _ := cookiejar.New(nil)
	w.url, w.client = ts.URL, &http.Client{Jar: jar}
	return w
}

type answer struct {
	status int
	body   []byte
}

func (a answer) json() map[string]any {
	var m map[string]any
	_ = json.Unmarshal(a.body, &m)
	return m
}

func (w *world) send(user, method, path string, v any) answer {
	w.t.Helper()
	var body io.Reader
	if v != nil {
		b, _ := json.Marshal(v)
		body = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, w.url+path, body)
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	if method != http.MethodGet {
		req.Header.Set("Origin", w.url)
		req.Header.Set("X-Riwaq-Request", "1")
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := w.client.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return answer{res.StatusCode, b}
}

// conn is one page's live connection.
type conn struct {
	t *testing.T
	c *websocket.Conn
}

func (w *world) join(user, code string) *conn {
	w.t.Helper()
	return w.joinAt(user, code, "")
}

// joinAt opens a live connection with a ticket asked for with this query (a breakout room).
func (w *world) joinAt(user, code, query string) *conn {
	w.t.Helper()
	a := w.send(user, "POST", "/api/v1/join/"+code+"/ticket"+query, nil)
	if a.status != 200 {
		w.t.Fatalf("ticket for %q: %d %s", user, a.status, a.body)
	}
	ctx, cancel := context.WithTimeout(w.ctx, 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, strings.Replace(w.url, "http", "ws", 1)+"/api/v1/live?ticket="+a.json()["ticket"].(string),
		&websocket.DialOptions{HTTPHeader: http.Header{"Origin": {w.url}}})
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { c.CloseNow() })
	cn := &conn{w.t, c}
	cn.write(map[string]any{"t": "hello", "caps": map[string]any{}})
	return cn
}

func (c *conn) write(v any) {
	c.t.Helper()
	b, _ := json.Marshal(v)
	if err := c.c.Write(context.Background(), websocket.MessageText, b); err != nil {
		c.t.Fatal(err)
	}
}

// closed waits for the server to close the connection, and says why.
func (c *conn) closed() string {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		if _, _, err := c.c.Read(ctx); err != nil {
			var ce websocket.CloseError
			if errors.As(err, &ce) {
				return ce.Reason
			}
			c.t.Fatalf("not closed: %v", err)
		}
	}
}

// next reads until a message of this type.
func (c *conn) next(typ string) map[string]any {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		_, b, err := c.c.Read(ctx)
		if err != nil {
			c.t.Fatalf("waiting for %s: %v", typ, err)
		}
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		if m["t"] == typ {
			return m
		}
	}
}

func TestMeetingsAndJoining(t *testing.T) {
	w := start(t)
	// The other apps in the navigation: only the ones this person may open.
	w.feed.add("access", "drive", `{"appId":"drive","groups":[],"people":[{"userId":"`+noura+`","allow":true,"until":null}]}`)
	if _, err := w.reader.Step(w.ctx); err != nil {
		t.Fatal(err)
	}
	for who, apps := range map[string]string{noura: `"apps":[{"id":"drive","url":"/drive/"}]`, omar: `"apps":[]`} {
		if a := w.send(who, "GET", "/api/v1/me", nil); a.status != 200 || !strings.Contains(string(a.body), apps) {
			t.Errorf("other apps: want %s, got %d %s", apps, a.status, a.body)
		}
	}
	starts := time.Now().Add(time.Hour).UTC().Truncate(time.Minute)
	create := map[string]any{"kind": "scheduled", "title": "Weekly review", "startsAt": starts, "minutes": 45, "timeZone": "Asia/Muscat",
		"access": "invited_and_guests", "waitingRoom": "guests", "notify": true,
		"invite":   []map[string]any{{"userId": omar}, {"email": "partner@partner.example"}},
		"settings": map[string]any{"share": "everyone", "chat": "everyone", "reactions": true}}
	if a := w.send(outside, "POST", "/api/v1/meetings", create); a.status != 403 {
		t.Fatalf("someone who may not use Meet created a meeting: %d", a.status)
	}
	a := w.send(noura, "POST", "/api/v1/meetings", create)
	if a.status != 201 {
		t.Fatalf("create: %d %s", a.status, a.body)
	}
	m := a.json()
	id, code := m["id"].(string), m["code"].(string)
	if len(code) != 11 || code[3] != '-' || code[7] != '-' {
		t.Fatalf("code: %q", code)
	}
	// Invitations are queued for both, the guest's with a calendar invitation.
	var queued, withCalendar int
	if err := w.pool.QueryRow(w.ctx, `SELECT count(*), count(*) FILTER (WHERE calendar LIKE 'BEGIN:VCALENDAR%METHOD:REQUEST%') FROM mail_outbox`).Scan(&queued, &withCalendar); err != nil {
		t.Fatal(err)
	}
	if queued != 2 || withCalendar != 2 {
		t.Fatalf("invitations: %d, with a calendar: %d", queued, withCalendar)
	}
	// The invited person sees it in their list; changing it is the organizer's.
	if a := w.send(omar, "GET", "/api/v1/meetings?view=invitations", nil); a.status != 200 || !strings.Contains(string(a.body), id) {
		t.Fatalf("omar's invitations: %d %s", a.status, a.body)
	}
	if a := w.send(omar, "PATCH", "/api/v1/meetings/"+id, map[string]any{"title": "Mine now", "version": 1}); a.status != 403 {
		t.Fatalf("an invitee changed the meeting: %d", a.status)
	}
	if a := w.send(noura, "PATCH", "/api/v1/meetings/"+id, map[string]any{"title": "Weekly review", "version": 0}); a.status != 409 {
		t.Fatalf("a change from an old version: %d %s", a.status, a.body)
	}

	// The door, for each kind of visitor.
	door := func(user string) map[string]any {
		t.Helper()
		a := w.send(user, "GET", "/api/v1/join/"+strings.ReplaceAll(code, "-", ""), nil)
		if a.status != 200 {
			t.Fatalf("door for %q: %d %s", user, a.status, a.body)
		}
		return a.json()
	}
	if d := door(noura); d["as"] != "organizer" || d["state"] != "open" {
		t.Fatalf("organizer: %v", d)
	}
	if d := door(salma); d["as"] != "member" || d["state"] != "waiting_host" && d["state"] != "open" {
		t.Fatalf("someone in the organization: %v", d)
	}
	if d := door(""); d["state"] != "sign_in" || d["guests"] != true || d["title"] != "Weekly review" {
		t.Fatalf("signed out: %v", d)
	}
	if d := door(outside); d["state"] != "refused" || d["reason"] != "no_access" {
		t.Fatalf("not allowed to use Meet: %v", d)
	}
	if d := w.send("", "GET", "/api/v1/join/999-999-999", nil).json(); d["reason"] != "not_found" {
		t.Fatalf("an unknown code: %v", d)
	}

	// A guest: a pass for this meeting only, in a cookie the page can't read.
	if a := w.send("", "POST", "/api/v1/join/"+code+"/guest", map[string]any{"name": "  "}); a.status != 422 {
		t.Fatalf("a guest without a name: %d", a.status)
	}
	if a := w.send("", "POST", "/api/v1/join/"+code+"/guest", map[string]any{"name": "Partner Person"}); a.status != 201 {
		t.Fatalf("guest pass: %d %s", a.status, a.body)
	}
	if d := door(""); d["as"] != "guest" || d["state"] != "waiting_room" {
		t.Fatalf("a guest with a pass: %v", d)
	}
	if a := w.send("", "GET", "/api/v1/meetings", nil); a.status != 401 {
		t.Fatalf("a guest pass opened the meetings API: %d", a.status)
	}

	// Live: the organizer comes in, the guest waits and is admitted.
	host := w.join(noura, code)
	if wel := host.next("welcome"); wel["self"].(map[string]any)["role"] != "host" {
		t.Fatalf("organizer's welcome: %v", wel)
	}
	guest := w.join("", code)
	if wt := guest.next("waiting"); wt["reason"] != "room" {
		t.Fatalf("guest: %v", wt)
	}
	var waiting []any
	for len(waiting) == 0 {
		waiting, _ = host.next("lobby")["x"].([]any)
	}
	host.write(map[string]any{"t": "admit", "id": waiting[0].(map[string]any)["id"]})
	guestID := guest.next("welcome")["self"].(map[string]any)["id"]
	if a := w.send(noura, "GET", "/api/v1/meetings/"+id, nil); a.json()["live"] == nil {
		t.Fatalf("the meeting is not shown as running: %s", a.body)
	}
	// Chat: everyone in the meeting sees it; it is kept with the session.
	guest.write(map[string]any{"t": "chat", "text": "Hello from outside"})
	if c := host.next("chat")["x"].(map[string]any); c["text"] != "Hello from outside" || c["name"] != "Partner Person" {
		t.Fatalf("chat: %v", c)
	}
	guest.next("chat")

	// Breakout rooms: the guest goes to the room the host put them in and comes back, still the same visit.
	if a := w.send("", "POST", "/api/v1/join/"+code+"/ticket?breakout=1", nil); a.status != 409 {
		t.Fatalf("a breakout room before any is open: %d %s", a.status, a.body)
	}
	if a := w.send("", "POST", "/api/v1/join/"+code+"/ticket?breakout=x", nil); a.status != 422 {
		t.Fatalf("a breakout room that isn't a number: %d", a.status)
	}
	host.write(map[string]any{"t": "breakout_open", "breakout": map[string]any{"minutes": 10, "rooms": []any{map[string]any{"people": []any{guestID}}, map[string]any{}}}})
	if x := guest.next("breakout")["x"].(map[string]any); x["room"] != float64(1) || x["go"] != true {
		t.Fatalf("the guest's room: %v", x)
	}
	if a := w.send("", "POST", "/api/v1/join/"+code+"/ticket?breakout=2", nil); a.status != 409 {
		t.Fatalf("someone else's breakout room: %d %s", a.status, a.body)
	}
	inRoom := w.joinAt("", code, "?breakout=1")
	inRoom.next("welcome")
	guest.write(map[string]any{"t": "move", "value": "1"})
	if why := guest.closed(); why != "moved" {
		t.Fatalf("the guest's main connection: %q", why)
	}
	host.write(map[string]any{"t": "breakout_close"})
	if why := inRoom.closed(); why != "breakout_closed" {
		t.Fatalf("the breakout room: %q", why)
	}
	// Back in the main room without waiting to be admitted again.
	guest = w.join("", code)
	guest.next("welcome")
	guest.write(map[string]any{"t": "leave"})
	host.write(map[string]any{"t": "end"})

	// Attendance and history, once the room has written them.
	deadline := time.Now().Add(10 * time.Second)
	var items []any
	for time.Now().Before(deadline) {
		items, _ = w.send(noura, "GET", "/api/v1/history", nil).json()["items"].([]any)
		if len(items) == 1 && items[0].(map[string]any)["ended"] != nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if len(items) != 1 {
		t.Fatalf("history: %v", items)
	}
	session := items[0].(map[string]any)["sessionId"].(string)
	people, _ := w.send(noura, "GET", "/api/v1/sessions/"+session, nil).json()["people"].([]any)
	if len(people) != 2 {
		t.Fatalf("attendance seen by the organizer: %v", people)
	}
	if a := w.send(salma, "GET", "/api/v1/sessions/"+session, nil); a.status != 404 {
		t.Fatalf("someone who wasn't there read the attendance: %d", a.status)
	}
	var said []any
	for time.Now().Before(deadline) && len(said) == 0 {
		said, _ = w.send(noura, "GET", "/api/v1/sessions/"+session+"/chat", nil).json()["items"].([]any)
		time.Sleep(100 * time.Millisecond)
	}
	if len(said) != 1 || said[0].(map[string]any)["text"] != "Hello from outside" || said[0].(map[string]any)["guest"] != true {
		t.Fatalf("chat kept with the session: %v", said)
	}
	if a := w.send(salma, "GET", "/api/v1/sessions/"+session+"/chat", nil); a.status != 404 {
		t.Fatalf("someone who wasn't there read the chat: %d", a.status)
	}
	// Cancelled: nobody can come in any more.
	if a := w.send(noura, "DELETE", "/api/v1/meetings/"+id+"?notify=false", nil); a.status != 204 {
		t.Fatalf("cancel: %d %s", a.status, a.body)
	}
	if d := door(omar); d["state"] != "refused" || d["reason"] != "cancelled" {
		t.Fatalf("a cancelled meeting: %v", d)
	}
}
