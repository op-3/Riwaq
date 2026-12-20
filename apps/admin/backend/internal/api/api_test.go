package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	netmail "net/mail"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	agentapi "riwaq/admin/internal/agent"
	"riwaq/admin/internal/connected"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/directory"
	"riwaq/admin/internal/federation"
	apps "riwaq/admin/internal/installed"
	"riwaq/admin/internal/keycloak"
	"riwaq/admin/internal/mail"
	"riwaq/admin/internal/mail/mailtest"
	"riwaq/admin/internal/people"
	"riwaq/admin/internal/providers"
	"riwaq/admin/internal/setup"
	"riwaq/admin/internal/signin"
	"riwaq/admin/internal/testdb"
	"riwaq/common/seal"
	"riwaq/common/session"
	"riwaq/common/testkit"
)

func TestClientIP(t *testing.T) {
	s := &Server{Proxies: []netip.Prefix{netip.MustParsePrefix("172.30.0.0/16")}}
	for _, c := range []struct{ remote, forwarded, want string }{
		{"172.30.0.5:1", "203.0.113.9", "203.0.113.9"},
		{"172.30.0.5:1", "10.0.0.1, 203.0.113.9", "203.0.113.9"}, // the first one was made up by the client
		{"203.0.113.9:1", "10.0.0.1", "203.0.113.9"},             // did not come through our proxy
		{"172.30.0.5:1", "", "172.30.0.5"},
		{"172.30.0.5:1", "nonsense", "172.30.0.5"},
		{"[::ffff:172.30.0.5]:1", "::ffff:203.0.113.9", "203.0.113.9"},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = c.remote
		if c.forwarded != "" {
			r.Header.Set("X-Forwarded-For", c.forwarded)
		}
		if got := s.clientIP(r).String(); got != c.want {
			t.Errorf("%s via %s: got %s, want %s", c.forwarded, c.remote, got, c.want)
		}
	}
}

var formAction = regexp.MustCompile(`action="([^"]+)"`)

var (
	proceed = regexp.MustCompile(`href="([^"]*action-token[^"]*)"`)
	anyLink = regexp.MustCompile(`https?://[^\s"<>]*action-token[^\s"<>]*`)
)

// mailLink reads the link from the plain text part.
func mailLink(t *testing.T, m *netmail.Message) string {
	t.Helper()
	_, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	part, err := multipart.NewReader(m.Body, params["boundary"]).NextPart() // decodes quoted-printable
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(part)
	link := anyLink.FindString(string(body))
	if link == "" {
		t.Fatalf("no link in: %s", body)
	}
	return html.UnescapeString(link)
}

type browser struct {
	t      *testing.T
	origin string
	http   *http.Client
	start  string // where a sign-in begins, if not at Admin
}

func newBrowser(t *testing.T, origin string) *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{t: t, origin: origin, http: &http.Client{Jar: jar}}
}

func (b *browser) page(res *http.Response, err error) (int, string) {
	b.t.Helper()
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(body)
}

func (b *browser) signIn(email, password string) {
	b.t.Helper()
	_, page := b.page(b.http.Get(b.origin + "/admin/auth/login"))
	a := formAction.FindStringSubmatch(page)
	if a == nil {
		b.t.Fatalf("no sign-in form: %.300s", page)
	}
	b.page(b.http.PostForm(html.UnescapeString(a[1]), url.Values{"username": {email}, "password": {password}}))
}

// call returns the status, the error code and the body.
func (b *browser) call(method, path string, in any) (int, string, map[string]any) {
	b.t.Helper()
	var body io.Reader
	if in != nil {
		raw, _ := json.Marshal(in)
		body = strings.NewReader(string(raw))
	}
	req, _ := http.NewRequest(method, b.origin+"/admin/api/v1"+path, body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", b.origin)
	req.Header.Set("X-Riwaq-Request", "1")
	status, raw := b.page(b.http.Do(req))
	out := map[string]any{}
	_ = json.Unmarshal([]byte(raw), &out)
	code, _ := out["code"].(string)
	return status, code, out
}

const ownerPassword = "correct horse battery 9"

// installed starts Admin with real PostgreSQL, Valkey and Keycloak, sets it up, and signs Noura in.
func installed(t *testing.T) (context.Context, *keycloak.Client, string, *browser) {
	return installedOn(t, testkit.Keycloak(t))
}

// installedOn uses a Keycloak that the test started itself, for example one on a private network.
func installedOn(t *testing.T, kcURL string) (context.Context, *keycloak.Client, string, *browser) {
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	pool, kv := testdb.New(t), testkit.Valkey(t)

	var h http.Handler
	app := testkit.HostServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Caddy removes the prefix in the same way.
		http.StripPrefix("/admin", h).ServeHTTP(w, r)
	}))
	t.Cleanup(app.Close)
	_, port, _ := strings.Cut(strings.TrimPrefix(app.URL, "http://"), ":")
	boot, err := keycloak.Bootstrap(ctx, kcURL, "boot", "boot-test")
	if err != nil {
		t.Fatal(err)
	}
	if err := boot.Provision(ctx, keycloak.Config{ServiceClientID: "riwaq-service", ServiceSecret: "svc", DefaultLang: "en",
		Apps: []keycloak.App{{ClientID: "riwaq-admin", Secret: "app", BaseURL: app.URL + "/admin", InternalURL: "http://host.docker.internal:" + port + "/admin"}}}); err != nil {
		t.Fatal(err)
	}
	kc := keycloak.New(kcURL, "riwaq-service", "svc")
	box, _ := seal.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	realm := kcURL + "/realms/" + keycloak.Realm
	ses, err := session.New(session.Config{App: "admin", BaseURL: app.URL + "/admin", Issuer: realm, InternalURL: realm, ClientID: "riwaq-admin", ClientSecret: "app", MaxAge: time.Hour,
		SignedIn: func(ctx context.Context, sid, userAgent string) {
			if err := db.New(pool).AddDevice(ctx, db.AddDeviceParams{SessionID: sid, UserAgent: userAgent}); err != nil {
				t.Error(err)
			}
		}}, kv, box)
	if err != nil {
		t.Fatal(err)
	}
	ps := people.New(pool)
	go ps.Run(ctx, kc)
	post := mail.New(pool, box, kc)
	go post.RunTemplates(ctx)
	fs := federation.New(pool, kc, ps.Nudge)
	go fs.Run(ctx)
	h = (&Server{Pool: pool, Federation: fs, Providers: providers.New(pool, kc, realm), Connected: connected.New(pool, kc, realm, nil, ps.Nudge), Installed: apps.New(pool), Sessions: ses, People: ps, Directory: directory.New(pool), Mail: post, SignIn: signin.New(pool, kc, ps.Nudge), Agent: agentapi.NewService(pool, nil), PublicURL: app.URL + "/admin", Ready: pool.Ping}).Handler()

	in := setup.Input{OrganizationEn: "Wahat", OrganizationAr: "واحات", Lang: "en", TimeZone: "Asia/Riyadh", FirstName: "Noura", LastName: "Harbi", Email: "noura@wahat.example", Password: "short"}
	if err := setup.Run(ctx, pool, kc, in); err == nil {
		t.Fatal("a weak password was accepted")
	}
	in.Password = ownerPassword
	if err := setup.Run(ctx, pool, kc, in); err != nil {
		t.Fatalf("setup after a failed attempt: %v", err)
	}
	if err := setup.Run(ctx, pool, kc, in); !errors.Is(err, setup.ErrDone) {
		t.Fatalf("setup ran twice: %v", err)
	}

	b := newBrowser(t, app.URL)
	if st, code, _ := b.call("GET", "/people", nil); st != 401 || code != "signed_out" {
		t.Errorf("without a session: %d %s", st, code)
	}
	b.signIn(in.Email, in.Password)
	return ctx, kc, app.URL, b
}

func expecting(t *testing.T) func(what string, status int, code string, gotStatus int, gotCode string) {
	return func(what string, status int, code string, gotStatus int, gotCode string) {
		t.Helper()
		if status != gotStatus || code != gotCode {
			t.Errorf("%s: got %d %q, want %d %q", what, gotStatus, gotCode, status, code)
		}
	}
}

// account waits until the worker has created the person in Keycloak, and gives them a password.
func account(t *testing.T, ctx context.Context, kc *keycloak.Client, id, password string) string {
	t.Helper()
	for range 100 {
		if u, err := kc.FindByRiwaqID(ctx, id); err == nil && u != nil {
			if err := kc.SetPassword(ctx, u.ID, password); err != nil {
				t.Fatal(err)
			}
			return u.ID
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the account never reached Keycloak")
	return ""
}

// TestWholePath runs installation, sign-in and the API.
func TestWholePath(t *testing.T) {
	ctx, kc, origin, b := installed(t)
	expect := expecting(t)
	in := setup.Input{Email: "noura@wahat.example", Password: ownerPassword}
	var st int
	var code string
	st, _, me := b.call("GET", "/me", nil)
	if st != 200 || me["email"] != in.Email || me["permissions"].(map[string]any)["backup"] == nil {
		t.Fatalf("me: %d %v", st, me)
	}

	st, _, dep := b.call("POST", "/departments", map[string]any{"nameEn": "Planning", "nameAr": "التخطيط"})
	expect("department", 201, "", st, "")
	st, _, omar := b.call("POST", "/people", map[string]any{"email": "omar@wahat.example", "firstName": "Omar", "lastName": "Salem", "departmentId": dep["id"]})
	expect("person", 201, "", st, "")
	if _, leaked := omar["keycloakId"]; leaked {
		t.Error("internal columns are in the response")
	}
	id := omar["id"].(string)
	st, code, _ = b.call("POST", "/people", map[string]any{"email": "x@y.example", "firstName": "X", "lastName": "Y", "status": "active"})
	expect("unknown field", 400, "bad_json", st, code)
	st, code, _ = b.call("GET", "/people?pageSize=100000", nil)
	expect("page size", 422, "invalid", st, code)
	st, code, _ = b.call("GET", "/people/not-an-id", nil)
	expect("bad id", 404, "not_found", st, code)

	// The worker creates the account in Keycloak. Then Omar can sign in, but is not an administrator.
	account(t, ctx, kc, id, in.Password)
	// An invitation: Keycloak sends the email, its link sets the password, and the first sign-in activates the account.
	invitation := map[string]any{"emails": []string{"huda@wahat.example", "omar@wahat.example"}, "days": 7}
	st, code, _ = b.call("POST", "/invitations", invitation)
	expect("invite without a mail server", 409, "mail_not_set_up", st, code)
	post := mailtest.Start(t, false)
	st, code, saved := b.call("PUT", "/settings/mail", map[string]any{"host": "host.docker.internal", "port": post.Port, "security": "none", "username": "", "fromAddress": "riwaq@wahat.example", "fromName": "Riwaq"})
	expect("mail server", 200, "", st, code)
	if _, leaked := saved["password"]; leaked {
		t.Error("the mail password is in the response")
	}
	// An administrator words the invitation. The sign-in service sends it, with the organization's name filled in
	// and markup in the wording kept as text.
	st, code, _ = b.call("PUT", "/settings/mail/templates/invitation/en", map[string]any{"subject": "Join us {today}", "title": "Welcome to {organization}", "text": "It's <b>ready</b> & waiting at {organization}.", "button": "Begin"})
	expect("email wording", 204, "", st, code)
	for range 100 {
		if texts, _ := kc.Texts(ctx, "en"); texts["inviteTitle"] != "" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	st, code, sent := b.call("POST", "/invitations", invitation)
	expect("invite", 200, "", st, code)
	if sent["invited"] != 1.0 || fmt.Sprint(sent["skipped"]) != "[omar@wahat.example]" {
		t.Errorf("invitations: %v", sent)
	}
	_, _, found := b.call("GET", "/people?search=huda", nil)
	hid := found["items"].([]any)[0].(map[string]any)["id"].(string)
	raw := post.Next(t)
	m, err := netmail.ReadMessage(strings.NewReader(raw))
	if err != nil || !strings.Contains(m.Header.Get("To"), "huda@wahat.example") {
		t.Fatalf("invitation: %v %s", err, raw)
	}
	link := mailLink(t, m)
	// This Keycloak runs without Riwaq's email theme, so only the subject can be checked here. The heading, the
	// message and that markup stays text are checked against the real theme in tests/e2e/templates.spec.ts.
	if subject, _ := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject")); subject != "Join us {today}" {
		t.Errorf("the invitation's subject is %q", subject)
	}
	st, code, _ = b.call("DELETE", "/settings/mail/templates/invitation/en", nil)
	expect("standard wording again", 204, "", st, code)
	h1 := newBrowser(t, origin)
	_, page := h1.page(h1.http.Get(link))
	if next := proceed.FindStringSubmatch(page); next != nil {
		u, _ := url.Parse(link)
		ref, err := u.Parse(html.UnescapeString(next[1]))
		if err != nil {
			t.Fatal(err)
		}
		_, page = h1.page(h1.http.Get(ref.String()))
	}
	// Keycloak decides the order of the two forms. The address is not the person's to change, even with a forged form.
	filled := map[string]bool{}
	for range 2 {
		form := formAction.FindStringSubmatch(page)
		if form == nil {
			t.Fatalf("no form: %q", page)
		}
		in, which := url.Values{"firstName": {"Huda"}, "lastName": {"Saleh"}, "email": {"boss@wahat.example"}, "username": {"boss@wahat.example"}}, "name"
		if strings.Contains(page, "password-new") {
			in, which = url.Values{"password-new": {"a long enough phrase 7"}, "password-confirm": {"a long enough phrase 7"}}, "password"
		}
		filled[which] = true
		_, page = h1.page(h1.http.PostForm(html.UnescapeString(form[1]), in))
	}
	if !filled["name"] || !filled["password"] {
		t.Fatalf("forms: %v, then %q", filled, page)
	}
	h2 := newBrowser(t, origin)
	h2.signIn("huda@wahat.example", "a long enough phrase 7")
	st, code, _ = h2.call("GET", "/people", nil)
	expect("signed in, not an administrator", 403, "not_admin", st, code)
	var huda map[string]any
	for range 150 { // Sign-ins are read every five seconds.
		if _, _, huda = b.call("GET", "/people/"+hid, nil); huda["firstName"] != "" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if huda["status"] != "active" || huda["firstName"] != "Huda" || huda["lastName"] != "Saleh" {
		t.Errorf("after the first sign-in: %v", huda)
	}
	if u, err := kc.FindByRiwaqID(ctx, hid); err != nil || u.Email != "huda@wahat.example" || u.Username != "huda@wahat.example" {
		t.Errorf("the address changed: %+v %v", u, err)
	}
	_, again := h2.page(newBrowser(t, origin).http.Get(link))
	if strings.Contains(again, "password-new") {
		t.Error("the invitation link works twice")
	}

	o := newBrowser(t, origin)
	o.signIn("omar@wahat.example", in.Password)
	st, code, _ = o.call("GET", "/people", nil)
	expect("not an administrator", 403, "not_admin", st, code)

	// With the auditor role Omar can read the audit log and nothing else, starting with the next request.
	_, _, roles := b.call("GET", "/roles", nil)
	var auditor string
	for _, r := range roles["items"].([]any) {
		if m := r.(map[string]any); m["key"] == "auditor" {
			auditor = m["id"].(string)
		}
	}
	st, _, given := b.call("POST", "/role-assignments", map[string]any{"roleId": auditor, "userId": id, "reason": "Review"})
	expect("assign", 201, "", st, "")
	st, code, _ = o.call("GET", "/people", nil)
	expect("auditor reads people", 403, "forbidden", st, code)
	st, code, _ = o.call("POST", "/people/"+id+"/suspend", map[string]any{"reason": "x"})
	expect("auditor changes people", 403, "forbidden", st, code)

	seen, cursor := map[string]bool{}, ""
	for page := 0; ; page++ {
		st, code, log := o.call("GET", "/audit?pageSize=2&cursor="+cursor, nil)
		expect("audit", 200, "", st, code)
		for _, e := range log["items"].([]any) {
			m := e.(map[string]any)
			if seen[m["id"].(string)] {
				t.Error("an event is on two pages")
			}
			seen[m["id"].(string)] = true
			if m["action"] == "user.create" && !strings.HasSuffix(fmt.Sprint(m["after"].(map[string]any)["email"]), "@wahat.example") {
				t.Errorf("details: %v", m["after"])
			}
			seen[fmt.Sprint(m["action"])] = true
		}
		next, more := log["nextCursor"].(string)
		if !more || page > 20 {
			break
		}
		cursor = next
	}
	for _, a := range []string{"organization.setup", "department.create", "user.create", "role.assign", "access.denied"} {
		if !seen[a] {
			t.Errorf("no audit record for %s", a)
		}
	}

	st, _, _ = b.call("DELETE", "/role-assignments/"+given["id"].(string), nil)
	expect("unassign", 204, "", st, "")
	st, code, _ = o.call("GET", "/audit", nil)
	expect("after the role is gone", 403, "not_admin", st, code)

	// Suspending in Admin must end the session by itself.
	st, _, _ = b.call("POST", "/people/"+id+"/suspend", map[string]any{"reason": "Left"})
	expect("suspend", 204, "", st, "")
	start := time.Now()
	for st = 403; st != 401 && time.Since(start) < 15*time.Second; time.Sleep(50 * time.Millisecond) {
		st, _, _ = o.call("GET", "/me", nil)
	}
	expect("session after suspension", 401, "", st, "")
	t.Logf("session ended %s after suspension", time.Since(start).Round(time.Millisecond))

	// Cross-site requests fail even with a valid cookie.
	req, _ := http.NewRequest("POST", origin+"/admin/api/v1/departments", strings.NewReader(`{"nameEn":"A","nameAr":"A"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example")
	if st, body := b.page(b.http.Do(req)); st != 403 || !strings.Contains(body, "cross_site") {
		t.Errorf("cross-site: %d %s", st, body)
	}
}
