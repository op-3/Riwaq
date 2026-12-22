package ops

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"riwaq/agent/internal/settings"
)

func appsDir(t *testing.T, env string) Apps {
	t.Helper()
	dir := t.TempDir()
	for _, d := range []string{"config", "secrets", "certs"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "config", "riwaq.env"), []byte(env), 0o644); err != nil {
		t.Fatal(err)
	}
	return Apps{Updates: Updates{Dir: dir, Now: time.Now}}
}

func refusedCode(err error) string {
	var r *Refused
	if errors.As(err, &r) {
		return r.Code
	}
	return ""
}

func TestWhere(t *testing.T) {
	drive := products["drive"]

	one := appsDir(t, "RIWAQ_CADDYFILE=single-domain.caddy\nRIWAQ_SITE=work.example.test\nRIWAQ_HTTPS_PORT=443\n")
	if to, err := one.where(drive, ""); err != nil || to.url != "https://work.example.test/drive" || to.host != "" {
		t.Fatalf("single domain: %+v %v", to, err)
	}
	if _, err := one.where(drive, "drive.example.test"); refusedCode(err) != "bad_params" {
		t.Fatalf("single domain takes no host: %v", err)
	}
	port := appsDir(t, "RIWAQ_CADDYFILE=single-domain.caddy\nRIWAQ_SITE=work.example.test\nRIWAQ_HTTPS_PORT=8443\n")
	if to, _ := port.where(drive, ""); to.url != "https://work.example.test:8443/drive" {
		t.Fatalf("port: %s", to.url)
	}

	auto := "RIWAQ_CADDYFILE=subdomains.caddy\nRIWAQ_ADMIN_HOST=admin.example.test\nRIWAQ_SSO_HOST=sso.example.test\nRIWAQ_PORTAL_HOST=portal.example.test\nRIWAQ_TLS=it@example.test\n"
	many := appsDir(t, auto)
	if to, err := many.where(drive, "drive.example.test"); err != nil || to.url != "https://drive.example.test" || to.host != "drive.example.test" {
		t.Fatalf("subdomains: %+v %v", to, err)
	}
	for _, h := range []string{"", "Drive.Example.om", "drive", "a b.example.test"} {
		if _, err := many.where(drive, h); refusedCode(err) != "bad_params" {
			t.Fatalf("host %q: %v", h, err)
		}
	}
	if _, err := many.where(drive, "portal.example.test"); refusedCode(err) != "address_taken" {
		t.Fatalf("a used address: %v", err)
	}

	own := appsDir(t, strings.Replace(auto, "RIWAQ_TLS=it@example.test", "RIWAQ_TLS=/certs/site.pem /certs/site.key", 1))
	certPEM, keyPEM := certificate(t, []string{"admin.example.test", "sso.example.test", "portal.example.test", "drive.example.test"}, time.Now().Add(time.Hour))
	_ = os.WriteFile(filepath.Join(own.Updates.Dir, "certs", "site.pem"), certPEM, 0o644)
	_ = os.WriteFile(filepath.Join(own.Updates.Dir, "certs", "site.key"), keyPEM, 0o600)
	if _, err := own.where(drive, "drive.example.test"); err != nil {
		t.Fatalf("covered by the certificate: %v", err)
	}
	if _, err := own.where(drive, "files.example.test"); refusedCode(err) != "bad_certificate" {
		t.Fatalf("not covered by the certificate: %v", err)
	}

	if _, err := appsDir(t, "").where(drive, ""); refusedCode(err) != "not_configured" {
		t.Fatalf("not set up: %v", err)
	}
}

func TestGenerateKeepsSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.env")
	if _, err := generate(path, products["drive"]); err == nil {
		t.Fatal("a missing secrets file must be an error")
	}
	if err := os.WriteFile(path, []byte("# secrets\nPOSTGRES_PASSWORD=abc\nDRIVE_FEED_SECRET=kept-as-it-was-0123456789abcdef0123456789\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := generate(path, products["drive"])
	if err != nil || n != 7 {
		t.Fatalf("made %d: %v", n, err)
	}
	first, _ := os.ReadFile(path)
	if n, err := generate(path, products["drive"]); err != nil || n != 0 {
		t.Fatalf("a second run made %d: %v", n, err)
	}
	if again, _ := os.ReadFile(path); string(again) != string(first) {
		t.Fatal("a second run changed the secrets")
	}
	get := func(k string) string { v, _ := settings.Get(path, k); return v }
	if get("DRIVE_FEED_SECRET") != "kept-as-it-was-0123456789abcdef0123456789" || get("POSTGRES_PASSWORD") != "abc" {
		t.Fatal("an existing secret was replaced")
	}
	if len(get("DRIVE_DB_PASSWORD")) != 48 || !strings.HasPrefix(get("STORAGE_ACCESS_KEY"), "riwaq-") {
		t.Fatalf("unexpected secrets: %q %q", get("DRIVE_DB_PASSWORD"), get("STORAGE_ACCESS_KEY"))
	}
	// Drive reads its session key as 32 bytes in standard base64.
	if raw, err := base64.StdEncoding.DecodeString(get("DRIVE_SESSION_KEY")); err != nil || len(raw) != 32 {
		t.Fatalf("the session key is not usable: %v", err)
	}
	// The Agent runs on Linux; Windows, where the tests also run, keeps no such modes.
	if info, _ := os.Stat(path); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode().Perm())
	}
	// An installation from before the document converter: an update adds its token and nothing else.
	token := get("DRIVE_PREVIEW_TOKEN")
	if len(token) < 32 {
		t.Fatalf("preview token %d characters", len(token))
	}
	if err := settings.Update(path, map[string]string{"DRIVE_PREVIEW_TOKEN": ""}); err != nil {
		t.Fatal(err)
	}
	before := map[string]string{}
	for _, k := range []string{"DRIVE_DB_PASSWORD", "DRIVE_SESSION_KEY", "STORAGE_ACCESS_KEY", "DRIVE_FEED_SECRET"} {
		before[k] = get(k)
	}
	if n, err := generate(path, products["drive"]); err != nil || n != 1 {
		t.Fatalf("an update made %d: %v", n, err)
	}
	if got := get("DRIVE_PREVIEW_TOKEN"); len(got) < 32 || got == token {
		t.Fatalf("new preview token %q", got)
	}
	for k, v := range before {
		if get(k) != v {
			t.Fatalf("%s changed", k)
		}
	}
}

func TestWithEntry(t *testing.T) {
	for _, c := range [][3]string{
		{"", "drive", "drive=http://drive:8080/readyz"},
		{"drive=http://old/readyz", "drive", "drive=http://drive:8080/readyz"},
		{"meet=http://meet:8080/readyz", "drive", "meet=http://meet:8080/readyz,drive=http://drive:8080/readyz"},
		{"drivex=http://x/readyz", "drive", "drivex=http://x/readyz,drive=http://drive:8080/readyz"},
	} {
		if got := withEntry(c[0], c[1], "http://drive:8080/readyz"); got != c[2] {
			t.Fatalf("%q: %q", c[0], got)
		}
	}
}

func TestCheckRefusesUnknown(t *testing.T) {
	a := appsDir(t, "")
	if err := a.check(context.Background(), map[string]string{"app": "calendar"}); refusedCode(err) != "unknown_app" {
		t.Fatalf("unknown app: %v", err)
	}
	if err := a.check(context.Background(), map[string]string{"app": "drive", "extra": "1"}); refusedCode(err) != "bad_params" {
		t.Fatalf("extra parameter: %v", err)
	}
	if err := a.check(context.Background(), map[string]string{"app": "drive", "backup": "maybe"}); refusedCode(err) != "bad_params" {
		t.Fatalf("backup: %v", err)
	}
}
