package installed_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	. "riwaq/admin/internal/installed"
	"riwaq/admin/internal/testdb"
	"riwaq/common/httpx"
)

func code(err error) string {
	var e *httpx.Error
	if errors.As(err, &e) {
		for k, v := range e.Fields {
			return k + ":" + v
		}
		return e.Code
	}
	if err != nil {
		return err.Error()
	}
	return "ok"
}

// TestAccess walks through who can open an app: groups, nesting, a person's own setting, time limits and the app's state.
func TestAccess(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	s := New(pool)
	actor := func(id uuid.UUID) *authz.Actor {
		return testdb.Actor(t, pool, authz.Actor{ID: id, Name: "Tester", AuthTime: time.Now()})
	}
	root := actor(testdb.Admin(t, pool, "root@x.example", "super_admin", nil))
	viewer := actor(testdb.Admin(t, pool, "people-admin@x.example", "user_admin", nil)) // may see apps, not change them
	expect := func(what, want string, err error) {
		t.Helper()
		if got := code(err); got != want {
			t.Errorf("%s: got %s, want %s", what, got, want)
		}
	}
	one := func(sql string, args ...any) (id uuid.UUID) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	person := func(name, status string) uuid.UUID {
		return one(`INSERT INTO users (email, first_name, last_name, status, deleted_at) VALUES ($1 || '@x.example', $1, 'Test', $2, CASE WHEN $2 = 'deleted' THEN now() END) RETURNING id`, name, status)
	}
	count := func(sql string, args ...any) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	amal, badr, dana, sami := person("amal", "active"), person("badr", "active"), person("dana", "active"), person("sami", "suspended")
	ines, gone := person("ines", "invited"), person("gone", "deleted") // invited: has not signed in yet
	team := one(`INSERT INTO groups (name) VALUES ('Team') RETURNING id`)
	inner := one(`INSERT INTO groups (name, parent_id) VALUES ('Inner', $1) RETURNING id`, team) // its members count as members of Team
	everyone := one(`SELECT id FROM groups WHERE kind = 'everyone'`)
	for g, u := range map[uuid.UUID][]uuid.UUID{team: {amal, sami, ines, gone}, inner: {badr}} {
		for _, id := range u {
			if _, err := pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, g, id); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Installed by the installer, not by a person.
	if err := s.Register(ctx, "admin", "1.4.2", Manifest{URL: "/admin/"}, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(ctx, "sso", "", Manifest{}, true); err != nil {
		t.Fatal(err)
	}
	drive := Manifest{URL: "/drive/", Needs: []Need{{ID: "admin", Version: "1.4"}, {ID: "sso", Version: "1.4"}, {ID: "postgresql"}, {ID: "portal", Version: "1.10"}}}
	if err := s.Register(ctx, "drive", "1.4.2", drive, false); err != nil {
		t.Fatal(err)
	}
	for what, err := range map[string]error{
		"an ID that could be a path": s.Register(ctx, "../etc", "1", Manifest{}, false),
		"an address elsewhere":       s.Register(ctx, "mail", "1", Manifest{URL: "https://evil.example/"}, false),
		"a script as address":        s.Register(ctx, "mail", "1", Manifest{URL: "javascript:alert(1)"}, false),
	} {
		if err == nil {
			t.Errorf("registered with %s", what)
		}
	}
	// Telling it again changes nothing, so the other products hear nothing.
	before := count(`SELECT count(*) FROM directory_changes WHERE entity = 'app'`)
	if err := s.Register(ctx, "drive", "1.4.2", drive, false); err != nil {
		t.Fatal(err)
	}
	if after := count(`SELECT count(*) FROM directory_changes WHERE entity = 'app'`); after != before {
		t.Errorf("registering the same again wrote %d changes", after-before)
	}

	can := func(what string, want map[uuid.UUID]bool) {
		t.Helper()
		n := 0
		for id, w := range want {
			got, err := s.CanOpen(ctx, "drive", id)
			if err != nil {
				t.Fatal(err)
			}
			if got != w {
				t.Errorf("%s: %s can open = %v, want %v", what, id, got, w)
			}
		}
		d, err := s.Get(ctx, root, "drive")
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []uuid.UUID{amal, badr, dana, sami, root.ID, viewer.ID, ines, gone} {
			if got, _ := s.CanOpen(ctx, "drive", id); got {
				n++
			}
		}
		if d.State == "on" && int(*d.People) != n {
			t.Errorf("%s: the page says %d people, %d can open", what, *d.People, n)
		}
	}
	all := func(a, b, d, sm, r bool) map[uuid.UUID]bool {
		return map[uuid.UUID]bool{amal: a, badr: b, dana: d, sami: sm, root.ID: r}
	}

	can("nothing decided", all(false, false, false, false, false))

	_, err := s.SetGroup(ctx, root, "drive", team, true)
	expect("Team gets access", "ok", err)
	can("Team: members and members of a group inside it, but nobody suspended", all(true, true, false, false, false))
	// Someone invited may open it at their first sign-in. Someone deleted may not, whatever group still lists them.
	for id, want := range map[uuid.UUID]bool{ines: true, gone: false} {
		if got, err := s.CanOpen(ctx, "drive", id); err != nil || got != want {
			t.Errorf("invited or deleted member %s: can open = %v (%v), want %v", id, got, err, want)
		}
	}

	_, err = s.SetPerson(ctx, root, "drive", amal, false, nil)
	expect("Amal is blocked", "ok", err)
	can("the personal setting wins over the group", all(false, true, false, false, false))

	soon := time.Now().Add(time.Hour)
	_, err = s.SetPerson(ctx, root, "drive", dana, true, &soon)
	expect("Dana for an hour", "ok", err)
	can("someone outside every group, with their own access", all(false, true, true, false, false))
	// A person's page says the same, and why.
	for id, want := range map[uuid.UUID]string{amal: "false blocked false", badr: "true  false", dana: "true own true", sami: "false  false"} {
		rows, err := db.New(pool).PersonApps(ctx, id)
		if err != nil || len(rows) != 1 || rows[0].ID != "drive" {
			t.Fatalf("apps of %s: %v %v", id, rows, err)
		}
		if got := fmt.Sprintf("%v %s %v", rows[0].Allowed, rows[0].Own, rows[0].Until != nil); got != want {
			t.Errorf("apps of %s: %q, want %q", id, got, want)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE app_access SET until = now() - interval '1 second' WHERE user_id = $1`, dana); err != nil {
		t.Fatal(err)
	}
	can("the hour is over", all(false, true, false, false, false))
	d, _ := s.Get(ctx, root, "drive")
	for _, p := range d.Persons {
		if p.ID == dana && !p.Expired {
			t.Error("Dana's ended access is not shown as ended")
		}
	}
	// Blocked until a time makes no sense, and a time that has passed is a mistake.
	past := time.Now().Add(-time.Minute)
	_, err = s.SetPerson(ctx, root, "drive", dana, true, &past)
	expect("until a time that has passed", "until:past", err)
	_, err = s.SetPerson(ctx, root, "drive", dana, false, &soon)
	expect("blocked until", "until:only_with_access", err)

	_, err = s.SetGroup(ctx, root, "drive", team, false)
	expect("Team switched off", "ok", err)
	can("a group that is switched off gives nothing", all(false, false, false, false, false))
	if d, _ := s.Get(ctx, root, "drive"); len(d.Groups) != 1 || d.Groups[0].Allow {
		t.Errorf("the switched-off group should stay listed: %+v", d.Groups)
	}
	_, err = s.SetGroup(ctx, root, "drive", everyone, true)
	expect("everyone gets access", "ok", err)
	can("a switched-off group takes nothing away, a block does", all(false, true, true, false, true))

	// An ended personal setting that is switched back on has no end.
	_, err = s.RemovePerson(ctx, root, "drive", dana)
	expect("Dana's setting removed", "ok", err)
	_, err = s.RemovePerson(ctx, root, "drive", dana)
	expect("removed twice", "not_found", err)
	_, err = s.RemoveGroup(ctx, root, "drive", team)
	expect("Team removed", "ok", err)

	// Off and maintenance close the app for everyone. The list of who could open it stays.
	for _, state := range []string{"off", "maintenance"} {
		_, err = s.SetState(ctx, root, "drive", state)
		expect(state, "ok", err)
		can(state, all(false, false, false, false, false))
		if d, _ := s.Get(ctx, root, "drive"); *d.People != 5 {
			t.Errorf("%s: %d people would be let in, want 5", state, *d.People)
		}
	}
	_, err = s.SetState(ctx, root, "drive", "broken")
	expect("an unknown state", "state:unknown", err)
	_, err = s.SetState(ctx, root, "drive", "on")
	expect("on again", "ok", err)
	can("on again", all(false, true, true, false, true))

	// Core services can't be closed or limited here.
	_, err = s.SetState(ctx, root, "admin", "off")
	expect("turning Admin off", "core_app", err)
	_, err = s.SetGroup(ctx, root, "sso", team, false)
	expect("an access list for sign-in", "core_app", err)
	_, err = s.SetPerson(ctx, root, "admin", amal, false, nil)
	expect("blocking someone from Admin here", "core_app", err)

	// What doesn't exist.
	_, err = s.SetGroup(ctx, root, "drive", uuid.New(), true)
	expect("an unknown group", "group:unknown", err)
	_, err = s.SetPerson(ctx, root, "drive", uuid.New(), true, nil)
	expect("an unknown person", "user:unknown", err)
	_, err = s.SetState(ctx, root, "mail", "off")
	expect("an app that is not installed", "not_found", err)
	_, err = s.Get(ctx, root, "mail")
	expect("reading an app that is not installed", "not_found", err)

	// Who may do this: only someone who may change apps. Seeing is not changing, and no role sees nothing.
	_, err = s.List(ctx, viewer)
	expect("a people administrator reads the list", "ok", err)
	_, err = s.SetState(ctx, viewer, "drive", "off")
	expect("a people administrator turns Drive off", "forbidden", err)
	_, err = s.SetGroup(ctx, viewer, "drive", team, true)
	expect("a people administrator gives access", "forbidden", err)
	_, err = s.SetPerson(ctx, viewer, "drive", viewer.ID, true, nil)
	expect("a people administrator gives themselves access", "forbidden", err)
	nobody := actor(amal)
	_, err = s.List(ctx, nobody)
	expect("someone without a role reads the list", "forbidden", err)
	_, err = s.Get(ctx, nobody, "drive")
	expect("someone without a role reads an app", "forbidden", err)
	_, err = s.RemovePerson(ctx, nobody, "drive", amal)
	expect("a blocked person lifts their own block", "forbidden", err)
	can("after the refused attempts", all(false, true, true, false, true))

	// Every change is in the audit log, and refused attempts changed nothing there.
	if n := count(`SELECT count(*) FROM audit_events WHERE action LIKE 'installed.%' AND actor_id = $1`, root.ID); n != 10 {
		t.Errorf("%d audit entries for 10 changes", n)
	}
	if n := count(`SELECT count(*) FROM audit_events WHERE action LIKE 'installed.%' AND actor_id <> $1`, root.ID); n != 0 {
		t.Errorf("%d audit entries by people who changed nothing", n)
	}
	// The other products hear about every change of access.
	if n := count(`SELECT count(*) FROM directory_changes WHERE entity = 'access' AND id = 'drive'`); n < 8 {
		t.Errorf("only %d access changes in the feed", n)
	}

	// What Drive needs.
	d, err = s.Get(ctx, root, "drive")
	expect("reading Drive", "ok", err)
	met := map[string]string{}
	for _, n := range d.Needs {
		switch {
		case n.Met == nil:
			met[n.ID] = "unknown"
		case *n.Met:
			met[n.ID] = "met"
		default:
			met[n.ID] = "not met"
		}
	}
	// Sign-in reported no version, PostgreSQL is not checked, Portal is not installed.
	for id, want := range map[string]string{"admin": "met", "sso": "unknown", "postgresql": "unknown", "portal": "unknown"} {
		if met[id] != want {
			t.Errorf("need %s: %s, want %s", id, met[id], want)
		}
	}
	if err := s.Register(ctx, "portal", "1.9.3", Manifest{URL: "/"}, false); err != nil {
		t.Fatal(err)
	}
	if d, _ = s.Get(ctx, root, "drive"); *d.Needs[3].Met {
		t.Error("Portal 1.9.3 counted as 1.10 or later")
	}
	if err := s.Register(ctx, "portal", "1.10.0", Manifest{URL: "/"}, false); err != nil {
		t.Fatal(err)
	}
	if d, _ = s.Get(ctx, root, "drive"); !*d.Needs[3].Met {
		t.Error("Portal 1.10.0 not counted as 1.10 or later")
	}

	// Removing a product takes its list along. Core services can't be removed.
	expect("removing Drive", "ok", s.Unregister(ctx, "drive"))
	if n := count(`SELECT count(*) FROM app_access WHERE app_id = 'drive'`); n != 0 {
		t.Errorf("%d access rows left behind", n)
	}
	expect("removing Admin", "not_found", s.Unregister(ctx, "admin"))
}

// The installer supplies each product's full address; a manifest never can, and an address only ever reaches the
// product it was given for.
func TestAddresses(t *testing.T) {
	got, err := ParseAddresses("admin=https://admin.wahat.example, sso=https://id.wahat.example/,portal=,drive=https://wahat.example:8443/drive")
	if err != nil || len(got) != 3 || got["admin"] != "https://admin.wahat.example/" || got["sso"] != "https://id.wahat.example/" || got["drive"] != "https://wahat.example:8443/drive/" {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []string{"admin", "Admin=https://x.example", "admin=javascript:alert(1)", "admin=https://x.example/?a=b", "admin=https://user@x.example/", "admin=ftp://x.example/"} {
		if _, err := ParseAddresses(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}

	ctx, pool := context.Background(), testdb.New(t)
	s := New(pool)
	s.Addresses = got
	if err := s.Register(ctx, "admin", "1.0.0", Manifest{URL: "/"}, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(ctx, "mail", "1.0.0", Manifest{URL: "/mail/"}, false); err != nil {
		t.Fatal(err)
	}
	var admin, mail string
	pool.QueryRow(ctx, `SELECT address FROM apps WHERE id = 'admin'`).Scan(&admin)
	pool.QueryRow(ctx, `SELECT address FROM apps WHERE id = 'mail'`).Scan(&mail)
	if admin != "https://admin.wahat.example/" || mail != "" {
		t.Errorf("admin %q, mail %q", admin, mail)
	}
	// Portal reads it from the feed.
	if rows, err := db.New(pool).FeedApps(ctx, []string{"admin"}); err != nil || len(rows) != 1 || !strings.Contains(string(rows[0].Data), `"address": "https://admin.wahat.example/"`) {
		t.Errorf("feed: %v %v", rows, err)
	}
	// The version learnt later is kept when Admin starts again.
	if err := s.Register(ctx, "sso", "26.8.3", Manifest{}, true); err != nil {
		t.Fatal(err)
	}
	if err := s.RegisterKeepingVersion(ctx, "sso", Manifest{}, true); err != nil {
		t.Fatal(err)
	}
	var v string
	pool.QueryRow(ctx, `SELECT version FROM apps WHERE id = 'sso'`).Scan(&v)
	if v != "26.8.3" {
		t.Errorf("version %q", v)
	}
}
