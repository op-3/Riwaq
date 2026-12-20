package feed_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	. "riwaq/admin/internal/feed"
	"riwaq/admin/internal/installed"
	"riwaq/admin/internal/testdb"
)

const secret = "a-secret-of-forty-characters-for-drive-1"

func TestFeed(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	s, apps := New(pool), installed.New(pool)
	must := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	one := func(sql string, args ...any) (id uuid.UUID) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}

	// Who may read.
	for id, core := range map[string]bool{"admin": true, "sso": true, "drive": false, "portal": true} {
		if err := apps.Register(ctx, id, "1.0.0", installed.Manifest{URL: "/" + id + "/"}, core); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetSecret(ctx, "drive", "short"); err == nil {
		t.Error("a short secret was accepted")
	}
	if err := s.SetSecret(ctx, "mail", secret); err == nil {
		t.Error("a product that is not installed got a secret")
	}
	for _, id := range []string{"admin", "sso"} {
		if err := s.SetSecret(ctx, id, secret); err == nil {
			t.Errorf("%s got a secret", id)
		}
	}
	// Portal is part of every installation, and reads the directory like any product.
	if err := s.SetSecret(ctx, "portal", strings.Repeat("p", 40)); err != nil {
		t.Errorf("portal: %v", err)
	}
	if err := s.SetSecret(ctx, "drive", secret); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSecret(ctx, "portal", secret); err == nil {
		t.Error("two products share one secret")
	}
	if app, err := s.Reader(ctx, secret); err != nil || app != "drive" {
		t.Errorf("the right secret: %q, %v", app, err)
	}
	var stored string
	if err := pool.QueryRow(ctx, `SELECT encode(feed_token_hash, 'hex') FROM apps WHERE id = 'drive'`).Scan(&stored); err != nil || stored == hex.EncodeToString([]byte(secret)) || len(stored) != 64 {
		t.Errorf("the secret itself is stored (%v)", err)
	}

	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	get := func(query, authorization string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/internal/v1/directory/changes"+query, nil)
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}
	for what, authorization := range map[string]string{
		"nothing": "", "a wrong secret": "Bearer " + strings.Repeat("x", 40), "a short secret": "Bearer x", "an empty secret": "Bearer ",
		"the secret without its kind": secret, "another kind": "Basic " + secret, "the stored hash": "Bearer " + stored,
	} {
		if st, body := get("", authorization); st != 401 || strings.Contains(body, "changes") {
			t.Errorf("%s: %d %.80s", what, st, body)
		}
	}
	for _, q := range []string{"?after=-1", "?after=x", "?limit=0", "?limit=1001", "?limit=x"} {
		if st, _ := get(q, "Bearer "+secret); st != 422 {
			t.Errorf("%s: %d, want 422", q, st)
		}
	}
	// Nothing else is served on this listener.
	for _, path := range []string{"/api/v1/people", "/internal/v1/people", "/internal/v1/directory"} {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 404 {
			t.Errorf("%s: %d, want 404", path, res.StatusCode)
		}
	}

	// Things to tell about.
	dept := one(`INSERT INTO departments (name_en, name_ar) VALUES ('Planning', 'التخطيط') RETURNING id`)
	lina := one(`INSERT INTO users (email, first_name, last_name, status, department_id, keycloak_id) VALUES ('lina@x.example', 'Lina', 'Qasem', 'active', $1, 'kc-lina') RETURNING id`, dept)
	omar := one(`INSERT INTO users (email, first_name, last_name, status) VALUES ('omar@x.example', 'Omar', 'Zaid', 'active') RETURNING id`)
	team := one(`INSERT INTO groups (name) VALUES ('Team') RETURNING id`)
	old := one(`INSERT INTO groups (name) VALUES ('Old') RETURNING id`)
	must(`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($1, $3)`, team, lina, omar)
	must(`INSERT INTO app_access (app_id, group_id) VALUES ('drive', $1)`, team)
	must(`INSERT INTO app_access (app_id, user_id, allow) VALUES ('drive', $1, false)`, omar)
	must(`UPDATE users SET job_title = 'Planner' WHERE id = $1`, lina)
	must(`UPDATE users SET job_title = 'Senior planner' WHERE id = $1`, lina)
	must(`UPDATE users SET status = 'deleted', deleted_at = now() WHERE id = $1`, omar)
	must(`DELETE FROM groups WHERE id = $1`, old)
	must(`UPDATE apps SET state = 'maintenance' WHERE id = 'drive'`)

	// Read everything in small pages, as a product would.
	type change struct {
		Seq    int64
		Entity string
		ID     string
		Data   map[string]any
	}
	var position int64 // where the last reading ended
	readFrom := func(after int64, limit int) (map[string]change, []string) {
		t.Helper()
		now, order := map[string]change{}, []string{}
		for range 500 {
			st, body := get(fmt.Sprintf("?after=%d&limit=%d", after, limit), "Bearer "+secret)
			if st != 200 {
				t.Fatalf("reading: %d %s", st, body)
			}
			for _, banned := range []string{"feed_token", "feedToken", "kc-lina", "keycloak", stored} {
				if strings.Contains(body, banned) {
					t.Fatalf("the feed gives away %q", banned)
				}
			}
			var page struct {
				Changes []change
				Next    int64
				More    bool
			}
			if err := json.Unmarshal([]byte(body), &page); err != nil {
				t.Fatal(err)
			}
			for _, c := range page.Changes {
				if c.Seq <= after {
					t.Fatalf("entry %d came after %d", c.Seq, after)
				}
				now[c.Entity+" "+c.ID] = c
				order = append(order, c.Entity+" "+c.ID)
			}
			if page.Next < after {
				t.Fatalf("the feed went back from %d to %d", after, page.Next)
			}
			after = page.Next
			if position = after; !page.More {
				return now, order
			}
		}
		t.Fatal("the feed never ended")
		return nil, nil
	}
	read := func(limit int) (map[string]change, []string) { return readFrom(0, limit) }
	check := func(what string, got map[string]change) {
		t.Helper()
		l := got["user "+lina.String()].Data
		if l["email"] != "lina@x.example" || l["jobTitle"] != "Senior planner" || l["departmentId"] != dept.String() || l["status"] != "active" {
			t.Errorf("%s: Lina as %v", what, l)
		}
		// Someone deleted: that fact and nothing about them.
		if o := got["user "+omar.String()].Data; o["status"] != "deleted" || len(o) != 2 {
			t.Errorf("%s: deleted Omar as %v", what, o)
		}
		if g := got["group "+team.String()].Data; g["name"] != "Team" || g["kind"] != "manual" {
			t.Errorf("%s: Team as %v", what, g)
		}
		if c, ok := got["group "+old.String()]; !ok || c.Data != nil {
			t.Errorf("%s: a removed group should be told as gone: %v %v", what, ok, c.Data)
		}
		if m, _ := got["membership "+team.String()].Data["members"].([]any); len(m) != 2 {
			t.Errorf("%s: Team's members as %v", what, got["membership "+team.String()].Data)
		}
		if d := got["department "+dept.String()].Data; d["nameAr"] != "التخطيط" {
			t.Errorf("%s: the department as %v", what, d)
		}
		if a := got["app drive"].Data; a["state"] != "maintenance" || a["url"] != "/drive/" || a["core"] != false {
			t.Errorf("%s: Drive as %v", what, a)
		}
		acc := got["access drive"].Data
		groups, _ := acc["groups"].([]any)
		people, _ := acc["people"].([]any)
		if len(groups) != 1 || len(people) != 1 || people[0].(map[string]any)["allow"] != false || groups[0].(map[string]any)["groupId"] != team.String() {
			t.Errorf("%s: access to Drive as %v", what, acc)
		}
	}
	whole, order := read(1000)
	check("in one page", whole)
	seen := map[string]bool{}
	for _, k := range order {
		if seen[k] {
			t.Errorf("%s was told twice in one page", k)
		}
		seen[k] = true
	}
	small, _ := read(2)
	check("two at a time", small)
	if len(small) != len(whole) {
		t.Errorf("two at a time found %d things, one page %d", len(small), len(whole))
	}

	// A change that is not committed yet holds back everything after it. Otherwise a reader would move past its
	// entry before it can be seen, and never learn of it.
	read(1000)
	upToDate := position
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE groups SET name = 'Team A' WHERE id = $1`, team); err != nil {
		t.Fatal(err)
	}
	must(`UPDATE departments SET name_en = 'Planning office' WHERE id = $1`, dept) // committed, but its entry is later
	if during, _ := readFrom(upToDate, 1000); len(during) != 0 || position != upToDate {
		t.Errorf("the feed moved from %d to %d past a change that was still open: %v", upToDate, position, during)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	late, _ := readFrom(upToDate, 1000)
	if late["department "+dept.String()].Data["nameEn"] != "Planning office" || late["group "+team.String()].Data["name"] != "Team A" || len(late) != 2 {
		t.Errorf("after the commit the reader got: %v", late)
	}
	after, _ := read(1000)
	end := position

	// Clearing removes what a newer entry replaced. A fresh reader still gets everything.
	var entries, things int
	if err := pool.QueryRow(ctx, `SELECT count(*), count(DISTINCT (entity, id)) FROM directory_changes`).Scan(&entries, &things); err != nil {
		t.Fatal(err)
	}
	removed, err := s.Compact(ctx)
	if err != nil || int(removed) != entries-things || removed == 0 {
		t.Errorf("cleared %d of %d entries about %d things (%v)", removed, entries, things, err)
	}
	cleared, _ := read(3)
	if len(cleared) != len(after) {
		t.Errorf("after clearing a fresh reader finds %d things, before %d", len(cleared), len(after))
	}
	for k, c := range after {
		if fmt.Sprint(cleared[k].Data) != fmt.Sprint(c.Data) {
			t.Errorf("%s differs after clearing: %v, was %v", k, cleared[k].Data, c.Data)
		}
	}
	// A reader that was up to date before the clearing has nothing to fetch.
	if st, body := get(fmt.Sprintf("?after=%d", end), "Bearer "+secret); st != 200 || !strings.Contains(body, `"changes":[]`) {
		t.Errorf("an up-to-date reader: %d %.120s", st, body)
	}

	// A new secret replaces the old one.
	const next = "another-secret-of-forty-characters-drive"
	if err := s.SetSecret(ctx, "drive", next); err != nil {
		t.Fatal(err)
	}
	if st, _ := get("", "Bearer "+secret); st != 401 {
		t.Errorf("the old secret still works: %d", st)
	}
	if st, _ := get("", "Bearer "+next); st != 200 {
		t.Errorf("the new secret: %d", st)
	}
	// A removed product can't read any more.
	if err := apps.Unregister(ctx, "drive"); err != nil {
		t.Fatal(err)
	}
	if st, _ := get("", "Bearer "+next); st != 401 {
		t.Errorf("a removed product still reads: %d", st)
	}
}
