package ops

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeCompose struct {
	mu    sync.Mutex
	calls []string
	fail  string // a service whose start fails
}

func (f *fakeCompose) Up(_ context.Context, log func(string), services ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "up "+strings.Join(services, " "))
	log("Container riwaq-" + services[0] + "-1 Healthy")
	if slices.Contains(services, f.fail) {
		return errors.New("docker compose up ended with code 1")
	}
	return nil
}

func (f *fakeCompose) Remove(_ context.Context, _ func(string), profile string, services ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "rm "+profile+" "+strings.Join(services, " "))
	return nil
}

func certificate(t *testing.T, names []string, notAfter time.Time) (certPEM, keyPEM []byte) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names, NotBefore: time.Now().Add(-time.Hour), NotAfter: notAfter}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	k, _ := x509.MarshalECPrivateKey(key)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: k})
}

func TestInstall(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	for _, d := range []string{"config", "secrets", "run/upload"} {
		os.MkdirAll(filepath.Join(dir, d), 0o755)
	}
	os.WriteFile(filepath.Join(dir, "config", "riwaq.env"), []byte("RIWAQ_ADMIN_IMAGE=admin@sha256:aa\nRIWAQ_SETUP_SITES=https://203.0.113.5\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "secrets", "secrets.env"), []byte("SESSION_KEY=k\nSETUP_CODE_HASH=abc\n"), 0o600)
	c := &fakeCompose{}
	in := Install{Dir: dir, Compose: c, Now: time.Now}
	m, err := Open(ctx, filepath.Join(dir, "ops"), map[string]Kind{"install.configure": in.Configure(), "install.finish": in.Finish(), "install.cleanup": in.Cleanup()})
	if err != nil {
		t.Fatal(err)
	}
	run := func(kind string, p map[string]string, key string) Operation {
		t.Helper()
		o, err := m.Start(ctx, kind, p, key, who, "")
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		m.Wait()
		got, _ := m.Get(o.ID)
		return got
	}
	own := map[string]string{"layout": "subdomains", "adminHost": "admin.wahat.example", "ssoHost": "id.wahat.example", "portalHost": "portal.wahat.example", "tls": "own", "lang": "en"}

	// Refused before anything happens.
	var refused *Refused
	if _, err := m.Start(ctx, "install.configure", map[string]string{"layout": "single-domain", "site": "a.example\nX=1", "tls": "own", "lang": "en"}, k1, who, ""); !errors.As(err, &refused) || refused.Code != "bad_params" {
		t.Errorf("bad settings: %v", err)
	}
	if _, err := m.Start(ctx, "install.finish", map[string]string{"x": "y"}, k1, who, ""); !errors.As(err, &refused) {
		t.Errorf("finish with parameters: %v", err)
	}

	// An uploaded certificate that does not cover both names, then a link in place of the key: both refused,
	// and no service was started.
	cert, key := certificate(t, []string{"admin.wahat.example"}, time.Now().Add(90*24*time.Hour))
	os.WriteFile(filepath.Join(dir, "run/upload/site.pem"), cert, 0o600)
	os.WriteFile(filepath.Join(dir, "run/upload/site.key"), key, 0o600)
	if o := run("install.configure", own, k1); o.State != Failed || o.Failure.Code != "bad_certificate" || !strings.Contains(o.Failure.Detail, "id.wahat.example") {
		t.Errorf("narrow certificate: %+v", o.Failure)
	}
	cert, key = certificate(t, []string{"admin.wahat.example", "id.wahat.example", "portal.wahat.example"}, time.Now().Add(90*24*time.Hour))
	os.WriteFile(filepath.Join(dir, "run/upload/site.pem"), cert, 0o600)
	os.Remove(filepath.Join(dir, "run/upload/site.key"))
	if err := os.Symlink(filepath.Join(dir, "secrets", "secrets.env"), filepath.Join(dir, "run/upload/site.key")); err == nil {
		if o := run("install.configure", own, k2); o.State != Failed || o.Failure.Code != "bad_certificate" || strings.Contains(o.Failure.Detail, "SESSION_KEY") {
			t.Errorf("a link as the key: %+v", o.Failure)
		}
		os.Remove(filepath.Join(dir, "run/upload/site.key"))
	}
	if len(c.calls) != 0 {
		t.Fatalf("services were started: %v", c.calls)
	}

	// A good certificate: moved, settings written, the three services started.
	os.WriteFile(filepath.Join(dir, "run/upload/site.key"), key, 0o600)
	o := run("install.configure", own, k3)
	if o.State != Done {
		t.Fatalf("configure: %s %+v", o.State, o.Failure)
	}
	if _, err := os.Stat(filepath.Join(dir, "run/upload/site.pem")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the upload was left behind")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "certs/site.pem")); string(b) != string(cert) {
		t.Error("the certificate was not installed")
	}
	env, _ := os.ReadFile(filepath.Join(dir, "config", "riwaq.env"))
	for _, want := range []string{"RIWAQ_ADMIN_IMAGE=admin@sha256:aa", "RIWAQ_SETUP_SITES=https://203.0.113.5", "ADMIN_URL=https://admin.wahat.example", "RIWAQ_CADDYFILE=subdomains.caddy", "RIWAQ_TLS=/certs/site.pem /certs/site.key", "PORTAL_URL=https://portal.wahat.example", "RIWAQ_HOME=https://portal.wahat.example/"} {
		if !strings.Contains(string(env), want+"\n") {
			t.Errorf("riwaq.env lacks %s:\n%s", want, env)
		}
	}
	// Run again (as after a crash): the certificate is found where it was moved to.
	if o := run("install.configure", own, k4); o.State != Done {
		t.Errorf("configure again: %+v", o.Failure)
	}

	if o := run("install.finish", nil, "55555555-5555-4555-8555-555555555555"); o.State != Done {
		t.Fatalf("finish: %+v", o.Failure)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "config/caddy/handover.caddy")); !strings.Contains(string(b), "reverse_proxy setup:8080") {
		t.Error("no handover")
	}
	if o := run("install.cleanup", nil, "66666666-6666-4666-8666-666666666666"); o.State != Done {
		t.Fatalf("cleanup: %+v", o.Failure)
	}
	if _, err := os.Stat(filepath.Join(dir, "config/caddy/handover.caddy")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the handover is still there")
	}
	env, _ = os.ReadFile(filepath.Join(dir, "config", "riwaq.env"))
	sec, _ := os.ReadFile(filepath.Join(dir, "secrets", "secrets.env"))
	// Subdomains: a visitor that names no server now gets Admin's certificate.
	if !strings.Contains(string(env), "RIWAQ_DEFAULT_SNI=admin.wahat.example\n") {
		t.Errorf("default server name after cleanup: %s", env)
	}
	if strings.Contains(string(env), "SETUP_SITES") || strings.Contains(string(sec), "SETUP_CODE_HASH") || !strings.Contains(string(sec), "SESSION_KEY=k") {
		t.Errorf("after cleanup:\n%s\n%s", env, sec)
	}
	want := []string{"up postgres valkey keycloak", "up postgres valkey keycloak", "up admin", "up portal prometheus", "up caddy", "rm setup setup"}
	if !slices.Equal(c.calls, want) {
		t.Errorf("compose was asked %v", c.calls)
	}

	// A failing start fails the operation at its step, with Compose's own words in the log.
	c.fail = "admin"
	if o := run("install.finish", nil, "77777777-7777-4777-8777-777777777777"); o.State != Failed || o.Steps[1].State != Failed || o.Steps[2].State != Waiting {
		t.Errorf("failing admin: %+v %+v", o.Steps, o.Failure)
	}
}
