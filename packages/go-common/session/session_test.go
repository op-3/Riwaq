package session

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"riwaq/common/seal"
	"riwaq/common/testkit"
)

// idp is a small signing identity provider that checks PKCE like Keycloak does.
type idp struct {
	*httptest.Server
	key       *rsa.PrivateKey
	clientID  string
	lifetime  time.Duration
	revoked   atomic.Bool
	down      atomic.Bool
	refreshes atomic.Int32
	nonce     string // overrides the nonce when set
	mu        sync.Mutex
	codes     map[string]url.Values
}

func newIDP(t *testing.T) *idp {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	p := &idp{key: key, clientID: "admin", lifetime: 5 * time.Minute, codes: map[string]url.Values{}}
	mux := http.NewServeMux()
	const base = "/realms/riwaq/protocol/openid-connect"
	mux.HandleFunc(base+"/certs", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc(base+"/auth", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		code := seal.Token()
		p.mu.Lock()
		p.codes[code] = q
		p.mu.Unlock()
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"code": {code}, "state": {q.Get("state")}}.Encode(), http.StatusSeeOther)
	})
	mux.HandleFunc(base+"/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if p.down.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		nonce := ""
		if r.Form.Get("grant_type") == "refresh_token" {
			p.refreshes.Add(1)
			time.Sleep(50 * time.Millisecond)
			if p.revoked.Load() {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
				return
			}
		} else {
			p.mu.Lock()
			q := p.codes[r.Form.Get("code")]
			p.mu.Unlock()
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if q == nil || base64.RawURLEncoding.EncodeToString(sum[:]) != q.Get("code_challenge") {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			nonce = q.Get("nonce")
		}
		if p.nonce != "" {
			nonce = p.nonce
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "a", "token_type": "Bearer", "expires_in": int(p.lifetime.Seconds()),
			"refresh_token": "refresh-secret", "refresh_expires_in": 1800,
			"id_token": p.sign(t, map[string]any{"sub": "kc-1", "riwaq_uid": "0190-user", "sid": "sid-1", "name": "Mariam", "nonce": nonce, "auth_time": time.Now().Unix()})})
	})
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Close)
	return p
}

func (p *idp) issuer() string { return p.URL + "/realms/riwaq" }

func (p *idp) sign(t *testing.T, extra map[string]any) string {
	s, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: p.key}, (&jose.SignerOptions{}).WithHeader("kid", "k"))
	if err != nil {
		t.Fatal(err)
	}
	c := map[string]any{"iss": p.issuer(), "aud": p.clientID, "iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix()}
	for k, v := range extra {
		c[k] = v
	}
	raw, err := jwt.Signed(s).Claims(c).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

type rig struct {
	idp    *idp
	app    *httptest.Server
	m      *Manager
	client *http.Client
	ended  []string // what Config.Ended was told
}

func newRig(t *testing.T) *rig {
	r := &rig{}
	p := newIDP(t)
	mux := http.NewServeMux()
	app := httptest.NewServer(mux)
	t.Cleanup(app.Close)
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	box, _ := seal.New(key)
	m, err := New(Config{App: "admin", BaseURL: app.URL + "/admin", Issuer: p.issuer(), InternalURL: p.issuer(), ClientID: "admin", ClientSecret: "s", MaxAge: time.Hour,
		Ended: func(keys []string) { r.ended = append(r.ended, keys...) }}, testkit.Valkey(t), box)
	if err != nil {
		t.Fatal(err)
	}
	h := func(f func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if err := f(w, r); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
			}
		}
	}
	mux.HandleFunc("/admin/auth/login", h(m.Login))
	mux.HandleFunc("/admin/auth/callback", h(m.Callback))
	mux.HandleFunc("/admin/auth/logout", h(m.Logout))
	mux.HandleFunc("/auth/backchannel", h(m.Backchannel))
	mux.Handle("/admin/me", m.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, From(r.Context()).UserID) })))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "page "+r.URL.Path) })
	r.idp, r.app, r.m, r.client = p, app, m, browser()
	return r
}

func browser() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }

func (r *rig) get(t *testing.T, path string) (int, string) {
	t.Helper()
	res, err := r.client.Get(r.app.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func (r *rig) backchannel(t *testing.T, token string) int {
	res, err := http.PostForm(r.app.URL+"/auth/backchannel", url.Values{"logout_token": {token}})
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

func TestSignInAndSignOut(t *testing.T) {
	r := newRig(t)
	if s, _ := r.get(t, "/admin/me"); s != http.StatusUnauthorized {
		t.Fatalf("before sign-in: %d", s)
	}
	if _, body := r.get(t, "/admin/auth/login?next=/admin/people"); body != "page /admin/people" {
		t.Fatalf("landed on %q", body)
	}
	if s, id := r.get(t, "/admin/me"); s != 200 || id != "0190-user" {
		t.Fatalf("me: %d %q", s, id)
	}
	if _, body := r.get(t, "/admin/auth/logout"); !strings.Contains(body, "id_token_hint") {
		t.Fatalf("logout: %q", body)
	}
	if s, _ := r.get(t, "/admin/me"); s != http.StatusUnauthorized {
		t.Fatalf("after sign-out: %d", s)
	}
}

func TestLoginAsksForAnAction(t *testing.T) {
	r := newRig(t)
	stop := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for action, want := range map[string]string{"password": "kc_action=UPDATE_PASSWORD", "two_step": "kc_action=CONFIGURE_TOTP", "delete_account": ""} {
		res, err := stop.Get(r.app.URL + "/admin/auth/login?action=" + action)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		where := res.Header.Get("Location")
		if want == "" && strings.Contains(where, "kc_action") || want != "" && !strings.Contains(where, want) {
			t.Errorf("%s: %s", action, where)
		}
	}
}

func TestStoredSessionHoldsNoReadableSecrets(t *testing.T) {
	r := newRig(t)
	r.get(t, "/admin/auth/login")
	u, _ := url.Parse(r.app.URL + "/admin/")
	id := r.client.Jar.Cookies(u)[0].Value
	ctx := t.Context()
	keys, err := r.m.kv.Do(ctx, r.m.kv.B().Keys().Pattern("*").Build()).AsStrSlice()
	if err != nil || len(keys) == 0 {
		t.Fatal(keys, err)
	}
	for _, k := range keys {
		v, _ := r.m.kv.Do(ctx, r.m.kv.B().Get().Key(k).Build()).ToString()
		if strings.Contains(k+v, id) || strings.Contains(v, "refresh-secret") {
			t.Fatalf("%s exposes a secret", k)
		}
	}
}

func TestNextCannotLeaveTheApp(t *testing.T) {
	r := newRig(t)
	for in, want := range map[string]string{
		"/admin/people?x=1": "/admin/people?x=1", "//evil.example": "/admin/", "https://evil.example/admin/": "/admin/",
		"/\\evil.example": "/admin/", "/drive/": "/admin/", "/admin/../drive": "/admin/", "/admin/%2e%2e/drive": "/admin/", "javascript:alert(1)": "/admin/", "": "/admin/",
	} {
		if got := r.m.safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCallbackAttacks(t *testing.T) {
	r := newRig(t)
	// A victim's browser is sent to the callback with the attacker's code (login CSRF).
	r.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	r.get(t, "/admin/auth/login")
	if s, body := r.get(t, "/admin/auth/callback?code=stolen&state=wrong"); s != 400 || !strings.Contains(body, "bad_state") {
		t.Fatalf("wrong state: %d %s", s, body)
	}
	r.client = browser()
	r.idp.nonce = "replayed"
	if s, body := r.get(t, "/admin/auth/login"); s != 400 || !strings.Contains(body, "bad_nonce") {
		t.Fatalf("wrong nonce: %d %s", s, body)
	}
	r.idp.nonce, r.idp.clientID = "", "another-app"
	if s, _ := r.get(t, "/admin/auth/login"); s != 400 {
		t.Fatalf("token for another client accepted: %d", s)
	}
	if s, _ := r.get(t, "/admin/me"); s != http.StatusUnauthorized {
		t.Fatalf("a session exists after failed sign-ins: %d", s)
	}
}

func TestRefreshIsSharedAndRevocationEndsTheSession(t *testing.T) {
	r := newRig(t)
	r.idp.lifetime = 10 * time.Second // Inside the refresh margin, so each first use refreshes.
	r.get(t, "/admin/auth/login")
	r.idp.lifetime = 5 * time.Minute
	var wg sync.WaitGroup
	var failed atomic.Int32
	for range 20 {
		wg.Go(func() {
			if res, err := r.client.Get(r.app.URL + "/admin/me"); err != nil || res.StatusCode != 200 {
				failed.Add(1)
			}
		})
	}
	wg.Wait()
	if failed.Load() != 0 || r.idp.refreshes.Load() != 1 {
		t.Fatalf("%d failed, %d refreshes", failed.Load(), r.idp.refreshes.Load())
	}

	r.client = browser()
	r.idp.lifetime = 10 * time.Second
	r.get(t, "/admin/auth/login")
	r.idp.down.Store(true)
	if s, _ := r.get(t, "/admin/me"); s != 200 {
		t.Fatalf("a valid token must survive a Keycloak outage: %d", s)
	}
	r.idp.down.Store(false)
	r.idp.revoked.Store(true)
	if s, _ := r.get(t, "/admin/me"); s != http.StatusUnauthorized {
		t.Fatalf("revoked session still works: %d", s)
	}
}

func TestBackchannelLogout(t *testing.T) {
	r := newRig(t)
	ev := map[string]any{backchannelEvent: map[string]any{}}
	r.get(t, "/admin/auth/login")
	for name, token := range map[string]string{
		"garbage":         "x",
		"an ID token":     r.idp.sign(t, map[string]any{"sub": "kc-1", "sid": "sid-1", "jti": "1", "nonce": "n"}),
		"with a nonce":    r.idp.sign(t, map[string]any{"sub": "kc-1", "sid": "sid-1", "jti": "1", "events": ev, "nonce": "n"}),
		"an old token":    r.idp.sign(t, map[string]any{"sub": "kc-1", "sid": "sid-1", "jti": "1", "events": ev, "iat": time.Now().Add(-time.Hour).Unix()}),
		"for another app": r.idp.sign(t, map[string]any{"sub": "kc-1", "sid": "sid-1", "jti": "1", "events": ev, "aud": "drive"}),
	} {
		if s := r.backchannel(t, token); s != 400 {
			t.Errorf("%s accepted: %d", name, s)
		}
	}
	if s, _ := r.get(t, "/admin/me"); s != 200 {
		t.Fatalf("refused tokens ended the session: %d", s)
	}
	if len(r.ended) != 0 {
		t.Fatalf("refused tokens were told as ended sessions: %v", r.ended)
	}
	if s := r.backchannel(t, r.idp.sign(t, map[string]any{"sub": "kc-1", "sid": "sid-1", "jti": "1", "events": ev})); s != 200 {
		t.Fatalf("logout by session: %d", s)
	}
	if s, _ := r.get(t, "/admin/me"); s != http.StatusUnauthorized {
		t.Fatalf("session survived back-channel logout: %d", s)
	}
	if len(r.ended) != 1 || !strings.HasPrefix(r.ended[0], "riwaq:admin:session:") {
		t.Fatalf("told of ended sessions: %v", r.ended)
	}
	r.get(t, "/admin/auth/login")
	if s := r.backchannel(t, r.idp.sign(t, map[string]any{"sub": "kc-1", "jti": "2", "events": ev})); s != 200 {
		t.Fatalf("logout by person: %d", s)
	}
	if s, _ := r.get(t, "/admin/me"); s != http.StatusUnauthorized {
		t.Fatalf("session survived logout of the person: %d", s)
	}
}

// Keycloak 26.8.4 lets its administrator store any attribute on an account that comes from a directory.
func TestAStoredIDIsNotBelievedOnADirectoryAccount(t *testing.T) {
	derived := DirectoryUserID("link", "entry")
	for want, c := range map[string]claims{
		"0190-user": {RiwaqID: "0190-user"},
		derived:     {RiwaqID: "0190-somebody-else", DirLink: "link", DirEntry: "entry"},
		"":          {RiwaqID: "0190-somebody-else", DirLink: "link"},
	} {
		if got := c.owner(); got != want {
			t.Errorf("%+v belongs to %q, not %q", c, got, want)
		}
	}
	if got := (claims{DirLink: "link", DirEntry: "entry"}).owner(); got != derived {
		t.Errorf("a directory account belongs to %q", got)
	}
}
