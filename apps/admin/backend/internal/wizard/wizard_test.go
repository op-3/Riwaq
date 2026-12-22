package wizard

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"riwaq/admin/internal/db"
	"riwaq/admin/internal/testdb"
	"riwaq/common/seal"
)

const code = "kq7m-2xfp-9wrt-hc4d"

type client struct {
	t      *testing.T
	h      http.Handler
	cookie string
}

func (c *client) do(method, path string, body any) (int, map[string]any) {
	c.t.Helper()
	var r *http.Request
	if body != nil {
		raw, _ := json.Marshal(body)
		r = httptest.NewRequest(method, "https://203.0.113.5"+path, bytes.NewReader(raw))
	} else {
		r = httptest.NewRequest(method, "https://203.0.113.5"+path, nil)
	}
	r.Header.Set("Origin", "https://203.0.113.5")
	r.Header.Set("X-Riwaq-Request", "1")
	r.Header.Set("Content-Type", "application/json")
	if c.cookie != "" {
		r.AddCookie(&http.Cookie{Name: cookie, Value: c.cookie})
	}
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	for _, ck := range w.Result().Cookies() {
		if ck.Name == cookie {
			if !ck.Secure || !ck.HttpOnly || ck.SameSite != http.SameSiteStrictMode || ck.Path != "/" {
				c.t.Errorf("cookie attributes: %+v", ck)
			}
			c.cookie = ck.Value
		}
	}
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func newServer(t *testing.T) (*Server, *db.Queries) {
	pool := testdb.New(t)
	box, _ := seal.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	h := sha256.Sum256([]byte(code))
	s := New(Config{CodeHash: hex.EncodeToString(h[:]), Version: "1.0.0", Run: t.TempDir()}, pool, box, nil, nil)
	return s, db.New(pool)
}

func TestTheSetupCode(t *testing.T) {
	s, q := newServer(t)
	ctx := context.Background()
	c := &client{t: t, h: s.Handler()}

	if st, _ := c.do("GET", "/setup/api/state", nil); st != 401 {
		t.Errorf("without a session: %d", st)
	}
	// Without our header or from another origin, nothing is accepted, not even a sign-in.
	r := httptest.NewRequest("POST", "https://203.0.113.5/setup/api/session", strings.NewReader(`{"code":"`+code+`"}`))
	r.Header.Set("Origin", "https://evil.example")
	r.Header.Set("X-Riwaq-Request", "1")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Errorf("cross-site sign-in: %d", w.Code)
	}

	for i := range 4 {
		if st, body := c.do("POST", "/setup/api/session", map[string]string{"code": "wrong"}); st != 401 || body["code"] != "setup_code" {
			t.Fatalf("wrong code %d: %d %v", i, st, body)
		}
	}
	// The fifth wrong code closes the door, and then even the right one is refused.
	if st, body := c.do("POST", "/setup/api/session", map[string]string{"code": "wrong"}); st != 429 || body["code"] != "setup_locked" {
		t.Fatalf("fifth wrong code: %d %v", st, body)
	}
	if st, _ := c.do("POST", "/setup/api/session", map[string]string{"code": code}); st != 429 {
		t.Fatalf("the right code while locked: %d", st)
	}
	if c.cookie != "" {
		t.Fatal("a session while locked")
	}
	if _, err := s.pool.Exec(ctx, "UPDATE setup_state SET locked_until = now() - interval '1 second'"); err != nil {
		t.Fatal(err)
	}
	st, body := c.do("POST", "/setup/api/session", map[string]string{"code": code})
	if st != 200 || body["phase"] != "collecting" || c.cookie == "" {
		t.Fatalf("the right code: %d %v", st, body)
	}
	if row, _ := q.SetupState(ctx); row.Failures != 0 || row.LockedUntil != nil || bytes.Contains(row.SessionHash, []byte(c.cookie)) {
		t.Errorf("after signing in: %+v", row)
	}
	// Only the hash of the session is kept.
	if row, _ := q.SetupState(ctx); bytes.Equal(row.SessionHash, []byte(c.cookie)) {
		t.Error("the session is stored as it is")
	}

	// A second browser takes over; the first one is signed out.
	other := &client{t: t, h: s.Handler()}
	if st, _ := other.do("POST", "/setup/api/session", map[string]string{"code": code}); st != 200 {
		t.Fatal(st)
	}
	if st, _ := c.do("GET", "/setup/api/state", nil); st != 401 {
		t.Errorf("the replaced session: %d", st)
	}
	if st, _ := other.do("GET", "/setup/api/state", nil); st != 200 {
		t.Errorf("the new session: %d", st)
	}

	// Without a code hash setup can't be claimed at all.
	s.cfg.CodeHash = ""
	if st, _ := (&client{t: t, h: s.Handler()}).do("POST", "/setup/api/session", map[string]string{"code": ""}); st != 410 {
		t.Errorf("no code hash: %d", st)
	}
}

func certificate(t *testing.T, names ...string) (string, string) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(48 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	k, _ := x509.MarshalECPrivateKey(key)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: k}))
}

func TestAnswersAndInstall(t *testing.T) {
	s, q := newServer(t)
	ctx := context.Background()
	c := &client{t: t, h: s.Handler()}
	c.do("POST", "/setup/api/session", map[string]string{"code": code})

	put := func(part string, v any) (int, map[string]any) { return c.do("PUT", "/setup/api/answers/"+part, v) }
	if st, body := put("organization", map[string]string{"nameEn": " ", "nameAr": "هيئة واحات", "timeZone": "Mars/Olympus"}); st != 422 || !strings.Contains(fmtAny(body), "nameEn") || !strings.Contains(fmtAny(body), "timeZone") {
		t.Errorf("bad organization: %d %v", st, body)
	}
	if st, _ := put("organization", map[string]any{"nameEn": "Wahat Authority", "nameAr": "هيئة واحات", "timeZone": "Asia/Muscat", "extra": 1}); st != 400 {
		t.Errorf("an unknown field: %d", st)
	}
	if st, _ := put("nothing", map[string]string{}); st != 404 {
		t.Errorf("an unknown part: %d", st)
	}
	ok := func(part string, v any) {
		t.Helper()
		if st, body := put(part, v); st != 204 {
			t.Fatalf("%s: %d %v", part, st, body)
		}
	}
	ok("lang", map[string]string{"lang": "ar"})
	ok("organization", map[string]string{"nameEn": "Wahat Authority", "nameAr": "هيئة واحات", "timeZone": "Asia/Muscat"})
	if st, body := put("administrator", map[string]string{"firstName": "Noura", "lastName": "Al-Harbi", "email": "noura@wahat.example", "password": "short"}); st != 422 || !strings.Contains(fmtAny(body), "too_short") {
		t.Errorf("short password: %d %v", st, body)
	}
	ok("administrator", map[string]string{"firstName": "Noura", "lastName": "Al-Harbi", "email": "Noura@Wahat.example", "password": "ten-chars!"})
	// The government level asks for 12 characters: the 10-character password is asked for again.
	ok("security", map[string]string{"level": "government"})
	_, state := c.do("GET", "/setup/api/state", nil)
	if state["hasPassword"] != false || !strings.Contains(fmtAny(state["missing"]), "administrator") {
		t.Errorf("after a stricter level: %v %v", state["hasPassword"], state["missing"])
	}
	ok("administrator", map[string]string{"firstName": "Noura", "lastName": "Al-Harbi", "email": "noura@wahat.example", "password": "a-long-passphrase"})
	// Changing the name keeps the password.
	ok("administrator", map[string]string{"firstName": "Noura", "lastName": "Al Harbi", "email": "noura@wahat.example"})

	// An own certificate has to be uploaded and has to cover the names.
	// The subdomain layout needs Portal's own address too, different from the others.
	if st, body := put("address", map[string]string{"layout": "subdomains", "adminHost": "admin.wahat.example", "ssoHost": "id.wahat.example", "tls": "auto"}); st != 422 || !strings.Contains(fmtAny(body), "portalHost") {
		t.Errorf("without Portal's address: %d %v", st, body)
	}
	if st, body := put("address", map[string]string{"layout": "subdomains", "adminHost": "admin.wahat.example", "ssoHost": "id.wahat.example", "portalHost": "admin.wahat.example", "tls": "auto"}); st != 422 || !strings.Contains(fmtAny(body), "same_host") {
		t.Errorf("Portal on Admin's address: %d %v", st, body)
	}
	if st, body := put("address", map[string]string{"layout": "subdomains", "adminHost": "admin.wahat.example", "ssoHost": "id.wahat.example", "portalHost": "portal.wahat.example", "tls": "own"}); st != 422 || !strings.Contains(fmtAny(body), "certificate") {
		t.Errorf("own certificate without one: %d %v", st, body)
	}
	ok("address", map[string]string{"layout": "subdomains", "adminHost": "admin.wahat.example", "ssoHost": "id.wahat.example", "portalHost": "portal.wahat.example", "tls": "auto"})
	cert, key := certificate(t, "admin.wahat.example")
	if st, body := c.do("PUT", "/setup/api/certificate", map[string]string{"certificate": cert, "key": key}); st != 422 || !strings.Contains(fmtAny(body), "names") {
		t.Errorf("a certificate for one name: %d %v", st, body)
	}
	cert, key = certificate(t, "admin.wahat.example", "id.wahat.example", "portal.wahat.example")
	_, otherKey := certificate(t, "admin.wahat.example", "id.wahat.example", "portal.wahat.example")
	if st, body := c.do("PUT", "/setup/api/certificate", map[string]string{"certificate": cert, "key": otherKey}); st != 422 || !strings.Contains(fmtAny(body), "pair") {
		t.Errorf("a key of another certificate: %d %v", st, body)
	}
	if st, body := c.do("PUT", "/setup/api/certificate", map[string]string{"certificate": cert, "key": key}); st != 204 {
		t.Fatalf("a good certificate: %d %v", st, body)
	}
	if info, err := os.Stat(filepath.Join(s.cfg.Run, "upload", "site.key")); err != nil || (os.PathSeparator == '/' && info.Mode().Perm() != 0o600) {
		t.Errorf("the key file: %v %v", info, err)
	}
	ok("address", map[string]string{"layout": "subdomains", "adminHost": "admin.wahat.example", "ssoHost": "id.wahat.example", "portalHost": "portal.wahat.example", "tls": "own"})

	// Drive with a domain per product needs a domain of its own, which the uploaded certificate covers.
	if st, body := put("apps", map[string]any{"drive": true}); st != 422 || !strings.Contains(fmtAny(body), "driveHost") {
		t.Errorf("Drive without an address: %d %v", st, body)
	}
	if st, body := put("apps", map[string]any{"drive": true, "driveHost": "portal.wahat.example"}); st != 422 || !strings.Contains(fmtAny(body), "same_host") {
		t.Errorf("Drive on Portal's address: %d %v", st, body)
	}
	if st, body := put("apps", map[string]any{"drive": true, "driveHost": "files.wahat.example"}); st != 422 || !strings.Contains(fmtAny(body), "not_covered") {
		t.Errorf("Drive outside the certificate: %d %v", st, body)
	}
	ok("apps", map[string]any{"drive": false, "driveHost": "files.wahat.example"})
	if _, st := c.do("GET", "/setup/api/state", nil); fmtAny(st["answers"].(map[string]any)["apps"]) != fmtAny(map[string]any{"drive": false}) {
		t.Errorf("Drive not chosen keeps no address: %v", st["answers"])
	}
	cert, key = certificate(t, "admin.wahat.example", "id.wahat.example", "portal.wahat.example", "files.wahat.example")
	if st, body := c.do("PUT", "/setup/api/certificate", map[string]string{"certificate": cert, "key": key}); st != 204 {
		t.Fatalf("a certificate with Drive's name: %d %v", st, body)
	}
	ok("apps", map[string]any{"drive": true, "driveHost": " Files.Wahat.example "})

	// Meet has a domain and a step of its own, which is asked for only with it.
	if st, body := put("apps", map[string]any{"drive": true, "driveHost": "files.wahat.example", "meet": true, "meetHost": "files.wahat.example"}); st != 422 || !strings.Contains(fmtAny(body), "same_host") {
		t.Errorf("Meet on Drive's address: %d %v", st, body)
	}
	if st, body := put("apps", map[string]any{"drive": true, "driveHost": "files.wahat.example", "meet": true, "meetHost": "meet.wahat.example"}); st != 422 || !strings.Contains(fmtAny(body), "not_covered") || strings.Contains(fmtAny(body), "driveHost") {
		t.Errorf("Meet outside the certificate: %d %v", st, body)
	}
	cert, key = certificate(t, "admin.wahat.example", "id.wahat.example", "portal.wahat.example", "files.wahat.example", "meet.wahat.example")
	if st, body := c.do("PUT", "/setup/api/certificate", map[string]string{"certificate": cert, "key": key}); st != 204 {
		t.Fatalf("a certificate with Meet's name: %d %v", st, body)
	}
	ok("apps", map[string]any{"drive": true, "driveHost": "files.wahat.example", "meet": true, "meetHost": "meet.wahat.example"})
	if _, st := c.do("GET", "/setup/api/state", nil); !strings.Contains(fmtAny(st["missing"]), "meetings") {
		t.Errorf("Meet without its step: %v", st["missing"])
	}
	for _, address := range []string{"", "meet.wahat.example", "127.0.0.1", "::1"} {
		if st, body := put("meetings", map[string]any{"mediaAddress": address, "media": true}); st != 422 || !strings.Contains(fmtAny(body), "not_ipv4") {
			t.Errorf("media address %q: %d %v", address, st, body)
		}
	}
	ok("meetings", map[string]any{"mediaAddress": "203.0.113.24", "media": true, "recording": true})
	if _, st := c.do("GET", "/setup/api/state", nil); strings.Contains(fmtAny(st["missing"]), "meetings") {
		t.Errorf("Meet with its step: %v", st["missing"])
	}

	// The email server's password is kept for that server only.
	smtp := map[string]any{"host": "smtp.wahat.example", "port": 587, "security": "starttls", "username": "riwaq", "password": "mail-secret", "fromAddress": "riwaq@wahat.example", "fromName": "Riwaq"}
	if st, body := put("email", map[string]any{"host": "smtp.wahat.example", "port": 25, "security": "none", "username": "riwaq", "password": "x", "fromAddress": "riwaq@wahat.example"}); st != 422 || !strings.Contains(fmtAny(body), "needs_encryption") {
		t.Errorf("a password in the clear: %d %v", st, body)
	}
	ok("email", smtp)
	moved := map[string]any{"host": "smtp.elsewhere.example", "port": 587, "security": "starttls", "username": "riwaq", "fromAddress": "riwaq@wahat.example"}
	if st, body := put("email", moved); st != 422 || !strings.Contains(fmtAny(body), "enter_again") {
		t.Errorf("the stored password to another server: %d %v", st, body)
	}

	// The organization's own certificate authorities: shown before they are saved, refused when not authorities.
	ca := authority(t)
	if st, body := c.do("POST", "/setup/api/check/authorities", map[string]string{"pem": cert}); st != 422 || !strings.Contains(fmtAny(body), "authority_not_authority") {
		t.Errorf("a server certificate: %d %v", st, body)
	}
	if st, body := c.do("POST", "/setup/api/check/authorities", map[string]string{"pem": ca}); st != 200 || !strings.Contains(fmtAny(body), "Wahat Root CA") || !strings.Contains(fmtAny(body), "fingerprint") {
		t.Errorf("an authority: %d %v", st, body)
	}
	if st, body := put("authorities", map[string]string{"pem": ca + key}); st != 422 || !strings.Contains(fmtAny(body), "authority_not_certificate") {
		t.Errorf("a key next to the authority: %d %v", st, body)
	}
	ok("authorities", map[string]string{"pem": ca})
	_, state = c.do("GET", "/setup/api/state", nil)
	if list, _ := state["authorities"].([]any); len(list) != 1 || !strings.Contains(fmtAny(list), "Wahat Root CA") {
		t.Errorf("state authorities: %v", state["authorities"])
	}
	ok("authorities", map[string]string{"pem": ""})
	if _, state = c.do("GET", "/setup/api/state", nil); fmtAny(state["authorities"]) != "[]" {
		t.Errorf("removed: %v", state["authorities"])
	}
	ok("authorities", map[string]string{"pem": ca})

	// Nothing secret is returned or stored readable.
	_, state = c.do("GET", "/setup/api/state", nil)
	raw, _ := json.Marshal(state)
	row, _ := q.SetupState(ctx)
	for _, secret := range []string{"a-long-passphrase", "mail-secret"} {
		if bytes.Contains(raw, []byte(secret)) || bytes.Contains(row.Answers, []byte(secret)) || bytes.Contains(row.Sealed, []byte(secret)) {
			t.Errorf("%s is readable", secret)
		}
	}
	if state["hasPassword"] != true || state["hasMailPassword"] != true || fmtAny(state["missing"]) != "[]" || state["adminUrl"] != "https://admin.wahat.example" {
		t.Errorf("state: %v", state)
	}

	// The install, with steps that stand in for the Agent and the sign-in service.
	var calls atomic.Int32
	failOnce := true
	var seen work
	s.steps = Steps{
		{"configure", func(_ context.Context, wk *work) error { calls.Add(1); wk.log("info", "configured"); return nil }},
		{"signin", func(_ context.Context, wk *work) error {
			calls.Add(1)
			seen = *wk
			if failOnce {
				failOnce = false
				return &failed{"signin_unreachable", "Not yet."}
			}
			return nil
		}},
		{"start", func(context.Context, *work) error {
			calls.Add(1)
			return errors.New("an error with a secret: a-long-passphrase")
		}},
	}
	wait := func(phase string) map[string]any {
		t.Helper()
		for range 200 {
			if _, st := c.do("GET", "/setup/api/state", nil); st["phase"] == phase {
				return st
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("never %s", phase)
		return nil
	}
	if st, _ := c.do("POST", "/setup/api/install", nil); st != 202 {
		t.Fatalf("install: %d", st)
	}
	st := wait("failed")
	if seen.sec.AdminPassword != "a-long-passphrase" || seen.sec.MailPassword != "mail-secret" || seen.a.Administrator.LastName != "Al Harbi" || seen.a.Authorities == nil || seen.a.Authorities.PEM != ca {
		t.Errorf("the steps saw %+v", seen)
	}
	p := st["progress"].(map[string]any)
	if f := p["failure"].(map[string]any); f["step"] != "signin" || f["code"] != "signin_unreachable" {
		t.Errorf("failure: %v", f)
	}
	// A retry starts at the failed step; an unexpected error is shown without its words.
	c.do("POST", "/setup/api/install", nil)
	st = wait("failed")
	if calls.Load() != 4 {
		t.Errorf("steps run: %d", calls.Load())
	}
	raw, _ = json.Marshal(st)
	if bytes.Contains(raw, []byte("a-long-passphrase")) || !bytes.Contains(raw, []byte(`"code":"unexpected"`)) {
		t.Errorf("unexpected failure: %s", raw)
	}
	s.steps[2].Run = func(context.Context, *work) error { calls.Add(1); return nil }
	c.do("POST", "/setup/api/install", nil)
	wait("done")
	if calls.Load() != 5 {
		t.Errorf("steps run: %d", calls.Load())
	}
	if row, _ := q.SetupState(ctx); row.Sealed != nil || row.CompletedAt == nil {
		t.Errorf("after setup: sealed %v, completed %v", row.Sealed != nil, row.CompletedAt)
	}

	// Setup is closed: no more answers, no new sign-ins. The page can still show the result.
	if st, _ := put("lang", map[string]string{"lang": "en"}); st != 410 {
		t.Errorf("an answer after setup: %d", st)
	}
	if st, _ := c.do("POST", "/setup/api/install", nil); st != 410 {
		t.Errorf("install after setup: %d", st)
	}
	if st, _ := (&client{t: t, h: s.Handler()}).do("POST", "/setup/api/session", map[string]string{"code": code}); st != 410 {
		t.Errorf("a sign-in after setup: %d", st)
	}
	if st, _ := c.do("GET", "/setup/api/state", nil); st != 200 {
		t.Errorf("state after setup: %d", st)
	}
}

func TestProbe(t *testing.T) {
	s, _ := newServer(t)
	nonce := strings.Repeat("ab", 16)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "http://wahat.example/.well-known/riwaq-setup/"+nonce, nil))
	if w.Code != 200 || w.Body.String() != s.proof(nonce) || len(w.Body.String()) != 64 {
		t.Errorf("probe: %d %q", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "http://wahat.example/.well-known/riwaq-setup/zz", nil))
	if w.Code != 404 {
		t.Errorf("a malformed nonce: %d", w.Code)
	}
}

func fmtAny(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

// The Admin image's health check (admin health) accepts only 200, for Admin and for the wizard alike.
func TestReady(t *testing.T) {
	s, _ := newServer(t)
	for _, path := range []string{"/healthz", "/readyz"} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "http://setup:8080"+path, nil))
		if w.Code != 200 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}

func authority(t *testing.T) string {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "Wahat Root CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func TestMeetingsParts(t *testing.T) {
	m := Meetings{MediaAddress: "203.0.113.24", Media: true, Recording: true, Captions: true}
	if bad := m.check(&Apps{Drive: true, Meet: true}); len(bad) != 0 || m.with() != "meet-media,meet-recording,meet-captions" {
		t.Errorf("%v %s", bad, m.with())
	}
	// Recording needs Drive, and the media server.
	if m.check(&Apps{Meet: true}); m.with() != "meet-media,meet-captions" {
		t.Errorf("without Drive: %s", m.with())
	}
	m = Meetings{MediaAddress: "203.0.113.24", Recording: true}
	if m.check(&Apps{Drive: true, Meet: true}); m.with() != "" {
		t.Errorf("without a media server: %s", m.with())
	}
}
