package keycloak

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"riwaq/common/httpx"
	"riwaq/common/seal"
	"riwaq/common/session"
	"riwaq/common/testkit"
)

const password = "correct horse battery 9"

var loginAction = regexp.MustCompile(`action="([^"]+)"`)

// TestRealKeycloak walks one person through the real server: provision, sync, sign in, suspend.
func TestRealKeycloak(t *testing.T) {
	ctx := context.Background()
	base := testkit.Keycloak(t)
	boot, err := Bootstrap(ctx, base, "boot", "boot-test")
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	app := testkit.HostServer(t, mux) // Keycloak calls it back from its container
	t.Cleanup(app.Close)
	_, port, _ := strings.Cut(strings.TrimPrefix(app.URL, "http://"), ":")
	cfg := Config{ServiceClientID: "riwaq-service", ServiceSecret: "svc-secret", DefaultLang: "en",
		Apps: []App{{ClientID: "riwaq-admin", Secret: "app-secret", BaseURL: app.URL + "/admin", InternalURL: "http://host.docker.internal:" + port}}}
	for range 2 { // Provisioning runs again on every update.
		if err := boot.Provision(ctx, cfg); err != nil {
			t.Fatal(err)
		}
	}
	kc := New(base, cfg.ServiceClientID, cfg.ServiceSecret)
	if _, err := kc.do(ctx, http.MethodGet, "/master/users", nil, nil); !IsStatus(err, http.StatusForbidden) && !IsStatus(err, http.StatusUnauthorized) {
		t.Errorf("the service account reaches the master realm: %v", err)
	}
	// The version Admin records for the sign-in service comes from the running Keycloak.
	if v, err := kc.Version(ctx); err != nil || v != strings.TrimPrefix(testkit.KeycloakImage[strings.LastIndex(testkit.KeycloakImage, ":")+1:], "v") {
		t.Errorf("version: %q %v (image %s)", v, err, testkit.KeycloakImage)
	}

	chosen := DefaultPolicy
	chosen.Methods.Passkey, chosen.Password.MinLength = true, 14
	if err := kc.SetPolicy(ctx, chosen); err != nil {
		t.Fatal(err)
	}
	if err := boot.Provision(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if now, err := kc.Policy(ctx); err != nil || now != chosen {
		t.Errorf("an update changed the administrator's choices: %+v %v", now, err)
	}

	p := Person{RiwaqID: "0190f000-0000-7000-8000-000000000001", Email: "dana@wahat.example", FirstName: "Dana", LastName: "Khoury", Lang: "ar", Enabled: true}
	id, err := kc.SyncUser(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	p.Email, p.LastName = "dana.k@wahat.example", "الخوري"
	if again, err := kc.SyncUser(ctx, p); err != nil || again != id {
		t.Fatalf("a new email must update the same account: %s %s %v", id, again, err)
	}
	clash := p
	clash.RiwaqID = "0190f000-0000-7000-8000-000000000002"
	if _, err := kc.SyncUser(ctx, clash); !IsStatus(err, http.StatusConflict) {
		t.Errorf("an address in use must conflict, not take over the account: %v", err)
	}
	if err := kc.SetPassword(ctx, id, "short"); !IsStatus(err, http.StatusBadRequest) {
		t.Errorf("the password policy is not applied: %v", err)
	}
	if err := kc.SetPassword(ctx, id, password); err != nil {
		t.Fatal(err)
	}

	box, _ := seal.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	issuer := base + "/realms/" + Realm
	m, err := session.New(session.Config{App: "admin", BaseURL: app.URL + "/admin", Issuer: issuer, InternalURL: issuer, ClientID: "riwaq-admin", ClientSecret: "app-secret", MaxAge: time.Hour}, testkit.Valkey(t), box)
	if err != nil {
		t.Fatal(err)
	}
	mux.HandleFunc("/admin/auth/login", httpx.Handler(m.Login))
	mux.HandleFunc("/admin/auth/callback", httpx.Handler(m.Callback))
	mux.HandleFunc("/auth/backchannel", httpx.Handler(m.Backchannel))
	mux.Handle("/admin/me", m.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode(session.From(r.Context())) })))
	mux.HandleFunc("/admin/", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "signed in") })

	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar}
	read := func(res *http.Response, err error) (int, string) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	signIn := func() string {
		t.Helper()
		_, page := read(browser.Get(app.URL + "/admin/auth/login"))
		a := loginAction.FindStringSubmatch(page)
		if a == nil {
			t.Fatalf("no sign-in form: %.300s", page)
		}
		_, page = read(browser.PostForm(html.UnescapeString(a[1]), url.Values{"username": {p.Email}, "password": {password}}))
		return page
	}
	if page := signIn(); page != "signed in" {
		t.Fatalf("sign-in: %.500s", page)
	}
	status, body := read(browser.Get(app.URL + "/admin/me"))
	var s session.Session
	if _ = json.Unmarshal([]byte(body), &s); status != 200 || s.UserID != p.RiwaqID || s.Email != p.Email || s.AuthTime.Unix() <= 0 {
		t.Fatalf("session: %d %s", status, body)
	}
	if open, err := kc.Sessions(ctx, id); err != nil || len(open) != 1 {
		t.Fatalf("open sessions: %v %v", open, err)
	}

	// Suspend: Keycloak must call our back channel, and the session must be gone within seconds.
	p.Enabled = false
	if _, err := kc.SyncUser(ctx, p); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := kc.EndSessions(ctx, id); err != nil {
		t.Fatal(err)
	}
	for status = 200; status == 200 && time.Since(start) < 10*time.Second; time.Sleep(50 * time.Millisecond) {
		status, _ = read(browser.Get(app.URL + "/admin/me"))
	}
	if status != http.StatusUnauthorized {
		t.Fatalf("a suspended person is still signed in: %d", status)
	}
	t.Logf("session ended %s after suspension", time.Since(start).Round(time.Millisecond))
	if page := signIn(); page == "signed in" {
		t.Fatal("a suspended person signed in again")
	}

	// What reconciliation reads: every account, with the mark Riwaq put on its own, and an account that somebody
	// created in Keycloak directly, which carries none.
	if _, err := boot.do(ctx, http.MethodPost, realm("/users"), map[string]any{"username": "stray", "email": "Stray@Elsewhere.example", "enabled": true}, nil); err != nil {
		t.Fatal(err)
	}
	accounts, err := kc.Accounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var mine, stray *Account
	for i, a := range accounts {
		switch {
		case a.Service:
			t.Errorf("an application's account is listed without saying so, or at all: %+v", a)
		case a.ID == id:
			mine = &accounts[i]
		case a.Email == "stray@elsewhere.example": // the realm signs people in by email, so that is the user name too
			stray = &accounts[i]
		}
	}
	if mine == nil || mine.RiwaqID != p.RiwaqID || mine.Enabled || mine.Directory || mine.Email != p.Email {
		t.Errorf("Riwaq's own account, suspended above: %+v", mine)
	}
	if stray == nil || stray.RiwaqID != "" || !stray.Enabled || stray.Email != "stray@elsewhere.example" {
		t.Fatalf("the account made in Keycloak directly: %+v in %+v", stray, accounts)
	}
	if err := kc.SetEnabled(ctx, stray.ID, false); err != nil {
		t.Fatal(err)
	}
	if now, err := kc.Account(ctx, stray.ID); err != nil || now == nil || now.Enabled || now.Username != stray.Username || now.Email != stray.Email {
		t.Errorf("after switching it off: %+v %v", now, err)
	}
	if gone, err := kc.Account(ctx, "0190f000-0000-7000-8000-00000000ffff"); err != nil || gone != nil {
		t.Errorf("an account that does not exist: %+v %v", gone, err)
	}
	if err := kc.DeleteUser(ctx, stray.ID); err != nil {
		t.Fatal(err)
	}

	for range 2 { // Deleting twice is not an error.
		if err := kc.DeleteUser(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
}
