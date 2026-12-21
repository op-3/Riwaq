package mail

import (
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	netmail "net/mail"
	"strings"
	"testing"
	"time"
)

func TestCompose(t *testing.T) {
	from := netmail.Address{Name: "رِواق", Address: "riwaq@example.com"}
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	ics := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\nUID:x@riwaq\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	read := func(raw string) *netmail.Message {
		t.Helper()
		m, err := netmail.ReadMessage(strings.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	decode := func(r io.Reader) string {
		t.Helper()
		b, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, r))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	// Text alone stays one part, as before.
	m := read(compose(from, Message{To: "a@example.com", Subject: "اجتماع", Text: "مرحبا"}, now, "id1"))
	if ct := m.Header.Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Fatalf("text alone: %s", ct)
	}
	if s, _ := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject")); s != "اجتماع" {
		t.Fatalf("subject: %q", s)
	}
	if decode(m.Body) != "مرحبا" {
		t.Fatal("text body")
	}

	// With HTML and an invitation: three alternatives, text first, the calendar with its method.
	m = read(compose(from, Message{To: "a@example.com", Subject: "Weekly", Text: "plain", HTML: "<p>html</p>", Calendar: ics}, now, "id2"))
	mt, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/alternative" {
		t.Fatalf("multipart: %s %v", mt, err)
	}
	r := multipart.NewReader(m.Body, params["boundary"])
	want := []struct{ ct, body string }{
		{"text/plain; charset=utf-8", "plain"},
		{"text/html; charset=utf-8", "<p>html</p>"},
		{"text/calendar; charset=utf-8; method=REQUEST", ics},
	}
	for i, w := range want {
		p, err := r.NextPart()
		if err != nil {
			t.Fatalf("part %d: %v", i, err)
		}
		if p.Header.Get("Content-Type") != w.ct || p.Header.Get("Content-Transfer-Encoding") != "base64" {
			t.Fatalf("part %d: %v", i, p.Header)
		}
		if got := decode(p); got != w.body {
			t.Fatalf("part %d body: %q", i, got)
		}
	}
	if _, err := r.NextPart(); err != io.EOF {
		t.Fatalf("no more parts: %v", err)
	}
	if CalendarMethod(strings.Replace(ics, "REQUEST", "CANCEL", 1)) != "CANCEL" || CalendarMethod("BEGIN:VCALENDAR\r\n") != "" {
		t.Fatal("calendar method")
	}
}
