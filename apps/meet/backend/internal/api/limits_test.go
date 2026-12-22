package api

import (
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"riwaq/meet/internal/limit"
	"riwaq/meet/internal/meetings"
)

// Everybody in an office comes from one address. Counted together, the people of one company locked each other out
// of a meeting: the eleventh guest in ten minutes was refused.
func TestAnOfficeIsNotCountedAsOnePerson(t *testing.T) {
	s := &Server{}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "203.0.113.7:4000"
	a, b := uuid.New(), uuid.New()
	one, two, stranger := s.counted(r, meetings.Visitor{UserID: &a}), s.counted(r, meetings.Visitor{UserID: &b}), s.counted(r, meetings.Visitor{})
	if one == two || one == stranger {
		t.Errorf("counted together: %q %q %q", one, two, stranger)
	}
	if stranger != "203.0.113.7" {
		t.Errorf("a stranger is counted by address, not %q", stranger)
	}
	if perMinute := float64(limit.Guest.Max) / limit.Guest.Window.Minutes(); perMinute < 50 {
		t.Errorf("only %.0f guests a minute may come from one address", perMinute)
	}
}
