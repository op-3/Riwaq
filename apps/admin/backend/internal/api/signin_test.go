package api

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"riwaq/admin/internal/mail/mailtest"
)

var (
	hiddenInput = regexp.MustCompile(`(?s)<input[^>]*type="hidden"[^>]*>`)
	attribute   = regexp.MustCompile(`(name|value)="([^"]*)"`)
)

// hidden returns the hidden fields of a form.
func hidden(page string) url.Values {
	out := url.Values{}
	for _, tag := range hiddenInput.FindAllString(page, -1) {
		var name, value string
		for _, a := range attribute.FindAllStringSubmatch(tag, -1) {
			if a[1] == "name" {
				name = a[2]
			} else {
				value = html.UnescapeString(a[2])
			}
		}
		out.Set(name, value)
	}
	return out
}

// totp is RFC 6238 with Keycloak's settings: SHA-1, six digits, 30 seconds.
func totp(secret string, at time.Time) string {
	var c [8]byte
	binary.BigEndian.PutUint64(c[:], uint64(at.Unix()/30))
	m := hmac.New(sha1.New, []byte(secret))
	m.Write(c[:])
	sum := m.Sum(nil)
	o := sum[len(sum)-1] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[o:])&0x7fffffff)%1_000_000)
}

func (b *browser) submit(page string, in url.Values) string {
	b.t.Helper()
	a := formAction.FindStringSubmatch(page)
	if a == nil {
		b.t.Fatalf("no form: %.600s", page)
	}
	_, next := b.page(b.http.PostForm(html.UnescapeString(a[1]), in))
	return next
}

// password opens the sign-in page, sends the password, and returns what follows.
func (b *browser) password(email, password string) string {
	b.t.Helper()
	_, page := b.page(b.http.Get(b.origin + "/admin/auth/login"))
	return b.submit(page, url.Values{"username": {email}, "password": {password}})
}

type agent struct{ name string }

func (a agent) RoundTrip(r *http.Request) (*http.Response, error) {
	r.Header.Set("User-Agent", a.name)
	return http.DefaultTransport.RoundTrip(r)
}

func TestSignInAdministration(t *testing.T) {
	ctx, kc, origin, b := installed(t)
	expect := expecting(t)
	within := func(what string, f func() bool) {
		t.Helper()
		for start := time.Now(); time.Since(start) < 15*time.Second; time.Sleep(100 * time.Millisecond) {
			if f() {
				return
			}
		}
		t.Fatalf("not within 15 seconds: %s", what)
	}
	items := func(path string) []map[string]any {
		t.Helper()
		st, code, v := b.call("GET", path, nil)
		expect(path, 200, "", st, code)
		out := []map[string]any{}
		for _, i := range v["items"].([]any) {
			out = append(out, i.(map[string]any))
		}
		return out
	}

	_, _, created := b.call("POST", "/people", map[string]any{"email": "omar@wahat.example", "firstName": "Omar", "lastName": "Salem"})
	id := created["id"].(string)
	const phrase = "another fine phrase 4"
	kcID := account(t, ctx, kc, id, phrase)
	o := newBrowser(t, origin)
	o.http.Transport = agent{"Mozilla/5.0 (iPhone; CPU iPhone OS 19_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/19.0 Mobile/15E148 Safari/604.1"}
	o.signIn("omar@wahat.example", phrase)

	// Policies: refused when they make no sense, otherwise applied by Keycloak at once.
	st, code, v := b.call("GET", "/sign-in/settings", nil)
	expect("settings", 200, "", st, code)
	in := map[string]any{"methods": v["methods"], "password": v["password"], "sessions": v["sessions"], "lockout": v["lockout"], "resetByEmail": true, "twoStepFor": "no_one"}
	if fmt.Sprint(v["methods"]) != "map[otp:true passkey:false recoveryCodes:true securityKey:true]" || fmt.Sprint(v["password"]) != "map[blockCommon:true history:5 maxAgeDays:0 minLength:12]" || v["twoStepFor"] != "no_one" {
		t.Errorf("settings of a new installation: %v", v)
	}
	in["methods"], in["twoStepFor"] = map[string]any{"otp": false, "securityKey": false, "recoveryCodes": false, "passkey": false}, "everyone"
	st, code, _ = b.call("PUT", "/sign-in/settings", in)
	expect("two steps without a method", 422, "invalid", st, code)
	in["methods"], in["twoStepFor"] = map[string]any{"otp": true, "securityKey": true, "recoveryCodes": true, "passkey": true}, "no_one"
	in["password"] = map[string]any{"minLength": 8, "maxAgeDays": 180, "history": 0, "blockCommon": true}
	in["lockout"] = map[string]any{"attempts": 3, "minutes": 15}
	in["sessions"] = map[string]any{"maxMinutes": 720, "idleMinutes": 60}
	st, code, v = b.call("PUT", "/sign-in/settings", in)
	expect("save", 200, "", st, code)
	if fmt.Sprint(v["methods"]) != fmt.Sprint(in["methods"]) || fmt.Sprint(v["password"]) != fmt.Sprint(in["password"]) || fmt.Sprint(v["lockout"]) != fmt.Sprint(in["lockout"]) || fmt.Sprint(v["sessions"]) != fmt.Sprint(in["sessions"]) {
		t.Errorf("Keycloak keeps something else: %v", v)
	}
	if p, err := kc.Policy(ctx); err != nil || !p.Methods.Passkey {
		t.Errorf("passkeys: %v %v", p.Methods, err)
	}
	if err := kc.SetPassword(ctx, kcID, "password123"); err == nil {
		t.Error("a common password was accepted")
	}

	// Sessions show the person, the app and the browser. Ending one closes it in the app.
	open := items("/sessions")
	if len(open) != 2 || len(items("/sessions?search=omar")) != 1 || len(items("/sessions?device=phone")) != 1 || len(items("/sessions?app=drive")) != 0 {
		t.Fatalf("sessions: %v", open)
	}
	mine := items("/sessions?search=omar")[0]
	if fmt.Sprint(mine["apps"]) != "[admin]" || fmt.Sprint(mine["device"]) != "map[browser:Safari kind:phone system:iPhone]" || mine["current"] != false {
		t.Errorf("session: %v", mine)
	}
	if noura := items("/sessions?search=noura")[0]; noura["current"] != true {
		t.Errorf("own session: %v", noura)
	}
	st, code, _ = b.call("DELETE", "/sessions/"+mine["id"].(string), nil)
	expect("end one", 204, "", st, code)
	within("the session ends", func() bool { st, _, _ := o.call("GET", "/me", nil); return st == 401 })
	st, code, _ = b.call("DELETE", "/sessions/"+mine["id"].(string), nil)
	expect("end it again", 404, "not_found", st, code)

	// Three wrong tries lock the account, even for the right password, until an administrator unlocks it.
	for range 3 {
		o.password("omar@wahat.example", "wrong")
	}
	o.password("nobody@wahat.example", "wrong")
	if page := o.password("omar@wahat.example", phrase); !strings.Contains(page, "password") {
		t.Errorf("a locked account signed in: %.300s", page)
	}
	var seen map[string]any
	within("the lock shows", func() bool {
		_, _, seen = b.call("GET", "/sign-in/overview", nil)
		return len(seen["locked"].([]any)) == 1
	})
	if l := seen["locked"].([]any)[0].(map[string]any); l["email"] != "omar@wahat.example" || l["failures"].(float64) < 2 { // Very fast tries lock earlier.
		t.Errorf("locked: %v", l)
	}
	st, code, _ = b.call("POST", "/people/"+id+"/unlock", nil)
	expect("unlock", 204, "", st, code)
	o.signIn("omar@wahat.example", phrase)
	if st, _, _ := o.call("GET", "/me", nil); st != 403 {
		t.Errorf("after unlocking: %d", st)
	}
	within("the history is complete", func() bool { return len(items("/sign-in/history?days=1&result=ok&search=omar")) == 2 })
	if failed := items("/sign-in/history?days=1&result=failed"); len(failed) < 5 {
		t.Errorf("failed tries: %v", failed)
	} else {
		nobody := 0
		for _, f := range failed {
			if f["person"] == nil {
				nobody++
			}
		}
		if nobody != 1 || strings.Contains(fmt.Sprint(failed), "nobody@") {
			t.Errorf("an unknown address must be counted but not stored: %v", failed)
		}
	}

	// Two steps for everyone: the next sign-in sets up the app and the recovery codes.
	in["twoStepFor"] = "everyone"
	st, code, _ = b.call("PUT", "/sign-in/settings", in)
	expect("two steps for everyone", 200, "", st, code)
	within("Keycloak is told", func() bool {
		_, _, p := b.call("GET", "/people/"+id+"/sign-in", nil)
		return fmt.Sprint(p["asked"]) == "[CONFIGURE_TOTP]"
	})
	p := newBrowser(t, origin)
	page := p.password("omar@wahat.example", phrase)
	form := hidden(page)
	secret := form.Get("totpSecret")
	if secret == "" {
		t.Fatalf("no setup page: %.600s", page)
	}
	form.Set("totp", totp(secret, time.Now()))
	form.Set("userLabel", "Phone")
	page = p.submit(page, form)
	codes := hidden(page)
	if codes.Get("generatedRecoveryAuthnCodes") == "" {
		t.Fatalf("no recovery codes after the setup: %.600s", page)
	}
	p.submit(page, codes)
	if st, _, _ := p.call("GET", "/me", nil); st != 403 {
		t.Errorf("after the setup: %d", st)
	}

	// Afterwards the password alone is not enough, and wrong codes count as wrong tries.
	q := newBrowser(t, origin)
	page = q.password("omar@wahat.example", phrase)
	if st, _, _ := q.call("GET", "/me", nil); st != 401 || !strings.Contains(page, `name="otp"`) {
		t.Fatalf("no second step: %d %.600s", st, page)
	}
	page = q.submit(page, url.Values{"otp": {"000000"}})
	if st, _, _ := q.call("GET", "/me", nil); st != 401 {
		t.Error("a wrong code was accepted")
	}
	q.submit(page, url.Values{"otp": {totp(secret, time.Now().Add(30*time.Second))}}) // The first code can't be used twice.
	if st, _, _ := q.call("GET", "/me", nil); st != 403 {
		t.Errorf("after the right code: %d", st)
	}
	_, _, who := b.call("GET", "/people/"+id+"/sign-in", nil)
	var app, recovery map[string]any
	for _, m := range who["methods"].([]any) {
		if m := m.(map[string]any); m["type"] == "otp" {
			app = m
		} else if m["type"] == "recovery-authn-codes" {
			recovery = m
		}
	}
	if app == nil || app["label"] != "Phone" || recovery == nil || recovery["left"] != 12.0 && recovery["left"] != 10.0 || fmt.Sprint(who["asked"]) != "[]" || who["passwordSetAt"] == nil {
		t.Fatalf("sign-in of one person: %v", who)
	}
	within("coverage", func() bool {
		_, _, v := b.call("GET", "/sign-in/overview", nil)
		return v["coverage"].(map[string]any)["twoStep"] == 1.0
	})

	// A lost phone: the method goes away, and the policy asks for a new one by itself.
	st, code, _ = b.call("DELETE", "/people/"+id+"/two-step/"+app["id"].(string), nil)
	expect("remove the app", 204, "", st, code)
	within("asked again", func() bool {
		_, _, p := b.call("GET", "/people/"+id+"/sign-in", nil)
		return fmt.Sprint(p["asked"]) == "[CONFIGURE_TOTP]"
	})
	// The recovery codes still protect the account until they are removed as well.
	page = newBrowser(t, origin).password("omar@wahat.example", phrase)
	if !strings.Contains(page, "recoveryCodeInput") {
		t.Errorf("without the app a recovery code must be asked for: %.600s", page)
	}
	st, code, _ = b.call("DELETE", "/people/"+id+"/two-step/"+recovery["id"].(string), nil)
	expect("remove the recovery codes", 204, "", st, code)
	in["twoStepFor"] = "no_one"
	in["methods"].(map[string]any)["passkey"] = false
	b.call("PUT", "/sign-in/settings", in)
	within("no longer asked", func() bool {
		_, _, p := b.call("GET", "/people/"+id+"/sign-in", nil)
		return fmt.Sprint(p["asked"]) == "[]"
	})
	st, code, _ = b.call("POST", "/people/"+id+"/two-step", map[string]any{"method": "webauthn-passwordless"})
	expect("ask for a method that is off", 409, "method_off", st, code)

	// Password resets: by email, or at the next sign-in.
	st, code, _ = b.call("POST", "/people/"+id+"/password-reset", map[string]any{"how": "email"})
	expect("reset without a mail server", 409, "mail_not_set_up", st, code)
	post := mailtest.Start(t, false)
	b.call("PUT", "/settings/mail", map[string]any{"host": "host.docker.internal", "port": post.Port, "security": "none", "username": "", "fromAddress": "riwaq@wahat.example", "fromName": "Riwaq"})
	st, code, _ = b.call("POST", "/people/"+id+"/password-reset", map[string]any{"how": "email"})
	expect("reset by email", 204, "", st, code)
	if m := post.Next(t); !strings.Contains(m, "omar@wahat.example") || !strings.Contains(m, "30 minutes") {
		t.Errorf("email: %s", m)
	}
	st, code, _ = b.call("POST", "/people/"+id+"/password-reset", map[string]any{"how": "next_sign_in"})
	expect("reset at the next sign-in", 204, "", st, code)
	if page := newBrowser(t, origin).password("omar@wahat.example", phrase); !strings.Contains(page, "password-new") {
		t.Errorf("no new password was asked for: %.400s", page)
	}

	// Everyone out, except the administrator who asks.
	st, code, v = b.call("DELETE", "/sessions", nil)
	expect("end all", 200, "", st, code)
	if v["people"] != 1.0 {
		t.Errorf("end all: %v", v)
	}
	within("everyone else is out", func() bool { st, _, _ := q.call("GET", "/me", nil); return st == 401 })
	if st, _, _ := b.call("GET", "/me", nil); st != 200 {
		t.Errorf("the administrator was signed out as well: %d", st)
	}

	// Nobody without the permission, and nothing about stronger administrators.
	_, _, roles := b.call("GET", "/roles", nil)
	var auditor, support string
	for _, r := range roles["items"].([]any) {
		switch m := r.(map[string]any); m["key"] {
		case "auditor":
			auditor = m["id"].(string)
		case "user_admin", "people_admin":
			support = m["id"].(string)
		}
	}
	if err := kc.Ask(ctx, kcID, "", "UPDATE_PASSWORD"); err != nil {
		t.Fatal(err)
	}
	b.call("POST", "/role-assignments", map[string]any{"roleId": auditor, "userId": id, "reason": "Test"})
	o.signIn("omar@wahat.example", phrase)
	_, _, noura := b.call("GET", "/me", nil)
	for _, c := range [][2]string{{"GET", "/sessions"}, {"DELETE", "/sessions"}, {"GET", "/sign-in/settings"}, {"GET", "/sign-in/history"}, {"GET", "/people/" + noura["id"].(string) + "/sign-in"}, {"DELETE", "/people/" + noura["id"].(string) + "/sessions"}} {
		st, code, _ = o.call(c[0], c[1], nil)
		expect(c[0]+" "+c[1]+" as auditor", 403, "forbidden", st, code)
	}
	if support == "" {
		t.Fatalf("no role for people: %v", roles)
	}
	b.call("POST", "/role-assignments", map[string]any{"roleId": support, "userId": id, "reason": "Test"})
	st, code, _ = o.call("POST", "/people/"+noura["id"].(string)+"/password-reset", map[string]any{"how": "next_sign_in"})
	if st != 403 || code != "stronger_admin" && code != "fresh_signin_required" {
		t.Errorf("resetting a super administrator: %d %s", st, code)
	}
}
