package keycloak

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// ConnectedApp is another system that lets people sign in with their Riwaq account: an OpenID Connect or OAuth 2.0
// client, or a SAML 2.0 service provider. Riwaq's own apps are provisioned elsewhere and are not managed through this.
type ConnectedApp struct {
	ID   string // Keycloak's own ID of the client. Empty before it exists.
	Key  string // Chosen by Riwaq, never changed. Names the scope, the role and the rules of this app.
	Name string
	Kind string // "oidc", "oauth" or "saml"
	// ClientID is what the app calls itself: chosen by Riwaq for OpenID Connect and OAuth, the entity ID for SAML.
	ClientID string
	Enabled  bool

	// OpenID Connect and OAuth 2.0.
	Public       bool // An app that can't keep a secret (in a browser or on a phone). It must use PKCE.
	RedirectURLs []string
	TokenMinutes int // 0 follows the realm.
	KeepMinutes  int // How long the app may renew tokens. 0 is as long as the person's session.

	// SAML 2.0.
	ReplyURL    string
	NameID      string // "email" or "persistent"
	Certificate string // The app's signing certificate. With one, requests must be signed by it.
	Encrypt     bool   // Encrypt assertions with EncryptionCertificate.
	EncryptWith string

	SignOutURL string // Back channel for OpenID Connect, single logout for SAML. Optional.

	// What the app is told about a person.
	ShareProfile, ShareDepartment, ShareGroups, SharePhone bool
}

// AppRule is who may use an app, enforced by Keycloak wherever a sign-in ends.
type AppRule struct {
	Key string
	// Restricted lets in only people who hold the app's role, which Riwaq gives to one group.
	Restricted bool
	// SecondStep asks for the second step on every sign-in to this app, also when the person already has a session.
	SecondStep bool
}

func appName(key string) string { return "riwaq-app-" + key }

// roleNobody is asked for by the step that refuses people. Nobody ever gets it.
const roleNobody = "riwaq-nobody"

// connectedMark tells the sign-in theme that a refusal concerns a connected app, so it can say so.
const connectedMark = "riwaq.connected"

func on(b bool) string { return strconv.FormatBool(b) }

func (a ConnectedApp) body() map[string]any {
	body := map[string]any{"clientId": a.ClientID, "name": a.Name, "enabled": a.Enabled, "fullScopeAllowed": false, "consentRequired": false,
		"frontchannelLogout": false, "serviceAccountsEnabled": false, "directAccessGrantsEnabled": false, "implicitFlowEnabled": false, "standardFlowEnabled": true}
	if a.Kind == "saml" {
		body["protocol"], body["redirectUris"] = "saml", []string{a.ReplyURL}
		format := "email"
		if a.NameID == "persistent" {
			format = "persistent"
		}
		body["attributes"] = map[string]string{
			// Every answer is signed. There is no switch for this.
			"saml.assertion.signature": "true", "saml.server.signature": "true", "saml.signature.algorithm": "RSA_SHA256",
			"saml.client.signature": on(a.Certificate != ""), "saml.signing.certificate": a.Certificate,
			"saml.encrypt": on(a.Encrypt), "saml.encryption.certificate": a.EncryptWith,
			"saml_name_id_format": format, "saml_force_name_id_format": "true", "saml.authnstatement": "true", "saml.force.post.binding": "true",
			"saml_assertion_consumer_url_post": a.ReplyURL, "saml_single_logout_service_url_post": a.SignOutURL, connectedMark: "true",
		}
		return body
	}
	pkce, origins := "", []string{}
	if a.Public {
		pkce, origins = "S256", []string{"+"} // A browser app calls Keycloak from its own origin.
	}
	seconds := func(minutes int) string {
		if minutes == 0 {
			return ""
		}
		return strconv.Itoa(minutes * 60)
	}
	body["protocol"], body["publicClient"], body["clientAuthenticatorType"] = "openid-connect", a.Public, "client-secret"
	body["redirectUris"], body["webOrigins"] = a.RedirectURLs, origins
	body["attributes"] = map[string]string{"pkce.code.challenge.method": pkce, "post.logout.redirect.uris": "+",
		"backchannel.logout.url": a.SignOutURL, "backchannel.logout.session.required": "true",
		"access.token.lifespan": seconds(a.TokenMinutes), "client.session.max.lifespan": seconds(a.KeepMinutes), connectedMark: "true"}
	return body
}

type mapper struct {
	Name   string            `json:"name"`
	Kind   string            `json:"protocolMapper"`
	Proto  string            `json:"protocol"`
	Config map[string]string `json:"config"`
}

// mappers is everything the app learns beyond who signed in. Roles in Keycloak are never sent.
func (a ConnectedApp) mappers() (out []mapper) {
	if a.Kind == "saml" {
		field := func(kind, from, name string) {
			out = append(out, mapper{name, kind, "saml", map[string]string{"user.attribute": from, "attribute.name": name, "attribute.nameformat": "Basic", "friendly.name": name}})
		}
		if a.ShareProfile {
			field("saml-user-property-mapper", "email", "email")
			field("saml-user-property-mapper", "firstName", "firstName")
			field("saml-user-property-mapper", "lastName", "lastName")
		}
		if a.ShareDepartment {
			field("saml-user-attribute-mapper", personDepartment, "department")
		}
		if a.SharePhone {
			field("saml-user-attribute-mapper", personPhone, "phone")
		}
		if a.ShareGroups {
			out = append(out, mapper{"groups", "saml-group-membership-mapper", "saml", map[string]string{"attribute.name": "groups", "attribute.nameformat": "Basic", "single": "true", "full.path": "false"}})
		}
		return out
	}
	claim := func(kind, name string, more map[string]string) {
		cfg := map[string]string{"claim.name": name, "id.token.claim": "true", "access.token.claim": "true", "userinfo.token.claim": "true"}
		for k, v := range more {
			cfg[k] = v
		}
		out = append(out, mapper{name, kind, "openid-connect", cfg})
	}
	if a.ShareDepartment {
		claim("oidc-usermodel-attribute-mapper", "department", map[string]string{"user.attribute": personDepartment, "jsonType.label": "String"})
	}
	if a.SharePhone {
		claim("oidc-usermodel-attribute-mapper", "phone_number", map[string]string{"user.attribute": personPhone, "jsonType.label": "String"})
	}
	if a.ShareGroups {
		claim("oidc-group-membership-mapper", "groups", map[string]string{"full.path": "false"})
	}
	return out
}

// scopes are the client scopes the app always gets. Name and email travel in Keycloak's own scopes; the app's own scope
// carries nothing and only tells the sign-in flows which app is asking.
func (a ConnectedApp) scopes() []string {
	out := []string{appName(a.Key)}
	if a.Kind == "saml" {
		return out
	}
	out = append(out, "basic", "acr")
	if a.ShareProfile {
		out = append(out, "profile", "email")
	}
	return out
}

func created(h http.Header) string {
	at := h.Get("Location")
	return at[strings.LastIndex(at, "/")+1:]
}

// PutApp creates or changes the client with its scope, its role and what it is told. It returns Keycloak's ID.
func (c *Client) PutApp(ctx context.Context, a ConnectedApp) (string, error) {
	protocol := "openid-connect"
	if a.Kind == "saml" {
		protocol = "saml"
	}
	type named struct{ ID, Name string }
	var all []named
	if _, err := c.do(ctx, http.MethodGet, realm("/client-scopes"), nil, &all); err != nil {
		return "", err
	}
	ids := map[string]string{}
	for _, s := range all {
		ids[s.Name] = s.ID
	}
	if ids[appName(a.Key)] == "" {
		h, err := c.do(ctx, http.MethodPost, realm("/client-scopes"), map[string]any{"name": appName(a.Key), "protocol": protocol, "description": "Created by Riwaq. Marks sign-ins to one connected app.",
			"attributes": map[string]string{"include.in.token.scope": "false", "display.on.consent.screen": "false"}}, nil)
		if err != nil {
			return "", err
		}
		ids[appName(a.Key)] = created(h)
	}
	if _, err := c.do(ctx, http.MethodPost, realm("/roles"), map[string]any{"name": appName(a.Key), "description": "Created by Riwaq. People who may use one connected app."}, nil); err != nil && !IsStatus(err, http.StatusConflict) {
		return "", err
	}
	id := a.ID
	if id == "" {
		body := a.body()
		body["defaultClientScopes"], body["optionalClientScopes"] = []string{}, []string{}
		h, err := c.do(ctx, http.MethodPost, realm("/clients"), body, nil)
		if err != nil {
			return "", err
		}
		id = created(h)
	} else if _, err := c.do(ctx, http.MethodPut, realm("/clients/"+url.PathEscape(id)), a.body(), nil); err != nil {
		return "", err
	}
	at := realm("/clients/" + url.PathEscape(id))
	for _, kind := range []string{"default", "optional"} {
		var have []named
		if _, err := c.do(ctx, http.MethodGet, at+"/"+kind+"-client-scopes", nil, &have); err != nil {
			return id, err
		}
		want := map[string]bool{}
		if kind == "default" {
			for _, s := range a.scopes() {
				want[s] = true
			}
		}
		for _, s := range have {
			if !want[s.Name] {
				if _, err := c.do(ctx, http.MethodDelete, at+"/"+kind+"-client-scopes/"+s.ID, nil, nil); err != nil {
					return id, err
				}
			}
			delete(want, s.Name)
		}
		for name := range want {
			if ids[name] == "" {
				return id, fmt.Errorf("keycloak: the client scope %q is missing", name)
			}
			if _, err := c.do(ctx, http.MethodPut, at+"/"+kind+"-client-scopes/"+ids[name], nil, nil); err != nil {
				return id, err
			}
		}
	}
	var mappers []struct{ ID string }
	if _, err := c.do(ctx, http.MethodGet, at+"/protocol-mappers/models", nil, &mappers); err != nil {
		return id, err
	}
	for _, m := range mappers {
		if _, err := c.do(ctx, http.MethodDelete, at+"/protocol-mappers/models/"+m.ID, nil, nil); err != nil {
			return id, err
		}
	}
	for _, m := range a.mappers() {
		if _, err := c.do(ctx, http.MethodPost, at+"/protocol-mappers/models", m, nil); err != nil {
			return id, err
		}
	}
	return id, nil
}

// DeleteApp removes the client with its scope and role. The rules must be taken out of the flows first.
func (c *Client) DeleteApp(ctx context.Context, id, key string) error {
	if id != "" {
		if _, err := c.do(ctx, http.MethodDelete, realm("/clients/"+url.PathEscape(id)), nil, nil); err != nil && !IsStatus(err, http.StatusNotFound) {
			return err
		}
	}
	var all []struct{ ID, Name string }
	if _, err := c.do(ctx, http.MethodGet, realm("/client-scopes"), nil, &all); err != nil {
		return err
	}
	for _, s := range all {
		if s.Name == appName(key) {
			if _, err := c.do(ctx, http.MethodDelete, realm("/client-scopes/"+s.ID), nil, nil); err != nil {
				return err
			}
		}
	}
	if _, err := c.do(ctx, http.MethodDelete, realm("/roles/"+url.PathEscape(appName(key))), nil, nil); err != nil && !IsStatus(err, http.StatusNotFound) {
		return err
	}
	return nil
}

// AppSecret reads the secret of a confidential client. Riwaq shows it once and never stores it.
func (c *Client) AppSecret(ctx context.Context, id string, replace bool) (string, error) {
	method := http.MethodGet
	if replace {
		method = http.MethodPost
	}
	var s struct{ Value string }
	_, err := c.do(ctx, method, realm("/clients/"+url.PathEscape(id)+"/client-secret"), nil, &s)
	return s.Value, err
}

// SigningCertificate is the certificate that SAML apps check Riwaq's answers against, base64 DER.
func (c *Client) SigningCertificate(ctx context.Context) (string, error) {
	var keys struct {
		Active map[string]string
		Keys   []struct{ Kid, Certificate, Use string }
	}
	if _, err := c.do(ctx, http.MethodGet, realm("/keys"), nil, &keys); err != nil {
		return "", err
	}
	for _, k := range keys.Keys {
		if k.Kid == keys.Active["RS256"] && k.Certificate != "" {
			return k.Certificate, nil
		}
	}
	return "", fmt.Errorf("keycloak: no active signing certificate")
}

// EndAppSessions signs out the browsers that have the app open: all of them, or those of one person. Keycloak has
// no way to end only the app's part of a session, so the person signs in again for the other apps too.
func (c *Client) EndAppSessions(ctx context.Context, id, user string) error {
	const size = 500
	for {
		var page []Session
		if _, err := c.do(ctx, http.MethodGet, realm(fmt.Sprintf("/clients/%s/user-sessions?first=0&max=%d", url.PathEscape(id), size)), nil, &page); err != nil {
			return err
		}
		ended := 0
		for _, s := range page {
			if user == "" || s.UserID == user {
				if err := c.EndSession(ctx, s.ID); err != nil {
					return err
				}
				ended++
			}
		}
		if len(page) < size || ended == 0 {
			return nil
		}
	}
}

// AppRoleGroup gives the app's role to one mirrored group and takes it from any other. Empty means nobody.
func (c *Client) AppRoleGroup(ctx context.Context, key, group string) error {
	var role map[string]any
	if _, err := c.do(ctx, http.MethodGet, realm("/roles/"+url.PathEscape(appName(key))), nil, &role); err != nil {
		return err
	}
	var holders []struct{ ID string }
	if _, err := c.do(ctx, http.MethodGet, realm("/roles/"+url.PathEscape(appName(key))+"/groups"), nil, &holders); err != nil {
		return err
	}
	grant, has := []map[string]any{{"id": role["id"], "name": role["name"]}}, false
	for _, h := range holders {
		if h.ID == group {
			has = true
			continue
		}
		if _, err := c.do(ctx, http.MethodDelete, realm("/groups/"+h.ID+"/role-mappings/realm"), grant, nil); err != nil {
			return err
		}
	}
	if group == "" || has {
		return nil
	}
	_, err := c.do(ctx, http.MethodPost, realm("/groups/"+url.PathEscape(group)+"/role-mappings/realm"), grant, nil)
	return err
}

// PutGroup mirrors a Riwaq group. Keycloak needs it to give an app's role to a group and to tell apps which groups a
// person is in. Members are mirrored one by one.
func (c *Client) PutGroup(ctx context.Context, id, name string) (string, error) {
	if id == "" {
		h, err := c.do(ctx, http.MethodPost, realm("/groups"), map[string]any{"name": name}, nil)
		if err != nil {
			return "", err
		}
		return created(h), nil
	}
	_, err := c.do(ctx, http.MethodPut, realm("/groups/"+url.PathEscape(id)), map[string]any{"name": name}, nil)
	return id, err
}

func (c *Client) DeleteGroup(ctx context.Context, id string) error {
	_, err := c.do(ctx, http.MethodDelete, realm("/groups/"+url.PathEscape(id)), nil, nil)
	if IsStatus(err, http.StatusNotFound) {
		return nil
	}
	return err
}

// SetMember adds a person to a mirrored group or takes them out. A person or group that has gone is not an error.
func (c *Client) SetMember(ctx context.Context, user, group string, member bool) error {
	method := http.MethodDelete
	if member {
		method = http.MethodPut
	}
	_, err := c.do(ctx, method, realm("/users/"+url.PathEscape(user)+"/groups/"+url.PathEscape(group)), nil, nil)
	if IsStatus(err, http.StatusNotFound) {
		return nil
	}
	return err
}

// SetAppRules writes who may use which app into every flow in which a sign-in can end: the normal one, and the two that
// run after another provider. A sign-in through a provider never reaches the end of the normal flow.
func (c *Client) SetAppRules(ctx context.Context, rules []AppRule) error {
	var browser []execution
	if _, err := c.do(ctx, http.MethodGet, realm(browserFlow), nil, &browser); err != nil {
		return err
	}
	methods := map[string]string{stepOTP: "DISABLED", stepKey: "DISABLED", stepRecovery: "DISABLED"}
	for _, s := range browser {
		if p, _ := s["providerId"].(string); methods[p] != "" {
			methods[p], _ = s["requirement"].(string)
		}
	}
	if _, err := c.do(ctx, http.MethodPost, realm("/roles"), map[string]any{"name": roleNobody, "description": "Created by Riwaq. Never give this role to anyone."}, nil); err != nil && !IsStatus(err, http.StatusConflict) {
		return err
	}
	for _, flow := range []string{flowSignIn, flowSecond, flowAfter} {
		want := map[string]AppRule{}
		for _, r := range rules {
			if r.Restricted {
				want[flow+" app "+r.Key+" who"] = r
			}
			if r.SecondStep {
				want[flow+" app "+r.Key+" step"] = r
			}
		}
		var steps []execution
		if _, err := c.do(ctx, http.MethodGet, realm(executions(flow)), nil, &steps); err != nil {
			return err
		}
		for _, s := range steps {
			alias, _ := s["displayName"].(string)
			if s["authenticationFlow"] != true || s["level"] != 0.0 || !strings.HasPrefix(alias, flow+" app ") {
				continue
			}
			// A rule that is not switched on was interrupted while it was built, and is built again.
			if _, keep := want[alias]; keep && s["requirement"] == "CONDITIONAL" {
				delete(want, alias)
				continue
			}
			if _, err := c.do(ctx, http.MethodDelete, realm("/authentication/executions/"+fmt.Sprint(s["id"])), nil, nil); err != nil {
				return err
			}
		}
		for alias, r := range want {
			if err := c.appRule(ctx, flow, alias, r, methods); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Client) appRule(ctx context.Context, flow, alias string, r AppRule, methods map[string]string) error {
	sub := func(parent, alias, about, requirement string) (execution, error) {
		return c.addStep(ctx, parent, "flow", map[string]any{"alias": alias, "type": "basic-flow", "provider": "registration-page-form", "description": about}, requirement)
	}
	step := func(parent, provider, requirement string, config map[string]string) error {
		e, err := c.addStep(ctx, parent, "execution", map[string]any{"provider": provider}, requirement)
		if err != nil || config == nil {
			return err
		}
		_, err = c.do(ctx, http.MethodPost, realm("/authentication/executions/"+fmt.Sprint(e["id"])+"/config"), map[string]any{"alias": parent + " " + provider, "config": config}, nil)
		return err
	}
	// Off until it is complete: half a rule must not count.
	rule, err := sub(flow, alias, "Created by Riwaq for a connected app. Do not change.", "DISABLED")
	if err != nil {
		return err
	}
	if err := step(alias, "conditional-client-scope", "REQUIRED", map[string]string{"client_scope": appName(r.Key)}); err != nil {
		return err
	}
	if strings.HasSuffix(alias, " who") {
		if err := step(alias, "conditional-user-role", "REQUIRED", map[string]string{"condUserRole": appName(r.Key), "negate": "true"}); err != nil {
			return err
		}
		// Keycloak's "deny access" counts as a failed sign-in, and a few of those lock the account everywhere: someone
		// who opens an app they may not use would lock themselves out of Riwaq. A required step that nobody can take
		// refuses just the same and counts as nothing. It asks for a role that is never given; if someone gave it by
		// hand in Keycloak, the deny step behind it still refuses.
		closed, never := alias+" closed", alias+" never"
		if _, err := sub(alias, closed, "Nobody passes", "REQUIRED"); err != nil {
			return err
		}
		if _, err := sub(closed, never, "Nobody passes", "CONDITIONAL"); err != nil {
			return err
		}
		if err := step(never, "conditional-user-role", "REQUIRED", map[string]string{"condUserRole": roleNobody}); err != nil {
			return err
		}
		if err := step(never, "deny-access-authenticator", "REQUIRED", nil); err != nil {
			return err
		}
	} else {
		// Not again for someone who has just given a second step in this sign-in.
		if err := step(alias, "conditional-credential", "REQUIRED", map[string]string{"credentials": "otp##webauthn##recovery-authn-codes", "included": "false"}); err != nil {
			return err
		}
		ways := alias + " methods"
		if _, err := sub(alias, ways, "The second step, or no entry", "REQUIRED"); err != nil {
			return err
		}
		for _, p := range []string{stepOTP, stepKey, stepRecovery} {
			if err := step(ways, p, methods[p], nil); err != nil {
				return err
			}
		}
		// Someone without a second step can take none of these, which refuses them without counting as a failed sign-in.
	}
	rule["requirement"] = "CONDITIONAL"
	_, err = c.do(ctx, http.MethodPut, realm(executions(flow)), rule, nil)
	return err
}
