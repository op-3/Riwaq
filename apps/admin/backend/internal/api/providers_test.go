package api

import (
	"fmt"
	"html"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"riwaq/admin/internal/keycloak"
	"riwaq/common/testkit"
)

// visitor is a browser that also reaches the partner, which lives at the address that containers use.
func visitor(t *testing.T, origin string) *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{t: t, origin: origin, http: &http.Client{Jar: jar, Transport: testkit.HostTransport()}}
}

// through starts a sign-in to Admin, chooses the provider on Riwaq's sign-in page and signs in there.
// It returns the page that follows. An empty user means that the partner still knows this browser.
func (b *browser) through(provider, user string) string {
	b.t.Helper()
	start := b.start
	if start == "" {
		start = b.origin + "/admin/auth/login"
	}
	_, page := b.page(b.http.Get(start))
	link := regexp.MustCompile(`id="social-[^"]*"[^>]*href="([^"]+)"[^>]*>(?s:.*?)` + regexp.QuoteMeta(html.EscapeString(provider))).FindStringSubmatch(page)
	if link == nil {
		link = regexp.MustCompile(`href="([^"]+)"[^>]*id="social-[^"]*"[^>]*>(?s:.*?)` + regexp.QuoteMeta(html.EscapeString(provider))).FindStringSubmatch(page)
	}
	if link == nil {
		return "no link to " + provider
	}
	at := html.UnescapeString(link[1])
	if strings.HasPrefix(at, "/") {
		u, _ := url.Parse(formAction.FindStringSubmatch(page)[1])
		at = u.Scheme + "://" + u.Host + at
	}
	_, page = b.page(b.http.Get(at))
	// SAML travels in pages that post themselves: the request to the partner, the answer back to Riwaq.
	posted := func() {
		for range 3 {
			if !strings.Contains(page, `name="SAMLResponse"`) && !strings.Contains(page, `name="SAMLRequest"`) {
				return
			}
			page = b.submit(page, hidden(page))
		}
	}
	posted()
	if user == "" {
		return page
	}
	if a := formAction.FindStringSubmatch(page); a == nil || !strings.Contains(a[1], "/realms/partner/") {
		b.t.Fatalf("no sign-in page at the partner: %.600s", page)
	}
	form := url.Values{"username": {user}, "password": {testkit.PartnerPassword}}
	page = b.submit(page, form)
	posted()
	return page
}

func (b *browser) me() (int, any) {
	st, _, me := b.call("GET", "/me", nil)
	return st, me["id"]
}

// TestProviders signs people in through another organization's OpenID Connect and SAML services.
func TestProviders(t *testing.T) {
	kcURL := testkit.Keycloak(t)
	ctx, kc, origin, b := installedOn(t, kcURL)
	expect := expecting(t)
	partner := testkit.Partner(t, kcURL, map[string]string{
		"lina.there": "lina@wahat.example",         // the same person as Lina in Riwaq
		"stranger":   "stranger@elsewhere.example", // nobody in Riwaq
		"mallory":    "noura@wahat.example",        // an account at the partner that claims the administrator's address
	})

	_, _, noura := b.call("GET", "/me", nil)
	st, _, lina := b.call("POST", "/people", map[string]any{"email": "lina@wahat.example", "firstName": "Lina", "lastName": "Qasem"})
	expect("Lina", 201, "", st, "")
	id := lina["id"].(string)
	const phrase = "a long phrase for Lina 4"
	linaKC := account(t, ctx, kc, id, phrase)
	_, _, roles := b.call("GET", "/roles", nil)
	for _, r := range roles["items"].([]any) {
		if r := r.(map[string]any); r["key"] == "auditor" {
			b.call("POST", "/role-assignments", map[string]any{"roleId": r["id"], "userId": id, "reason": "Test"})
		}
	}
	people := func() float64 {
		_, _, l := b.call("GET", "/people", nil)
		return l["total"].(float64)
	}
	before := people()

	// Reading the provider's own description.
	st, code, read := b.call("POST", "/providers/read", map[string]any{"kind": "oidc", "from": partner.Base + "/realms/partner"})
	expect("read from the issuer", 200, "", st, code)
	if read["issuer"] != partner.Base+"/realms/partner" || read["tokenUrl"] == "" || read["keysUrl"] == "" {
		t.Fatalf("discovery: %v", read)
	}
	st, code, _ = b.call("POST", "/providers/read", map[string]any{"kind": "oidc", "from": partner.Base + "/realms/nobody"})
	expect("a description that is not there", 409, "provider_unreadable", st, code)
	st, code, _ = b.call("POST", "/providers/read", map[string]any{"kind": "oidc", "from": "file:///etc/passwd"})
	expect("not a web address", 422, "invalid", st, code)

	in := map[string]any{"name": "National sign-in", "kind": "oidc", "enabled": true, "secondStep": false, "clientId": partner.ClientID, "secret": partner.Secret}
	for _, k := range []string{"issuer", "authUrl", "tokenUrl", "userInfoUrl", "keysUrl", "signOutUrl"} {
		in[k] = read[k]
	}
	delete(in, "secret")
	st, code, _ = b.call("POST", "/providers", in)
	expect("without a secret", 422, "invalid", st, code)
	in["secret"] = partner.Secret
	st, code, p := b.call("POST", "/providers", in)
	expect("connect", 201, "", st, code)
	path := "/providers/" + p["id"].(string)
	if _, shown := p["secret"]; shown || p["status"] != "unused" || p["people"] != 0.0 || !strings.Contains(fmt.Sprint(p["give"]), "/realms/riwaq/broker/p-") {
		t.Errorf("after connecting: %v", p)
	}
	st, code, _ = b.call("POST", "/providers", in)
	expect("the same name twice", 422, "invalid", st, code)
	_, _, log := b.call("GET", "/audit?action=provider.create", nil)
	if s := fmt.Sprint(log); !strings.Contains(s, "National sign-in") || strings.Contains(s, partner.Secret) {
		t.Errorf("audit: %.300s", s)
	}

	// Someone the partner knows and Riwaq does not: no account appears.
	x := visitor(t, origin)
	page := x.through("National sign-in", "stranger")
	if st, _ := x.me(); st != 401 {
		t.Errorf("a stranger got in: %d", st)
	}
	if u, err := kc.FindByEmail(ctx, "stranger@elsewhere.example"); err != nil || u != nil || people() != before {
		t.Errorf("the partner created an account: %v %v, page %.300s", u, err, page)
	}

	// An account at the partner that carries the administrator's address gets nowhere without her password,
	// and can't attach itself to another account either.
	m := visitor(t, origin)
	page = m.through("National sign-in", "mallory")
	if !strings.Contains(page, `name="password"`) {
		t.Fatalf("expected Riwaq to ask who this is: %.800s", page)
	}
	page = m.submit(page, url.Values{"username": {"noura@wahat.example"}, "password": {"not her password 1"}})
	if st, _ := m.me(); st != 401 {
		t.Fatalf("signed in as the administrator without her password: %d", st)
	}
	nouraKC, err := kc.FindByEmail(ctx, "noura@wahat.example")
	if err != nil || nouraKC == nil {
		t.Fatal(err)
	}
	if links, err := kc.Links(ctx, nouraKC.ID); err != nil || len(links) != 0 {
		t.Fatalf("the administrator was linked: %v %v", links, err)
	}
	// The address only chooses which account is offered. Whoever then signs in to Riwaq is the one who gets linked:
	// with Lina's password this becomes Lina's link, never the administrator's.
	m.submit(page, url.Values{"username": {"lina@wahat.example"}, "password": {phrase}})
	if st, who := m.me(); st != 200 || who != id {
		t.Fatalf("after signing in to Riwaq as Lina: %d as %v, want Lina %s", st, who, id)
	}
	if links, err := kc.Links(ctx, nouraKC.ID); err != nil || len(links) != 0 {
		t.Fatalf("the administrator was linked: %v %v", links, err)
	}
	if links, err := kc.Links(ctx, linaKC); err != nil || len(links) != 1 || links[0].Name != "mallory" {
		t.Fatalf("Lina's link: %v %v", links, err)
	}
	// An administrator sees which account at the partner a person is linked to, and can end it.
	_, _, seen := b.call("GET", "/people/"+id+"/sign-in", nil)
	if !strings.Contains(fmt.Sprint(seen["links"]), "mallory") {
		t.Errorf("the link is not shown: %v", seen["links"])
	}
	st, code, _ = b.call("DELETE", "/people/"+id+"/links/"+p["id"].(string), nil)
	expect("end the link", 204, "", st, code)
	if st, _ := m.me(); st != 401 {
		t.Error("the session that came through the ended link is still open")
	}
	st, code, _ = b.call("POST", "/people/"+noura["id"].(string)+"/unlock", map[string]any{})
	expect("unlock after the wrong tries", 204, "", st, code)

	// Lina signs in at the partner, proves once who she is in Riwaq, and is linked.
	l := visitor(t, origin)
	page = l.through("National sign-in", "lina.there")
	if !strings.Contains(page, `name="password"`) {
		t.Fatalf("expected Riwaq to ask Lina who she is: %.800s", page)
	}
	if st, _ := l.me(); st != 401 {
		t.Fatal("signed in before proving anything")
	}
	l.submit(page, url.Values{"username": {"lina@wahat.example"}, "password": {phrase}})
	if st, who := l.me(); st != 200 || who != id {
		t.Fatalf("after linking: %d as %v, want %s", st, who, id)
	}
	// From now on the partner's sign-in is enough.
	l2 := visitor(t, origin)
	l2.through("National sign-in", "lina.there")
	if st, who := l2.me(); st != 200 || who != id {
		t.Fatalf("the second sign-in through the partner: %d as %v", st, who)
	}
	if people() != before {
		t.Error("linking changed the list of people")
	}
	// The link is to the account at the partner, not to an address. If that account later carries the
	// administrator's address, it still opens Lina's account and nothing else.
	partner.Rename(t, "mallory", "mallory@elsewhere.example")
	partner.Rename(t, "lina.there", "noura@wahat.example")
	r := visitor(t, origin)
	r.through("National sign-in", "lina.there")
	if st, who := r.me(); st != 200 || who != id {
		t.Fatalf("a linked account with a changed address: %d as %v, want Lina %s", st, who, id)
	}
	if links, err := kc.Links(ctx, nouraKC.ID); err != nil || len(links) != 0 {
		t.Fatalf("the administrator was linked: %v %v", links, err)
	}
	// A second account at the partner that carries Lina's address is not let in on the strength of the first link.
	partner.Rename(t, "mallory", "lina@wahat.example")
	second := visitor(t, origin)
	page = second.through("National sign-in", "mallory")
	if st, _ := second.me(); st != 401 || !strings.Contains(page, `name="password"`) {
		t.Fatalf("a second partner account with Lina's address: %d %.400s", st, page)
	}
	if links, err := kc.Links(ctx, linaKC); err != nil || len(links) != 1 || links[0].Name != "lina.there" {
		t.Fatalf("Lina's links: %v %v", links, err)
	}
	partner.Rename(t, "mallory", "mallory@elsewhere.example")
	partner.Rename(t, "lina.there", "lina@wahat.example")
	// One provider can be the main way to sign in, as long as it is on.
	in["main"] = true
	delete(in, "secret")
	st, code, first := b.call("PUT", path, in)
	expect("main provider", 200, "", st, code)
	if first["main"] != true {
		t.Errorf("main: %v", first["main"])
	}
	in["enabled"] = false
	st, code, _ = b.call("PUT", path, in)
	expect("main but off", 422, "invalid", st, code)
	in["enabled"], in["main"] = true, false
	st, code, _ = b.call("PUT", path, in)
	expect("no longer main", 200, "", st, code)
	// A provider that asks for the second step still lets in people who have none, as the normal sign-in does.
	in["secondStep"] = true
	delete(in, "secret")
	st, code, _ = b.call("PUT", path, in)
	expect("ask for the second step", 200, "", st, code)
	plain := visitor(t, origin)
	plain.through("National sign-in", "lina.there")
	if st, who := plain.me(); st != 200 || who != id {
		t.Fatalf("without a second step, through a provider that asks for it: %d as %v", st, who)
	}
	within := func(what string, ok func() bool) {
		t.Helper()
		for range 150 {
			if ok() {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Errorf("never happened: %s", what)
	}
	within("the provider is shown as working, with one person", func() bool {
		_, _, v := b.call("GET", path, nil)
		return v["status"] == "working" && v["people"] == 1.0 && v["lastOkAt"] != nil
	})
	_, _, own := b.call("GET", "/people/"+id+"/sign-in", nil)
	if links := fmt.Sprint(own["links"]); !strings.Contains(links, "National sign-in") || !strings.Contains(links, "lina.there") {
		t.Errorf("Lina's links: %v", own["links"])
	}
	// Her name and address in Riwaq stay as they were.
	if u, _ := kc.FindByEmail(ctx, "lina@wahat.example"); u == nil || u.FirstName != "Lina" || u.LastName != "Qasem" {
		t.Errorf("the partner rewrote the person: %+v", u)
	}

	// With a second step in Riwaq and the provider set to ask for it, the partner's sign-in alone is not enough.
	if err := kc.Ask(ctx, linaKC, keycloak.AskOTP); err != nil {
		t.Fatal(err)
	}
	s := newBrowser(t, origin)
	page = s.password("lina@wahat.example", phrase)
	form := hidden(page)
	secret := form.Get("totpSecret")
	if secret == "" {
		t.Fatalf("no setup page: %.600s", page)
	}
	used := time.Now().Unix() / 30
	form.Set("totp", totp(secret, time.Now()))
	form.Set("userLabel", "Phone")
	page = s.submit(page, form)
	// A code works once, so each use waits for the next one, as a person would.
	fresh := func() string {
		for time.Now().Unix()/30 <= used {
			time.Sleep(time.Second)
		}
		used = time.Now().Unix() / 30
		return totp(secret, time.Now())
	}
	if codes := hidden(page); codes.Get("generatedRecoveryAuthnCodes") != "" {
		s.submit(page, codes)
	}
	in["secondStep"] = true
	delete(in, "secret")
	st, code, _ = b.call("PUT", path, in)
	expect("ask for the second step", 200, "", st, code)
	l3 := visitor(t, origin)
	page = l3.through("National sign-in", "lina.there")
	if st, _ := l3.me(); st != 401 || !strings.Contains(page, `name="otp"`) {
		t.Fatalf("no second step after the partner's sign-in: %d %.600s", st, page)
	}
	l3.submit(page, url.Values{"otp": {"000000"}})
	if st, _ := l3.me(); st != 401 {
		t.Fatal("a wrong code was accepted")
	}
	l4 := visitor(t, origin)
	page = l4.through("National sign-in", "lina.there")
	l4.submit(page, url.Values{"otp": {fresh()}})
	if st, who := l4.me(); st != 200 || who != id {
		t.Fatalf("with the right code: %d %v", st, who)
	}
	b.call("POST", "/people/"+id+"/unlock", map[string]any{})

	// The secret stays unless a new one is sent, and it does not follow to another token address.
	in["tokenUrl"] = partner.Base + "/realms/other/protocol/openid-connect/token"
	st, code, _ = b.call("PUT", path, in)
	expect("another token address without the secret", 422, "invalid", st, code)
	in["tokenUrl"] = read["tokenUrl"]

	// Suspended in Riwaq: the partner can't open the door.
	st, code, _ = b.call("POST", "/people/"+id+"/suspend", map[string]any{"reason": "Leave"})
	expect("suspend", 204, "", st, code)
	time.Sleep(2 * time.Second)
	l5 := visitor(t, origin)
	l5.through("National sign-in", "lina.there")
	if st, _ := l5.me(); st != 401 {
		t.Error("a suspended person signed in through the partner")
	}
	st, code, _ = b.call("POST", "/people/"+id+"/reactivate", map[string]any{})
	expect("reactivate", 204, "", st, code)
	time.Sleep(2 * time.Second)

	// Unlinking ends her sessions, and the next sign-in through the partner asks again who she is.
	in["secondStep"] = false
	st, code, _ = b.call("PUT", path, in)
	expect("no second step", 200, "", st, code)
	l6 := visitor(t, origin)
	l6.through("National sign-in", "lina.there")
	if st, _ := l6.me(); st != 200 {
		t.Fatalf("before unlinking: %d", st)
	}
	st, code, _ = b.call("DELETE", "/people/"+id+"/links/"+p["id"].(string), nil)
	expect("unlink", 204, "", st, code)
	within("her session ends", func() bool { st, _ := l6.me(); return st == 401 })
	if links, err := kc.Links(ctx, linaKC); err != nil || len(links) != 0 {
		t.Errorf("links after unlinking: %v %v", links, err)
	}
	// A suspended person can't be linked, even with the right password and code.
	st, code, _ = b.call("POST", "/people/"+id+"/suspend", map[string]any{"reason": "Leave"})
	expect("suspend", 204, "", st, code)
	time.Sleep(2 * time.Second)
	z := visitor(t, origin)
	if page = z.through("National sign-in", "lina.there"); strings.Contains(page, `name="password"`) {
		if page = z.submit(page, url.Values{"username": {"lina@wahat.example"}, "password": {phrase}}); strings.Contains(page, `name="otp"`) {
			z.submit(page, url.Values{"otp": {fresh()}})
		}
	}
	if st, _ := z.me(); st != 401 {
		t.Error("a suspended person signed in while linking")
	}
	if links, err := kc.Links(ctx, linaKC); err != nil || len(links) != 0 {
		t.Errorf("a suspended person was linked: %v %v", links, err)
	}
	st, code, _ = b.call("POST", "/people/"+id+"/reactivate", map[string]any{})
	expect("reactivate", 204, "", st, code)
	time.Sleep(2 * time.Second)
	l7 := visitor(t, origin)
	page = l7.through("National sign-in", "lina.there")
	if st, _ := l7.me(); st != 401 || !strings.Contains(page, `name="password"`) {
		t.Fatalf("after unlinking the partner's sign-in was still enough: %d", st)
	}
	page = l7.submit(page, url.Values{"username": {"lina@wahat.example"}, "password": {phrase}})
	if strings.Contains(page, `name="otp"`) { // Linking is a full sign-in to Riwaq: the second step belongs to it.
		l7.submit(page, url.Values{"otp": {fresh()}})
	} else {
		t.Errorf("linking did not ask for Lina's second step: %.400s", page)
	}
	if st, who := l7.me(); st != 200 || who != id {
		t.Fatalf("linked again: %d %v", st, who)
	}

	// Only sign-in administrators for the whole organization manage providers.
	st, code, _ = l7.call("GET", "/providers", nil)
	expect("an auditor reads", 403, "forbidden", st, code)
	st, code, _ = l7.call("PUT", path, in)
	expect("an auditor changes", 403, "forbidden", st, code)
	st, code, _ = l7.call("DELETE", path, nil)
	expect("an auditor removes", 403, "forbidden", st, code)

	// Switched off: no link on the sign-in page, and the people who came through it are signed out.
	in["enabled"] = false
	st, code, off := b.call("PUT", path, in)
	expect("switch off", 200, "", st, code)
	if off["status"] != "off" {
		t.Errorf("status: %v", off["status"])
	}
	within("sessions through the provider end", func() bool { st, _ := l7.me(); return st == 401 })
	if page := visitor(t, origin).through("National sign-in", ""); page != "no link to National sign-in" {
		t.Errorf("a provider that is off is still offered: %.200s", page)
	}

	// SAML 2.0, described by the partner's metadata.
	st, code, meta := b.call("POST", "/providers/read", map[string]any{"kind": "saml", "from": partner.Metadata})
	expect("read metadata", 200, "", st, code)
	saml := map[string]any{"name": "Partner authority", "kind": "saml", "enabled": true, "secondStep": false, "nameId": "email", "emailAttribute": "",
		"entityId": meta["entityId"], "signInUrl": meta["signInUrl"], "signOutUrl": meta["signOutUrl"], "certificates": meta["certificates"]}
	saml["certificates"] = []any{"not a certificate"}
	st, code, _ = b.call("POST", "/providers", saml)
	expect("something that is not a certificate", 422, "invalid", st, code)
	saml["certificates"] = []any{}
	st, code, _ = b.call("POST", "/providers", saml)
	expect("no certificate", 422, "invalid", st, code)
	saml["certificates"] = meta["certificates"]
	st, code, sp := b.call("POST", "/providers", saml)
	expect("connect SAML", 201, "", st, code)
	samlPath := "/providers/" + sp["id"].(string)
	// Only one provider is the main one: making another the main one takes it from the first.
	saml["main"] = true
	st, code, _ = b.call("PUT", samlPath, saml)
	expect("SAML as the main provider", 200, "", st, code)
	in["enabled"], in["main"] = true, true
	st, code, _ = b.call("PUT", path, in)
	expect("OpenID Connect as the main provider", 200, "", st, code)
	if _, _, v := b.call("GET", samlPath, nil); v["main"] != false {
		t.Errorf("two main providers: %v", v["main"])
	}
	in["enabled"], in["main"], saml["main"] = false, false, false
	st, code, _ = b.call("PUT", path, in)
	expect("off again", 200, "", st, code)
	// The provider names people by their address.
	if page = visitor(t, origin).through("Partner authority", "lina.there"); !strings.Contains(page, `name="password"`) {
		t.Fatalf("with the address as name, Riwaq did not ask who this is: %.1500s", regexp.MustCompile(`(?s)<(script|style|svg)[^>]*>.*?</(script|style|svg)>|<[^>]+>|\s+`).ReplaceAllString(page, " "))
	}
	if signing, _ := sp["signing"].([]any); len(signing) != 1 || signing[0].(map[string]any)["fingerprint"] == "" || signing[0].(map[string]any)["notAfter"] == nil {
		t.Errorf("certificate details: %v", sp["signing"])
	}
	// The provider names people by an ID of its own and sends the address as an attribute. Until Riwaq is told which
	// attribute that is, there is nobody to offer.
	saml["nameId"] = "persistent"
	st, code, _ = b.call("PUT", samlPath, saml)
	expect("an ID as name without an attribute for the address", 422, "invalid", st, code)
	saml["emailAttribute"] = "wrong-name"
	st, code, _ = b.call("PUT", samlPath, saml)
	expect("the wrong attribute", 200, "", st, code)
	if page = visitor(t, origin).through("Partner authority", "lina.there"); strings.Contains(page, `name="password"`) {
		t.Error("an answer without an address offered an account")
	}
	saml["emailAttribute"] = "mail"
	st, code, changed := b.call("PUT", samlPath, saml)
	expect("the right attribute", 200, "", st, code)
	if changed["nameId"] != "persistent" || changed["emailAttribute"] != "mail" {
		t.Errorf("stored: %v %v", changed["nameId"], changed["emailAttribute"])
	}
	a := visitor(t, origin)
	page = a.through("Partner authority", "lina.there")
	if !strings.Contains(page, `name="password"`) {
		t.Fatalf("expected Riwaq to ask Lina who she is after SAML: %.1500s", regexp.MustCompile(`(?s)<(script|style|svg)[^>]*>.*?</(script|style|svg)>|<[^>]+>|\s+`).ReplaceAllString(page, " "))
	}
	page = a.submit(page, url.Values{"username": {"lina@wahat.example"}, "password": {phrase}})
	if strings.Contains(page, `name="otp"`) {
		a.submit(page, url.Values{"otp": {fresh()}})
	}
	if st, who := a.me(); st != 200 || who != id {
		t.Fatalf("after linking through SAML: %d %v", st, who)
	}
	a2 := visitor(t, origin)
	a2.through("Partner authority", "lina.there")
	if st, who := a2.me(); st != 200 || who != id {
		t.Fatalf("the second sign-in through SAML: %d %v", st, who)
	}
	within("SAML is shown as working", func() bool {
		_, _, v := b.call("GET", samlPath, nil)
		return v["status"] == "working" && v["people"] == 1.0
	})

	// The partner renews its certificate. Answers signed with the new key are refused until an administrator
	// stores the new certificate, and the page says that sign-ins fail.
	partner.RotateKeys(t)
	a3 := visitor(t, origin)
	a3.through("Partner authority", "lina.there")
	if st, _ := a3.me(); st != 401 {
		t.Fatal("an answer signed with an unknown key was accepted")
	}
	within("SAML is shown as failing", func() bool {
		_, _, v := b.call("GET", samlPath, nil)
		return v["status"] == "failing" && v["lastError"] != ""
	})
	_, _, failing := b.call("GET", samlPath, nil)
	t.Logf("after the partner changed its key: %v", failing["lastError"])
	st, code, renewed := b.call("POST", "/providers/read", map[string]any{"kind": "saml", "from": partner.Metadata})
	expect("read the new metadata", 200, "", st, code)
	if fmt.Sprint(renewed["certificates"]) == fmt.Sprint(meta["certificates"]) {
		t.Fatal("the partner's metadata still shows the old certificate")
	}
	saml["certificates"] = renewed["certificates"]
	st, code, _ = b.call("PUT", samlPath, saml)
	expect("store the new certificate", 200, "", st, code)
	a4 := visitor(t, origin)
	a4.through("Partner authority", "lina.there")
	if st, who := a4.me(); st != 200 || who != id {
		t.Fatalf("with the new certificate: %d %v", st, who)
	}
	within("SAML works again", func() bool {
		_, _, v := b.call("GET", samlPath, nil)
		return v["status"] == "working"
	})

	// Removing a provider removes its links and signs its people out. The people stay.
	st, code, _ = b.call("DELETE", samlPath, nil)
	expect("remove SAML", 204, "", st, code)
	within("sessions end", func() bool { st, _ := a4.me(); return st == 401 })
	if links, err := kc.Links(ctx, linaKC); err != nil || len(links) != 1 {
		t.Errorf("links after removing SAML: %v %v", links, err)
	}
	st, code, _ = b.call("DELETE", path, nil)
	expect("remove OpenID Connect", 204, "", st, code)
	if _, _, l := b.call("GET", "/providers", nil); l["total"] != 0.0 || people() != before {
		t.Errorf("at the end: %v providers, %v people", l["total"], people())
	}
}
