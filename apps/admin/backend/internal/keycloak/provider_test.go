package keycloak

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"

	"riwaq/common/testkit"
)

// TestProviders describes, connects, changes and removes providers against a real second realm.
func TestProviders(t *testing.T) {
	ctx := context.Background()
	base := testkit.Keycloak(t)
	kc := provisioned(t, base)
	provisioned(t, base) // The flows are created once.
	partner := testkit.Partner(t, base, map[string]string{"lina.there": "lina@wahat.example"})

	o, err := kc.ReadProvider(ctx, "oidc", partner.Discovery, nil)
	if err != nil {
		t.Fatal(err)
	}
	if o.Issuer != partner.Base+"/realms/partner" || o.AuthURL == "" || o.TokenURL == "" || o.KeysURL == "" || o.SignOutURL == "" {
		t.Errorf("discovery: %+v", o)
	}
	s, err := kc.ReadProvider(ctx, "saml", partner.Metadata, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.EntityID != partner.Base+"/realms/partner" || s.SignInURL == "" || len(s.Certificates) != 1 || len(s.Certificates[0]) < 500 {
		t.Errorf("metadata: %+v", s)
	}
	res, err := (&http.Client{Transport: testkit.HostTransport()}).Get(partner.Metadata)
	if err != nil {
		t.Fatal(err)
	}
	xml, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if f, err := kc.ReadProvider(ctx, "saml", "", xml); err != nil || f.SignInURL != s.SignInURL || f.Certificates[0] != s.Certificates[0] {
		t.Errorf("metadata from a file: %+v %v", f, err)
	}
	for what, read := range map[string]func() (Provider, error){
		"an address that is not there": func() (Provider, error) {
			return kc.ReadProvider(ctx, "oidc", partner.Base+"/realms/nobody/.well-known/openid-configuration", nil)
		},
		"a server that does not answer": func() (Provider, error) {
			return kc.ReadProvider(ctx, "oidc", "http://nobody.invalid/.well-known/openid-configuration", nil)
		},
		"a file that is not metadata":      func() (Provider, error) { return kc.ReadProvider(ctx, "saml", "", []byte("<html>hello</html>")) },
		"a discovery document as metadata": func() (Provider, error) { return kc.ReadProvider(ctx, "saml", partner.Discovery, nil) },
	} {
		if _, err := read(); !errors.Is(err, ErrProvider) {
			t.Errorf("%s: %v", what, err)
		}
	}

	o.Alias, o.Name, o.Enabled, o.ClientID, o.Secret, o.SecondStep = "p-oidc", "National sign-in", true, partner.ClientID, partner.Secret, true
	if err := kc.CreateProvider(ctx, o); err != nil {
		t.Fatal(err)
	}
	got, err := kc.GetProvider(ctx, "p-oidc")
	if err != nil || got == nil {
		t.Fatal(err)
	}
	if got.Secret != "" || got.Name != o.Name || got.Issuer != o.Issuer || !got.SecondStep || !got.Enabled || got.ClientID != "riwaq" {
		t.Errorf("stored: %+v", got)
	}
	// The secret stays when it is not sent again, and Keycloak never gives it back.
	o.Secret, o.Name, o.SecondStep = "", "National", false
	if err := kc.UpdateProvider(ctx, o); err != nil {
		t.Fatal(err)
	}
	var raw struct{ Config map[string]string }
	if _, err := kc.do(ctx, http.MethodGet, realm("/identity-provider/instances/p-oidc"), nil, &raw); err != nil {
		t.Fatal(err)
	}
	t.Logf("secret as Keycloak shows it: %q, first sign-in %q", raw.Config["clientSecret"], raw.Config["syncMode"])
	if raw.Config["clientSecret"] == partner.Secret || raw.Config["clientSecret"] == "" {
		t.Errorf("the secret is readable or gone: %q", raw.Config["clientSecret"])
	}
	if got, _ = kc.GetProvider(ctx, "p-oidc"); got.Name != "National" || got.SecondStep {
		t.Errorf("after a change: %+v", got)
	}

	s.Alias, s.Name, s.Enabled = "p-saml", "Partner authority", true
	if err := kc.CreateProvider(ctx, s); err != nil {
		t.Fatal(err)
	}
	if got, _ = kc.GetProvider(ctx, "p-saml"); got == nil || got.Kind != "saml" || got.SignInURL != s.SignInURL || len(got.Certificates) != 1 {
		t.Errorf("SAML stored: %+v", got)
	}
	if ids, err := kc.Linked(ctx, "p-saml"); err != nil || len(ids) != 0 {
		t.Errorf("linked: %v %v", ids, err)
	}
	// The policy reaches the provider flows.
	p := DefaultPolicy
	p.Methods.OTP = !p.Methods.OTP
	if err := kc.SetPolicy(ctx, p); err != nil {
		t.Fatal(err)
	}
	for _, flow := range []string{flowFirst, flowSecond} {
		var steps []execution
		if _, err := kc.do(ctx, http.MethodGet, realm(executions(flow)), nil, &steps); err != nil {
			t.Fatal(err)
		}
		line := ""
		for _, e := range steps {
			line += " " + (map[bool]string{true: "flow", false: ""})[e["authenticationFlow"] == true] + toString(e["providerId"]) + "=" + toString(e["requirement"])
			if e["providerId"] == stepOTP && (e["requirement"] == "ALTERNATIVE") != p.Methods.OTP {
				t.Errorf("%s: the code step did not follow the policy", flow)
			}
		}
		t.Logf("%s:%s", flow, line)
	}
	for _, alias := range []string{"p-oidc", "p-saml", "p-saml"} {
		if err := kc.DeleteProvider(ctx, alias); err != nil {
			t.Error(err)
		}
	}
	if got, err := kc.GetProvider(ctx, "p-oidc"); got != nil || err != nil {
		t.Errorf("after removal: %+v %v", got, err)
	}
}

func toString(v any) string {
	s, _ := v.(string)
	return s
}
