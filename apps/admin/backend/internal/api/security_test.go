package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"riwaq/admin/internal/security"
	"riwaq/admin/internal/testdb"
)

// A blocked address is turned away before sign-in or the API, and only the address our own proxy reports counts.
func TestBlockedAddress(t *testing.T) {
	pool := testdb.New(t)
	if _, err := pool.Exec(context.Background(), `INSERT INTO networks (kind, cidr) VALUES ('blocked', '203.0.113.0/24')`); err != nil {
		t.Fatal(err)
	}
	s := &Server{Pool: pool, Security: security.New(pool), Proxies: []netip.Prefix{netip.MustParsePrefix("172.30.0.0/16")}}
	reached := false
	h := s.notBlocked(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	for _, c := range []struct {
		what, remote, forwarded string
		blocked                 bool
	}{
		{"a blocked address through our proxy", "172.30.0.2:4000", "203.0.113.40", true},
		{"a blocked address directly", "203.0.113.9:4000", "", true},
		{"another address through our proxy", "172.30.0.2:4000", "198.51.100.7", false},
		{"a stranger who claims a blocked address is judged by their own", "198.51.100.7:4000", "203.0.113.40", false},
		{"a blocked address that claims another is still blocked", "203.0.113.9:4000", "198.51.100.7", true},
	} {
		r := httptest.NewRequest("GET", "/auth/login", nil)
		r.RemoteAddr = c.remote
		if c.forwarded != "" {
			r.Header.Set("X-Forwarded-For", c.forwarded)
		}
		w := httptest.NewRecorder()
		reached = false
		h.ServeHTTP(w, r)
		if reached == c.blocked || (c.blocked && w.Code != http.StatusForbidden) {
			t.Errorf("%s: reached %v, status %d", c.what, reached, w.Code)
		}
	}
}
