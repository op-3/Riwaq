package ops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"riwaq/agent/internal/settings"
)

func TestSiteChange(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	os.MkdirAll(filepath.Join(dir, "config"), 0o755)
	env := filepath.Join(dir, "config", "riwaq.env")
	first, _ := settings.Parse(map[string]string{"layout": "single-domain", "site": "riwaq.wahat.example", "tls": "auto", "email": "it@wahat.example", "lang": "ar"})
	if err := settings.Update(env, first.Env()); err != nil {
		t.Fatal(err)
	}
	settings.Update(env, map[string]string{"RIWAQ_APPS": "drive", "DRIVE_URL": "https://riwaq.wahat.example/drive", "SESSION_KEY": "kept"})
	c := &fakeCompose{}
	healthy := error(nil)
	site := Site{Install: Install{Dir: dir, Compose: c, Now: time.Now}, Healthy: func(context.Context, []string) error { return healthy }}
	m, err := Open(ctx, filepath.Join(dir, "ops"), map[string]Kind{"site.change": site.Kind()})
	if err != nil {
		t.Fatal(err)
	}
	var refused *Refused
	sub := map[string]string{"layout": "subdomains", "adminHost": "admin.wahat.example", "ssoHost": "id.wahat.example", "portalHost": "portal.wahat.example", "tls": "auto", "email": "it@wahat.example"}
	for code, p := range map[string]map[string]string{
		"unchanged":  {"layout": "single-domain", "site": "riwaq.wahat.example", "tls": "auto", "email": "it@wahat.example"},
		"bad_params": sub, // Drive is installed: it needs an address of its own
	} {
		if _, err := m.Start(ctx, "site.change", p, k1, who, ""); !errors.As(err, &refused) || refused.Code != code {
			t.Fatalf("%s: %v", code, err)
		}
	}
	for _, p := range []map[string]string{
		{"layout": "single-domain", "site": "new.wahat.example", "tls": "auto", "email": "it@wahat.example", "lang": "en"}, // the language is not changed here
		{"layout": "single-domain", "site": "new.wahat.example", "tls": "auto", "email": "it@wahat.example", "driveHost": "drive.wahat.example"},
		{"layout": "subdomains", "adminHost": "admin.wahat.example", "ssoHost": "id.wahat.example", "portalHost": "portal.wahat.example", "driveHost": "admin.wahat.example", "tls": "auto", "email": "it@wahat.example"},
	} {
		if _, err := m.Start(ctx, "site.change", p, k1, who, ""); !errors.As(err, &refused) || refused.Code != "bad_params" {
			t.Fatalf("%v: %v", p, err)
		}
	}
	run := func(p map[string]string, key string) Operation {
		t.Helper()
		o, err := m.Start(ctx, "site.change", p, key, who, "")
		if err != nil {
			t.Fatal(err)
		}
		m.Wait()
		got, _ := m.Get(o.ID)
		return got
	}

	// A change to an address per product: every address follows, the language and secrets stay, sessions end.
	sub["driveHost"] = "drive.wahat.example"
	if o := run(sub, k1); o.State != Done {
		t.Fatalf("change: %+v", o.Failure)
	}
	for k, want := range map[string]string{"RIWAQ_CADDYFILE": "subdomains.caddy", "ADMIN_URL": "https://admin.wahat.example", "SSO_URL": "https://id.wahat.example",
		"PORTAL_URL": "https://portal.wahat.example", "DRIVE_URL": "https://drive.wahat.example", "RIWAQ_DRIVE_HOST": "drive.wahat.example", "RIWAQ_SITE": "",
		"DEFAULT_LANG": "ar", "SESSION_KEY": "kept"} {
		if v, _ := settings.Get(env, k); v != want {
			t.Errorf("%s = %q, want %q", k, v, want)
		}
	}
	if !slices.Equal(c.calls, []string{"rm  valkey", "up valkey keycloak admin portal caddy drive"}) {
		t.Fatalf("calls: %v", c.calls)
	}

	// A change whose services do not come up: everything is put back and started again as it was.
	before, _ := os.ReadFile(env)
	c.calls, healthy = nil, errors.New("keycloak is restarting")
	if o := run(map[string]string{"layout": "single-domain", "site": "new.wahat.example", "tls": "auto", "email": "it@wahat.example"}, k2); o.State != Failed || o.Failure.Code != "site_failed" {
		t.Fatalf("failing: %+v", o)
	}
	if after, _ := os.ReadFile(env); string(after) != string(before) {
		t.Fatalf("not put back:\n%s", after)
	}
	if !slices.Equal(c.calls, []string{"rm  valkey", "up valkey keycloak admin portal caddy drive", "up valkey keycloak admin portal caddy drive"}) {
		t.Fatalf("calls: %v", c.calls)
	}

	// An uploaded certificate stays: new names it does not cover are refused before anything changes.
	os.MkdirAll(filepath.Join(dir, "certs"), 0o755)
	certPEM, keyPEM := certificate(t, []string{"admin.wahat.example", "id.wahat.example", "portal.wahat.example", "drive.wahat.example"}, time.Now().Add(24*time.Hour))
	os.WriteFile(filepath.Join(dir, "certs", "site.pem"), certPEM, 0o644)
	os.WriteFile(filepath.Join(dir, "certs", "site.key"), keyPEM, 0o600)
	own := map[string]string{"layout": "single-domain", "site": "other.wahat.example", "tls": "own"}
	if _, err := m.Start(ctx, "site.change", own, k3, who, ""); !errors.As(err, &refused) || refused.Code != "bad_certificate" {
		t.Fatalf("uncovered: %v", err)
	}
}

// Meet's address and those its media uses follow a change of address, and only an installed Meet has one.
func TestSiteChangeMovesMeet(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	os.MkdirAll(filepath.Join(dir, "config"), 0o755)
	env := filepath.Join(dir, "config", "riwaq.env")
	first, _ := settings.Parse(map[string]string{"layout": "single-domain", "site": "riwaq.wahat.example", "tls": "auto", "email": "it@wahat.example"})
	if err := settings.Update(env, first.Env()); err != nil {
		t.Fatal(err)
	}
	settings.Update(env, map[string]string{"RIWAQ_APPS": "meet,meet-media", "MEET_URL": "https://riwaq.wahat.example/meet"})
	c := &fakeCompose{}
	site := Site{Install: Install{Dir: dir, Compose: c, Now: time.Now}, Healthy: func(context.Context, []string) error { return nil }}
	m, err := Open(ctx, filepath.Join(dir, "ops"), map[string]Kind{"site.change": site.Kind()})
	if err != nil {
		t.Fatal(err)
	}
	to := map[string]string{"layout": "subdomains", "adminHost": "admin.wahat.example", "ssoHost": "id.wahat.example", "portalHost": "portal.wahat.example", "tls": "auto", "email": "it@wahat.example"}
	var refused *Refused
	if _, err := m.Start(ctx, "site.change", to, k1, who, ""); !errors.As(err, &refused) || refused.Code != "bad_params" {
		t.Fatalf("Meet without an address: %v", err)
	}
	to["meetHost"] = "admin.wahat.example"
	if _, err := m.Start(ctx, "site.change", to, k1, who, ""); !errors.As(err, &refused) || refused.Code != "bad_params" {
		t.Fatalf("Meet at Admin's address: %v", err)
	}
	to["meetHost"] = "meet.wahat.example"
	o, err := m.Start(ctx, "site.change", to, k1, who, "")
	if err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if got, _ := m.Get(o.ID); got.State != Done {
		t.Fatalf("%+v", got.Failure)
	}
	for k, want := range map[string]string{"MEET_URL": "https://meet.wahat.example", "RIWAQ_MEET_HOST": "meet.wahat.example"} {
		if v, _ := settings.Get(env, k); v != want {
			t.Errorf("%s = %q, want %q", k, v, want)
		}
	}
	if up := c.calls[len(c.calls)-1]; !strings.Contains(up, " meet") {
		t.Errorf("Meet was not started at its new address: %s", up)
	}
}
