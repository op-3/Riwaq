package notify

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/mail"
	"riwaq/admin/internal/security"
	"riwaq/admin/internal/testdb"
	"riwaq/common/httpx"
)

type fakeMail struct {
	down bool
	sent []string
}

func (f *fakeMail) SendMessage(_ context.Context, m mail.Message) error {
	if f.down {
		return httpx.E(http.StatusBadGateway, "mail_unreachable", "The mail server can't be reached.")
	}
	f.sent = append(f.sent, m.To+" | "+m.Subject+" | "+m.Text)
	return nil
}

func code(err error) string {
	if err == nil {
		return ""
	}
	return strings.SplitN(err.Error(), ":", 2)[0]
}

func TestNotifications(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	post := &fakeMail{down: true}
	s := New(pool, post, "https://riwaq.example/admin")
	sec := security.New(pool)
	sec.Tell = s.SecurityAlerts
	if _, err := pool.Exec(ctx, `INSERT INTO organization (name_en, name_ar, default_lang, time_zone) VALUES ('X', 'س', 'en', 'UTC') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	var planning uuid.UUID
	if err := pool.QueryRow(ctx, "INSERT INTO departments (name_en, name_ar) VALUES ('Planning', 'التخطيط') RETURNING id").Scan(&planning); err != nil {
		t.Fatal(err)
	}
	actor := func(email, role string, dept *uuid.UUID) *authz.Actor {
		return testdb.Actor(t, pool, authz.Actor{ID: testdb.Admin(t, pool, email, role, dept), Name: email, AuthTime: time.Now()})
	}
	root := actor("root@x.example", "super_admin", nil)
	guard := actor("guard@x.example", "security_admin", nil)
	helper := actor("users@x.example", "user_admin", nil)  // may not view Security
	actor("local@x.example", "security_admin", &planning)  // Security for one department only: not the whole picture
	gone := actor("gone@x.example", "security_admin", nil) // suspended below
	if _, err := pool.Exec(ctx, `UPDATE users SET lang = 'ar' WHERE id = $1`, guard.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET status = 'suspended' WHERE id = $1`, gone.ID); err != nil {
		t.Fatal(err)
	}
	victim := func(email string) (id uuid.UUID) {
		t.Helper()
		if err := pool.QueryRow(ctx, `INSERT INTO users (email, first_name, last_name, status) VALUES ($1, 'Tariq', 'Aziz', 'active') RETURNING id`, email).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	attempts := func(user uuid.UUID, n int, result string) {
		t.Helper()
		for range n {
			if _, err := pool.Exec(ctx, `INSERT INTO signin_events (id, at, user_id, app, session_id, ip, result) VALUES ($1, now(), $2, 'riwaq-admin', '', '203.0.113.7', $3)`, uuid.NewString(), user, result); err != nil {
				t.Fatal(err)
			}
		}
	}
	count := func(sql string, args ...any) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	detect := func() {
		t.Helper()
		if _, err := sec.Detect(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// Five failed sign-ins raise an alert; the people who may view Security for the whole organization are told once.
	tariq := victim("tariq@x.example")
	attempts(tariq, 5, "wrong")
	detect()
	detect()
	if n := count(`SELECT count(*) FROM notifications WHERE kind = 'failed_signins' AND shown`); n != 1 {
		t.Fatalf("%d notifications, want 1", n)
	}
	var to string
	if err := pool.QueryRow(ctx, `SELECT string_agg(to_address || ' ' || lang, ', ' ORDER BY to_address) FROM mail_deliveries`).Scan(&to); err != nil || to != "guard@x.example ar, root@x.example en" {
		t.Fatalf("told by email: %q %v", to, err)
	}
	// The account gets locked: told once more, and not a third time.
	attempts(tariq, 1, "locked")
	detect()
	detect()
	if n := count(`SELECT count(*) FROM notifications`); n != 2 {
		t.Errorf("%d notifications after the lock, want 2", n)
	}
	if n := count(`SELECT count(*) FROM mail_deliveries WHERE kind = 'account_locked'`); n != 2 {
		t.Errorf("%d messages about the lock, want 2", n)
	}

	// The panel follows permissions at the time of looking.
	p, err := s.Panel(ctx, root, "")
	if err != nil || len(p.Items) != 2 || p.Unread != 2 || p.Items[0].Kind != "account_locked" || !strings.Contains(string(p.Items[0].Data), `"person": "Tariq Aziz"`) || !strings.Contains(string(p.Items[0].Data), `"count": 6`) {
		t.Errorf("the super administrator's panel: %+v %v %s", p, err, p.Items[0].Data)
	}
	if p, err := s.Panel(ctx, helper, ""); err != nil || len(p.Items) != 0 || p.Unread != 0 || len(p.Topics) != 0 {
		t.Errorf("somebody who may not view Security sees: %+v %v", p, err)
	}
	if _, err := s.Panel(ctx, root, "weather"); code(err) != "invalid" {
		t.Errorf("an unknown topic: %v", err)
	}
	if err := s.MarkRead(ctx, root); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Panel(ctx, root, "security"); p.Unread != 0 || len(p.Items) != 2 || p.Items[0].Unread {
		t.Errorf("after marking all read: %+v", p)
	}
	if p, _ := s.Panel(ctx, guard, ""); p.Unread != 2 {
		t.Errorf("one person's reading marked another's as read: %+v", p)
	}

	// The mail server is down: every message waits, longer each time, and after the last attempt it is marked failed.
	for attempt := 1; attempt <= len(waits)+1; attempt++ {
		n, err := s.Deliver(ctx)
		if err != nil || n != 4 {
			t.Fatalf("attempt %d: tried %d, %v", attempt, n, err)
		}
		if again, _ := s.Deliver(ctx); attempt <= len(waits) && again != 0 {
			t.Fatalf("attempt %d was repeated at once", attempt)
		}
		want := "waiting"
		if attempt > len(waits) {
			want = "failed"
		} else if early := count(`SELECT count(*) FROM mail_deliveries WHERE run_after < now() + make_interval(secs => $1) - interval '5 seconds'`, waits[attempt-1].Seconds()); early != 0 {
			t.Errorf("attempt %d: %d messages do not wait %s", attempt, early, waits[attempt-1])
		}
		if n := count(`SELECT count(*) FROM mail_deliveries WHERE state = $1 AND attempts = $2 AND last_error = 'mail_unreachable'`, want, attempt); n != 4 {
			t.Fatalf("attempt %d: %d messages are %s", attempt, n, want)
		}
		if _, err := pool.Exec(ctx, `UPDATE mail_deliveries SET run_after = now() WHERE state = 'waiting'`); err != nil {
			t.Fatal(err)
		}
	}
	if n, _ := s.Deliver(ctx); n != 0 {
		t.Errorf("%d failed messages were tried again by themselves", n)
	}

	// The history, and sending again by hand.
	if _, _, err := s.Deliveries(ctx, helper, DeliveryFilter{Days: 7, Page: 1, PageSize: 25}); code(err) != "forbidden" {
		t.Errorf("somebody without the right reads the history: %v", err)
	}
	if _, _, err := s.Deliveries(ctx, root, DeliveryFilter{State: "lost", Days: 7, Page: 1, PageSize: 25}); code(err) != "invalid" {
		t.Errorf("an unknown status: %v", err)
	}
	rows, total, err := s.Deliveries(ctx, root, DeliveryFilter{Search: "GUARD@", State: "failed", Days: 7, Page: 1, PageSize: 1})
	if err != nil || total != 2 || len(rows) != 1 || rows[0].ToAddress != "guard@x.example" || !strings.HasPrefix(rows[0].Subject, "رِواق:") {
		t.Fatalf("history: %d %+v %v", total, rows, err)
	}
	if err := s.Resend(ctx, guard, rows[0].ID); code(err) != "forbidden" {
		t.Errorf("somebody without the right sends again: %v", err)
	}
	post.down = false
	if err := s.Resend(ctx, root, rows[0].ID); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Deliver(ctx); err != nil || n != 1 || len(post.sent) != 1 {
		t.Fatalf("after sending again: %d %v %v", n, err, post.sent)
	}
	if !strings.HasPrefix(post.sent[0], "guard@x.example | رِواق:") || !strings.Contains(post.sent[0], "https://riwaq.example/admin/security/alerts/") {
		t.Errorf("the message: %s", post.sent[0])
	}
	if err := s.Resend(ctx, root, rows[0].ID); code(err) != "not_failed" {
		t.Errorf("a delivered message is sent again: %v", err)
	}
	if n := count(`SELECT count(*) FROM audit_events WHERE action = 'notification.resend' AND outcome = 'ok'`); n != 1 {
		t.Errorf("%d records of sending again, want 1", n)
	}

	// The switches. Email off: shown in Riwaq, nothing queued. In Riwaq off: remembered, so it is not raised again, and not shown.
	if _, err := s.SaveSettings(ctx, guard, Settings{}); code(err) != "forbidden" {
		t.Errorf("somebody without the right changes the settings: %v", err)
	}
	if got, err := s.Settings(ctx, root); err != nil || !got.Security.InApp || !got.Security.Email {
		t.Errorf("before any choice both are on: %+v %v", got, err)
	}
	if _, err := s.SaveSettings(ctx, root, Settings{Security: Channels{InApp: true, Email: false}}); err != nil {
		t.Fatal(err)
	}
	before := count(`SELECT count(*) FROM mail_deliveries`)
	attempts(victim("second@x.example"), 5, "wrong")
	detect()
	if p, _ := s.Panel(ctx, guard, ""); len(p.Items) != 3 || count(`SELECT count(*) FROM mail_deliveries`) != before {
		t.Errorf("with email off: %d shown, %d messages (were %d)", len(p.Items), count(`SELECT count(*) FROM mail_deliveries`), before)
	}
	if _, err := s.SaveSettings(ctx, root, Settings{Security: Channels{InApp: false, Email: true}}); err != nil {
		t.Fatal(err)
	}
	attempts(victim("third@x.example"), 5, "wrong")
	detect()
	detect()
	if p, _ := s.Panel(ctx, guard, ""); len(p.Items) != 3 || count(`SELECT count(*) FROM mail_deliveries`) != before+2 || count(`SELECT count(*) FROM notifications WHERE NOT shown`) != 1 {
		t.Errorf("with In Riwaq off: %d shown, %d messages (were %d)", len(p.Items), count(`SELECT count(*) FROM mail_deliveries`), before)
	}
	if n := count(`SELECT count(*) FROM audit_events WHERE action = 'settings.notifications'`); n != 2 {
		t.Errorf("%d records of changed settings, want 2", n)
	}
}
