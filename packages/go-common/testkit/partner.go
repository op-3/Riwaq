package testkit

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// PartnerOrg is another organization's sign-in service: a second realm in the test Keycloak that speaks real
// OpenID Connect and SAML 2.0. Riwaq's realm knows nothing about it until a test connects it.
type PartnerOrg struct {
	// Base is an address that both the test and the Keycloak container can reach.
	Base             string
	Discovery        string // OpenID Connect discovery document
	Metadata         string // SAML metadata
	ClientID, Secret string
	admin            func(method, path string, in any) []byte
}

// Partner creates the realm, an OpenID Connect client and a SAML client for Riwaq's realm, and people who can sign in there.
// people maps a user name to an email address. Everyone's password is PartnerPassword.
func Partner(t testing.TB, keycloak string, people map[string]string) *PartnerOrg {
	t.Helper()
	u, err := url.Parse(keycloak)
	if err != nil {
		t.Fatal(err)
	}
	base := "http://host.docker.internal:" + u.Port()
	// A token of the bootstrap administrator lives for a minute, so every call gets its own.
	token := func() string {
		form := url.Values{"grant_type": {"client_credentials"}, "client_id": {"boot"}, "client_secret": {"boot-test"}}
		res, err := http.PostForm(keycloak+"/realms/master/protocol/openid-connect/token", form)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out struct {
			Access string `json:"access_token"`
		}
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil || out.Access == "" {
			t.Fatalf("partner: no administrator token: %v", err)
		}
		return out.Access
	}
	admin := func(method, path string, in any) []byte {
		t.Helper()
		var body io.Reader
		if in != nil {
			raw, _ := json.Marshal(in)
			body = bytes.NewReader(raw)
		}
		req, _ := http.NewRequestWithContext(context.Background(), method, keycloak+"/admin/realms"+path, body)
		req.Header.Set("Authorization", "Bearer "+token())
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		if res.StatusCode >= 300 {
			t.Fatalf("partner: %s %s: %d %s", method, path, res.StatusCode, out)
		}
		return out
	}
	back := []string{keycloak + "/realms/riwaq/broker/*", base + "/realms/riwaq/broker/*"}
	admin("POST", "", map[string]any{"realm": "partner", "enabled": true, "sslRequired": "none", "registrationEmailAsUsername": false})
	admin("POST", "/partner/clients", map[string]any{"clientId": "riwaq", "secret": "partner-secret-1", "protocol": "openid-connect", "publicClient": false,
		"standardFlowEnabled": true, "directAccessGrantsEnabled": false, "redirectUris": back})
	// As a SAML application, Riwaq is known by the address of its realm.
	for _, entity := range []string{keycloak + "/realms/riwaq", base + "/realms/riwaq"} {
		admin("POST", "/partner/clients", map[string]any{"clientId": entity, "protocol": "saml", "redirectUris": back, "frontchannelLogout": true,
			"attributes": map[string]string{"saml.assertion.signature": "true", "saml.server.signature": "true", "saml.client.signature": "false",
				"saml.force.post.binding": "true", "saml_name_id_format": "persistent", "saml_force_name_id_format": "false"},
			// The address travels as the attribute "mail", as many providers send it.
			"protocolMappers": []map[string]any{{"name": "mail", "protocol": "saml", "protocolMapper": "saml-user-property-mapper",
				"config": map[string]string{"user.attribute": "email", "attribute.name": "mail", "attribute.nameformat": "Basic", "friendly.name": "mail"}}}})
	}
	p := &PartnerOrg{Base: base, Discovery: base + "/realms/partner/.well-known/openid-configuration", Metadata: base + "/realms/partner/protocol/saml/descriptor",
		ClientID: "riwaq", Secret: "partner-secret-1", admin: admin}
	for name, email := range people {
		first, _, _ := strings.Cut(name, ".")
		admin("POST", "/partner/users", map[string]any{"username": name, "email": email, "emailVerified": true, "enabled": true, "firstName": first, "lastName": "Partner",
			"credentials": []map[string]any{{"type": "password", "value": PartnerPassword, "temporary": false}}})
	}
	return p
}

const PartnerPassword = "partner pass 77"

// RotateKeys gives the partner a new signing key and retires the old one, as happens when a certificate is renewed.
func (p *PartnerOrg) RotateKeys(t testing.TB) {
	t.Helper()
	var realm struct{ ID string }
	if err := json.Unmarshal(p.admin("GET", "/partner", nil), &realm); err != nil {
		t.Fatal(err)
	}
	var old []struct{ ID, ProviderID string }
	if err := json.Unmarshal(p.admin("GET", "/partner/components?type=org.keycloak.keys.KeyProvider", nil), &old); err != nil {
		t.Fatal(err)
	}
	p.admin("POST", "/partner/components", map[string]any{"name": "renewed", "providerId": "rsa-generated", "providerType": "org.keycloak.keys.KeyProvider", "parentId": realm.ID,
		"config": map[string][]string{"priority": {"200"}, "keySize": {"2048"}, "algorithm": {"RS256"}}})
	for _, k := range old {
		if k.ProviderID == "rsa-generated" {
			p.admin("DELETE", "/partner/components/"+k.ID, nil)
		}
	}
}

// Rename changes the address of an account at the partner, as the partner's own administrators can at any time.
func (p *PartnerOrg) Rename(t testing.TB, user, email string) {
	t.Helper()
	var found []map[string]any
	if err := json.Unmarshal(p.admin("GET", "/partner/users?exact=true&username="+user, nil), &found); err != nil || len(found) != 1 {
		t.Fatalf("partner account %s: %v %v", user, found, err)
	}
	found[0]["email"], found[0]["emailVerified"] = email, true
	p.admin("PUT", "/partner/users/"+found[0]["id"].(string), found[0])
}

// HostTransport lets a test on this computer use the addresses that containers use for it. On Windows the name
// host.docker.internal points at the network card, where published ports are not open.
func HostTransport() *http.Transport {
	return &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if host, port, err := net.SplitHostPort(addr); err == nil && host == "host.docker.internal" {
			addr = net.JoinHostPort("127.0.0.1", port)
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}
}
