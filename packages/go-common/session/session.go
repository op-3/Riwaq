// Package session signs people in through Keycloak (Authorization Code with PKCE) and keeps
// the session on the server. Tokens never reach the browser.
package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/valkey-io/valkey-go"
	"golang.org/x/oauth2"

	"riwaq/common/httpx"
	"riwaq/common/seal"
)

const (
	loginTTL      = 10 * time.Minute
	refreshMargin = 20 * time.Second
	// backchannelEvent is the fixed event name from OpenID Connect Back-Channel Logout 1.0.
	backchannelEvent = "http://schemas.openid.net/event/backchannel-logout"
)

type Config struct {
	App          string // cookie and key prefix, such as "admin"
	BaseURL      string // public URL of the app without a trailing slash, such as https://work.example/admin
	Issuer       string // public issuer, compared with the "iss" claim
	InternalURL  string // the same realm on the private network, used for token and key requests
	ClientID     string
	ClientSecret string
	MaxAge       time.Duration // absolute limit whatever Keycloak says
	// SignedIn is told about each new session and its browser. A failure there never stops a sign-in.
	SignedIn func(ctx context.Context, sid, userAgent string)
	// Ended is told which sessions (Session.Key) were ended on purpose: signed out here or elsewhere, or ended by an
	// administrator. It is not told about sessions that ran out.
	Ended func(keys []string)
}

// Session is what handlers may see. Tokens stay inside the package.
type Session struct {
	UserID    string    `json:"userId"` // Riwaq ID, stable for life
	Subject   string    `json:"subject"`
	SID       string    `json:"sid"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	AuthTime  time.Time `json:"authTime"`
	ACR       string    `json:"acr"`
	CreatedAt time.Time `json:"createdAt"`
	// Directory is set for an account that comes from an organization's directory: its password is the directory's.
	Directory bool `json:"directory"`

	key string // Valkey key, also identifies the session for "sign out this one"
}

// Key names this session on the server, for Config.Ended. It is not a credential: the cookie can't be made from it.
func (s *Session) Key() string { return s.key }

type record struct {
	Session
	Access  time.Time `json:"accessUntil"`
	Refresh []byte    `json:"refresh"`
	IDToken []byte    `json:"idToken"`
}

type pending struct {
	State, Nonce, Verifier, Next string
}

type Manager struct {
	cfg      Config
	kv       valkey.Client
	box      *seal.Box
	oauth    oauth2.Config
	idTokens *oidc.IDTokenVerifier
	logouts  *oidc.IDTokenVerifier
	path     string
	secure   bool
	client   *http.Client
}

type claims struct {
	RiwaqID  string `json:"riwaq_uid"`
	DirEntry string `json:"riwaq_dir"`      // set by Keycloak for accounts that come from a directory
	DirLink  string `json:"riwaq_dir_link"` // which directory
	SID      string `json:"sid"`
	Name     string `json:"name"`
	Email    string `json:"email"`
	AuthTime int64  `json:"auth_time"`
	ACR      string `json:"acr"`
	Nonce    string `json:"nonce"`
}

// directoryIDs is the namespace of the IDs below. It must never change.
var directoryIDs = uuid.MustParse("5f0c7a0e-6d3b-5c53-9a40-52697761710a")

// DirectoryUserID is the Riwaq ID of someone who comes from a directory. Such an account belongs to its directory, so
// the ID isn't stored on it as it is for everyone else. It is derived from the directory (an ID that
// Keycloak chose) and the entry's permanent ID in that directory. A directory can therefore never produce the ID of
// someone else, and a person who leaves and returns is the same person.
func DirectoryUserID(link, entry string) string {
	return uuid.NewSHA1(directoryIDs, []byte(link+"\x00"+entry)).String()
}

// owner is the Riwaq ID of the person the token is about, or "" when the account isn't set up for Riwaq. The ID of an
// account from a directory is always derived: one that somebody stored on the account is never believed.
func (c claims) owner() string {
	switch {
	case c.DirLink == "" && c.DirEntry == "":
		return c.RiwaqID
	case c.DirLink == "" || c.DirEntry == "":
		return ""
	}
	return DirectoryUserID(c.DirLink, c.DirEntry)
}

func New(cfg Config, kv valkey.Client, box *seal.Box) (*Manager, error) {
	base, err := url.Parse(cfg.BaseURL)
	if err != nil || base.Host == "" {
		return nil, errors.New("session: bad base URL")
	}
	client := &http.Client{Timeout: 10 * time.Second}
	const protocol = "/protocol/openid-connect"
	keys := oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), client), cfg.InternalURL+protocol+"/certs")
	algs := []string{oidc.RS256, oidc.ES256, oidc.PS256}
	return &Manager{
		cfg: cfg, kv: kv, box: box, client: client, secure: base.Scheme == "https", path: base.Path + "/",
		oauth: oauth2.Config{
			ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, RedirectURL: cfg.BaseURL + "/auth/callback",
			Scopes:   []string{oidc.ScopeOpenID, "profile", "email"},
			Endpoint: oauth2.Endpoint{AuthURL: cfg.Issuer + protocol + "/auth", TokenURL: cfg.InternalURL + protocol + "/token", AuthStyle: oauth2.AuthStyleInHeader},
		},
		idTokens: oidc.NewVerifier(cfg.Issuer, keys, &oidc.Config{ClientID: cfg.ClientID, SupportedSigningAlgs: algs}),
		// Logout tokens may have no expiry claim. Freshness is checked through "iat" below.
		logouts: oidc.NewVerifier(cfg.Issuer, keys, &oidc.Config{ClientID: cfg.ClientID, SupportedSigningAlgs: algs, SkipExpiryCheck: true}),
	}, nil
}

func (m *Manager) cookieName(kind string) string {
	if m.secure {
		return "__Secure-riwaq_" + m.cfg.App + "_" + kind
	}
	return "riwaq_" + m.cfg.App + "_" + kind
}

func (m *Manager) setCookie(w http.ResponseWriter, kind, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: m.cookieName(kind), Value: value, Path: m.path, MaxAge: maxAge,
		HttpOnly: true, Secure: m.secure, SameSite: http.SameSiteLaxMode})
}

func (m *Manager) key(kind, id string) string { return "riwaq:" + m.cfg.App + ":" + kind + ":" + id }

func hash(v string) string {
	h := sha256.Sum256([]byte(v))
	return hex.EncodeToString(h[:])
}

// SafeNext accepts only a path inside this app, so sign-in cannot be used as an open redirect.
func (m *Manager) safeNext(next string) string {
	u, err := url.Parse(next)
	if err != nil || u.Host != "" || u.Scheme != "" || !strings.HasPrefix(u.Path, m.path) ||
		strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n\t") || strings.Contains(u.Path, "..") {
		return m.path
	}
	return u.RequestURI()
}

// actions are the changes a person may ask the sign-in service for while signing in ("action=..."): Keycloak's
// application-initiated actions. Keycloak itself refuses a password to an account that comes from a directory.
var actions = map[string]string{"password": "UPDATE_PASSWORD", "two_step": "CONFIGURE_TOTP"}

// Login starts a sign-in. "fresh=1" asks for the password again before a sensitive change.
func (m *Manager) Login(w http.ResponseWriter, r *http.Request) error {
	p := pending{State: seal.Token(), Nonce: seal.Token(), Verifier: oauth2.GenerateVerifier(), Next: m.safeNext(r.URL.Query().Get("next"))}
	id := seal.Token()
	b, _ := json.Marshal(p)
	if err := m.kv.Do(r.Context(), m.kv.B().Set().Key(m.key("login", hash(id))).Value(string(b)).Ex(loginTTL).Build()).Error(); err != nil {
		return fmt.Errorf("session: save login: %w", err)
	}
	m.setCookie(w, "login", id, int(loginTTL.Seconds()))
	opts := []oauth2.AuthCodeOption{oidc.Nonce(p.Nonce), oauth2.S256ChallengeOption(p.Verifier)}
	if lang := r.URL.Query().Get("lang"); lang == "ar" || lang == "en" {
		opts = append(opts, oauth2.SetAuthURLParam("ui_locales", lang))
	}
	if a, ok := actions[r.URL.Query().Get("action")]; ok {
		opts = append(opts, oauth2.SetAuthURLParam("kc_action", a))
	}
	if r.URL.Query().Get("fresh") == "1" {
		opts = append(opts, oauth2.SetAuthURLParam("prompt", "login"), oauth2.SetAuthURLParam("max_age", "0"))
	}
	http.Redirect(w, r, m.oauth.AuthCodeURL(p.State, opts...), http.StatusSeeOther)
	return nil
}

func (m *Manager) Callback(w http.ResponseWriter, r *http.Request) error {
	ctx, q := r.Context(), r.URL.Query()
	restart := func() error {
		http.Redirect(w, r, m.path+"auth/login", http.StatusSeeOther)
		return nil
	}
	c, err := r.Cookie(m.cookieName("login"))
	if err != nil {
		return restart() // Back button or an old tab.
	}
	m.setCookie(w, "login", "", -1)
	// GETDEL makes the login state single use.
	raw, err := m.kv.Do(ctx, m.kv.B().Getdel().Key(m.key("login", hash(c.Value))).Build()).AsBytes()
	if valkey.IsValkeyNil(err) {
		return restart()
	} else if err != nil {
		return fmt.Errorf("session: read login: %w", err)
	}
	var p pending
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	if q.Get("state") == "" || q.Get("state") != p.State {
		return httpx.E(http.StatusBadRequest, "bad_state", "Sign-in could not be completed. Start again.")
	}
	if q.Get("iss") != "" && q.Get("iss") != m.cfg.Issuer {
		return httpx.E(http.StatusBadRequest, "bad_issuer", "Sign-in could not be completed. Start again.")
	}
	if code := q.Get("error"); code != "" {
		slog.WarnContext(ctx, "sign-in refused", "reason", code)
		return httpx.E(http.StatusForbidden, "sign_in_refused", "Sign-in was not completed.")
	}
	token, err := m.oauth.Exchange(oidc.ClientContext(ctx, m.client), q.Get("code"), oauth2.VerifierOption(p.Verifier))
	if err != nil {
		return fmt.Errorf("session: code exchange: %w", err)
	}
	rec, err := m.build(ctx, token, nil)
	if err != nil {
		return err
	}
	if rec.nonce != p.Nonce {
		return httpx.E(http.StatusBadRequest, "bad_nonce", "Sign-in could not be completed. Start again.")
	}
	// Always a new ID. An ID from before sign-in is never promoted.
	if old, err := r.Cookie(m.cookieName("session")); err == nil {
		m.drop(ctx, m.key("session", hash(old.Value)))
	}
	id := seal.Token()
	rec.record.key = m.key("session", hash(id))
	if err := m.save(ctx, &rec.record, token, false); err != nil {
		return err
	}
	m.setCookie(w, "session", id, 0)
	if m.cfg.SignedIn != nil {
		m.cfg.SignedIn(ctx, rec.SID, r.UserAgent())
	}
	http.Redirect(w, r, p.Next, http.StatusSeeOther)
	return nil
}

type built struct {
	record
	nonce string
}

// build verifies the ID token and encrypts what must be kept. prev is set on refresh.
func (m *Manager) build(ctx context.Context, token *oauth2.Token, prev *record) (*built, error) {
	raw, _ := token.Extra("id_token").(string)
	idt, err := m.idTokens.Verify(oidc.ClientContext(ctx, m.client), raw)
	if err != nil {
		return nil, fmt.Errorf("session: ID token: %w", err)
	}
	var c claims
	if err := idt.Claims(&c); err != nil {
		return nil, err
	}
	c.RiwaqID = c.owner()
	if c.RiwaqID == "" || c.SID == "" {
		return nil, httpx.E(http.StatusForbidden, "unknown_account", "This account is not set up for Riwaq.")
	}
	rec := record{Session: Session{UserID: c.RiwaqID, Subject: idt.Subject, SID: c.SID, Name: c.Name, Email: c.Email,
		AuthTime: time.Unix(c.AuthTime, 0), ACR: c.ACR, CreatedAt: time.Now(), Directory: c.DirEntry != ""}, Access: token.Expiry}
	if prev != nil {
		if prev.UserID != c.RiwaqID || prev.Subject != idt.Subject {
			return nil, errors.New("session: the refreshed token belongs to someone else")
		}
		rec.CreatedAt, rec.key = prev.CreatedAt, prev.key
	}
	rec.Refresh = m.box.Seal([]byte(token.RefreshToken), "refresh")
	rec.IDToken = m.box.Seal([]byte(raw), "id")
	return &built{rec, c.Nonce}, nil
}

// save stores the session. With existing set, a session that a logout deleted meanwhile stays deleted.
func (m *Manager) save(ctx context.Context, rec *record, token *oauth2.Token, existing bool) error {
	ttl := time.Until(rec.CreatedAt.Add(m.cfg.MaxAge))
	if s, ok := token.Extra("refresh_expires_in").(float64); ok && s > 0 {
		ttl = min(ttl, time.Duration(s)*time.Second)
	}
	if ttl <= 0 {
		return httpx.ErrUnauthenticated
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	// Index by Keycloak session and by person, so back-channel logout can find every session.
	sid, sub := m.key("sid", rec.SID), m.key("sub", rec.Subject)
	long := int64(m.cfg.MaxAge.Seconds())
	set := m.kv.B().Set().Key(rec.key).Value(string(b)).Ex(ttl).Build()
	if existing {
		set = m.kv.B().Set().Key(rec.key).Value(string(b)).Xx().Ex(ttl).Build()
	}
	if err := m.kv.Do(ctx, set).Error(); valkey.IsValkeyNil(err) {
		return httpx.ErrUnauthenticated
	} else if err != nil {
		return fmt.Errorf("session: save: %w", err)
	}
	for _, res := range m.kv.DoMulti(ctx,
		m.kv.B().Sadd().Key(sid).Member(rec.key).Build(), m.kv.B().Expire().Key(sid).Seconds(long).Build(),
		m.kv.B().Sadd().Key(sub).Member(rec.key).Build(), m.kv.B().Expire().Key(sub).Seconds(long).Build(),
	) {
		if err := res.Error(); err != nil {
			return fmt.Errorf("session: save: %w", err)
		}
	}
	return nil
}

func (m *Manager) load(ctx context.Context, key string) (*record, error) {
	b, err := m.kv.Do(ctx, m.kv.B().Get().Key(key).Build()).AsBytes()
	if valkey.IsValkeyNil(err) {
		return nil, httpx.ErrUnauthenticated
	} else if err != nil {
		return nil, fmt.Errorf("session: load: %w", err)
	}
	var rec record
	if err := json.Unmarshal(b, &rec); err != nil {
		return nil, err
	}
	rec.key = key
	return &rec, nil
}

func (m *Manager) drop(ctx context.Context, keys ...string) {
	if len(keys) == 0 {
		return
	}
	if err := m.kv.Do(ctx, m.kv.B().Del().Key(keys...).Build()).Error(); err != nil {
		slog.ErrorContext(ctx, "could not delete sessions", "error", err, "count", len(keys))
	}
}

// Get returns the signed-in person, refreshing with Keycloak when the access token runs out.
// A failed refresh is how a lost back-channel logout is noticed.
func (m *Manager) Get(r *http.Request) (*Session, error) {
	c, err := r.Cookie(m.cookieName("session"))
	if err != nil {
		return nil, httpx.ErrUnauthenticated
	}
	ctx := r.Context()
	rec, err := m.load(ctx, m.key("session", hash(c.Value)))
	if err != nil {
		return nil, err
	}
	if time.Until(rec.Access) > refreshMargin {
		return &rec.Session, nil
	}
	return m.refresh(ctx, rec)
}

func (m *Manager) refresh(ctx context.Context, rec *record) (*Session, error) {
	lock := rec.key + ":refresh"
	err := m.kv.Do(ctx, m.kv.B().Set().Key(lock).Value("1").Nx().Ex(15*time.Second).Build()).Error()
	if valkey.IsValkeyNil(err) {
		// Another request is refreshing. Wait for its result instead of refreshing twice.
		for range 60 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
			cur, err := m.load(ctx, rec.key)
			if err != nil {
				return nil, err
			}
			if time.Until(cur.Access) > refreshMargin {
				return &cur.Session, nil
			}
		}
		return nil, httpx.E(http.StatusServiceUnavailable, "sign_in_unavailable", "Sign-in is not answering. Try again.")
	} else if err != nil {
		return nil, fmt.Errorf("session: lock: %w", err)
	}
	defer m.drop(context.WithoutCancel(ctx), lock)

	// The session may have been refreshed between our read and our lock.
	if cur, err := m.load(ctx, rec.key); err != nil {
		return nil, err
	} else if time.Until(cur.Access) > refreshMargin {
		return &cur.Session, nil
	}
	old, err := m.box.Open(rec.Refresh, "refresh")
	if err != nil {
		m.drop(ctx, rec.key)
		return nil, httpx.ErrUnauthenticated
	}
	token, err := m.oauth.TokenSource(oidc.ClientContext(ctx, m.client), &oauth2.Token{RefreshToken: string(old)}).Token()
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && re.Response.StatusCode < 500 {
			m.drop(ctx, rec.key)
			return nil, httpx.ErrUnauthenticated
		}
		// Keycloak is down. The access token still counts until it really ends, then fail closed.
		if time.Now().Before(rec.Access) {
			return &rec.Session, nil
		}
		slog.WarnContext(ctx, "cannot refresh, Keycloak is not answering", "error", err)
		return nil, httpx.E(http.StatusServiceUnavailable, "sign_in_unavailable", "Sign-in is not answering. Try again.")
	}
	next, err := m.build(ctx, token, rec)
	if err != nil {
		m.drop(ctx, rec.key)
		return nil, err
	}
	if err := m.save(ctx, &next.record, token, true); err != nil {
		return nil, err
	}
	return &next.record.Session, nil
}

// Logout ends the local session and returns the Keycloak address that ends the shared one.
func (m *Manager) Logout(w http.ResponseWriter, r *http.Request) error {
	q := url.Values{"client_id": {m.cfg.ClientID}, "post_logout_redirect_uri": {m.cfg.BaseURL + "/"}}
	if c, err := r.Cookie(m.cookieName("session")); err == nil {
		key := m.key("session", hash(c.Value))
		if rec, err := m.load(r.Context(), key); err == nil {
			if idt, err := m.box.Open(rec.IDToken, "id"); err == nil {
				q.Set("id_token_hint", string(idt))
			}
		}
		m.drop(r.Context(), key)
		m.ended(key)
	}
	m.setCookie(w, "session", "", -1)
	httpx.JSON(w, http.StatusOK, map[string]string{"redirect": m.cfg.Issuer + "/protocol/openid-connect/logout?" + q.Encode()})
	return nil
}

// Backchannel is called by Keycloak when a session ends anywhere. It is authenticated by the
// signed logout token, so it sits outside the session and origin checks.
func (m *Manager) Backchannel(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	bad := httpx.E(http.StatusBadRequest, "bad_logout_token", "The logout token is not valid.")
	if err := r.ParseForm(); err != nil {
		return bad
	}
	tok, err := m.logouts.Verify(oidc.ClientContext(r.Context(), m.client), r.PostForm.Get("logout_token"))
	if err != nil {
		slog.WarnContext(r.Context(), "logout token refused", "error", err)
		return bad
	}
	var c struct {
		SID    string                     `json:"sid"`
		JTI    string                     `json:"jti"`
		Nonce  *string                    `json:"nonce"`
		Events map[string]json.RawMessage `json:"events"`
	}
	if err := tok.Claims(&c); err != nil {
		return bad
	}
	if _, ok := c.Events[backchannelEvent]; !ok || c.Nonce != nil || c.JTI == "" || (c.SID == "" && tok.Subject == "") ||
		time.Since(tok.IssuedAt).Abs() > 5*time.Minute {
		return bad
	}
	index := m.key("sub", tok.Subject)
	if c.SID != "" {
		index = m.key("sid", c.SID)
	}
	if err := m.endIndex(r.Context(), index); err != nil {
		return err
	}
	w.WriteHeader(http.StatusOK)
	return nil
}

func (m *Manager) endIndex(ctx context.Context, index string) error {
	keys, err := m.kv.Do(ctx, m.kv.B().Smembers().Key(index).Build()).AsStrSlice()
	if err != nil && !valkey.IsValkeyNil(err) {
		return fmt.Errorf("session: logout: %w", err)
	}
	if err := m.kv.Do(ctx, m.kv.B().Del().Key(append(slices.Clone(keys), index)...).Build()).Error(); err != nil {
		return fmt.Errorf("session: logout: %w", err)
	}
	m.ended(keys...)
	return nil
}

func (m *Manager) ended(keys ...string) {
	if m.cfg.Ended != nil && len(keys) > 0 {
		m.cfg.Ended(keys)
	}
}

// EndAll removes every local session of a person (by Keycloak subject) at once.
func (m *Manager) EndAll(ctx context.Context, subject string) error {
	return m.endIndex(ctx, m.key("sub", subject))
}

type ctxKey struct{}

// NewContext returns ctx carrying s, as Require does. Servers use Require; tests use this to name a person.
func NewContext(ctx context.Context, s *Session) context.Context {
	return context.WithValue(ctx, ctxKey{}, s)
}

func From(ctx context.Context) *Session {
	s, _ := ctx.Value(ctxKey{}).(*Session)
	return s
}

// Require rejects requests without a valid session.
func (m *Manager) Require(next http.Handler) http.Handler {
	return httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		s, err := m.Get(r)
		if err != nil {
			return err
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, s)))
		return nil
	})
}
