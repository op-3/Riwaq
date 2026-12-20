package api

import (
	"bytes"
	"compress/flate"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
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

// relying is a system that signs people in with Riwaq, as a connected app does. It never fetches its own address:
// the answer is read from the redirect.
type relying struct {
	*browser
	realm, clientID, secret, redirect string
	back                              *url.URL
	otp                               func() string // the person's code app, if they have one
}

func party(t *testing.T, realm, clientID, secret, redirect string) *relying {
	jar, _ := cookiejar.New(nil)
	r := &relying{realm: realm, clientID: clientID, secret: secret, redirect: redirect}
	r.browser = &browser{t: t, http: &http.Client{Jar: jar, Transport: testkit.HostTransport(), CheckRedirect: func(req *http.Request, _ []*http.Request) error {
		if strings.HasPrefix(req.URL.String(), r.redirect) {
			r.back = req.URL
			return http.ErrUseLastResponse
		}
		return nil
	}}}
	return r
}

// as is the same browser at another app: the session in Keycloak is shared.
func (r *relying) as(clientID, secret, redirect string) *relying {
	next := &relying{browser: r.browser, realm: r.realm, clientID: clientID, secret: secret, redirect: redirect}
	r.browser.http.CheckRedirect = func(req *http.Request, _ []*http.Request) error {
		if strings.HasPrefix(req.URL.String(), next.redirect) {
			next.back = req.URL
			return http.ErrUseLastResponse
		}
		return nil
	}
	return next
}

func (r *relying) address() string {
	return r.realm + "/protocol/openid-connect/auth?" + url.Values{"client_id": {r.clientID}, "redirect_uri": {r.redirect}, "response_type": {"code"}, "scope": {"openid"}, "state": {"s"}}.Encode()
}

// open asks Riwaq to sign the person in and returns the page that Riwaq shows, if it shows one.
func (r *relying) open() string {
	r.t.Helper()
	r.back = nil
	_, page := r.page(r.http.Get(r.address()))
	return page
}

// signIn opens the app and enters the password if Riwaq asks for it.
func (r *relying) signIn(email, password string) string {
	r.t.Helper()
	page := r.open()
	if r.back == nil && strings.Contains(page, `name="password"`) {
		page = r.submit(page, url.Values{"username": {email}, "password": {password}})
	}
	return page
}

func (r *relying) code() string {
	if r.back == nil {
		return ""
	}
	return r.back.Query().Get("code")
}

// tokens exchanges the code as the app's server would.
func (r *relying) tokens(secret string) (int, map[string]any) {
	r.t.Helper()
	res, err := http.PostForm(r.realm+"/protocol/openid-connect/token", url.Values{"grant_type": {"authorization_code"}, "code": {r.code()}, "redirect_uri": {r.redirect}, "client_id": {r.clientID}, "client_secret": {secret}})
	if err != nil {
		r.t.Fatal(err)
	}
	defer res.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

// claims is what the app learns about the person: the ID token and the user-info answer together.
func (r *relying) claims() map[string]any {
	r.t.Helper()
	if r.code() == "" {
		r.t.Fatalf("%s: no code came back", r.clientID)
	}
	st, tokens := r.tokens(r.secret)
	if st != 200 {
		r.t.Fatalf("%s: token answer %d %v", r.clientID, st, tokens)
	}
	part := strings.Split(fmt.Sprint(tokens["id_token"]), ".")
	if len(part) != 3 {
		r.t.Fatalf("no ID token: %v", tokens)
	}
	raw, _ := base64.RawURLEncoding.DecodeString(part[1])
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	req, _ := http.NewRequest("GET", r.realm+"/protocol/openid-connect/userinfo", nil)
	req.Header.Set("Authorization", "Bearer "+fmt.Sprint(tokens["access_token"]))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer res.Body.Close()
	info := map[string]any{}
	_ = json.NewDecoder(res.Body).Decode(&info)
	for k, v := range info {
		out["userinfo:"+k] = v
	}
	access, _ := base64.RawURLEncoding.DecodeString(strings.Split(fmt.Sprint(tokens["access_token"]), ".")[1])
	out["access_token"] = string(access)
	return out
}

var tags = regexp.MustCompile(`(?s)<(script|style|svg)[^>]*>.*?</(script|style|svg)>|<[^>]+>|\s+`)

func words(page string) string { return strings.TrimSpace(tags.ReplaceAllString(page, " ")) }

// saml opens a SAML app in the browser and returns Riwaq's answer as XML, or the page that Riwaq shows instead.
func (r *relying) saml(entity, reply, email, password string) (answer, page string) {
	r.t.Helper()
	request := fmt.Sprintf(`<samlp:AuthnRequest xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion" ID="_%d" Version="2.0" IssueInstant="%s" Destination="%s/protocol/saml" AssertionConsumerServiceURL="%s" ProtocolBinding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST"><saml:Issuer>%s</saml:Issuer></samlp:AuthnRequest>`,
		time.Now().UnixNano(), time.Now().UTC().Format(time.RFC3339), r.realm, reply, entity)
	var packed bytes.Buffer
	w, _ := flate.NewWriter(&packed, flate.DefaultCompression)
	_, _ = io.WriteString(w, request)
	_ = w.Close()
	_, page = r.page(r.http.Get(r.realm + "/protocol/saml?" + url.Values{"SAMLRequest": {base64.StdEncoding.EncodeToString(packed.Bytes())}}.Encode()))
	if strings.Contains(page, `name="password"`) && !strings.Contains(page, `name="SAMLResponse"`) {
		page = r.submit(page, url.Values{"username": {email}, "password": {password}})
	}
	if strings.Contains(page, `name="otp"`) && r.otp != nil {
		page = r.submit(page, url.Values{"otp": {r.otp()}})
	}
	if raw := hidden(page).Get("SAMLResponse"); raw != "" {
		xml, _ := base64.StdEncoding.DecodeString(raw)
		return string(xml), page
	}
	return "", page
}

// TestConnectedApps connects apps over OpenID Connect and SAML and signs people in to them through Keycloak.
func TestConnectedApps(t *testing.T) {
	kcURL := testkit.Keycloak(t)
	ctx, kc, origin, b := installedOn(t, kcURL)
	expect := expecting(t)
	realm := kcURL + "/realms/" + keycloak.Realm
	within := func(what string, ok func() bool) {
		t.Helper()
		for range 150 {
			if ok() {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatalf("never happened: %s", what)
	}

	st, code, dept := b.call("POST", "/departments", map[string]any{"nameEn": "Planning", "nameAr": "التخطيط"})
	expect("department", 201, "", st, code)
	const phrase = "a long phrase for apps 4"
	person := func(email, first, last string, department any) (id, inKeycloak string) {
		st, code, p := b.call("POST", "/people", map[string]any{"email": email, "firstName": first, "lastName": last, "departmentId": department})
		expect(first, 201, "", st, code)
		return p["id"].(string), account(t, ctx, kc, p["id"].(string), phrase)
	}
	lina, linaKC := person("lina@wahat.example", "Lina", "Qasem", dept["id"])
	omar, omarKC := person("omar@wahat.example", "Omar", "Zaid", nil)
	st, code, team := b.call("POST", "/groups", map[string]any{"name": "Planning team", "kind": "manual", "members": []string{lina}})
	expect("group", 201, "", st, code)
	groupPath := "/groups/" + team["id"].(string)

	// What can't be saved.
	const back = "http://maps.wahat.test/callback"
	in := map[string]any{"name": "City maps", "kind": "oidc", "enabled": true, "redirectUrls": []string{}, "shareProfile": true, "shareDepartment": true, "who": "everyone"}
	st, code, _ = b.call("POST", "/connected-apps", in)
	expect("no redirect address", 422, "invalid", st, code)
	in["redirectUrls"] = []string{"http://maps.wahat.test/*"}
	st, code, _ = b.call("POST", "/connected-apps", in)
	expect("a pattern as redirect address", 422, "invalid", st, code)
	in["redirectUrls"] = []string{back}
	in["who"], in["groupId"] = "group", "0198b6a0-0000-7000-8000-000000000000"
	st, code, _ = b.call("POST", "/connected-apps", in)
	expect("a group that does not exist", 422, "invalid", st, code)
	in["who"], in["groupId"] = "everyone", nil
	in["tokenMinutes"] = 7
	st, code, _ = b.call("POST", "/connected-apps", in)
	expect("a token lifetime that is not offered", 422, "invalid", st, code)
	in["tokenMinutes"] = 15

	st, code, app := b.call("POST", "/connected-apps", in)
	expect("connect", 201, "", st, code)
	path := "/connected-apps/" + app["id"].(string)
	clientID, secret := fmt.Sprint(app["clientId"]), fmt.Sprint(app["secret"])
	if !regexp.MustCompile(`^riwaq-city-maps-[0-9a-f]{4}$`).MatchString(clientID) || len(secret) < 20 || app["status"] != "active" {
		t.Fatalf("after connecting: %v", app)
	}
	_, _, shown := b.call("GET", path, nil)
	if _, again := shown["secret"]; again {
		t.Error("the secret is shown a second time")
	}
	if give := fmt.Sprint(shown["give"]); !strings.Contains(give, realm+"/.well-known/openid-configuration") || !strings.Contains(give, "department") {
		t.Errorf("what to give the app: %v", give)
	}
	st, code, _ = b.call("POST", "/connected-apps", in)
	expect("the same name twice", 422, "invalid", st, code)
	_, _, log := b.call("GET", "/audit?action=app.create", nil)
	if s := fmt.Sprint(log); !strings.Contains(s, "City maps") || strings.Contains(s, secret) {
		t.Errorf("audit: %.300s", s)
	}
	st, code, open := b.call("POST", "/connected-apps", map[string]any{"name": "Open app", "kind": "oauth", "enabled": true, "redirectUrls": []string{"http://open.wahat.test/cb"}, "who": "everyone"})
	expect("a second app", 201, "", st, code)
	openID, openSecret := fmt.Sprint(open["clientId"]), fmt.Sprint(open["secret"])
	_, _, all := b.call("GET", "/connected-apps", nil)
	if all["total"] != 2.0 {
		t.Errorf("apps listed: %v", all["total"])
	}

	// Lina signs in to the app. It learns what was switched on, and nothing about roles in Riwaq.
	l := party(t, realm, clientID, secret, back)
	if page := l.signIn("lina@wahat.example", "not her phrase 1"); l.code() != "" {
		t.Fatalf("a wrong password opened the app: %.200s", words(page))
	}
	l.signIn("lina@wahat.example", phrase)
	if st, _ := l.tokens("not the secret"); st == 200 {
		t.Fatal("a wrong client secret was accepted")
	}
	l.signIn("lina@wahat.example", phrase) // A code works once; the session is still there.
	claims := l.claims()
	if claims["email"] != "lina@wahat.example" || claims["given_name"] != "Lina" || claims["department"] != "Planning" || claims["userinfo:department"] != "Planning" {
		t.Errorf("claims: %v", claims)
	}
	for _, private := range []string{"groups", "phone_number", "realm_access", "resource_access", "riwaq_uid"} {
		if _, sent := claims[private]; sent || strings.Contains(fmt.Sprint(claims["access_token"]), `"`+private+`"`) {
			t.Errorf("the app was told %q: %v", private, claims)
		}
	}
	// Only the registered address gets an answer.
	stranger := party(t, realm, clientID, secret, "http://evil.example/callback")
	if stranger.signIn("lina@wahat.example", phrase); stranger.code() != "" {
		t.Fatal("a code was sent to an address that is not registered")
	}

	// A renamed department reaches the app.
	st, code, _ = b.call("PUT", "/departments/"+dept["id"].(string), map[string]any{"nameEn": "City planning", "nameAr": "التخطيط"})
	expect("rename the department", 200, "", st, code)
	within("the app is told the new name", func() bool { l.open(); return l.code() != "" && l.claims()["department"] == "City planning" })

	// Limited to a group: members get in, everyone else is refused, whether they come with a password or with a session.
	o := party(t, realm, openID, openSecret, "http://open.wahat.test/cb")
	if o.signIn("omar@wahat.example", phrase); o.code() == "" {
		t.Fatal("Omar could not open the app that is open to everyone")
	}
	in["who"], in["groupId"], in["shareGroups"], in["sharePhone"] = "group", team["id"], true, true
	st, code, limited := b.call("PUT", path, in)
	expect("limit to the group", 200, "", st, code)
	if limited["groupName"] != "Planning team" {
		t.Errorf("group: %v", limited["groupName"])
	}
	if page := l.open(); l.code() != "" || !strings.Contains(page, `name="password"`) {
		t.Errorf("Lina's session in the app survived the new rule: %.200s", words(page))
	}
	within("Lina, a member, gets in", func() bool { l.signIn("lina@wahat.example", phrase); return l.code() != "" })
	claims = l.claims()
	// Riwaq holds a phone number only for people from a directory, so there is none to tell.
	if _, phone := claims["phone_number"]; fmt.Sprint(claims["groups"]) != "[Planning team]" || phone {
		t.Errorf("groups and phone: %v %v", claims["groups"], claims["phone_number"])
	}
	om := o.as(clientID, secret, back)
	page := om.open() // Omar has a session from the open app.
	if om.code() != "" {
		t.Fatal("Omar got into the limited app with his session")
	}
	t.Logf("what Omar sees: %.160s", words(page))
	fresh := party(t, realm, clientID, secret, back)
	if fresh.signIn("omar@wahat.example", phrase); fresh.code() != "" {
		t.Fatal("Omar got into the limited app with his password")
	}
	// Being refused is not a failed sign-in: it must not count towards locking the account.
	if locked, tries, err := kc.Locked(ctx, omarKC); err != nil || locked || tries != 0 {
		t.Fatalf("after being refused at an app: locked %v, %d failed tries, %v", locked, tries, err)
	}
	// Still welcome where everyone is.
	o = party(t, realm, openID, openSecret, "http://open.wahat.test/cb")
	if page := o.signIn("omar@wahat.example", phrase); o.code() == "" {
		locked, tries, err := kc.Locked(ctx, omarKC)
		t.Fatalf("the rule of one app closed another: locked %v after %d tries (%v): %.300s", locked, tries, err, words(page))
	}
	// Joining the group opens the app, leaving it closes the app and ends the session there.
	st, code, _ = b.call("POST", groupPath+"/members", map[string]any{"users": []string{omar}, "role": "member"})
	expect("Omar joins", 204, "", st, code)
	om = party(t, realm, clientID, secret, back)
	within("Omar gets in after joining", func() bool { om.signIn("omar@wahat.example", phrase); return om.code() != "" })
	st, code, _ = b.call("DELETE", groupPath+"/members/"+omar, nil)
	expect("Omar leaves", 204, "", st, code)
	within("Omar is out after leaving", func() bool { page := om.open(); return om.code() == "" && strings.Contains(page, `name="password"`) })
	if om.signIn("omar@wahat.example", phrase); om.code() != "" {
		t.Fatal("Omar got in after leaving the group")
	}
	st, code, _ = b.call("DELETE", groupPath, nil)
	expect("remove a group that an app is limited to", 409, "group_in_use", st, code)

	// Through another organization's sign-in the same rule holds.
	partner := testkit.Partner(t, kcURL, map[string]string{"omar.there": "omar@wahat.example"})
	prov := map[string]any{"name": "National sign-in", "kind": "oidc", "enabled": true, "secondStep": false, "clientId": partner.ClientID, "secret": partner.Secret}
	_, _, read := b.call("POST", "/providers/read", map[string]any{"kind": "oidc", "from": partner.Base + "/realms/partner"})
	for _, k := range []string{"issuer", "authUrl", "tokenUrl", "userInfoUrl", "keysUrl", "signOutUrl"} {
		prov[k] = read[k]
	}
	st, code, _ = b.call("POST", "/providers", prov)
	expect("a provider", 201, "", st, code)
	link := party(t, realm, openID, openSecret, "http://open.wahat.test/cb") // Linking, at the app that is open to everyone.
	link.start = link.address()
	page = link.through("National sign-in", "omar.there")
	link.submit(page, url.Values{"username": {"omar@wahat.example"}, "password": {phrase}})
	if link.code() == "" {
		t.Fatalf("Omar could not link at the open app: %.300s", words(page))
	}
	via := party(t, realm, clientID, secret, back)
	via.start = via.address()
	page = via.through("National sign-in", "omar.there")
	if via.code() != "" {
		t.Fatal("Omar got into the limited app through the provider")
	}
	t.Logf("what Omar sees after the provider: %.160s", words(page))
	st, code, _ = b.call("POST", groupPath+"/members", map[string]any{"users": []string{omar}, "role": "member"})
	expect("Omar joins again", 204, "", st, code)
	within("Omar gets in through the provider as a member", func() bool {
		v := party(t, realm, clientID, secret, back)
		v.start = v.address()
		v.through("National sign-in", "omar.there")
		return v.code() != ""
	})
	st, code, _ = b.call("DELETE", groupPath+"/members/"+omar, nil)
	expect("Omar leaves again", 204, "", st, code)

	// Nobody at all.
	in["who"], in["groupId"] = "no_one", nil
	st, code, _ = b.call("PUT", path, in)
	expect("no one", 200, "", st, code)
	nobody := party(t, realm, clientID, secret, back)
	if nobody.signIn("lina@wahat.example", phrase); nobody.code() != "" {
		t.Fatal("Lina got into an app that is for no one")
	}

	// Always the second step: also with a session, and not twice in one sign-in. Without a second step, no entry.
	in["who"], in["secondStep"] = "everyone", true
	st, code, _ = b.call("PUT", path, in)
	expect("always the second step", 200, "", st, code)
	plain := party(t, realm, clientID, secret, back)
	page = plain.signIn("omar@wahat.example", phrase)
	if plain.code() != "" {
		t.Fatal("Omar, who has no second step, got into an app that always asks for it")
	}
	t.Logf("what Omar sees without a second step: %.400s", words(page)[max(0, len(words(page))-400):])
	if locked, tries, err := kc.Locked(ctx, omarKC); err != nil || locked || tries != 0 {
		t.Fatalf("after being refused for lack of a second step: locked %v, %d failed tries, %v", locked, tries, err)
	}
	if err := kc.Ask(ctx, linaKC, keycloak.AskOTP); err != nil {
		t.Fatal(err)
	}
	setup := party(t, realm, openID, openSecret, "http://open.wahat.test/cb")
	page = setup.signIn("lina@wahat.example", phrase)
	form := hidden(page)
	otpSecret := form.Get("totpSecret")
	if otpSecret == "" {
		t.Fatalf("no setup page: %.300s", words(page))
	}
	used := time.Now().Unix() / 30
	form.Set("totp", totp(otpSecret, time.Now()))
	form.Set("userLabel", "Phone")
	page = setup.submit(page, form)
	if codes := hidden(page); codes.Get("generatedRecoveryAuthnCodes") != "" {
		setup.submit(page, codes)
	}
	if setup.code() == "" {
		t.Fatalf("Lina did not reach the open app after setting up her code app: %.300s", words(page))
	}
	next := func() string { // A code works once, so each use waits for the next one, as a person would.
		for time.Now().Unix()/30 <= used {
			time.Sleep(time.Second)
		}
		used = time.Now().Unix() / 30
		return totp(otpSecret, time.Now())
	}
	strict := setup.as(clientID, secret, back) // With the session from the open app.
	page = strict.open()
	if strict.code() != "" || !strings.Contains(page, `name="otp"`) {
		t.Fatalf("a session was enough for an app that always asks: %.300s", words(page))
	}
	strict.submit(page, url.Values{"otp": {"000000"}})
	if strict.code() != "" {
		t.Fatal("a wrong code was accepted")
	}
	page = strict.open()
	strict.submit(page, url.Values{"otp": {next()}})
	if strict.code() == "" {
		t.Fatal("the right code did not open the app")
	}
	once := party(t, realm, clientID, secret, back) // A fresh sign-in asks once, not twice.
	page = once.signIn("lina@wahat.example", phrase)
	if !strings.Contains(page, `name="otp"`) {
		t.Fatalf("no second step in a fresh sign-in: %.300s", words(page))
	}
	page = once.submit(page, url.Values{"otp": {next()}})
	if once.code() == "" {
		t.Fatalf("asked again after the second step: %.300s", words(page))
	}
	b.call("POST", "/people/"+lina+"/unlock", map[string]any{})

	// A replaced secret: the old one stops working at once.
	in["secondStep"] = false
	st, code, _ = b.call("PUT", path, in)
	expect("no second step", 200, "", st, code)
	st, code, replaced := b.call("POST", path+"/secret", nil)
	expect("replace the secret", 200, "", st, code)
	newSecret := fmt.Sprint(replaced["secret"])
	if newSecret == secret || len(newSecret) < 20 {
		t.Fatalf("the new secret: %v", replaced["secret"])
	}
	old := party(t, realm, clientID, secret, back)
	old.signIn("omar@wahat.example", phrase)
	if st, _ := old.tokens(secret); st == 200 {
		t.Fatal("the old secret still works")
	}
	old.open()
	if st, _ := old.tokens(newSecret); st != 200 {
		t.Fatalf("the new secret does not work: %d", st)
	}

	// Switched off: nobody gets in.
	in["enabled"] = false
	st, code, off := b.call("PUT", path, in)
	expect("switch off", 200, "", st, code)
	if off["status"] != "off" {
		t.Errorf("status: %v", off["status"])
	}
	closed := party(t, realm, clientID, newSecret, back)
	if closed.signIn("omar@wahat.example", phrase); closed.code() != "" {
		t.Fatal("an app that is off let someone in")
	}
	in["enabled"] = true
	st, code, _ = b.call("PUT", path, in)
	expect("switch on", 200, "", st, code)

	// SAML 2.0, described by the app's own metadata.
	const entity, reply = "https://tenders.wahat.test/saml", "http://tenders.wahat.test/acs"
	st, code, _ = b.call("POST", "/connected-apps/read", map[string]any{"file": "<html>not metadata</html>"})
	expect("a file that is not metadata", 409, "metadata_unreadable", st, code)
	st, code, meta := b.call("POST", "/connected-apps/read", map[string]any{"file": `<?xml version="1.0"?><md:EntityDescriptor xmlns:md="urn:oasis:names:tc:SAML:2.0:metadata" entityID="` + entity + `">
		<md:SPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol"><md:NameIDFormat>urn:oasis:names:tc:SAML:2.0:nameid-format:persistent</md:NameIDFormat>
		<md:AssertionConsumerService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST" Location="` + reply + `" index="0"/></md:SPSSODescriptor></md:EntityDescriptor>`})
	expect("read the app's metadata", 200, "", st, code)
	if meta["entityId"] != entity || meta["replyUrl"] != reply || meta["nameId"] != "persistent" {
		t.Fatalf("metadata: %v", meta)
	}
	sp := map[string]any{"name": "Tenders portal", "kind": "saml", "enabled": true, "entityId": meta["entityId"], "replyUrl": meta["replyUrl"], "nameId": "email",
		"shareProfile": false, "shareDepartment": true, "who": "group", "groupId": team["id"]}
	st, code, _ = b.call("POST", "/connected-apps", sp)
	expect("the address as name, but not shared", 422, "invalid", st, code)
	sp["shareProfile"] = true
	sp["certificate"] = "not a certificate"
	st, code, _ = b.call("POST", "/connected-apps", sp)
	expect("something that is not a certificate", 422, "invalid", st, code)
	sp["certificate"] = ""
	st, code, tenders := b.call("POST", "/connected-apps", sp)
	expect("connect SAML", 201, "", st, code)
	samlPath := "/connected-apps/" + tenders["id"].(string)
	if _, has := tenders["secret"]; has || !strings.Contains(fmt.Sprint(tenders["give"]), "BEGIN CERTIFICATE") || !strings.Contains(fmt.Sprint(tenders["give"]), realm+"/protocol/saml") {
		t.Errorf("what to give the SAML app: %v", tenders)
	}
	st, code, _ = b.call("POST", "/connected-apps", sp)
	expect("the same entity ID twice", 422, "invalid", st, code)
	linaAtTenders := party(t, realm, "", "", reply)
	linaAtTenders.otp = next
	answer, page := linaAtTenders.saml(entity, reply, "lina@wahat.example", phrase)
	if !strings.Contains(answer, `StatusCode Value="urn:oasis:names:tc:SAML:2.0:status:Success"`) {
		t.Fatalf("Lina, a member, got no answer: %.700s | %.1500s", words(page)[max(0, len(words(page))-700):], answer)
	}
	for _, want := range []string{"lina@wahat.example", `Name="department"`, "City planning", "<dsig:Signature", `Name="firstName"`} {
		if !strings.Contains(answer, want) {
			t.Errorf("the answer lacks %s: %.2500s", want, answer)
		}
	}
	for _, private := range []string{`Name="groups"`, `Name="phone"`, `Name="Role"`} {
		if strings.Contains(answer, private) {
			t.Errorf("the SAML app was told %s", private)
		}
	}
	answer, page = party(t, realm, "", "", reply).saml(entity, reply, "omar@wahat.example", phrase)
	if strings.Contains(answer, "status:Success") || strings.Contains(answer, "omar@wahat.example") {
		t.Fatalf("Omar got into the limited SAML app: %.600s", answer)
	}
	t.Logf("what Omar sees at the SAML app: %.160s %.300s", words(page), answer)
	// Another app can't use this one's reply address.
	evil := party(t, realm, "", "", reply)
	evil.otp = next
	if answer, _ = evil.saml(entity, "http://evil.example/acs", "lina@wahat.example", phrase); answer != "" {
		t.Fatal("an answer was sent to an address that is not registered")
	}
	sp["kind"] = "oidc"
	st, code, _ = b.call("PUT", samlPath, sp)
	expect("turn a SAML app into another kind", 422, "invalid", st, code)

	// Only sign-in administrators for the whole organization manage connected apps.
	_, _, roles := b.call("GET", "/roles", nil)
	for _, r := range roles["items"].([]any) {
		if r := r.(map[string]any); r["key"] == "auditor" {
			b.call("POST", "/role-assignments", map[string]any{"roleId": r["id"], "userId": omar, "reason": "Test"})
		}
	}
	auditor := newBrowser(t, origin)
	auditor.signIn("omar@wahat.example", phrase)
	st, code, _ = auditor.call("GET", "/connected-apps", nil)
	expect("an auditor reads", 403, "forbidden", st, code)
	st, code, _ = auditor.call("POST", path+"/secret", nil)
	expect("an auditor replaces a secret", 403, "forbidden", st, code)
	st, code, _ = auditor.call("DELETE", path, nil)
	expect("an auditor disconnects", 403, "forbidden", st, code)

	// Disconnected: the app is gone from Keycloak, the group is free again, the others still work.
	st, code, _ = b.call("DELETE", samlPath, nil)
	expect("disconnect SAML", 204, "", st, code)
	st, code, _ = b.call("DELETE", path, nil)
	expect("disconnect", 204, "", st, code)
	gone := party(t, realm, clientID, newSecret, back)
	if gone.signIn("lina@wahat.example", phrase); gone.code() != "" {
		t.Fatal("a disconnected app still lets people in")
	}
	st, code, _ = b.call("DELETE", groupPath, nil)
	expect("remove the group", 204, "", st, code)
	o = party(t, realm, openID, openSecret, "http://open.wahat.test/cb")
	if o.signIn("omar@wahat.example", phrase); o.code() == "" {
		t.Error("the open app stopped working")
	}
	if st, who := b.me(); st != 200 || who == nil {
		t.Errorf("the administrator's own session: %d", st)
	}
}
