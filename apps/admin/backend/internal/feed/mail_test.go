package feed_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"riwaq/admin/internal/feed"
	"riwaq/admin/internal/installed"
	"riwaq/admin/internal/testdb"
)

// A product hands over its email with its own secret: only its own kinds, to one plain address, each message once.
func TestProductMail(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	s, apps := feed.New(pool), installed.New(pool)
	if err := apps.Register(ctx, "meet", "1.0.0", installed.Manifest{URL: "/meet/"}, false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSecret(ctx, "meet", secret); err != nil {
		t.Fatal(err)
	}
	var lina uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (email, first_name, last_name, status) VALUES ('lina@x.example', 'Lina', 'Qasem', 'active') RETURNING id`).Scan(&lina); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	post := func(authorization string, m map[string]any) int {
		t.Helper()
		b, _ := json.Marshal(m)
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/internal/v1/mail", strings.NewReader(string(b)))
		req.Header.Set("Content-Type", "application/json")
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	ics := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\nUID:m@riwaq\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	good := func() map[string]any {
		return map[string]any{"id": uuid.NewString(), "kind": "meet.invitation", "toUser": lina.String(), "to": "lina@x.example", "lang": "ar",
			"subject": "دعوة: الاجتماع الأسبوعي", "text": "انضم", "html": "<p>انضم</p>", "calendar": ics}
	}
	if st := post("", good()); st != 401 {
		t.Fatalf("no secret: %d", st)
	}
	if st := post("Bearer "+strings.Repeat("x", 40), good()); st != 401 {
		t.Fatalf("a wrong secret: %d", st)
	}
	bad := map[string]func(m map[string]any){
		"another product's kind":    func(m map[string]any) { m["kind"] = "admin.password" },
		"a display name":            func(m map[string]any) { m["to"] = "Lina <lina@x.example>" },
		"several addresses":         func(m map[string]any) { m["to"] = "lina@x.example, b@x.example" },
		"a header in the subject":   func(m map[string]any) { m["subject"] = "Hi\r\nBcc: all@x.example" },
		"a language Riwaq lacks":    func(m map[string]any) { m["lang"] = "fr" },
		"a calendar without method": func(m map[string]any) { m["calendar"] = "BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n" },
		"no reference":              func(m map[string]any) { m["id"] = uuid.Nil.String() },
	}
	for what, change := range bad {
		m := good()
		change(m)
		if st := post("Bearer "+secret, m); st != 422 {
			t.Errorf("%s: %d", what, st)
		}
	}
	m := good()
	for range 2 {
		if st := post("Bearer "+secret, m); st != 200 {
			t.Fatalf("a good message: %d", st)
		}
	}
	guest := good()
	guest["toUser"], guest["to"] = uuid.NewString(), "guest@partner.example" // unknown to Admin: not linked
	if st := post("Bearer "+secret, guest); st != 200 {
		t.Fatalf("a guest: %d", st)
	}
	var n, linked int
	var html, calendar string
	if err := pool.QueryRow(ctx, `SELECT count(*), count(to_user), max(html), max(calendar) FROM mail_deliveries WHERE app = 'meet'`).Scan(&n, &linked, &html, &calendar); err != nil {
		t.Fatal(err)
	}
	if n != 2 || linked != 1 || html != "<p>انضم</p>" || calendar != ics {
		t.Fatalf("queued %d (linked %d), html %q", n, linked, html)
	}
}
