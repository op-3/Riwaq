package keycloak

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
)

// Provider is another organization's sign-in service (OpenID Connect or SAML 2.0) that people may use instead of a
// password in Riwaq. It never creates people: someone signs in there, proves once who they are in Riwaq, and the two
// accounts stay linked.
type Provider struct {
	Alias   string // Chosen by Riwaq, part of the addresses given to the provider, never changed.
	Name    string
	Kind    string // "oidc" or "saml"
	Enabled bool
	// SecondStep asks for the person's second step in Riwaq after every sign-in at the provider.
	SecondStep bool
	// Main puts the provider first on the sign-in page. The theme reads it as Keycloak's display order 1.
	Main bool

	// OpenID Connect.
	Issuer, AuthURL, TokenURL, UserInfoURL, KeysURL, SignOutURL string
	ClientID                                                    string
	Secret                                                      string // Write only. Empty keeps the stored one.

	// SAML 2.0. SignOutURL is shared with OpenID Connect.
	EntityID, SignInURL string
	Certificates        []string // The provider's signing certificates, base64 DER without PEM lines.
	// How the provider says who signed in. NameID "email" asks for the address as the name of the person.
	// With "persistent" the name is an opaque ID, and EmailAttribute names the attribute that carries the address.
	NameID, EmailAttribute string
}

const (
	nameEmail      = "urn:oasis:names:tc:SAML:1.1:nameid-format:emailAddress"
	namePersistent = "urn:oasis:names:tc:SAML:2.0:nameid-format:persistent"
	emailMapper    = "riwaq email"
)

// The flows that Provision creates for providers.
const (
	flowSignIn = "riwaq sign-in"
	flowFirst  = "riwaq first sign-in"
	flowSecond = "riwaq second step"
	flowAfter  = "riwaq after provider"
)

const allowAccess = "allow-access-authenticator"

const keepSecret = "**********" // Keycloak's own way to say "unchanged".

var ErrProvider = errors.New("keycloak: the provider's description can't be read")

func executions(flow string) string {
	return "/authentication/flows/" + url.PathEscape(flow) + "/executions"
}

// providerFlows creates what a sign-in through a provider runs.
//
// First sign-in: Keycloak's own flow would create an account for anyone the provider vouches for, or attach the sign-in
// to whoever has the same email address. Ours does neither. The person must exist, and must sign in to Riwaq once more
// with their own password and second step. Only then are the accounts linked.
//
// Second step: runs after every sign-in at a provider that asks for it.
func (c *Client) providerFlows(ctx context.Context) error {
	var browser []execution
	if _, err := c.do(ctx, http.MethodGet, realm(browserFlow), nil, &browser); err != nil {
		return err
	}
	now := map[any]any{}
	for _, s := range browser {
		now[s["providerId"]] = s["requirement"]
	}
	add := func(flow, kind string, body map[string]any, requirement string) error {
		_, err := c.addStep(ctx, flow, kind, body, requirement)
		return err
	}
	step := func(flow, provider, requirement string) error {
		return add(flow, "execution", map[string]any{"provider": provider}, requirement)
	}
	second := func(flow string) error {
		sub := flow + " methods"
		if err := add(flow, "flow", map[string]any{"alias": sub, "type": "basic-flow", "provider": "registration-page-form", "description": "The second step, for people who have one"}, "CONDITIONAL"); err != nil {
			return err
		}
		if err := step(sub, "conditional-user-configured", "REQUIRED"); err != nil {
			return err
		}
		for _, p := range []string{stepOTP, stepKey, stepRecovery} {
			requirement, _ := now[p].(string)
			if requirement == "" {
				requirement = "DISABLED"
			}
			if err := step(sub, p, requirement); err != nil {
				return err
			}
		}
		return nil
	}
	builders := map[string]func() error{
		// The normal sign-in. It is Keycloak's own browser flow, rebuilt so that steps can follow whichever way a person
		// came in: Keycloak ignores alternatives that stand beside a required step, so the ways sit one level down.
		flowSignIn: func() error {
			ways, form := flowSignIn+" ways", flowSignIn+" form"
			if err := add(flowSignIn, "flow", map[string]any{"alias": ways, "type": "basic-flow", "provider": "registration-page-form", "description": "A session, a provider or the form"}, "REQUIRED"); err != nil {
				return err
			}
			for _, p := range []string{"auth-cookie", "identity-provider-redirector"} {
				if err := step(ways, p, "ALTERNATIVE"); err != nil {
					return err
				}
			}
			if err := add(ways, "flow", map[string]any{"alias": form, "type": "basic-flow", "provider": "registration-page-form", "description": "Password, then the second step"}, "ALTERNATIVE"); err != nil {
				return err
			}
			if err := step(form, "auth-username-password-form", "REQUIRED"); err != nil {
				return err
			}
			return second(form)
		},
		// After a provider that does not ask for the second step. It exists so that the rules of connected apps have
		// a place to stand.
		flowAfter: func() error { return step(flowAfter, allowAccess, "REQUIRED") },
		flowFirst: func() error {
			if err := step(flowFirst, "idp-detect-existing-broker-user", "REQUIRED"); err != nil {
				return err
			}
			if err := step(flowFirst, "idp-username-password-form", "REQUIRED"); err != nil {
				return err
			}
			return second(flowFirst)
		},
		// A flow in which every step is skipped counts as failed. "Allow access" lets people through who have no
		// second step, as the normal sign-in does.
		flowSecond: func() error {
			if err := second(flowSecond); err != nil {
				return err
			}
			return step(flowSecond, allowAccess, "REQUIRED")
		},
	}
	for _, flow := range []string{flowSignIn, flowAfter, flowFirst, flowSecond} {
		build := builders[flow]
		_, err := c.do(ctx, http.MethodGet, realm(executions(flow)), nil, nil)
		if err == nil {
			continue
		}
		if !IsStatus(err, http.StatusNotFound) {
			return err
		}
		if _, err := c.do(ctx, http.MethodPost, realm("/authentication/flows"), map[string]any{"alias": flow, "providerId": "basic-flow", "topLevel": true, "builtIn": false,
			"description": "Created by Riwaq. Do not change."}, nil); err != nil {
			return err
		}
		if err := build(); err != nil {
			// Half a flow would let people through without the missing steps, and would count as finished next time.
			_, undo := c.deleteFlow(context.WithoutCancel(ctx), flow)
			return errors.Join(err, undo)
		}
	}
	// Installations from before "allow access" was part of the flow.
	var steps []execution
	if _, err := c.do(ctx, http.MethodGet, realm(executions(flowSecond)), nil, &steps); err != nil {
		return err
	}
	found := false
	for _, s := range steps {
		found = found || s["providerId"] == allowAccess
	}
	if !found {
		if err := step(flowSecond, allowAccess, "REQUIRED"); err != nil {
			return err
		}
	}
	// Providers from before every provider had a flow that runs after it.
	var providers []map[string]any
	if _, err := c.do(ctx, http.MethodGet, realm("/identity-provider/instances"), nil, &providers); err != nil {
		return err
	}
	for _, p := range providers {
		if after, _ := p["postBrokerLoginFlowAlias"].(string); after == "" {
			p["postBrokerLoginFlowAlias"] = flowAfter
			if _, err := c.do(ctx, http.MethodPut, realm("/identity-provider/instances/"+url.PathEscape(fmt.Sprint(p["alias"]))), p, nil); err != nil {
				return err
			}
		}
	}
	_, err := c.do(ctx, http.MethodPut, realm(""), map[string]any{"browserFlow": flowSignIn}, nil)
	return err
}

// addStep appends a step or a sub-flow to a flow and returns it as Keycloak lists it.
func (c *Client) addStep(ctx context.Context, flow, kind string, body map[string]any, requirement string) (execution, error) {
	h, err := c.do(ctx, http.MethodPost, realm(executions(flow)+"/"+kind), body, nil)
	if err != nil {
		return nil, err
	}
	at := h.Get("Location")
	id := at[strings.LastIndex(at, "/")+1:]
	var all []execution
	if _, err := c.do(ctx, http.MethodGet, realm(executions(flow)), nil, &all); err != nil {
		return nil, err
	}
	for _, e := range all {
		// A sub-flow answers with the ID of the flow, an execution with its own.
		if e["id"] == id || e["flowId"] == id {
			e["requirement"] = requirement
			_, err := c.do(ctx, http.MethodPut, realm(executions(flow)), e, nil)
			return e, err
		}
	}
	return nil, fmt.Errorf("keycloak: step %v of %q was not created", body, flow)
}

func (c *Client) deleteFlow(ctx context.Context, alias string) (bool, error) {
	var flows []struct{ ID, Alias string }
	if _, err := c.do(ctx, http.MethodGet, realm("/authentication/flows"), nil, &flows); err != nil {
		return false, err
	}
	for _, f := range flows {
		if f.Alias == alias {
			_, err := c.do(ctx, http.MethodDelete, realm("/authentication/flows/"+url.PathEscape(f.ID)), nil, nil)
			return true, err
		}
	}
	return false, nil
}

func (p Provider) body() map[string]any {
	cfg := map[string]string{"syncMode": "IMPORT"} // The provider never rewrites a person's name or address in Riwaq.
	if p.Main {
		cfg["guiOrder"] = "1"
	}
	if p.Kind == "saml" {
		cfg["idpEntityId"], cfg["singleSignOnServiceUrl"], cfg["singleLogoutServiceUrl"] = p.EntityID, p.SignInURL, p.SignOutURL
		cfg["signingCertificate"] = strings.Join(p.Certificates, ",")
		// Every answer must be signed by the provider, and the signature is checked. There is no switch for this.
		cfg["validateSignature"], cfg["wantAssertionsSigned"], cfg["wantAuthnRequestsSigned"] = "true", "true", "true"
		cfg["signatureAlgorithm"], cfg["postBindingResponse"], cfg["postBindingAuthnRequest"] = "RSA_SHA256", "true", "true"
		cfg["nameIDPolicyFormat"], cfg["principalType"] = nameEmail, "SUBJECT"
		if p.NameID == "persistent" {
			cfg["nameIDPolicyFormat"] = namePersistent
		}
		cfg["allowCreate"], cfg["backchannelSupported"] = "true", "false"
	} else {
		cfg["issuer"], cfg["authorizationUrl"], cfg["tokenUrl"], cfg["userInfoUrl"], cfg["jwksUrl"], cfg["logoutUrl"] = p.Issuer, p.AuthURL, p.TokenURL, p.UserInfoURL, p.KeysURL, p.SignOutURL
		cfg["clientId"], cfg["clientSecret"], cfg["clientAuthMethod"] = p.ClientID, p.Secret, "client_secret_post"
		if p.Secret == "" {
			cfg["clientSecret"] = keepSecret
		}
		cfg["defaultScope"], cfg["validateSignature"], cfg["useJwksUrl"] = "openid email profile", "true", "true"
		cfg["pkceEnabled"], cfg["pkceMethod"] = "true", "S256"
	}
	second := flowAfter
	if p.SecondStep {
		second = flowSecond
	}
	return map[string]any{"alias": p.Alias, "displayName": p.Name, "providerId": p.Kind, "enabled": p.Enabled,
		// An address that the provider reports is never taken as proof of who someone is in Riwaq.
		"trustEmail": false, "storeToken": false, "linkOnly": false, "addReadTokenRoleOnCreate": false,
		"firstBrokerLoginFlowAlias": flowFirst, "postBrokerLoginFlowAlias": second, "config": cfg}
}

func providerOf(alias string, r map[string]any) Provider {
	cfg := map[string]string{}
	if m, ok := r["config"].(map[string]any); ok {
		for k, v := range m {
			cfg[k], _ = v.(string)
		}
	}
	p := Provider{Alias: alias, SignOutURL: cfg["logoutUrl"]}
	p.Name, _ = r["displayName"].(string)
	p.Kind, _ = r["providerId"].(string)
	p.Enabled, _ = r["enabled"].(bool)
	p.SecondStep, p.Main = r["postBrokerLoginFlowAlias"] == flowSecond, cfg["guiOrder"] == "1"
	if p.Kind == "saml" {
		p.EntityID, p.SignInURL, p.SignOutURL = cfg["idpEntityId"], cfg["singleSignOnServiceUrl"], cfg["singleLogoutServiceUrl"]
		if p.NameID = "email"; cfg["nameIDPolicyFormat"] == namePersistent {
			p.NameID = "persistent"
		}
		for _, cert := range strings.Split(cfg["signingCertificate"], ",") {
			if cert = strings.TrimSpace(cert); cert != "" {
				p.Certificates = append(p.Certificates, cert)
			}
		}
		return p
	}
	p.Issuer, p.AuthURL, p.TokenURL, p.UserInfoURL, p.KeysURL, p.ClientID = cfg["issuer"], cfg["authorizationUrl"], cfg["tokenUrl"], cfg["userInfoUrl"], cfg["jwksUrl"], cfg["clientId"]
	return p
}

// ReadProvider asks Keycloak to read a provider's own description: the discovery document of an OpenID Connect
// provider, or SAML metadata from an address or a file. Keycloak fetches it, so its trusted certificates apply.
func (c *Client) ReadProvider(ctx context.Context, kind, from string, file []byte) (Provider, error) {
	var out map[string]any
	var err error
	if file == nil {
		_, err = c.do(ctx, http.MethodPost, realm("/identity-provider/import-config"), map[string]string{"providerId": kind, "fromUrl": from}, &out)
	} else {
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		_ = form.WriteField("providerId", kind)
		part, _ := form.CreateFormFile("file", "metadata.xml")
		_, _ = part.Write(file)
		_ = form.Close()
		var req *http.Request
		if req, err = http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/admin/realms"+realm("/identity-provider/import-config"), &body); err != nil {
			return Provider{}, err
		}
		req.Header.Set("Content-Type", form.FormDataContentType())
		var res *http.Response
		if res, err = c.http.Do(req); err != nil {
			return Provider{}, fmt.Errorf("keycloak: read provider: %w", err)
		}
		defer res.Body.Close()
		if res.StatusCode >= 300 {
			msg, _ := io.ReadAll(io.LimitReader(res.Body, 300))
			err = &StatusError{res.StatusCode, "POST import-config", string(msg)}
		} else {
			err = json.NewDecoder(res.Body).Decode(&out)
		}
	}
	var status *StatusError
	if errors.As(err, &status) && (status.Status == http.StatusBadRequest || status.Status >= 500) {
		return Provider{}, errors.Join(ErrProvider, err) // Keycloak answers 500 when the address can't be fetched or parsed.
	}
	if err != nil {
		return Provider{}, err
	}
	p := providerOf("", map[string]any{"providerId": kind, "config": out})
	if kind == "saml" && (p.SignInURL == "" || len(p.Certificates) == 0) || kind == "oidc" && (p.AuthURL == "" || p.TokenURL == "" || p.KeysURL == "") {
		return Provider{}, ErrProvider
	}
	return p, nil
}

func (c *Client) CreateProvider(ctx context.Context, p Provider) error {
	if _, err := c.do(ctx, http.MethodPost, realm("/identity-provider/instances"), p.body(), nil); err != nil {
		return err
	}
	if err := c.emailFrom(ctx, p); err != nil {
		return errors.Join(err, c.DeleteProvider(context.WithoutCancel(ctx), p.Alias))
	}
	return nil
}

func (c *Client) UpdateProvider(ctx context.Context, p Provider) error {
	if _, err := c.do(ctx, http.MethodPut, realm("/identity-provider/instances/"+url.PathEscape(p.Alias)), p.body(), nil); err != nil {
		return err
	}
	return c.emailFrom(ctx, p)
}

type providerMapper struct {
	ID     string            `json:"id,omitempty"`
	Name   string            `json:"name"`
	Alias  string            `json:"identityProviderAlias"`
	Mapper string            `json:"identityProviderMapper"`
	Config map[string]string `json:"config"`
}

func (c *Client) emailMapper(ctx context.Context, alias string) (*providerMapper, error) {
	var all []providerMapper
	if _, err := c.do(ctx, http.MethodGet, realm("/identity-provider/instances/"+url.PathEscape(alias)+"/mappers"), nil, &all); err != nil {
		return nil, err
	}
	for _, m := range all {
		if m.Name == emailMapper {
			return &m, nil
		}
	}
	return nil, nil
}

// emailFrom tells Keycloak which attribute of a SAML answer is the address. The address only offers an account
// to sign in to. It is never copied onto a person.
func (c *Client) emailFrom(ctx context.Context, p Provider) error {
	if p.Kind != "saml" {
		return nil
	}
	path := realm("/identity-provider/instances/" + url.PathEscape(p.Alias) + "/mappers")
	have, err := c.emailMapper(ctx, p.Alias)
	if err != nil {
		return err
	}
	want := providerMapper{Name: emailMapper, Alias: p.Alias, Mapper: "saml-user-attribute-idp-mapper",
		Config: map[string]string{"syncMode": "INHERIT", "user.attribute": "email", "attribute.name": p.EmailAttribute}}
	switch {
	case have == nil && p.EmailAttribute == "":
		return nil
	case have == nil:
		_, err = c.do(ctx, http.MethodPost, path, want, nil)
	case p.EmailAttribute == "":
		_, err = c.do(ctx, http.MethodDelete, path+"/"+url.PathEscape(have.ID), nil, nil)
	default:
		want.ID = have.ID
		_, err = c.do(ctx, http.MethodPut, path+"/"+url.PathEscape(have.ID), want, nil)
	}
	return err
}

// DeleteProvider also removes every link between a person and the provider.
func (c *Client) DeleteProvider(ctx context.Context, alias string) error {
	_, err := c.do(ctx, http.MethodDelete, realm("/identity-provider/instances/"+url.PathEscape(alias)), nil, nil)
	if IsStatus(err, http.StatusNotFound) {
		return nil
	}
	return err
}

// GetProvider returns nil when Keycloak has no such provider.
func (c *Client) GetProvider(ctx context.Context, alias string) (*Provider, error) {
	var r map[string]any
	if _, err := c.do(ctx, http.MethodGet, realm("/identity-provider/instances/"+url.PathEscape(alias)), nil, &r); IsStatus(err, http.StatusNotFound) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	p := providerOf(alias, r)
	if p.Kind == "saml" {
		m, err := c.emailMapper(ctx, alias)
		if err != nil {
			return nil, err
		}
		if m != nil {
			p.EmailAttribute = m.Config["attribute.name"]
		}
	}
	return &p, nil
}

// Link says that a person signs in through a provider. Subject is who they are there.
type Link struct {
	Alias   string `json:"identityProvider"`
	Subject string `json:"userId"`
	Name    string `json:"userName"`
}

func (c *Client) Links(ctx context.Context, userID string) (out []Link, err error) {
	_, err = c.do(ctx, http.MethodGet, realm("/users/"+url.PathEscape(userID)+"/federated-identity"), nil, &out)
	return out, err
}

func (c *Client) Unlink(ctx context.Context, userID, alias string) error {
	_, err := c.do(ctx, http.MethodDelete, realm("/users/"+url.PathEscape(userID)+"/federated-identity/"+url.PathEscape(alias)), nil, nil)
	if IsStatus(err, http.StatusNotFound) {
		return nil
	}
	return err
}

// Linked returns the Keycloak IDs of the people who are linked to a provider.
func (c *Client) Linked(ctx context.Context, alias string) (ids []string, err error) {
	for first := 0; ; first += 500 {
		var page []struct{ ID string }
		q := url.Values{"idpAlias": {alias}, "briefRepresentation": {"true"}, "first": {fmt.Sprint(first)}, "max": {"500"}}
		if _, err := c.do(ctx, http.MethodGet, realm("/users?"+q.Encode()), nil, &page); err != nil {
			return nil, err
		}
		for _, u := range page {
			ids = append(ids, u.ID)
		}
		if len(page) < 500 {
			return ids, nil
		}
	}
}
