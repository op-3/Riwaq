// Package keycloak is the only place that talks to the Keycloak Admin API.
package keycloak

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
)

const Realm = "riwaq"

type Client struct {
	base string // private address including the relative path, such as http://keycloak:8080/sso
	http *http.Client
}

// StatusError keeps the status so callers can tell "missing" and "conflict" from an outage.
type StatusError struct {
	Status  int
	Op, Msg string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("keycloak: %s: %d %s", e.Op, e.Status, e.Msg)
}

func IsStatus(err error, status int) bool {
	var e *StatusError
	return errors.As(err, &e) && e.Status == status
}

func withTimeout() context.Context {
	return context.WithValue(context.Background(), oauth2.HTTPClient, &http.Client{Timeout: 15 * time.Second})
}

// New signs in as the service account that Provision creates. It can manage one realm only.
func New(base, clientID, secret string) *Client {
	cc := clientcredentials.Config{ClientID: clientID, ClientSecret: secret, TokenURL: base + "/realms/" + Realm + "/protocol/openid-connect/token"}
	h := cc.Client(withTimeout())
	h.Timeout = 20 * time.Second
	return &Client{base, h}
}

// Bootstrap signs in with the temporary administrator that exists only during installation.
func Bootstrap(ctx context.Context, base, clientID, secret string) (*Client, error) {
	cc := clientcredentials.Config{ClientID: clientID, ClientSecret: secret, TokenURL: base + "/realms/master/protocol/openid-connect/token"}
	if _, err := cc.Token(context.WithValue(ctx, oauth2.HTTPClient, &http.Client{Timeout: 15 * time.Second})); err != nil {
		return nil, fmt.Errorf("keycloak: bootstrap sign-in: %w", err)
	}
	h := cc.Client(withTimeout())
	h.Timeout = 60 * time.Second
	return &Client{base, h}, nil
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) (http.Header, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/admin/realms"+path, body)
	if err != nil {
		return nil, err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("keycloak: %s %s: %w", method, path, err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 500))
		p, _, _ := strings.Cut(path, "?")
		return nil, &StatusError{res.StatusCode, method + " " + p, string(msg)}
	}
	if out != nil {
		return res.Header, json.NewDecoder(res.Body).Decode(out)
	}
	_, _ = io.Copy(io.Discard, res.Body)
	return res.Header, nil
}

// patient returns a client for work that takes Keycloak minutes. The context still limits it.
func (c *Client) patient() *Client {
	h := *c.http
	h.Timeout = 0
	return &Client{c.base, &h}
}

func realm(path string) string { return "/" + Realm + path }

type User struct {
	ID              string              `json:"id,omitempty"`
	Username        string              `json:"username"`
	Email           string              `json:"email"`
	EmailVerified   bool                `json:"emailVerified"`
	FirstName       string              `json:"firstName"`
	LastName        string              `json:"lastName"`
	Enabled         bool                `json:"enabled"`
	Attributes      map[string][]string `json:"attributes"`
	RequiredActions []string            `json:"requiredActions,omitempty"`
}

// Person is the desired state that Admin owns.
type Person struct {
	RiwaqID, Email, FirstName, LastName, Lang string
	Enabled                                   bool
	// Kept in Keycloak only so that connected apps can be told. Not used for people from a directory.
	Department, Phone string
}

// Where Keycloak keeps a person's department and phone number: the fields that a directory fills for its own people.
const (
	personDepartment = "directory_department"
	personPhone      = "directory_phone"
)

func (c *Client) FindByRiwaqID(ctx context.Context, id string) (*User, error) {
	var found []User
	q := url.Values{"q": {"riwaq_id:" + id}, "exact": {"true"}, "max": {"2"}}
	if _, err := c.do(ctx, http.MethodGet, realm("/users?"+q.Encode()), nil, &found); err != nil {
		return nil, err
	}
	switch len(found) {
	case 0:
		return nil, nil
	case 1:
		return &found[0], nil
	}
	return nil, fmt.Errorf("keycloak: two accounts carry the Riwaq ID %s", id)
}

// SyncUser makes the account match. It is safe to repeat after any failure, because the account
// is found by its Riwaq ID and never by name or email.
// FindByEmail returns the account with exactly this address, or nil.
func (c *Client) FindByEmail(ctx context.Context, email string) (*User, error) {
	var found []User
	q := url.Values{"email": {email}, "exact": {"true"}, "max": {"2"}}
	if _, err := c.do(ctx, http.MethodGet, realm("/users?"+q.Encode()), nil, &found); err != nil || len(found) == 0 {
		return nil, err
	}
	return &found[0], nil
}

func (c *Client) SyncUser(ctx context.Context, p Person) (string, error) {
	cur, err := c.FindByRiwaqID(ctx, p.RiwaqID)
	if err != nil {
		return "", err
	}
	if cur == nil {
		cur = &User{}
	}
	if cur.Attributes == nil {
		cur.Attributes = map[string][]string{}
	}
	cur.Username, cur.Email, cur.EmailVerified = p.Email, p.Email, true
	cur.Enabled = p.Enabled
	if p.FirstName != "" || p.LastName != "" { // Otherwise keep what the person entered when accepting.
		cur.FirstName, cur.LastName = p.FirstName, p.LastName
	}
	cur.Attributes["riwaq_id"] = []string{p.RiwaqID}
	// For people from a directory Keycloak fills the same two fields from the directory.
	for name, value := range map[string]string{personDepartment: p.Department, personPhone: p.Phone} {
		if value == "" {
			delete(cur.Attributes, name)
		} else {
			cur.Attributes[name] = []string{value}
		}
	}
	if p.Lang != "" {
		cur.Attributes["locale"] = []string{p.Lang}
	}
	if cur.ID != "" {
		_, err := c.do(ctx, http.MethodPut, realm("/users/"+cur.ID), cur, nil)
		return cur.ID, err
	}
	h, err := c.do(ctx, http.MethodPost, realm("/users"), cur, nil)
	if err != nil {
		return "", err // 409 means the address belongs to an account that Riwaq did not create.
	}
	loc := h.Get("Location")
	return loc[strings.LastIndexByte(loc, '/')+1:], nil
}

func (c *Client) DeleteUser(ctx context.Context, id string) error {
	_, err := c.do(ctx, http.MethodDelete, realm("/users/"+url.PathEscape(id)), nil, nil)
	if IsStatus(err, http.StatusNotFound) {
		return nil
	}
	return err
}

// EndSessions signs the person out everywhere. Keycloak then calls every product's back channel.
func (c *Client) EndSessions(ctx context.Context, id string) error {
	_, err := c.do(ctx, http.MethodPost, realm("/users/"+url.PathEscape(id)+"/logout"), nil, nil)
	if IsStatus(err, http.StatusNotFound) { // An account that has gone has no sessions.
		return nil
	}
	return err
}

func (c *Client) SetPassword(ctx context.Context, id, password string) error {
	_, err := c.do(ctx, http.MethodPut, realm("/users/"+url.PathEscape(id)+"/reset-password"),
		map[string]any{"type": "password", "value": password, "temporary": false}, nil)
	return err
}

// SendInvitation emails a link with which the person chooses a password. Keycloak signs the link, checks
// its age and accepts it once, so no password passes through Riwaq.
func (c *Client) SendInvitation(ctx context.Context, id string, validFor time.Duration, askName bool) error {
	actions := []string{"UPDATE_PASSWORD"}
	if askName {
		actions = append(actions, "UPDATE_PROFILE")
	}
	q := url.Values{"lifespan": {fmt.Sprint(int(validFor.Seconds()))}}
	_, err := c.do(ctx, http.MethodPut, realm("/users/"+url.PathEscape(id)+"/execute-actions-email?"+q.Encode()), actions, nil)
	return err
}

// Event is something that a person did at Keycloak. The typed user name is left out on purpose:
// people sometimes type their password there.
type Event struct {
	ID        string `json:"id"`
	Time      int64  `json:"time"`
	Type      string `json:"type"`
	UserID    string `json:"userId"`
	ClientID  string `json:"clientId"`
	SessionID string `json:"sessionId"`
	IP        string `json:"ipAddress"`
	Error     string `json:"error"`
	// Details names the provider when the sign-in came through one. Other details are not kept.
	Details map[string]string `json:"details"`
}

// Events returns sign-ins, failed tries and changed second steps in every app since a moment, oldest first.
func (c *Client) Events(ctx context.Context, since time.Time) ([]Event, error) {
	const size = 500
	var out []Event
	for first := 0; ; first += size {
		var page []Event
		q := url.Values{"type": eventTypes, "direction": {"asc"}, "dateFrom": {fmt.Sprint(since.UnixMilli())}, "first": {fmt.Sprint(first)}, "max": {fmt.Sprint(size)}}
		if _, err := c.do(ctx, http.MethodGet, realm("/events?"+q.Encode()), nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page...)
		if len(page) < size {
			return out, nil
		}
	}
}

// NameOf returns the name that the person entered.
func (c *Client) NameOf(ctx context.Context, id string) (first, last string, err error) {
	var u User
	_, err = c.do(ctx, http.MethodGet, realm("/users/"+url.PathEscape(id)), nil, &u)
	return u.FirstName, u.LastName, err
}

// Mail is the mail server that Keycloak uses for invitations and forgotten passwords.
type Mail struct {
	Host, Security, Username, Password, FromAddress, FromName string
	Port                                                      int
}

func (c *Client) SetMail(ctx context.Context, m Mail) error {
	_, err := c.do(ctx, http.MethodPut, "/"+Realm, map[string]any{"smtpServer": map[string]string{
		"host": m.Host, "port": fmt.Sprint(m.Port), "from": m.FromAddress, "fromDisplayName": m.FromName,
		"ssl": fmt.Sprint(m.Security == "tls"), "starttls": fmt.Sprint(m.Security == "starttls"),
		"auth": fmt.Sprint(m.Username != ""), "user": m.Username, "password": m.Password,
	}}, nil)
	return err
}

// SetTexts replaces texts of the theme for one language, and gives others back to the theme. Realm localization
// takes precedence over a theme's message files, which is how Keycloak means wording to be customized.
// The values go through Java's MessageFormat: the caller escapes them.
func (c *Client) SetTexts(ctx context.Context, lang string, set map[string]string, unset []string) error {
	if len(set) > 0 {
		if _, err := c.do(ctx, http.MethodPost, realm("/localization/"+lang), set, nil); err != nil {
			return err
		}
	}
	for _, key := range unset {
		if _, err := c.do(ctx, http.MethodDelete, realm("/localization/"+lang+"/"+url.PathEscape(key)), nil, nil); err != nil && !IsStatus(err, http.StatusNotFound) {
			return err
		}
	}
	return nil
}

// Texts are the realm's own texts for one language: what was set over the themes.
func (c *Client) Texts(ctx context.Context, lang string) (map[string]string, error) {
	out := map[string]string{}
	_, err := c.do(ctx, http.MethodGet, realm("/localization/"+lang), nil, &out)
	return out, err
}

// Organization is what the sign-in pages and emails show.
type Organization struct {
	NameEn, NameAr, SupportEmail, DefaultLang string
}

// The texts go through Java's MessageFormat, where quotes and braces are special.
var messageFormat = strings.NewReplacer("'", "''", "{", "'{'", "}", "'}'")

func (c *Client) SetOrganization(ctx context.Context, o Organization) error {
	if _, err := c.do(ctx, http.MethodPut, realm(""), map[string]any{"defaultLocale": o.DefaultLang}, nil); err != nil {
		return err
	}
	for lang, name := range map[string]string{"en": o.NameEn, "ar": o.NameAr} {
		texts := map[string]string{"riwaqOrganization": messageFormat.Replace(name), "riwaqSupport": messageFormat.Replace(o.SupportEmail)}
		if _, err := c.do(ctx, http.MethodPost, realm("/localization/"+lang), texts, nil); err != nil {
			return err
		}
	}
	return nil
}

type Session struct {
	ID         string            `json:"id"`
	UserID     string            `json:"userId"`
	IPAddress  string            `json:"ipAddress"`
	Start      int64             `json:"start"`
	LastAccess int64             `json:"lastAccess"`
	Clients    map[string]string `json:"clients"`
}

func (c *Client) Sessions(ctx context.Context, userID string) (s []Session, err error) {
	_, err = c.do(ctx, http.MethodGet, realm("/users/"+url.PathEscape(userID)+"/sessions"), nil, &s)
	return s, err
}

// Version is the version the running Keycloak reports of itself (server information, which any administrator of
// the realm may read).
func (c *Client) Version(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/admin/serverinfo", nil)
	if err != nil {
		return "", err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("keycloak: server information: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", &StatusError{res.StatusCode, "GET /admin/serverinfo", ""}
	}
	var info struct {
		SystemInfo struct {
			Version string `json:"version"`
		} `json:"systemInfo"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&info); err != nil {
		return "", err
	}
	if info.SystemInfo.Version == "" {
		return "", errors.New("keycloak: no version in the server information")
	}
	return info.SystemInfo.Version, nil
}
