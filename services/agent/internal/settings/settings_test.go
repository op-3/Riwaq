package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	good := map[string]string{"layout": "single-domain", "site": "workspace.wahat.example", "tls": "auto", "email": "it@wahat.example", "lang": "ar"}
	in, err := Parse(good)
	if err != nil {
		t.Fatal(err)
	}
	e := in.Env()
	for k, v := range map[string]string{"RIWAQ_CADDYFILE": "single-domain.caddy", "ADMIN_URL": "https://workspace.wahat.example/admin", "SSO_URL": "https://workspace.wahat.example/sso",
		"SSO_PATH": "/sso", "RIWAQ_TLS": "it@wahat.example", "DEFAULT_LANG": "ar", "PORTAL_URL": "https://workspace.wahat.example", "RIWAQ_HOME": "https://workspace.wahat.example/", "RIWAQ_PORTAL_HOST": ""} {
		if e[k] != v {
			t.Errorf("%s = %q, want %q", k, e[k], v)
		}
	}
	sub, err := Parse(map[string]string{"layout": "subdomains", "adminHost": "admin.wahat.example", "ssoHost": "id.wahat.example", "portalHost": "portal.wahat.example", "tls": "own", "lang": "en", "port": "8443"})
	if err != nil {
		t.Fatal(err)
	}
	if e := sub.Env(); e["ADMIN_URL"] != "https://admin.wahat.example:8443" || e["SSO_PATH"] != "" || e["RIWAQ_TLS"] != "/certs/site.pem /certs/site.key" || e["RIWAQ_SITE"] != "" ||
		e["PORTAL_URL"] != "https://portal.wahat.example:8443" || e["RIWAQ_PORTAL_HOST"] != "portal.wahat.example" || e["RIWAQ_HOME"] != "https://portal.wahat.example:8443/" {
		t.Errorf("subdomains: %v", e)
	}
	with := func(k, v string) map[string]string {
		m := map[string]string{}
		for a, b := range good {
			m[a] = b
		}
		m[k] = v
		return m
	}
	// Each of these would change Compose or Caddy's configuration, or is simply wrong.
	for name, p := range map[string]map[string]string{
		"newline":        with("site", "a.example\nRIWAQ_ADMIN_IMAGE=evil"),
		"caddy block":    with("site", "a.example { respond 200 }"),
		"placeholder":    with("site", "{$SESSION_KEY}.example"),
		"no dot":         with("site", "localhost"),
		"upper case":     with("site", "Workspace.example"),
		"ip":             with("site", "203.0.113.5"),
		"port in host":   with("site", "a.example:8443"),
		"unknown key":    with("image", "x"),
		"bad email":      with("email", "it@wahat.example\nx"),
		"named email":    with("email", "IT <it@wahat.example>"),
		"bad layout":     with("layout", "multi"),
		"bad tls":        with("tls", "internal"),
		"bad lang":       with("lang", "fr"),
		"bad port":       with("port", "0"),
		"email with own": with("tls", "own"),
		"site in sub":    {"layout": "subdomains", "site": "a.example", "adminHost": "admin.a.example", "ssoHost": "id.a.example", "portalHost": "portal.a.example", "tls": "own", "lang": "en"},
		"same hosts":     {"layout": "subdomains", "adminHost": "a.example", "ssoHost": "a.example", "portalHost": "p.example", "tls": "own", "lang": "en"},
		"no portal":      {"layout": "subdomains", "adminHost": "admin.a.example", "ssoHost": "id.a.example", "tls": "own", "lang": "en"},
		"portal twice":   {"layout": "subdomains", "adminHost": "admin.a.example", "ssoHost": "id.a.example", "portalHost": "id.a.example", "tls": "own", "lang": "en"},
		"portal in one":  with("portalHost", "portal.a.example"),
		"host in single": with("adminHost", "admin.a.example"),
	} {
		if _, err := Parse(p); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestUpdate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "riwaq.env")
	os.WriteFile(path, []byte("# written by the installer\nRIWAQ_ADMIN_IMAGE=ghcr.io/x/admin@sha256:aa\nRIWAQ_SETUP_SITES=https://203.0.113.5\nADMIN_URL=old\n"), 0o600)
	if err := Update(path, map[string]string{"ADMIN_URL": "https://a.example/admin", "SSO_PATH": "/sso"}, "RIWAQ_SETUP_SITES"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if want := "# written by the installer\nRIWAQ_ADMIN_IMAGE=ghcr.io/x/admin@sha256:aa\nADMIN_URL=https://a.example/admin\nSSO_PATH=/sso\n"; string(raw) != want {
		t.Errorf("got\n%s", raw)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 && os.PathSeparator == '/' {
		t.Errorf("mode %v", info.Mode())
	}
	for _, bad := range []map[string]string{{"A": "x\nB=y"}, {"lower": "x"}, {"A": "{$X}"}, {"A": strings.Repeat("a", 600)}} {
		if Update(path, bad) == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestGet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "riwaq.env")
	if v, err := Get(path, "RIWAQ_SITE"); v != "" || err != nil {
		t.Fatalf("no file: %q %v", v, err)
	}
	os.WriteFile(path, []byte("# RIWAQ_SITE=commented\nRIWAQ_SITE_X=no\r\nRIWAQ_SITE=wahat.example\r\n"), 0o600)
	if v, err := Get(path, "RIWAQ_SITE"); v != "wahat.example" || err != nil {
		t.Errorf("got %q %v", v, err)
	}
}
