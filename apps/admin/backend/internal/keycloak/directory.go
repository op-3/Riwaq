package keycloak

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// Directory is a connection to LDAP or Active Directory. Keycloak reads it, never writes to it,
// checks passwords against it and is the only place that stores the password of the service account.
type Directory struct {
	Name, Kind, Host, BaseDN, BindDN string
	Password                         *string // nil keeps the stored one
	Filter                           string  // an extra LDAP filter, may be empty
	Port                             int
	TLS                              bool // encrypted, with the certificate checked against the trusted authorities
	StartTLS                         bool // with TLS: start unencrypted on the LDAP port and upgrade, instead of LDAPS
	Enabled                          bool
}

func (d Directory) address() string {
	scheme := "ldap"
	if d.TLS && !d.StartTLS {
		scheme = "ldaps"
	}
	return fmt.Sprintf("%s://%s:%d", scheme, d.Host, d.Port)
}

const stored = "**********" // Keycloak's sign for "the password that you already have"

func (d Directory) secret() string {
	if d.Password == nil {
		return stored
	}
	return *d.Password
}

func (d Directory) component() map[string]any {
	one := func(v string) []string { return []string{v} }
	cfg := map[string][]string{
		"enabled": one(fmt.Sprint(d.Enabled)), "editMode": one("READ_ONLY"), "importEnabled": one("true"), "syncRegistrations": one("false"),
		"connectionUrl": one(d.address()), "usersDn": one(d.BaseDN), "searchScope": one("2"), "authType": one("simple"), "bindDn": one(d.BindDN), "bindCredential": one(d.secret()),
		"useTruststoreSpi": one("always"), "startTls": one(fmt.Sprint(d.TLS && d.StartTLS)), "connectionPooling": one(fmt.Sprint(!d.StartTLS)), "pagination": one("true"), "connectionTimeout": one("5000"), "readTimeout": one("15000"),
		"trustEmail": one("true"), "validatePasswordPolicy": one("false"), "allowKerberosAuthentication": one("false"), "useKerberosForPasswordAuthentication": one("false"),
		// Admin starts every synchronization, so that it can follow up on the result.
		"fullSyncPeriod": one("-1"), "changedSyncPeriod": one("-1"), "batchSizeForSync": one("500"), "cachePolicy": one("DEFAULT"), "priority": one("0"),
		// The realm signs people in by email address. Any other user name makes Keycloak treat each later change as a rename, which it refuses.
		"vendor": one("other"), "usernameLDAPAttribute": one("mail"), "rdnLDAPAttribute": one("uid"), "uuidLDAPAttribute": one("entryUUID"), "userObjectClasses": one("inetOrgPerson, organizationalPerson"),
	}
	// Without an address there is no account. Keycloak can't even list such an entry, because the address is the user name.
	filter := "(mail=*)" + d.Filter
	if d.Kind == "ad" {
		cfg["vendor"], cfg["rdnLDAPAttribute"], cfg["uuidLDAPAttribute"] = one("ad"), one("cn"), one("objectGUID")
		cfg["userObjectClasses"] = one("person, organizationalPerson, user")
		// Computers are users too in Active Directory. A disabled account (bit 2 of userAccountControl) counts as gone.
		filter = "(objectCategory=person)(!(userAccountControl:1.2.840.113556.1.4.803:=2))" + filter
	}
	cfg["customUserSearchFilter"] = one("(&" + filter + ")")
	return map[string]any{"name": d.Name, "providerId": "ldap", "providerType": "org.keycloak.storage.UserStorageProvider", "parentId": nil, "config": cfg}
}

// What Riwaq reads in addition to the name and the address.
var directoryFields = map[string]string{"directory_department": "department", "directory_title": "title", "directory_phone": "telephoneNumber", directoryGroups: "memberOf"}

// directoryGroups holds the full names of the groups that list a person as a direct member.
const directoryGroups = "directory_groups"

// ErrDirectory means that Keycloak or the directory refused the settings. Reason is safe to show.
type ErrDirectory struct{ Reason string }

func (e *ErrDirectory) Error() string { return "directory: " + e.Reason }

func (c *Client) CreateDirectory(ctx context.Context, d Directory) (string, error) {
	realmID, err := c.realmID(ctx)
	if err != nil {
		return "", err
	}
	body := d.component()
	body["parentId"] = realmID
	h, err := c.do(ctx, http.MethodPost, realm("/components"), body, nil)
	if err != nil {
		return "", directoryError(err)
	}
	loc := h.Get("Location")
	id := loc[strings.LastIndexByte(loc, '/')+1:]
	if err := c.directoryMappers(ctx, id, d.Kind); err != nil {
		return "", errors.Join(err, c.DeleteDirectory(context.WithoutCancel(ctx), id))
	}
	return id, nil
}

// directoryMappers makes Keycloak read the fields that Riwaq uses. It adds what is missing, so a connection made by an
// older version catches up.
func (c *Client) directoryMappers(ctx context.Context, directory, kind string) error {
	var mappers []map[string]any
	if _, err := c.do(ctx, http.MethodGet, realm("/components?parent="+url.QueryEscape(directory)+"&type=org.keycloak.storage.ldap.mappers.LDAPStorageMapper"), nil, &mappers); err != nil {
		return err
	}
	for attribute, field := range directoryFields {
		if slices.ContainsFunc(mappers, func(m map[string]any) bool { return m["name"] == attribute }) {
			continue
		}
		if attribute == "directory_department" && kind == "ldap" {
			field = "ou" // "department" exists in Active Directory only.
		}
		if _, err := c.do(ctx, http.MethodPost, realm("/components"), map[string]any{"name": attribute, "parentId": directory,
			"providerId": "user-attribute-ldap-mapper", "providerType": "org.keycloak.storage.ldap.mappers.LDAPStorageMapper",
			"config": map[string][]string{"ldap.attribute": {field}, "user.model.attribute": {attribute}, "read.only": {"true"}, "always.read.value.from.ldap": {"false"}, "is.mandatory.in.ldap": {"false"}}}, nil); err != nil {
			return err
		}
	}
	// Keycloak's own choice for first names is the full name: for LDAP in the field for first names, for Active Directory
	// in a field of its own that splits the full name at the first space. Both are replaced by the first name itself.
	first := false
	for _, m := range mappers {
		id, _ := m["id"].(string)
		cfg, _ := m["config"].(map[string]any)
		switch {
		// "MSAD account controls" answers "is this account enabled" from Active Directory alone, so a suspension in Riwaq
		// would not hold. Without it Keycloak's own switch decides, and Active Directory still refuses the password of an
		// account that is disabled there.
		case m["name"] == "full name", m["name"] == "MSAD account controls":
			if _, err := c.do(ctx, http.MethodDelete, realm("/components/"+url.PathEscape(id)), nil, nil); err != nil {
				return err
			}
		case m["name"] == "first name" && cfg != nil:
			first = true
			if fmt.Sprint(cfg["ldap.attribute"]) != "[givenName]" {
				cfg["ldap.attribute"] = []string{"givenName"}
				if _, err := c.do(ctx, http.MethodPut, realm("/components/"+url.PathEscape(id)), m, nil); err != nil {
					return err
				}
			}
		}
	}
	if first {
		return nil
	}
	_, err := c.do(ctx, http.MethodPost, realm("/components"), map[string]any{"name": "first name", "parentId": directory,
		"providerId": "user-attribute-ldap-mapper", "providerType": "org.keycloak.storage.ldap.mappers.LDAPStorageMapper",
		"config": map[string][]string{"ldap.attribute": {"givenName"}, "user.model.attribute": {"firstName"}, "read.only": {"true"}, "always.read.value.from.ldap": {"true"}, "is.mandatory.in.ldap": {"false"}}}, nil)
	return err
}

func (c *Client) UpdateDirectory(ctx context.Context, id string, d Directory) error {
	realmID, err := c.realmID(ctx)
	if err != nil {
		return err
	}
	body := d.component()
	body["parentId"], body["id"] = realmID, id
	if _, err = c.do(ctx, http.MethodPut, realm("/components/"+url.PathEscape(id)), body, nil); err != nil {
		return directoryError(err)
	}
	return c.directoryMappers(ctx, id, d.Kind)
}

// DeleteDirectory removes the connection together with the accounts that Keycloak imported from it.
func (c *Client) DeleteDirectory(ctx context.Context, id string) error {
	_, err := c.patient().do(ctx, http.MethodDelete, realm("/components/"+url.PathEscape(id)), nil, nil)
	if IsStatus(err, http.StatusNotFound) {
		return nil
	}
	return err
}

// TestDirectory connects and signs in with the service account. id may be empty.
func (c *Client) TestDirectory(ctx context.Context, id string, d Directory) error {
	for _, action := range []string{"testConnection", "testAuthentication"} {
		_, err := c.do(ctx, http.MethodPost, realm("/testLDAPConnection"), map[string]any{"action": action, "connectionUrl": d.address(), "authType": "simple",
			"bindDn": d.BindDN, "bindCredential": d.secret(), "useTruststoreSpi": "always", "connectionTimeout": "5000", "startTls": fmt.Sprint(d.TLS && d.StartTLS), "componentId": id}, nil)
		if IsStatus(err, http.StatusBadRequest) {
			return &ErrDirectory{map[string]string{"testConnection": "unreachable", "testAuthentication": "credentials"}[action]}
		} else if err != nil {
			return err
		}
	}
	return nil
}

func directoryError(err error) error {
	var e *StatusError
	if errors.As(err, &e) && e.Status == http.StatusBadRequest {
		if strings.Contains(e.Msg, "re-entered") {
			return &ErrDirectory{"enter_again"}
		}
		return &ErrDirectory{"refused"}
	}
	return err
}

type SyncResult struct {
	Added   int `json:"added"`
	Updated int `json:"updated"`
	Removed int `json:"removed"`
	Failed  int `json:"failed"`
}

// SyncDirectory makes Keycloak read the whole directory.
func (c *Client) SyncDirectory(ctx context.Context, id string) (r SyncResult, err error) {
	_, err = c.patient().do(ctx, http.MethodPost, realm("/user-storage/"+url.PathEscape(id)+"/sync?action=triggerFullSync"), nil, &r)
	return r, err
}

// DirectoryUser is an account that Keycloak imported.
type DirectoryUser struct {
	ID, EntryID, Email, FirstName, LastName string
	Department, Title, Phone                string
	Groups                                  []string // full names (DN)
	Enabled                                 bool
}

func first(m map[string][]string, k string) string {
	if v := m[k]; len(v) > 0 {
		return strings.TrimSpace(v[0])
	}
	return ""
}

// DirectoryUsers lists the accounts of one directory. Keycloak looks each of them up in the directory
// while it lists them, and drops those that are gone.
func (c *Client) DirectoryUsers(ctx context.Context, id string) ([]DirectoryUser, error) {
	const size = 200
	out := []DirectoryUser{}
	// Accounts that Keycloak remembers are listed without a look at the directory, so someone who left would stay.
	if _, err := c.do(ctx, http.MethodPost, realm("/clear-user-cache"), nil, nil); err != nil {
		return nil, err
	}
	for from := 0; ; from += size {
		var page []struct {
			User
			Link string `json:"federationLink"`
		}
		q := url.Values{"briefRepresentation": {"false"}, "first": {fmt.Sprint(from)}, "max": {fmt.Sprint(size)}}
		if _, err := c.patient().do(ctx, http.MethodGet, realm("/users?"+q.Encode()), nil, &page); err != nil {
			return nil, err
		}
		for _, u := range page {
			if u.Link != id {
				continue
			}
			out = append(out, DirectoryUser{ID: u.ID, EntryID: first(u.Attributes, "LDAP_ID"), Email: strings.ToLower(strings.TrimSpace(u.Email)), FirstName: u.FirstName, LastName: u.LastName,
				Department: first(u.Attributes, "directory_department"), Title: first(u.Attributes, "directory_title"),
				Phone: first(u.Attributes, "directory_phone"), Groups: u.Attributes[directoryGroups], Enabled: u.Enabled})
		}
		if len(page) < size {
			return out, nil
		}
	}
}

// SetDirectoryUser switches an imported account on or off in Riwaq and sets its language. Keycloak allows nothing else:
// accounts of a directory are read-only, so nobody can give them a second password that the directory does not know.
// It refuses even this while the directory holds a newer name than Keycloak has read. The next synchronization ends that.
func (c *Client) SetDirectoryUser(ctx context.Context, id string, p Person) error {
	var u map[string]json.RawMessage
	path := realm("/users/" + url.PathEscape(id))
	if _, err := c.do(ctx, http.MethodGet, path, nil, &u); err != nil {
		return err
	}
	if p.Lang != "" {
		attrs := map[string][]string{}
		if raw, ok := u["attributes"]; ok {
			if err := json.Unmarshal(raw, &attrs); err != nil {
				return err
			}
		}
		attrs["locale"] = []string{p.Lang}
		u["attributes"], _ = json.Marshal(attrs)
	}
	u["enabled"], _ = json.Marshal(p.Enabled)
	_, err := c.do(ctx, http.MethodPut, path, u, nil)
	return err
}

func (c *Client) realmID(ctx context.Context) (string, error) {
	var r struct{ ID string }
	_, err := c.do(ctx, http.MethodGet, realm(""), nil, &r)
	return r.ID, err
}
