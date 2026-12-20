package security_test

import (
	"context"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	. "riwaq/admin/internal/security"
	"riwaq/admin/internal/testdb"
)

func TestAlerts(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	s := New(pool)
	actor := func(id uuid.UUID, ip string) *authz.Actor {
		return testdb.Actor(t, pool, authz.Actor{ID: id, Name: "Tester", AuthTime: time.Now(), IP: netip.MustParseAddr(ip)})
	}
	root := actor(testdb.Admin(t, pool, "root@x.example", "super_admin", nil), "10.0.0.1")
	viewer := actor(testdb.Admin(t, pool, "viewer@x.example", "auditor", nil), "10.0.0.2")
	tariq := testdb.Admin(t, pool, "tariq@x.example", "auditor", nil)
	sara := testdb.Admin(t, pool, "sara@x.example", "auditor", nil)
	n := 0
	event := func(user uuid.UUID, result, ip string, ago time.Duration) {
		t.Helper()
		n++
		if _, err := pool.Exec(ctx, `INSERT INTO signin_events (id, at, user_id, app, session_id, ip, result) VALUES ($1, now() - $2::interval, $3, 'admin', '', $4, $5)`,
			fmt.Sprint("e", n), fmt.Sprintf("%d seconds", int(ago.Seconds())), user, ip, result); err != nil {
			t.Fatal(err)
		}
	}
	detect := func(want int64) {
		t.Helper()
		if got, err := s.Detect(ctx); err != nil || got != want {
			t.Fatalf("raised %d, want %d (%v)", got, want, err)
		}
	}
	open := func() []string {
		t.Helper()
		rows, err := s.Alerts(ctx, root, false)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range rows {
			out = append(out, fmt.Sprintf("%s %s %d %s locked=%v", r.Email, r.Level, r.Count, r.Ip, r.Locked))
		}
		return out
	}
	same := func(what string, got []string, want ...string) {
		t.Helper()
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s:\n got %v\nwant %v", what, got, want)
		}
	}

	// Four wrong passwords are not an alert. Old ones and a success don't count.
	event(tariq, "ok", "10.9.9.9", 3*time.Hour)
	for i := range 4 {
		event(tariq, "wrong", "203.0.113.40", time.Duration(10-i)*time.Minute)
	}
	for range 6 {
		event(sara, "wrong", "198.51.100.1", 2*time.Hour)
	}
	detect(0)
	same("below the limit", open())

	// The fifth raises one; more attempts and a lock make it grow, not multiply.
	event(tariq, "wrong", "203.0.113.40", 5*time.Minute)
	detect(1)
	same("at the limit", open(), "tariq@x.example medium 5 203.0.113.40 locked=false")
	event(tariq, "wrong", "203.0.113.41", 4*time.Minute)
	event(tariq, "locked", "203.0.113.41", 3*time.Minute)
	detect(0)
	same("grown", open(), "tariq@x.example high 7 203.0.113.41 locked=true")

	// Who may see and close.
	if _, err := s.Alerts(ctx, viewer, false); code(err) != "forbidden" {
		t.Errorf("someone without the right lists alerts: %s", code(err))
	}
	rows, _ := s.Alerts(ctx, root, false)
	id := rows[0].ID
	if _, err := s.Alert(ctx, viewer, id); code(err) != "forbidden" {
		t.Errorf("someone without the right reads an alert: %s", code(err))
	}
	if err := s.Close(ctx, viewer, id); code(err) != "forbidden" {
		t.Errorf("someone without the right closes an alert: %s", code(err))
	}
	d, err := s.Alert(ctx, root, id)
	if err != nil {
		t.Fatal(err)
	}
	// The earlier success came from another address, so this one is new for them.
	if len(d.Events) != 7 || d.Events[0].Result != "wrong" || d.Events[6].Result != "locked" || d.SeenBefore || d.YourAddress || d.Person == "" {
		t.Errorf("details: %+v", d)
	}
	if _, err := s.Alert(ctx, root, uuid.New()); code(err) != "not_found" {
		t.Errorf("an unknown alert: %s", code(err))
	}
	// An address the person used before is said to be known; the reader's own address is pointed out.
	event(tariq, "ok", "203.0.113.41", 5*time.Hour)
	mine := actor(root.ID, "203.0.113.41")
	if d, err = s.Alert(ctx, mine, id); err != nil || !d.SeenBefore || !d.YourAddress {
		t.Errorf("a known address, read from it: %+v %v", d, err)
	}

	// Closing is recorded, happens once, and the same attempts never raise it again.
	if err := s.Close(ctx, root, id); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(ctx, root, id); code(err) != "not_found" {
		t.Errorf("closing twice: %s", code(err))
	}
	detect(0)
	same("after closing", open())
	closed, err := s.Alerts(ctx, root, true)
	if err != nil || len(closed) != 1 || closed[0].ClosedAt == nil || closed[0].ClosedByName == "" {
		t.Errorf("closed list: %+v %v", closed, err)
	}
	var recorded int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'alert.close' AND resource_id = $1`, id.String()).Scan(&recorded); err != nil || recorded != 1 {
		t.Errorf("%d records of the closing (%v)", recorded, err)
	}

	// New attempts after the closing are a new alert. (Their time is a moment ahead, so they are surely later.)
	for i := range 5 {
		event(tariq, "wrong", "203.0.113.50", -time.Duration(i+1)*time.Second)
	}
	detect(1)
	same("a new one", open(), "tariq@x.example medium 5 203.0.113.50 locked=false")
}
