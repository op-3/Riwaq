package meetadmin

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/directory"
	"riwaq/admin/internal/testdb"
	"riwaq/common/httpx"
)

const secret = "the-secret-of-meet"

// fakeMeet answers as Meet's private listener does, and remembers what it was asked.
type fakeMeet struct {
	asked   []string
	bodies  []string
	live    map[string]any // the running meeting; nil: none
	refuses bool           // refuses to let anyone watch
}

func (f *fakeMeet) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+secret {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	b, _ := io.ReadAll(r.Body)
	f.asked, f.bodies = append(f.asked, r.Method+" "+strings.TrimPrefix(r.URL.RequestURI(), "/internal/v1")), append(f.bodies, string(b))
	switch {
	case strings.HasSuffix(r.URL.Path, "/watch") && r.Method == "POST":
		if f.refuses {
			httpx.Fail(w, r, httpx.E(409, "watch_unavailable", "No."))
			return
		}
		f.live["watched"] = true
		httpx.JSON(w, 200, map[string]string{"url": "https://meet.test/watch#ticket"})
	case strings.Contains(r.URL.Path, "/watch/"):
		f.live["watched"] = false
		w.WriteHeader(204)
	case strings.Contains(r.URL.Path, "/live/"):
		if f.live == nil {
			httpx.Fail(w, r, httpx.ErrNotFound)
			return
		}
		httpx.JSON(w, 200, f.live)
	case strings.HasSuffix(r.URL.Path, "/settings"):
		httpx.JSON(w, 200, map[string]any{"policy": map[string]any{"e2ee": false}, "media": map[string]any{"x": 1}})
	case strings.HasSuffix(r.URL.Path, "/reports/export"):
		id := uuid.New()
		httpx.JSON(w, 200, map[string]any{"meetings": []any{map[string]any{"sessionId": id, "title": "=HYPERLINK(1)", "organizer": "Noura", "startedAt": time.Now(), "minutes": 12, "people": 1}},
			"visits": []any{map[string]any{"sessionId": id, "name": "Omar", "joinedAt": time.Now()}}})
	default:
		httpx.JSON(w, 200, map[string]any{"ok": true})
	}
}

type world struct {
	t    *testing.T
	pool *pgxpool.Pool
	svc  *Service
	meet *fakeMeet
}

func start(t *testing.T) *world {
	f := &fakeMeet{}
	ts := httptest.NewServer(f)
	t.Cleanup(ts.Close)
	pool := testdb.New(t)
	return &world{t, pool, &Service{Pool: pool, Meet: &Client{URL: ts.URL, Secret: secret, HTTP: ts.Client()}, PublicURL: "https://admin.test"}, f}
}

func (w *world) actor(id uuid.UUID, name string, signedIn time.Duration) *authz.Actor {
	return testdb.Actor(w.t, w.pool, authz.Actor{ID: id, Name: name, AuthTime: time.Now().Add(-signedIn)})
}

func (w *world) audited(action string) (n int) {
	if err := w.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action = $1`, action).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func code(err error) string {
	var e *httpx.Error
	if errors.As(err, &e) {
		return e.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func (w *world) want(what string, err error, want string) {
	w.t.Helper()
	if got := code(err); got != want {
		w.t.Fatalf("%s: %q, want %q", what, got, want)
	}
}

func TestSupervisedViewing(t *testing.T) {
	w, ctx := start(t), context.Background()
	boss := testdb.Admin(t, w.pool, "boss@riwaq.test", "super_admin", nil)
	sam := testdb.Admin(t, w.pool, "sam@riwaq.test", "meet_supervisor", nil)
	rim := testdb.Admin(t, w.pool, "rim@riwaq.test", "meet_supervisor", nil)
	a, s, r := w.actor(boss, "Boss", 0), w.actor(sam, "Sam", 0), w.actor(rim, "Rim", 0)
	id := uuid.New()
	var dep, other uuid.UUID
	if err := w.pool.QueryRow(ctx, `INSERT INTO departments (name_en, name_ar) VALUES ('Finance', 'المالية') RETURNING id`).Scan(&dep); err != nil {
		t.Fatal(err)
	}
	if err := w.pool.QueryRow(ctx, `INSERT INTO departments (name_en, name_ar) VALUES ('Legal', 'القانونية') RETURNING id`).Scan(&other); err != nil {
		t.Fatal(err)
	}
	w.meet.live = map[string]any{"title": "Budget", "organizer": "Noura", "departmentId": dep, "e2ee": false, "watched": false}
	ask := func(who *authz.Actor) (Watch, error) {
		return w.svc.Ask(ctx, who, id, " A complaint about this meeting ")
	}

	// Off by default, and never an ordinary administrator's, whatever else they may do.
	_, err := ask(s)
	w.want("while it is off", err, "watch_off")
	set := WatchSettings{Enabled: true, Minutes: 30}
	w.want("a supervisor changing the limits", w.svc.SaveSupervision(ctx, s, set), "forbidden")
	w.want("turning it on", w.svc.SaveSupervision(ctx, a, set), "")
	_, err = ask(a)
	w.want("a super administrator", err, "forbidden")
	_, err = ask(w.actor(sam, "Sam", 24*time.Hour))
	w.want("an old sign-in", err, "fresh_signin_required")
	_, err = w.svc.Ask(ctx, s, id, "  ")
	w.want("without a reason", err, "invalid")

	// Asked, and decided by someone else only.
	x, err := ask(s)
	w.want("asking", err, "")
	if x.State != "requested" || !x.Mine || x.MayDecide || x.Until == nil || x.Reason != "A complaint about this meeting" {
		t.Fatalf("%+v", x)
	}
	_, err = ask(s)
	w.want("two at once", err, "watch_open")
	_, err = w.svc.Decide(ctx, s, x.ID, true, "")
	w.want("approving one's own", err, "watch_changed")
	_, err = w.svc.Decide(ctx, a, x.ID, true, "")
	w.want("an administrator approving", err, "forbidden")
	_, err = w.svc.Start(ctx, s, x.ID)
	w.want("starting without approval", err, "watch_changed")
	_, err = w.svc.Decide(ctx, r, x.ID, true, "")
	w.want("approving", err, "")
	_, err = w.svc.Start(ctx, r, x.ID)
	w.want("the approver watching", err, "not_found")

	// What Meet refuses leaves the approval usable, and no record that it was watched.
	w.meet.refuses = true
	_, err = w.svc.Start(ctx, s, x.ID)
	w.want("Meet refusing", err, "watch_unavailable")
	if n := w.audited("meet.watch.start"); n != 0 {
		t.Fatalf("%d starts recorded", n)
	}
	w.meet.refuses = false
	page, err := w.svc.Start(ctx, s, x.ID)
	w.want("starting", err, "")
	if page != "https://meet.test/watch#ticket" || !strings.Contains(w.meet.bodies[len(w.meet.bodies)-1], `"approver":"Rim"`) {
		t.Fatalf("%s, Meet was told %s", page, w.meet.bodies[len(w.meet.bodies)-1])
	}
	_, err = w.svc.Start(ctx, s, x.ID)
	w.want("starting twice", err, "watch_changed")

	// Who loses the role stops watching.
	if _, err := w.pool.Exec(ctx, `DELETE FROM role_assignments WHERE user_id = $1`, sam); err != nil {
		t.Fatal(err)
	}
	if err := w.svc.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if w.meet.live["watched"] != false || w.audited("meet.watch.revoke") != 1 {
		t.Fatal("watching went on after the role was taken away")
	}
	_, err = w.svc.Ask(ctx, r, id, "Alone now")
	w.want("nobody to approve", err, "no_approver")
	sam = testdb.Admin(t, w.pool, "sam2@riwaq.test", "meet_supervisor", nil)
	s = w.actor(sam, "Sam", 0)

	// The limits as they are when it starts, not when it was asked.
	x, err = ask(s)
	w.want("asking again", err, "")
	_, err = w.svc.Decide(ctx, r, x.ID, true, "")
	w.want("approving again", err, "")
	w.want("another department", w.svc.SaveSupervision(ctx, a, WatchSettings{Enabled: true, Minutes: 30, Departments: []uuid.UUID{other}}), "")
	_, err = w.svc.Start(ctx, s, x.ID)
	w.want("a department it isn't allowed in", err, "watch_department")
	w.want("the meeting's department", w.svc.SaveSupervision(ctx, a, WatchSettings{Enabled: true, Minutes: 30, Departments: []uuid.UUID{dep}}), "")
	w.meet.live["e2ee"] = true
	_, err = w.svc.Start(ctx, s, x.ID)
	w.want("an encrypted meeting", err, "e2ee")
	w.meet.live["e2ee"] = false
	if _, err := w.pool.Exec(ctx, `UPDATE meet_watches SET decided_at = now() - interval '16 minutes' WHERE id = $1`, x.ID); err != nil {
		t.Fatal(err)
	}
	_, err = w.svc.Start(ctx, s, x.ID)
	w.want("a late start", err, "watch_changed")
	list, err := w.svc.Watches(ctx, s)
	if err != nil || len(list) != 2 || list[0].State != "cancelled" {
		t.Fatalf("%v %+v", err, list)
	}

	// Turned off while someone watches.
	x, _ = ask(s)
	_, _ = w.svc.Decide(ctx, r, x.ID, true, "")
	if _, err = w.svc.Start(ctx, s, x.ID); err != nil {
		t.Fatal(err)
	}
	w.want("turning it off", w.svc.SaveSupervision(ctx, a, WatchSettings{Minutes: 30}), "")
	if err := w.svc.Check(ctx); err != nil || w.meet.live["watched"] != false {
		t.Fatalf("still watched after it was turned off: %v", err)
	}
	var mails int
	if err := w.pool.QueryRow(ctx, `SELECT count(*) FROM mail_deliveries WHERE kind LIKE 'meet_watch_%'`).Scan(&mails); err != nil || mails != 6 {
		t.Fatalf("%d messages: %v", mails, err)
	}
	if n := w.audited("meet.watch.start"); n != 2 {
		t.Fatalf("%d starts recorded", n)
	}
}

// Naming a supervisor: by someone who may change roles, one person at a time, and never themselves.
func TestNamingSupervisors(t *testing.T) {
	w, ctx := start(t), context.Background()
	boss := testdb.Admin(t, w.pool, "boss@riwaq.test", "super_admin", nil)
	sam := testdb.Admin(t, w.pool, "sam@riwaq.test", "auditor", nil)
	var role, group uuid.UUID
	if err := w.pool.QueryRow(ctx, `SELECT id FROM roles WHERE key = 'meet_supervisor'`).Scan(&role); err != nil {
		t.Fatal(err)
	}
	if err := w.pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Watchers') RETURNING id`).Scan(&group); err != nil {
		t.Fatal(err)
	}
	dir, a := directory.New(w.pool), w.actor(boss, "Boss", 0)
	if a.Holds(authz.MeetWatch, authz.Create) {
		t.Fatal("a super administrator holds supervised viewing")
	}
	give := func(who *authz.Actor, in directory.AssignmentInput) error {
		_, err := dir.Assign(ctx, who, in)
		return err
	}
	w.want("oneself", give(a, directory.AssignmentInput{RoleID: role, UserID: &boss}), "invalid")
	w.want("a group", give(a, directory.AssignmentInput{RoleID: role, GroupID: &group}), "invalid")
	if err := give(w.actor(sam, "Sam", 0), directory.AssignmentInput{RoleID: role, UserID: &boss}); err == nil {
		t.Fatal("an auditor named a supervisor")
	}
	w.want("someone else", give(a, directory.AssignmentInput{RoleID: role, UserID: &sam}), "")
	if !w.actor(sam, "Sam", 0).Holds(authz.MeetWatch, authz.Create) {
		t.Fatal("the role gave nothing")
	}
	if slices.Contains(authz.Areas, authz.MeetWatch) || (authz.Permission{Area: authz.MeetWatch, Action: authz.Create, Scope: "all"}).Valid() {
		t.Fatal("a custom role could hold supervised viewing")
	}
}

// What reaches Meet is authorized here and recorded, without secrets.
func TestRoutes(t *testing.T) {
	w := start(t)
	a := w.actor(testdb.Admin(t, w.pool, "boss@riwaq.test", "super_admin", nil), "Boss", 0)
	reader := w.actor(testdb.Admin(t, w.pool, "sam@riwaq.test", "meet_supervisor", nil), "Sam", 0)
	do := func(who *authz.Actor, method, path, body string) (int, string) {
		t.Helper()
		r := chi.NewRouter()
		for _, rt := range Routes {
			r.Method(rt.Method, rt.Path, httpx.Handler(func(rw http.ResponseWriter, r *http.Request) error { return w.svc.Serve(rt)(rw, r, who) }))
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	for _, rt := range Routes {
		if (rt.Method == "GET") != (rt.Audit == "") || (rt.Method == "GET") != (rt.Action == authz.View) {
			t.Errorf("%s %s: changes are recorded and reading asks for no more than view: %+v", rt.Method, rt.Path, rt)
		}
		if rt.Method != "GET" {
			if status, body := do(reader, rt.Method, strings.ReplaceAll(rt.Path, "{id}", "x"), "{}"); status != 403 {
				t.Errorf("%s %s without the permission: %d %s", rt.Method, rt.Path, status, body)
			}
		}
	}
	if len(w.meet.asked) != 0 {
		t.Fatalf("Meet was asked for what was refused: %v", w.meet.asked)
	}
	if status, body := do(a, "POST", "/servers", `{"name":"m1","apiSecret":"a-very-secret-value"}`); status != 200 {
		t.Fatalf("%d %s", status, body)
	}
	if status, body := do(a, "PUT", "/settings/policy", `{"e2ee":true}`); status != 200 {
		t.Fatalf("%d %s", status, body)
	}
	if status, _ := do(a, "GET", "/reports?from=a&until=b&other=c", ""); status != 200 || w.meet.asked[len(w.meet.asked)-1] != "GET /reports?from=a&until=b" {
		t.Fatalf("%d %v", status, w.meet.asked)
	}
	rec := httptest.NewRecorder()
	if err := w.svc.Export(rec, httptest.NewRequest("GET", "/?from=a&until=b&attendance=yes", nil), a); err != nil {
		t.Fatal(err)
	}
	if got := rec.Body.String(); !strings.Contains(got, "'=HYPERLINK") || !strings.Contains(got, "Omar") || strings.Count(got, "\n") != 2 || w.audited("meet.report.export") != 1 {
		t.Fatalf("the export: %s", got)
	}
	rows, err := w.pool.Query(context.Background(), `SELECT row_to_json(e)::text FROM audit_events e ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var all string
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		all += s
	}
	if strings.Contains(all, "a-very-secret-value") || !strings.Contains(all, "meet.server.add") || !strings.Contains(all, `"e2ee": false`) && !strings.Contains(all, `"e2ee":false`) {
		t.Fatalf("the audit log: %s", all)
	}

	// A wrong secret or no Meet is not the administrator's mistake.
	w.svc.Meet.Secret = "another"
	if status, body := do(a, "GET", "/overview", ""); status != 503 || !strings.Contains(body, "meet_unreachable") {
		t.Fatalf("%d %s", status, body)
	}
	w.svc.Meet = nil
	if status, body := do(a, "GET", "/overview", ""); status != 409 || !strings.Contains(body, "meet_absent") {
		t.Fatalf("%d %s", status, body)
	}
}
