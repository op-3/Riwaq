package providers

import "testing"

// A secret or a sign-in answer never crosses a network in the clear, except where Riwaq itself has no TLS.
func TestAddress(t *testing.T) {
	https, plain := &Service{issuer: "https://id.wahat.example/realms/riwaq"}, &Service{issuer: "http://localhost:58080/realms/riwaq"}
	for _, c := range []struct {
		s        *Service
		in, want string
	}{
		{https, "https://id.gov.example/token", ""},
		{https, "http://id.gov.example/token", "needs_https"},
		{plain, "http://localhost:9000/token", ""},
		{https, "file:///etc/passwd", "unknown_url"},
		{plain, "ldap://id.gov.example", "needs_https"},
		{https, "https://user:pw@id.gov.example/token", "unknown_url"},
		{https, "id.gov.example/token", "unknown_url"},
		{https, "", "required"},
	} {
		if got := c.s.address(c.in, true); got != c.want {
			t.Errorf("%s (issuer %s): %q, want %q", c.in, c.s.issuer, got, c.want)
		}
	}
	if got := https.address("", false); got != "" {
		t.Errorf("an optional address: %q", got)
	}
}
