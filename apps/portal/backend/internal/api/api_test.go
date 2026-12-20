package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/common/directory"
	"riwaq/common/pg"
	"riwaq/common/session"
	"riwaq/common/testkit"
	"riwaq/portal/migrations"
)

const (
	noura  = "01900000-0000-7000-8000-000000000001"
	omar   = "01900000-0000-7000-8000-000000000002"
	team   = "01900000-0000-7000-8000-0000000000a2"
	secret = "a-secret-of-at-least-thirty-two-characters"
)

// feed is Admin's directory feed as Portal reads it, served from a list, and can be switched off.
type feed struct {
	mu      sync.Mutex
	changes []directory.Change
	down    bool
}

func (f *feed) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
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
	json.NewEncoder(w).Encode(out)
}

func (f *feed) add(entity, id, data string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.changes = append(f.changes, directory.Change{Seq: int64(len(f.changes) + 1), Entity: entity, ID: id, Data: json.RawMessage(data)})
}

func (f *feed) person(id, first, status string) {
	f.add("user", id, `{"id":"`+id+`","email":"`+first+`@wahat.example","firstName":"`+first+`","lastName":"Harbi","jobTitle":"Planner","status":"`+status+`","lang":"ar"}`)
}

type world struct {
	t      *testing.T
	ctx    context.Context
	feed   *feed
	reader *directory.Reader
	url    string
	now    time.Time
}

// read brings Portal's copy up to date with the feed, as its reader does every few seconds.
func (w *world) read() {
	w.t.Helper()
	for more := true; more; {
		var err error
		if more, err = w.reader.Step(w.ctx); err != nil {
			w.t.Fatal(err)
		}
	}
}

func (w *world) get(user, path string) (int, map[string]any) {
	w.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, w.url+path, nil)
	req.Header.Set("X-Test-User", user)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer res.Body.Close()
	var body map[string]any
	json.NewDecoder(res.Body).Decode(&body)
	return res.StatusCode, body
}

// apps lists the launcher as one person sees it: id to state.
func (w *world) apps(user string) map[string]string {
	w.t.Helper()
	st, body := w.get(user, "/api/v1/apps")
	if st != 200 {
		w.t.Fatalf("apps for %s: %d %v", user, st, body)
	}
	out := map[string]string{}
	for _, a := range body["apps"].([]any) {
		m := a.(map[string]any)
		out[m["id"].(string)] = m["state"].(string) + " " + m["url"].(string)
	}
	return out
}

func start(t *testing.T) *world {
	ctx := context.Background()
	url := testkit.Postgres(t)
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `CREATE ROLE riwaq_portal_app`); err != nil {
		t.Fatal(err)
	}
	if err := pg.Migrate(ctx, url, migrations.FS); err != nil {
		t.Fatal(err)
	}
	f := &feed{}
	admin := httptest.NewServer(f)
	t.Cleanup(admin.Close)
	w := &world{t: t, ctx: ctx, feed: f, now: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)}
	w.reader = &directory.Reader{Copy: directory.NewCopy(), Pool: pool, Feed: admin.URL, Secret: secret}

	drive := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusOK) }))
	t.Cleanup(drive.Close)
	srv := &Server{Directory: w.reader, PublicURL: "http://portal.test", Now: func() time.Time { return w.now },
		Health: map[string]string{"drive": drive.URL + "/readyz", "meet": "http://127.0.0.1:1/readyz"},
		Ready:  func(context.Context) error { return nil },
		// The sign-in is tested with Keycloak in the browser tests. Here the person is named by a header.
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
	portal := httptest.NewServer(srv.Handler())
	t.Cleanup(portal.Close)
	w.url = portal.URL
	return w
}

func TestLauncher(t *testing.T) {
	w := start(t)
	if st, body := w.get(noura, "/api/v1/apps"); st != 503 || body["code"] != "directory_unavailable" {
		t.Fatalf("before the directory was read: %d %v", st, body)
	}
	f := w.feed
	f.person(noura, "Noura", "active")
	f.person(omar, "Omar", "active")
	f.add("organization", "true", `{"nameEn":"Wahat","nameAr":"واحات","defaultLang":"ar","timeZone":"Asia/Riyadh"}`)
	f.add("group", team, `{"id":"`+team+`","name":"Team","kind":"manual"}`)
	f.add("membership", team, `{"groupId":"`+team+`","members":[{"userId":"`+noura+`"}]}`)
	f.add("app", "portal", `{"id":"portal","state":"on","core":true,"url":"/"}`)
	f.add("app", "admin", `{"id":"admin","state":"on","core":true,"url":"/admin/"}`)
	f.add("app", "drive", `{"id":"drive","state":"on","url":"/drive/","address":"https://drive.wahat.example"}`)
	f.add("app", "meet", `{"id":"meet","state":"on","url":"/meet/"}`)
	f.add("access", "drive", `{"appId":"drive","groups":[{"groupId":"`+team+`","allow":true}],"people":[]}`)
	f.add("access", "meet", `{"appId":"meet","groups":[],"people":[{"userId":"`+noura+`","allow":true}]}`)
	w.read()

	if st, _ := w.get("", "/api/v1/apps"); st != 401 {
		t.Errorf("without a session: %d", st)
	}
	st, me := w.get(noura, "/api/v1/me")
	if st != 200 || me["firstName"] != "Noura" || me["name"] != "Noura Harbi" || me["organization"].(map[string]any)["nameAr"] != "واحات" {
		t.Errorf("me: %d %v", st, me)
	}
	// Core services are not listed; an app whose server does not answer is listed as such.
	got := w.apps(noura)
	if len(got) != 2 || got["drive"] != "on https://drive.wahat.example/" || got["meet"] != "unavailable /meet/" {
		t.Errorf("Noura's launcher: %v", got)
	}
	if st, o := w.get(noura, "/api/v1/apps/meet"); st != 200 || o["allowed"] != false || o["reason"] != "unavailable" {
		t.Errorf("opening an app that does not answer: %v", o)
	}
	if st, o := w.get(noura, "/api/v1/apps/drive"); st != 200 || o["allowed"] != true || o["url"] != "https://drive.wahat.example/" {
		t.Errorf("opening Drive: %d %v", st, o)
	}
	// Omar was given nothing: no apps, and Drive is refused with no address.
	if got := w.apps(omar); len(got) != 0 {
		t.Errorf("Omar's launcher: %v", got)
	}
	if _, o := w.get(omar, "/api/v1/apps/drive"); o["allowed"] != false || o["reason"] != "no_access" || o["url"] != "" {
		t.Errorf("Omar opening Drive: %v", o)
	}
	if st, _ := w.get(noura, "/api/v1/apps/admin"); st != 404 {
		t.Errorf("a core service is not opened from Portal: %d", st)
	}
	if st, _ := w.get(noura, "/api/v1/apps/nothing"); st != 404 {
		t.Errorf("an unknown app: %d", st)
	}

	// Maintenance: listed, and opening says so.
	f.add("app", "drive", `{"id":"drive","state":"maintenance","url":"/drive/","address":"https://drive.wahat.example"}`)
	w.read()
	if got := w.apps(noura); got["drive"] != "maintenance https://drive.wahat.example/" {
		t.Errorf("in maintenance: %v", got)
	}
	if _, o := w.get(noura, "/api/v1/apps/drive"); o["allowed"] != false || o["reason"] != "maintenance" {
		t.Errorf("opening Drive in maintenance: %v", o)
	}
	// Turned off: gone from the launcher and refused.
	f.add("app", "drive", `{"id":"drive","state":"off","url":"/drive/"}`)
	w.read()
	if _, ok := w.apps(noura)["drive"]; ok {
		t.Error("an app that is off is listed")
	}
	if _, o := w.get(noura, "/api/v1/apps/drive"); o["allowed"] != false || o["reason"] != "app_off" {
		t.Errorf("opening Drive while off: %v", o)
	}
	f.add("app", "drive", `{"id":"drive","state":"on","url":"/drive/"}`)

	// Blocked by her own row, which outranks the group; then allowed until a time that passes.
	f.add("access", "drive", `{"appId":"drive","groups":[{"groupId":"`+team+`","allow":true}],"people":[{"userId":"`+noura+`","allow":false}]}`)
	w.read()
	if _, ok := w.apps(noura)["drive"]; ok {
		t.Error("a blocked person still sees Drive")
	}
	until := w.now.Add(time.Hour)
	f.add("access", "drive", `{"appId":"drive","groups":[],"people":[{"userId":"`+omar+`","allow":true,"until":"`+until.Format(time.RFC3339)+`"}]}`)
	w.read()
	if _, ok := w.apps(omar)["drive"]; !ok {
		t.Error("Omar's access until a later time is not counted")
	}
	w.now = until.Add(time.Minute)
	if _, ok := w.apps(omar)["drive"]; ok {
		t.Error("Omar's access ran out and Drive is still listed")
	}
	if _, o := w.get(omar, "/api/v1/apps/drive"); o["reason"] != "no_access" || o["endedAt"] != until.Format(time.RFC3339) {
		t.Errorf("after his access ran out: %v", o)
	}
	// Leaving the last group that gives access.
	f.add("access", "drive", `{"appId":"drive","groups":[{"groupId":"`+team+`","allow":true}],"people":[]}`)
	f.add("membership", team, `{"groupId":"`+team+`","members":[]}`)
	w.read()
	if _, ok := w.apps(noura)["drive"]; ok {
		t.Error("Noura left the group and still sees Drive")
	}

	// Suspended: Portal itself refuses her next request, whatever her session says.
	f.person(omar, "Omar", "suspended")
	w.read()
	if st, body := w.get(omar, "/api/v1/apps"); st != 403 || body["code"] != "suspended" {
		t.Errorf("a suspended person: %d %v", st, body)
	}
	if st, body := w.get("01900000-0000-7000-8000-0000000000ff", "/api/v1/me"); st != 403 || body["code"] != "unknown_person" {
		t.Errorf("someone the directory does not know: %d %v", st, body)
	}

	// Admin goes down: Portal goes on deciding from its copy.
	f.add("membership", team, `{"groupId":"`+team+`","members":[{"userId":"`+noura+`"}]}`)
	w.read()
	f.mu.Lock()
	f.down = true
	f.mu.Unlock()
	if _, err := w.reader.Step(w.ctx); err == nil {
		t.Fatal("the feed is down")
	}
	if _, ok := w.apps(noura)["drive"]; !ok {
		t.Error("with Admin down, Noura's launcher lost Drive")
	}
	if st, body := w.get(omar, "/api/v1/apps"); st != 403 || body["code"] != "suspended" {
		t.Errorf("with Admin down, a suspended person: %d %v", st, body)
	}
}
