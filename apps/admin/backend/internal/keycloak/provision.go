package keycloak

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// App is a product that signs people in.
type App struct {
	ClientID, Secret string
	BaseURL          string // public, without a trailing slash
	InternalURL      string // private address of the backend, for back-channel logout
}

type Config struct {
	ServiceClientID, ServiceSecret string
	Apps                           []App
	DefaultLang                    string
	LoginTheme                     string // empty keeps the server default, which only tests do
}

// Roles of the service account inside the realm. It has no rights in the master realm,
// cannot impersonate people and cannot read other realms.
var serviceRoles = []string{"manage-users", "view-users", "query-users", "manage-realm", "view-realm", "manage-clients", "view-clients", "manage-identity-providers", "view-identity-providers", "view-events", "manage-events"}

// Provision creates or updates the realm. Policies that administrators can change are only
// written when the realm is new, so running it again on update does not undo their choices.
// eventTypes are the events that Admin copies: sign-ins, changed second steps, and answers of providers that were refused.
var eventTypes = []string{"LOGIN", "LOGIN_ERROR", "UPDATE_CREDENTIAL", "REMOVE_CREDENTIAL",
	"IDENTITY_PROVIDER_LOGIN_ERROR", "IDENTITY_PROVIDER_RESPONSE_ERROR", "IDENTITY_PROVIDER_FIRST_LOGIN_ERROR", "IDENTITY_PROVIDER_POST_LOGIN_ERROR"}

func (c *Client) Provision(ctx context.Context, cfg Config) error {
	always := map[string]any{
		"realm": Realm, "enabled": true, "displayName": "Riwaq",
		"registrationAllowed": false, "editUsernameAllowed": false, "duplicateEmailsAllowed": false,
		"loginWithEmailAllowed": true, "registrationEmailAsUsername": true,
		"internationalizationEnabled": true, "supportedLocales": []string{"en", "ar"},
		"accessTokenLifespan": 300, "sslRequired": "external",
		"webAuthnPolicyRpEntityName": "Riwaq", // The name for passkeys belongs to SetPolicy: sent alone, it switches passkeys off.
		// Admin copies sign-ins within seconds. Keycloak also stores what was typed as a user name, so it keeps them briefly.
		"eventsEnabled": true, "eventsExpiration": 604800, "adminEventsEnabled": true, "adminEventsDetailsEnabled": false,
		// Only what Admin reads is kept. Refused answers of a provider are not kept unless they are named here.
		"enabledEventTypes": eventTypes,
	}
	if cfg.LoginTheme != "" {
		always["loginTheme"], always["emailTheme"] = cfg.LoginTheme, cfg.LoginTheme
	}
	_, err := c.do(ctx, http.MethodGet, realm(""), nil, nil)
	if IsStatus(err, http.StatusNotFound) {
		first := map[string]any{
			"defaultLocale": cfg.DefaultLang, // Later it follows the organization settings.
			"rememberMe":    true, "actionTokenGeneratedByUserLifespan": 1800,
		}
		for k, v := range always {
			first[k] = v
		}
		if _, err = c.do(ctx, http.MethodPost, "", first, nil); err == nil {
			if err = c.SetPolicy(ctx, DefaultPolicy); err != nil { // Half a realm would count as finished next time.
				_, undo := c.do(context.WithoutCancel(ctx), http.MethodDelete, realm(""), nil, nil)
				return errors.Join(err, undo)
			}
		}
	} else if err == nil {
		_, err = c.do(ctx, http.MethodPut, realm(""), always, nil)
	}
	if err != nil {
		return err
	}
	if err := c.lockRiwaqID(ctx); err != nil {
		return err
	}
	if err := c.recoveryAfterOTP(ctx); err != nil {
		return err
	}
	if err := c.closeAccountConsole(ctx); err != nil {
		return err
	}
	if err := c.identityScope(ctx); err != nil {
		return err
	}
	if err := c.providerFlows(ctx); err != nil {
		return err
	}
	for _, a := range cfg.Apps {
		if err := c.app(ctx, a); err != nil {
			return err
		}
	}
	return c.serviceAccount(ctx, cfg.ServiceClientID, cfg.ServiceSecret)
}

// lockRiwaqID declares the attribute so that only administrators can see or change it.
// Without this a person could edit the ID and become someone else.
func (c *Client) lockRiwaqID(ctx context.Context) error {
	var profile map[string]any
	if _, err := c.do(ctx, http.MethodGet, realm("/users/profile"), nil, &profile); err != nil {
		return err
	}
	attrs, _ := profile["attributes"].([]any)
	attrs = slices.DeleteFunc(attrs, func(a any) bool {
		m, _ := a.(map[string]any)
		n, _ := m["name"].(string)
		return n == "riwaq_id" || directoryFields[n] != ""
	})
	for _, a := range attrs { // Admin owns the address. People enter their name once, when they accept an invitation.
		if m, _ := a.(map[string]any); m["name"] == "email" || m["name"] == "username" {
			m["permissions"] = map[string]any{"view": []string{"admin", "user"}, "edit": []string{"admin"}}
		}
	}
	for _, name := range append([]string{"riwaq_id"}, slices.Sorted(maps.Keys(directoryFields))...) {
		attrs = append(attrs, map[string]any{"name": name, "displayName": name, "multivalued": name == directoryGroups,
			"permissions": map[string]any{"view": []string{"admin"}, "edit": []string{"admin"}}})
	}
	profile["attributes"] = attrs
	delete(profile, "unmanagedAttributePolicy")
	_, err := c.do(ctx, http.MethodPut, realm("/users/profile"), profile, nil)
	return err
}

// closeAccountConsole turns off Keycloak's own profile pages, where a change would not reach Riwaq.
func (c *Client) closeAccountConsole(ctx context.Context) error {
	var found []map[string]any
	if _, err := c.do(ctx, http.MethodGet, realm("/clients?clientId=account-console"), nil, &found); err != nil || len(found) == 0 {
		return err
	}
	found[0]["enabled"] = false
	id, _ := found[0]["id"].(string)
	_, err := c.do(ctx, http.MethodPut, realm("/clients/"+id), found[0], nil)
	return err
}

func (c *Client) identityScope(ctx context.Context) error {
	var scopes []struct{ ID, Name string }
	if _, err := c.do(ctx, http.MethodGet, realm("/client-scopes"), nil, &scopes); err != nil {
		return err
	}
	i := slices.IndexFunc(scopes, func(s struct{ ID, Name string }) bool { return s.Name == "riwaq" })
	if i < 0 {
		h, err := c.do(ctx, http.MethodPost, realm("/client-scopes"), map[string]any{
			"name": "riwaq", "protocol": "openid-connect", "attributes": map[string]string{"include.in.token.scope": "false"}}, nil)
		if err != nil {
			return err
		}
		loc := h.Get("Location")
		scopes, i = append(scopes, struct{ ID, Name string }{ID: loc[strings.LastIndexByte(loc, '/')+1:]}), len(scopes)
	}
	path := realm("/client-scopes/" + scopes[i].ID + "/protocol-mappers/models")
	var have []struct{ Name string }
	if _, err := c.do(ctx, http.MethodGet, path, nil, &have); err != nil {
		return err
	}
	// The Riwaq ID of a local account, and for an account from a directory what session.DirectoryUserID needs.
	for _, m := range [][3]string{{"riwaq_uid", "oidc-usermodel-attribute-mapper", "riwaq_id"}, {"riwaq_dir", "oidc-usermodel-attribute-mapper", "LDAP_ID"},
		{"riwaq_dir_link", "oidc-usermodel-property-mapper", "federationLink"}} {
		if slices.ContainsFunc(have, func(h struct{ Name string }) bool { return h.Name == m[0] }) {
			continue
		}
		if _, err := c.do(ctx, http.MethodPost, path, map[string]any{"name": m[0], "protocol": "openid-connect", "protocolMapper": m[1],
			"config": map[string]string{"user.attribute": m[2], "claim.name": m[0], "jsonType.label": "String",
				"id.token.claim": "true", "access.token.claim": "true", "userinfo.token.claim": "false"}}, nil); err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) findClient(ctx context.Context, clientID string) (string, error) {
	var found []struct{ ID string }
	_, err := c.do(ctx, http.MethodGet, realm("/clients?clientId="+url.QueryEscape(clientID)), nil, &found)
	if err != nil || len(found) == 0 {
		return "", err
	}
	return found[0].ID, nil
}

func (c *Client) putClient(ctx context.Context, clientID string, body map[string]any) (string, error) {
	id, err := c.findClient(ctx, clientID)
	if err != nil {
		return "", err
	}
	body["clientId"] = clientID
	if id == "" {
		if _, err := c.do(ctx, http.MethodPost, realm("/clients"), body, nil); err != nil {
			return "", err
		}
		return c.findClient(ctx, clientID)
	}
	_, err = c.do(ctx, http.MethodPut, realm("/clients/"+id), body, nil)
	return id, err
}

func (c *Client) app(ctx context.Context, a App) error {
	_, err := c.putClient(ctx, a.ClientID, map[string]any{
		"protocol": "openid-connect", "enabled": true, "publicClient": false, "secret": a.Secret, "clientAuthenticatorType": "client-secret",
		"standardFlowEnabled": true, "implicitFlowEnabled": false, "directAccessGrantsEnabled": false, "serviceAccountsEnabled": false,
		"fullScopeAllowed": false, "frontchannelLogout": false,
		"redirectUris": []string{a.BaseURL + "/auth/callback"}, "webOrigins": []string{}, "baseUrl": a.BaseURL + "/",
		"defaultClientScopes": []string{"basic", "acr", "profile", "email", "riwaq"}, "optionalClientScopes": []string{},
		"attributes": map[string]string{
			"pkce.code.challenge.method": "S256", "post.logout.redirect.uris": a.BaseURL + "/",
			"backchannel.logout.url": a.InternalURL + "/auth/backchannel", "backchannel.logout.session.required": "true",
		},
	})
	if err != nil {
		return fmt.Errorf("client %s: %w", a.ClientID, err)
	}
	return nil
}

// EnsureApp creates or updates the sign-in client of a product installed after setup. Admin's own service account
// does it (it may manage clients), so no bootstrap credential is needed once the installation runs.
func (c *Client) EnsureApp(ctx context.Context, a App) error { return c.app(ctx, a) }

// RemoveApp deletes the sign-in client of a product that was removed, which ends the sessions made with it.
// A client that is not there is not an error.
func (c *Client) RemoveApp(ctx context.Context, clientID string) error {
	id, err := c.findClient(ctx, clientID)
	if err != nil || id == "" {
		return err
	}
	_, err = c.do(ctx, http.MethodDelete, realm("/clients/"+id), nil, nil)
	return err
}

func (c *Client) serviceAccount(ctx context.Context, clientID, secret string) error {
	id, err := c.putClient(ctx, clientID, map[string]any{
		"protocol": "openid-connect", "enabled": true, "publicClient": false, "secret": secret, "clientAuthenticatorType": "client-secret",
		"standardFlowEnabled": false, "implicitFlowEnabled": false, "directAccessGrantsEnabled": false, "serviceAccountsEnabled": true, "fullScopeAllowed": false,
		// kc-admin-api adds the audience that the Admin API has required since Keycloak 26.
		"defaultClientScopes": []string{"basic", "roles", "kc-admin-api"}, "optionalClientScopes": []string{},
	})
	if err != nil {
		return err
	}
	var account struct{ ID string }
	if _, err := c.do(ctx, http.MethodGet, realm("/clients/"+id+"/service-account-user"), nil, &account); err != nil {
		return err
	}
	mgmt, err := c.findClient(ctx, "realm-management")
	if err != nil {
		return err
	}
	var all []map[string]any
	if _, err := c.do(ctx, http.MethodGet, realm("/clients/"+mgmt+"/roles"), nil, &all); err != nil {
		return err
	}
	grant := slices.DeleteFunc(all, func(r map[string]any) bool { n, _ := r["name"].(string); return !slices.Contains(serviceRoles, n) })
	if len(grant) != len(serviceRoles) {
		return fmt.Errorf("keycloak: expected %d management roles, found %d", len(serviceRoles), len(grant))
	}
	if _, err := c.do(ctx, http.MethodPost, realm("/users/"+account.ID+"/role-mappings/clients/"+mgmt), grant, nil); err != nil {
		return err
	}
	_, err = c.do(ctx, http.MethodPost, realm("/clients/"+id+"/scope-mappings/clients/"+mgmt), grant, nil)
	return err
}
