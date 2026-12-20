package webhooks

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/notify"
	"riwaq/admin/internal/security"
	"riwaq/admin/internal/testdb"
	"riwaq/common/httpx"
	"riwaq/common/seal"
)

type got struct {
	path, event, delivery, signature, body string
}

func TestWebhooks(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	box, _ := seal.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	s := New(pool, box)

	var mu sync.Mutex
	var posts []got
	answer := http.StatusNoContent
	receiver := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		posts = append(posts, got{r.URL.Path, r.Header.Get("X-Riwaq-Event"), r.Header.Get("X-Riwaq-Delivery"), r.Header.Get("X-Riwaq-Signature"), string(b)})
		status := answer
		mu.Unlock()
		if status == http.StatusFound {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte("words of the other side that Riwaq must not keep"))
	}))
	defer receiver.Close()
	s.local, s.roots = true, x509.NewCertPool()
	s.roots.AddCert(receiver.Certificate())
	received := func() []got {
		mu.Lock()
		defer mu.Unlock()
		out := posts
		posts = nil
		return out
	}
	answers := func(status int) {
		mu.Lock()
		answer = status
		mu.Unlock()
	}

	code := func(err error) string {
		if e, is := err.(*httpx.Error); is {
			return e.Code
		}
		if err != nil {
			return err.Error()
		}
		return ""
	}
	field := func(err error, name string) string {
		if e, is := err.(*httpx.Error); is {
			return e.Fields[name]
		}
		return ""
	}
	one := func(sql string, args ...any) (v string) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	deliver := func(want int) {
		t.Helper()
		if n, err := s.Deliver(ctx); err != nil || n != want {
			t.Fatalf("delivered %d, want %d: %v", n, want, err)
		}
	}
	root := testdb.Actor(t, pool, authz.Actor{ID: testdb.Admin(t, pool, "root@x.example", "super_admin", nil), Name: "Root", AuthTime: time.Now()})
	auditor := testdb.Actor(t, pool, authz.Actor{ID: testdb.Admin(t, pool, "auditor@x.example", "auditor", nil), Name: "A", AuthTime: time.Now()})

	// What is refused.
	for what, in := range map[string]Input{
		"url:needs_https": {Name: "x", URL: "http://soc.x.example/hook", Events: []string{"account.locked"}},
		"url:unknown_url": {Name: "x", URL: "https://user:pass@soc.x.example/hook", Events: []string{"account.locked"}},
		"url:required":    {Name: "x", Events: []string{"account.locked"}},
		"name:required":   {Name: " ", URL: receiver.URL, Events: []string{"account.locked"}},
		"events:required": {Name: "x", URL: receiver.URL},
		"events:unknown":  {Name: "x", URL: receiver.URL, Events: []string{"account.locked", "everything"}},
	} {
		name, reason, _ := strings.Cut(what, ":")
		if _, err := s.Create(ctx, root, in); code(err) != "invalid" || field(err, name) != reason {
			t.Errorf("%s: %v %v", what, err, field(err, name))
		}
	}
	if _, err := s.Create(ctx, auditor, Input{Name: "x", URL: receiver.URL, Events: []string{"account.locked"}}); code(err) != "forbidden" {
		t.Errorf("someone without the settings permission added a webhook: %v", err)
	}
	if _, err := s.List(ctx, auditor); code(err) != "forbidden" {
		t.Errorf("someone without the settings permission listed webhooks: %v", err)
	}

	desk, err := s.Create(ctx, root, Input{Name: " Security desk ", URL: receiver.URL + "/desk", Events: []string{"signins.failed", "account.locked", "account.locked"}})
	if err != nil {
		t.Fatal(err)
	}
	locks, err := s.Create(ctx, root, Input{Name: "Locks only", URL: receiver.URL + "/locks", Events: []string{"account.locked"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(desk.Secret, "whsec_") || len(desk.Secret) != 49 || desk.Secret == locks.Secret {
		t.Errorf("secret %q", desk.Secret)
	}
	// The secret is sealed, shown only on request, and never listed.
	if stored := one(`SELECT encode(secret, 'escape') || (SELECT string_agg(e::text, ' ') FROM audit_events e) FROM webhooks WHERE id = $1`, desk.ID); strings.Contains(stored, desk.Secret[6:]) {
		t.Error("the secret is stored in the clear")
	}
	list, err := s.List(ctx, root)
	if raw, _ := json.Marshal(list); err != nil || len(list) != 2 || list[0].Name != "Security desk" || list[0].Last != nil || strings.Contains(string(raw), "whsec_") ||
		strings.Join(list[0].Events, ",") != "account.locked,signins.failed" {
		t.Fatalf("list %s, %v", raw, err)
	}
	if secret, err := s.Secret(ctx, root, desk.ID); err != nil || secret != desk.Secret {
		t.Errorf("the secret shown is not the one made: %v", err)
	}
	key := authz.ForKey(authz.Actor{Trusted: true}, []authz.KeyGrant{{Area: "settings", Action: authz.View}, {Area: "settings", Action: authz.Change}})
	if _, err := s.Secret(ctx, key, desk.ID); code(err) != "forbidden" {
		t.Errorf("an API key read a signing secret: %v", err)
	}
	if _, err := s.Secret(ctx, auditor, desk.ID); code(err) != "forbidden" {
		t.Errorf("someone without the permission read a signing secret: %v", err)
	}

	// Something happens: each webhook that asked hears of it once, signed.
	queue := func(event string) {
		t.Helper()
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return s.Queue(ctx, db.New(tx), event, map[string]any{"account": "Tariq Aziz"}) }); err != nil {
			t.Fatal(err)
		}
	}
	queue("signins.failed")
	deliver(1)
	in := received()
	if len(in) != 1 || in[0].path != "/desk" || in[0].event != "signins.failed" {
		t.Fatalf("received %+v", in)
	}
	var sent struct {
		ID    uuid.UUID
		Event string
		At    time.Time
		Data  map[string]string
	}
	if err := json.Unmarshal([]byte(in[0].body), &sent); err != nil || sent.ID.String() != in[0].delivery || sent.Event != "signins.failed" || sent.Data["account"] != "Tariq Aziz" || time.Since(sent.At) > time.Minute {
		t.Errorf("body %s: %v", in[0].body, err)
	}
	stamp, _, _ := strings.Cut(strings.TrimPrefix(in[0].signature, "t="), ",")
	unix, _ := strconv.ParseInt(stamp, 10, 64)
	if at := time.Unix(unix, 0); time.Since(at) > time.Minute || in[0].signature != Sign(desk.Secret, at, in[0].body) || in[0].signature == Sign(locks.Secret, at, in[0].body) {
		t.Errorf("signature %q does not verify with the webhook's secret", in[0].signature)
	}
	detail, err := s.Get(ctx, root, desk.ID)
	if err != nil || len(detail.Deliveries) != 1 || detail.Deliveries[0].State != "sent" || *detail.Deliveries[0].Status != 204 || detail.Deliveries[0].Attempts != 1 || detail.Deliveries[0].DoneAt == nil {
		t.Fatalf("detail %+v, %v", detail.Deliveries, err)
	}
	deliver(0) // nothing is sent twice
	queue("account.locked")
	deliver(2)
	if in := received(); len(in) != 2 || in[0].path == in[1].path {
		t.Errorf("received %+v", in)
	}

	// The other side fails: wait and try again, five times, then give up. Its words are not kept.
	answers(http.StatusInternalServerError)
	queue("signins.failed")
	for attempt := 1; attempt <= 6; attempt++ {
		deliver(1)
		var state, reason string
		var status, attempts int
		var wait float64
		if err := pool.QueryRow(ctx, `SELECT state, status, attempts, last_error, extract(epoch FROM run_after - now()) FROM webhook_deliveries WHERE webhook_id = $1 ORDER BY created_at DESC, id DESC LIMIT 1`, desk.ID).
			Scan(&state, &status, &attempts, &reason, &wait); err != nil {
			t.Fatal(err)
		}
		wantState, wantWait := "waiting", 0.0
		if attempt == 6 {
			wantState = "failed"
		} else {
			wantWait = waits[attempt-1].Seconds()
		}
		if state != wantState || status != 500 || attempts != attempt || reason != "hook_status" || wait > wantWait+1 || wait < wantWait-5 {
			t.Fatalf("attempt %d: %s %d after %d attempts, %q, waits %.0f s", attempt, state, status, attempts, reason, wait)
		}
		deliver(0) // not before its time
		exec(`UPDATE webhook_deliveries SET run_after = now() WHERE state = 'waiting'`)
	}
	deliver(0)
	if n := len(received()); n != 6 {
		t.Errorf("posted %d times, want 6", n)
	}
	if all := one(`SELECT string_agg(d::text, ' ') FROM webhook_deliveries d`); strings.Contains(all, "words of the other side") {
		t.Error("the receiver's answer was stored")
	}
	if list, _ := s.List(ctx, root); list[0].Last == nil || list[0].Last.State != "failed" || *list[0].Last.Status != 500 || list[0].Last.Error != "hook_status" {
		t.Errorf("last delivery %+v", list[0].Last)
	}

	// A redirect is not followed.
	answers(http.StatusFound)
	if err := s.Test(ctx, root, locks.ID); err != nil {
		t.Fatal(err)
	}
	deliver(1)
	if in := received(); len(in) != 1 || in[0].path != "/locks" || in[0].event != "test" {
		t.Errorf("a redirect was followed: %+v", in)
	}
	if last := one(`SELECT last_error || ' ' || status FROM webhook_deliveries WHERE webhook_id = $1 ORDER BY created_at DESC, id DESC LIMIT 1`, locks.ID); last != "hook_status 302" {
		t.Errorf("a redirect ended as %q", last)
	}
	exec(`DELETE FROM webhook_deliveries`)
	answers(http.StatusOK)

	// A certificate that can't be verified, and an address on this machine, are refused.
	trusted := s.roots
	s.roots = nil
	if err := s.Test(ctx, root, locks.ID); err != nil {
		t.Fatal(err)
	}
	deliver(1)
	if last := one(`SELECT last_error FROM webhook_deliveries`); last != "hook_certificate" {
		t.Errorf("an unverified certificate ended as %q", last)
	}
	s.roots, s.local = trusted, false
	exec(`UPDATE webhook_deliveries SET run_after = now()`)
	deliver(1)
	if last := one(`SELECT last_error FROM webhook_deliveries`); last != "hook_address" {
		t.Errorf("a post to this machine ended as %q", last)
	}
	if n := len(received()); n != 0 {
		t.Errorf("%d posts arrived that should have been refused", n)
	}
	s.local = true

	// A new secret signs from now on, also what was already waiting.
	replaced, err := s.NewSecret(ctx, root, locks.ID)
	if err != nil || replaced == locks.Secret {
		t.Fatal(err)
	}
	exec(`UPDATE webhook_deliveries SET run_after = now()`)
	deliver(1)
	in = received()
	stamp, _, _ = strings.Cut(strings.TrimPrefix(in[0].signature, "t="), ",")
	unix, _ = strconv.ParseInt(stamp, 10, 64)
	if in[0].signature != Sign(replaced, time.Unix(unix, 0), in[0].body) {
		t.Error("the post is not signed with the new secret")
	}

	// Switched off: nothing new is queued, what waits is dropped without a post, and a test is refused.
	off := false
	edit := Input{Name: "Security desk", URL: receiver.URL + "/desk", Events: []string{"account.locked"}}
	queue("account.locked")
	edit.Enabled = &off
	if err := s.Update(ctx, root, desk.ID, edit); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(ctx, auditor, desk.ID, edit); code(err) != "forbidden" {
		t.Errorf("someone without the permission changed a webhook: %v", err)
	}
	if err := s.Test(ctx, root, desk.ID); code(err) != "webhook_off" {
		t.Errorf("a test through a webhook that is off: %v", err)
	}
	queue("account.locked")
	deliver(3) // two for the webhook that is on, and the one that waited for the desk
	if in := received(); len(in) != 2 || in[0].path != "/locks" || in[1].path != "/locks" {
		t.Errorf("a webhook that is off was posted to: %+v", in)
	}
	if last := one(`SELECT state || ' ' || last_error FROM webhook_deliveries WHERE webhook_id = $1`, desk.ID); last != "failed webhook_off" {
		t.Errorf("what waited for a webhook that was switched off ended as %q", last)
	}

	// From a real alert: the security check raises it, notifications pass it on, the webhook receives it.
	exec(`DELETE FROM webhook_deliveries`)
	told := notify.New(pool, nil, "https://riwaq.example/admin")
	told.Events = s.Queue
	sec := security.New(pool)
	sec.Tell = told.SecurityAlerts
	exec(`INSERT INTO organization (name_en, name_ar, default_lang, time_zone) VALUES ('X', 'س', 'en', 'UTC') ON CONFLICT DO NOTHING`)
	if _, err := told.SaveSettings(ctx, root, notify.Settings{}); err != nil { // administrators chose to hear nothing; webhooks still do
		t.Fatal(err)
	}
	victim := one(`INSERT INTO users (email, first_name, last_name, status) VALUES ('tariq@x.example', 'Tariq', 'Aziz', 'active') RETURNING id::text`)
	for range 6 {
		exec(`INSERT INTO signin_events (id, at, user_id, app, session_id, ip, result) VALUES ($1, now(), $2, 'riwaq-admin', '', '203.0.113.7', 'wrong')`, uuid.NewString(), victim)
	}
	if _, err := sec.Detect(ctx); err != nil {
		t.Fatal(err)
	}
	deliver(0) // nobody asked for failed sign-ins any more: the desk is off and asks only for locks
	exec(`INSERT INTO signin_events (id, at, user_id, app, session_id, ip, result) VALUES ($1, now(), $2, 'riwaq-admin', '', '203.0.113.7', 'locked')`, uuid.NewString(), victim)
	if _, err := sec.Detect(ctx); err != nil {
		t.Fatal(err)
	}
	deliver(1)
	in = received()
	var alert struct {
		Event string
		Data  struct {
			AlertID, Account, Link string
			FailedAttempts         int
		}
	}
	if len(in) != 1 || json.Unmarshal([]byte(in[0].body), &alert) != nil || alert.Event != "account.locked" || alert.Data.Account != "Tariq Aziz" ||
		alert.Data.FailedAttempts < 6 || alert.Data.Link != "https://riwaq.example/admin/security/alerts/"+alert.Data.AlertID {
		t.Errorf("the alert arrived as %+v", in)
	}

	// Removing a webhook removes what it sent. Every change is recorded.
	if err := s.Delete(ctx, root, desk.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, root, desk.ID); code(err) != "not_found" {
		t.Errorf("a removed webhook is still there: %v", err)
	}
	if actions := one(`SELECT string_agg(action, ' ' ORDER BY at, id) FROM audit_events WHERE action LIKE 'webhook.%'`); actions != "webhook.create webhook.create webhook.secret_view webhook.secret_new webhook.update webhook.delete" {
		t.Errorf("recorded %q", actions)
	}
}
