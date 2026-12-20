package keycloak

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Account is what Riwaq needs to know about one Keycloak account in order to compare it with its own records.
type Account struct {
	ID, Username, Email, FirstName, LastName string
	Enabled                                  bool
	RiwaqID                                  string // empty when Riwaq never marked the account
	Directory                                bool   // Keycloak fills it from a connected directory
	Service                                  bool   // an application's own account, not a person
}

type accountBody struct {
	User
	Link    string `json:"federationLink"`
	Service string `json:"serviceAccountClientId"`
}

func (b accountBody) account() Account {
	return Account{ID: b.ID, Username: b.Username, Email: strings.ToLower(strings.TrimSpace(b.Email)), FirstName: b.FirstName, LastName: b.LastName, Enabled: b.Enabled,
		RiwaqID: first(b.Attributes, "riwaq_id"), Directory: b.Link != "", Service: b.Service != "" || strings.HasPrefix(b.Username, "service-account-")}
}

// Accounts lists every account of the realm.
func (c *Client) Accounts(ctx context.Context) ([]Account, error) {
	const size = 500
	out, seen := []Account{}, map[string]bool{}
	for from := 0; ; from += size {
		var page []accountBody
		q := url.Values{"briefRepresentation": {"false"}, "first": {fmt.Sprint(from)}, "max": {fmt.Sprint(size)}}
		if _, err := c.patient().do(ctx, http.MethodGet, realm("/users?"+q.Encode()), nil, &page); err != nil {
			return nil, err
		}
		for _, b := range page {
			if !seen[b.ID] { // an account created while the pages are read can appear twice
				seen[b.ID] = true
				out = append(out, b.account())
			}
		}
		if len(page) < size {
			return out, nil
		}
	}
}

// Account returns one account, or nil when Keycloak has none with this ID.
func (c *Client) Account(ctx context.Context, id string) (*Account, error) {
	var b accountBody
	if _, err := c.do(ctx, http.MethodGet, realm("/users/"+url.PathEscape(id)), nil, &b); IsStatus(err, http.StatusNotFound) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	a := b.account()
	return &a, nil
}

// SetEnabled switches one account on or off and leaves everything else about it as it is.
func (c *Client) SetEnabled(ctx context.Context, id string, on bool) error {
	var u map[string]json.RawMessage
	path := realm("/users/" + url.PathEscape(id))
	if _, err := c.do(ctx, http.MethodGet, path, nil, &u); err != nil {
		return err
	}
	u["enabled"], _ = json.Marshal(on)
	_, err := c.do(ctx, http.MethodPut, path, u, nil)
	return err
}
