package directory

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

	"riwaq/common/testkit"
)

const (
	noura = "01900000-0000-7000-8000-000000000001"
	omar  = "01900000-0000-7000-8000-000000000002"
	sara  = "01900000-0000-7000-8000-000000000003"
	fahad = "01900000-0000-7000-8000-000000000004"
	sales = "01900000-0000-7000-8000-0000000000d1"
	all   = "01900000-0000-7000-8000-0000000000a1"
	team  = "01900000-0000-7000-8000-0000000000a2"
	inner = "01900000-0000-7000-8000-0000000000a3"
	dept  = "01900000-0000-7000-8000-0000000000a4"
)

func ch(entity, id, data string) Change {
	return Change{Entity: entity, ID: id, Data: json.RawMessage(data)}
}

func person(id, status, department string) Change {
	d := "null"
	if department != "" {
		d = strconv.Quote(department)
	}
	return ch("user", id, `{"id":"`+id+`","email":"x@wahat.example","firstName":"A","lastName":"B","status":"`+status+`","departmentId":`+d+`}`)
}

var now = time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)

func world(t *testing.T) *Copy {
	t.Helper()
	c := NewCopy()
	err := c.Apply([]Change{
		person(noura, "active", sales), person(omar, "active", ""), person(sara, "suspended", sales), person(fahad, "invited", ""),
		ch("department", sales, `{"id":"`+sales+`","nameEn":"Sales","nameAr":"المبيعات"}`),
		ch("group", all, `{"id":"`+all+`","name":"Everyone","kind":"everyone"}`),
		ch("group", team, `{"id":"`+team+`","name":"Team","kind":"manual"}`),
		ch("group", inner, `{"id":"`+inner+`","name":"Inner","kind":"manual","parentId":"`+team+`"}`),
		ch("group", dept, `{"id":"`+dept+`","name":"Sales","kind":"department","departmentId":"`+sales+`"}`),
		ch("membership", inner, `{"groupId":"`+inner+`","members":[{"userId":"`+fahad+`","role":"member"}]}`),
		ch("membership", team, `{"groupId":"`+team+`","members":[]}`),
		ch("app", "drive", `{"id":"drive","version":"1.0.0","state":"on","core":false,"url":"/drive/","address":"https://riwaq.example/drive/"}`),
		ch("app", "admin", `{"id":"admin","version":"1.0.0","state":"on","core":true,"url":"/admin/"}`),
		ch("access", "drive", `{"appId":"drive","groups":[{"groupId":"`+team+`","allow":true}],"people":[]}`),
		ch("organization", "true", `{"nameEn":"Wahat","nameAr":"واحات","defaultLang":"ar","timeZone":"Asia/Riyadh"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func want(t *testing.T, c *Copy, app, user string, allowed bool, reason string) {
	t.Helper()
	d := c.MayOpen(app, user, now)
	if d.Allowed != allowed || d.Reason != reason {
		t.Errorf("%s for %s: %+v, want allowed=%v reason=%q", app, user, d, allowed, reason)
	}
}

func TestAccessRule(t *testing.T) {
	c := world(t)
	// Through a group inside the allowed group; nobody else.
	want(t, c, "drive", fahad, true, "")
	want(t, c, "drive", noura, false, "no_access")
	want(t, c, "drive", sara, false, "suspended")
	want(t, c, "drive", "01900000-0000-7000-8000-00000000ffff", false, "unknown_person")
	want(t, c, "chat", noura, false, "unknown_app")
	// A core service has no list.
	want(t, c, "admin", omar, true, "")

	// A department group counts the department's people; a refusing group row lets nobody in.
	c.Apply([]Change{ch("access", "drive", `{"appId":"drive","groups":[{"groupId":"`+dept+`","allow":true},{"groupId":"`+all+`","allow":false}],"people":[]}`)})
	want(t, c, "drive", noura, true, "")
	want(t, c, "drive", omar, false, "no_access")
	want(t, c, "drive", sara, false, "suspended")

	// A person's own entry decides over the groups, until it runs out.
	later := now.Add(time.Hour).Format(time.RFC3339)
	c.Apply([]Change{ch("access", "drive", `{"appId":"drive","groups":[{"groupId":"`+dept+`","allow":true}],"people":[{"userId":"`+noura+`","allow":false,"until":"`+later+`"},{"userId":"`+omar+`","allow":true,"until":null}]}`)})
	want(t, c, "drive", noura, false, "no_access")
	want(t, c, "drive", omar, true, "")
	if d := c.MayOpen("drive", noura, now.Add(2*time.Hour)); !d.Allowed {
		t.Errorf("after her entry ran out the department lets her in again: %+v", d)
	}
	// An allowing entry that runs out says when, when nothing else lets the person in.
	c.Apply([]Change{ch("access", "drive", `{"appId":"drive","groups":[],"people":[{"userId":"`+omar+`","allow":true,"until":"`+later+`"}]}`)})
	if d := c.MayOpen("drive", omar, now.Add(2*time.Hour)); d.Allowed || d.EndedAt == nil || d.EndedAt.Format(time.RFC3339) != later {
		t.Errorf("after his access ran out: %+v", d)
	}
	if d := c.MayOpen("drive", omar, now); !d.Allowed || d.EndedAt != nil {
		t.Errorf("before his access ran out: %+v", d)
	}
	c.Apply([]Change{ch("access", "drive", `{"appId":"drive","groups":[{"groupId":"`+dept+`","allow":true}],"people":[{"userId":"`+noura+`","allow":false,"until":"`+later+`"},{"userId":"`+omar+`","allow":true,"until":null}]}`)})

	// An app's own navigation: the other apps the person may open now, where they are, and nothing about the rest.
	c.Apply([]Change{ch("app", "meet", `{"id":"meet","state":"on","core":false,"url":"/meet/"}`), ch("app", "drive", `{"id":"drive","state":"on","core":false,"url":"/drive/","address":"https://drive.example"}`)})
	if l := c.LinksFor(omar, "meet", now); len(l) != 1 || l[0] != (AppLink{ID: "drive", URL: "https://drive.example/"}) {
		t.Errorf("from Meet he can go to Drive: %+v", l)
	}
	if l := c.LinksFor(omar, "drive", now); l == nil || len(l) != 0 {
		t.Errorf("he may not open Meet, and the app he is in is not another app: %#v", l)
	}
	if l := c.LinksFor(noura, "meet", now); len(l) != 0 {
		t.Errorf("Drive is blocked for her: %+v", l)
	}

	// Leaving the last group, maintenance, the app off, suspension, deletion.
	c.Apply([]Change{person(noura, "active", "")})
	if d := c.MayOpen("drive", noura, now.Add(2*time.Hour)); d.Allowed {
		t.Error("she left the department and still gets in")
	}
	c.Apply([]Change{ch("app", "drive", `{"id":"drive","state":"maintenance","core":false}`)})
	want(t, c, "drive", omar, false, "maintenance")
	if l := c.AppsFor(omar, now); len(l) != 1 || !l[0].Maintenance {
		t.Errorf("in maintenance the launcher shows it as such: %+v", l)
	}
	if l := c.LinksFor(omar, "meet", now); len(l) != 0 {
		t.Errorf("in maintenance it can't be opened from another app: %+v", l)
	}
	c.Apply([]Change{ch("app", "drive", `{"id":"drive","state":"off","core":false}`)})
	want(t, c, "drive", omar, false, "app_off")
	if l := c.AppsFor(omar, now); len(l) != 0 {
		t.Errorf("an app that is off is not listed: %+v", l)
	}
	c.Apply([]Change{ch("app", "drive", `{"id":"drive","state":"on","core":false}`), person(omar, "suspended", "")})
	want(t, c, "drive", omar, false, "suspended")
	if l := c.AppsFor(omar, now); len(l) != 0 {
		t.Errorf("a suspended person sees no apps: %+v", l)
	}
	c.Apply([]Change{ch("user", omar, `{"id":"`+omar+`","status":"deleted"}`)})
	want(t, c, "drive", omar, false, "deleted")
	c.Apply([]Change{ch("user", omar, "null")})
	want(t, c, "drive", omar, false, "unknown_person")
}

func TestGroupsOf(t *testing.T) {
	c := world(t)
	if got := c.GroupsOf(fahad); len(got) != 3 || got[0] != all || got[1] != team || got[2] != inner {
		t.Errorf("fahad is in everyone, inner and (through it) team: %v", got)
	}
	// A deleted person is in no group, even "everyone".
	c.Apply([]Change{ch("user", fahad, `{"id":"`+fahad+`","status":"deleted"}`)})
	if got := c.GroupsOf(fahad); len(got) != 0 {
		t.Errorf("a deleted person is in groups: %v", got)
	}
	// A cycle can't hang the walk.
	c.Apply([]Change{ch("group", team, `{"id":"`+team+`","name":"Team","kind":"manual","parentId":"`+inner+`"}`), person(fahad, "active", "")})
	if got := c.GroupsOf(fahad); len(got) != 3 {
		t.Errorf("with a cycle: %v", got)
	}
}

// fakeAdmin serves a feed from a list, a page at a time, and can be switched off.
type fakeAdmin struct {
	mu      sync.Mutex
	changes []Change
	down    bool
	secret  string
}

func (f *fakeAdmin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+f.secret || r.URL.Path != "/internal/v1/directory/changes" {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	var out page
	out.Next = after
	for _, c := range f.changes {
		if c.Seq > after {
			if len(out.Changes) == 2 { // small pages, so that "more" is exercised
				out.More = true
				break
			}
			out.Changes = append(out.Changes, c)
			out.Next = c.Seq
		}
	}
	if out.Changes == nil {
		out.Changes = []Change{}
	}
	json.NewEncoder(w).Encode(out)
}

func (f *fakeAdmin) add(cs ...Change) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range cs {
		c.Seq = int64(len(f.changes) + 1)
		f.changes = append(f.changes, c)
	}
}

func TestReader(t *testing.T) {
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testkit.Postgres(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, Schema); err != nil {
		t.Fatal(err)
	}
	admin := &fakeAdmin{secret: "a-secret-of-at-least-thirty-two-characters"}
	srv := httptest.NewServer(admin)
	defer srv.Close()
	admin.add(person(noura, "active", ""), ch("group", team, `{"id":"`+team+`","name":"Team","kind":"manual"}`),
		ch("membership", team, `{"groupId":"`+team+`","members":[{"userId":"`+noura+`"}]}`),
		ch("app", "drive", `{"id":"drive","state":"on"}`), ch("access", "drive", `{"appId":"drive","groups":[{"groupId":"`+team+`","allow":true}],"people":[]}`))

	r := &Reader{Copy: NewCopy(), Pool: pool, Feed: srv.URL, Secret: admin.secret}
	if err := r.Load(ctx); err != nil || r.Ready() {
		t.Fatalf("a product that never read is not ready: %v", err)
	}
	for more := true; more; {
		if more, err = r.Step(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if !r.Ready() || !r.Copy.MayOpen("drive", noura, time.Now()).Allowed {
		t.Fatal("after reading everything she may open Drive")
	}

	// Removed from the group: the next read refuses her.
	admin.add(ch("membership", team, `{"groupId":"`+team+`","members":[]}`))
	if _, err := r.Step(ctx); err != nil {
		t.Fatal(err)
	}
	if r.Copy.MayOpen("drive", noura, time.Now()).Allowed {
		t.Fatal("she left the group and may still open Drive")
	}
	admin.add(ch("membership", team, `{"groupId":"`+team+`","members":[{"userId":"`+noura+`"}]}`))
	r.Step(ctx)

	// Admin goes down; a restarted product decides from what it kept.
	admin.mu.Lock()
	admin.down = true
	admin.mu.Unlock()
	if _, err := r.Step(ctx); err == nil {
		t.Fatal("a failed read is reported")
	}
	again := &Reader{Copy: NewCopy(), Pool: pool, Feed: srv.URL, Secret: admin.secret}
	if err := again.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if !again.Ready() || !again.Copy.MayOpen("drive", noura, time.Now()).Allowed {
		t.Fatal("after a restart with Admin down the kept copy decides")
	}

	// A wrong secret is refused by Admin, and the copy stays as it was.
	admin.mu.Lock()
	admin.down = false
	admin.mu.Unlock()
	wrong := &Reader{Copy: NewCopy(), Pool: pool, Feed: srv.URL, Secret: "wrong"}
	if _, err := wrong.Step(ctx); err == nil {
		t.Fatal("a wrong secret was accepted")
	}
}

func TestQuotaFor(t *testing.T) {
	c := world(t)
	if q := c.QuotaFor(noura); q != nil {
		t.Errorf("no quota anywhere: %v", *q)
	}
	must := func(changes ...Change) {
		t.Helper()
		if err := c.Apply(changes); err != nil {
			t.Fatal(err)
		}
	}
	// The department's, then the groups' (the largest wins, nested groups count), then the person's own.
	must(ch("department", sales, `{"id":"`+sales+`","nameEn":"Sales","nameAr":"المبيعات","quotaBytes":1000}`))
	if q := c.QuotaFor(noura); q == nil || *q != 1000 {
		t.Errorf("department: %v", q)
	}
	must(ch("group", all, `{"id":"`+all+`","name":"Everyone","kind":"everyone","quotaBytes":500}`),
		ch("group", team, `{"id":"`+team+`","name":"Team","kind":"manual","quotaBytes":800}`),
		ch("membership", inner, `{"groupId":"`+inner+`","members":[{"userId":"`+noura+`","role":"member"}]}`))
	if q := c.QuotaFor(noura); q == nil || *q != 800 {
		t.Errorf("groups: %v", q)
	}
	if q := c.QuotaFor(omar); q == nil || *q != 500 {
		t.Errorf("everyone: %v", q)
	}
	must(ch("user", noura, `{"id":"`+noura+`","status":"active","departmentId":"`+sales+`","quotaBytes":200}`))
	if q := c.QuotaFor(noura); q == nil || *q != 200 {
		t.Errorf("own: %v", q)
	}
	if q := c.QuotaFor("01900000-0000-7000-8000-00000000ffff"); q != nil {
		t.Errorf("unknown person: %v", *q)
	}
}
