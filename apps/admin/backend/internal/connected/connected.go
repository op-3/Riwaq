// Package connected manages the other systems that let people sign in with their Riwaq account: OpenID Connect and
// OAuth 2.0 clients, and SAML 2.0 service providers.
//
// Keycloak does the signing in. It also decides who gets into which app, because that is the only place every sign-in
// passes: Riwaq gives each limited app a role, gives that role to one group, and keeps Keycloak's copy of the group up
// to date (see people.MirrorGroups). An app is told only what an administrator switched on.
package connected

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/keycloak"
	"riwaq/common/httpx"
)

type identity interface {
	PutApp(context.Context, keycloak.ConnectedApp) (string, error)
	DeleteApp(ctx context.Context, id, key string) error
	AppSecret(ctx context.Context, id string, replace bool) (string, error)
	SigningCertificate(context.Context) (string, error)
	EndAppSessions(ctx context.Context, id, user string) error
	AppRoleGroup(ctx context.Context, key, group string) error
	PutGroup(ctx context.Context, id, name string) (string, error)
	SetAppRules(context.Context, []keycloak.AppRule) error
}

// BuiltIn is one of Riwaq's own apps. They are listed with the connected apps and can't be changed there.
type BuiltIn struct {
	Name     string `json:"name"`
	ClientID string `json:"clientId"`
}

type Service struct {
	pool    *pgxpool.Pool
	q       *db.Queries
	kc      identity
	issuer  string // the public address of Riwaq's realm
	builtIn []BuiltIn
	nudge   func() // wakes the worker that copies group members to Keycloak
}

func New(pool *pgxpool.Pool, kc identity, issuer string, builtIn []BuiltIn, nudge func()) *Service {
	return &Service{pool, db.New(pool), kc, strings.TrimSuffix(issuer, "/"), builtIn, nudge}
}

// whole checks the permission: a connected app always concerns the whole organization.
func whole(a *authz.Actor, action authz.Action) error {
	r, err := a.Can("signin", action)
	if err == nil && !r.All {
		return httpx.ErrForbidden
	}
	return err
}

type Input struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"` // "oidc", "oauth" or "saml"
	Enabled bool   `json:"enabled"`

	// OpenID Connect and OAuth 2.0.
	Public       bool     `json:"public"` // an app in a browser or on a phone, which can't keep a secret
	RedirectURLs []string `json:"redirectUrls"`
	TokenMinutes int      `json:"tokenMinutes"` // 0 follows the sign-in policy
	KeepMinutes  int      `json:"keepMinutes"`  // 0 is as long as the person's session

	// SAML 2.0.
	EntityID    string `json:"entityId"`
	ReplyURL    string `json:"replyUrl"`
	NameID      string `json:"nameId"`      // "email" or "persistent"
	Certificate string `json:"certificate"` // the app's signing certificate; with one, its requests must be signed
	Encrypt     bool   `json:"encrypt"`
	EncryptWith string `json:"encryptWith"`

	SignOutURL string `json:"signOutUrl"`

	ShareProfile    bool `json:"shareProfile"`
	ShareDepartment bool `json:"shareDepartment"`
	ShareGroups     bool `json:"shareGroups"`
	SharePhone      bool `json:"sharePhone"`

	Who        string     `json:"who"` // "everyone", "group" or "no_one"
	GroupID    *uuid.UUID `json:"groupId"`
	SecondStep bool       `json:"secondStep"`
}

type Certificate struct {
	Subject     string    `json:"subject"`
	NotBefore   time.Time `json:"notBefore"`
	NotAfter    time.Time `json:"notAfter"`
	Fingerprint string    `json:"fingerprint"` // SHA-256
}

// Give is what the app's own administrator needs from Riwaq.
type Give struct {
	// OpenID Connect and OAuth 2.0.
	Issuer      string `json:"issuer,omitempty"`
	Discovery   string `json:"discovery,omitempty"`
	AuthURL     string `json:"authUrl,omitempty"`
	TokenURL    string `json:"tokenUrl,omitempty"`
	UserInfoURL string `json:"userInfoUrl,omitempty"`
	KeysURL     string `json:"keysUrl,omitempty"`
	// SAML 2.0.
	EntityID    string `json:"entityId,omitempty"`
	SignInURL   string `json:"signInUrl,omitempty"`
	MetadataURL string `json:"metadataUrl,omitempty"`
	Certificate string `json:"certificate,omitempty"` // PEM
	SignOutURL  string `json:"signOutUrl"`
	// Sent names the fields that reach the app with a sign-in, in the app's own vocabulary.
	Sent []string `json:"sent"`
}

type View struct {
	ID uuid.UUID `json:"id"`
	Input
	ClientID  string `json:"clientId"`
	Host      string `json:"host"`
	GroupName string `json:"groupName"`
	Status    string `json:"status"` // "active" or "off"
	BuiltIn   bool   `json:"builtIn"`
	// Secret is present once: right after the app was connected or its secret was replaced.
	Secret     string       `json:"secret,omitempty"`
	SecretAt   *time.Time   `json:"secretAt"`
	Signing    *Certificate `json:"signing"`
	Encryption *Certificate `json:"encryption"`
	Give       Give         `json:"give"`
	UpdatedAt  time.Time    `json:"updatedAt"`
}

// certificate accepts PEM or bare base64 and returns the form that Keycloak keeps.
func certificate(in string) (string, *x509.Certificate, error) {
	in = strings.TrimSpace(in)
	var der []byte
	if block, _ := pem.Decode([]byte(in)); block != nil {
		der = block.Bytes
	} else {
		var err error
		if der, err = base64.StdEncoding.DecodeString(strings.Join(strings.Fields(in), "")); err != nil {
			return "", nil, err
		}
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		return "", nil, err
	}
	return base64.StdEncoding.EncodeToString(der), c, nil
}

func describe(in string) *Certificate {
	_, c, err := certificate(in)
	if in == "" || err != nil {
		return nil
	}
	sum := sha256.Sum256(c.Raw)
	return &Certificate{Subject: c.Subject.String(), NotBefore: c.NotBefore, NotAfter: c.NotAfter, Fingerprint: hex.EncodeToString(sum[:])}
}

func host(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return u.Host
}

func (s *Service) input(r db.ConnectedApp) Input {
	in := Input{Name: r.Name, Kind: r.Kind, Enabled: r.Enabled, Public: r.Public, RedirectURLs: r.RedirectUrls, TokenMinutes: int(r.TokenMinutes), KeepMinutes: int(r.KeepMinutes),
		ReplyURL: r.ReplyUrl, NameID: r.NameID, Certificate: r.Certificate, Encrypt: r.Encrypt, EncryptWith: r.EncryptWith, SignOutURL: r.SignOutUrl,
		ShareProfile: r.ShareProfile, ShareDepartment: r.ShareDepartment, ShareGroups: r.ShareGroups, SharePhone: r.SharePhone, Who: r.Who, GroupID: r.GroupID, SecondStep: r.SecondStep}
	if r.Kind == "saml" {
		in.EntityID = r.ClientID
	}
	if in.RedirectURLs == nil {
		in.RedirectURLs = []string{}
	}
	return in
}

func (s *Service) view(r db.ConnectedApp, group string) View {
	v := View{ID: r.ID, Input: s.input(r), ClientID: r.ClientID, GroupName: group, Status: "off", SecretAt: r.SecretAt, Signing: describe(r.Certificate), Encryption: describe(r.EncryptWith), UpdatedAt: r.UpdatedAt}
	if r.Enabled {
		v.Status = "active"
	}
	v.Give.Sent = []string{}
	if r.Kind == "saml" {
		v.Host = host(r.ReplyUrl)
		v.Give.EntityID, v.Give.SignInURL, v.Give.SignOutURL, v.Give.MetadataURL = s.issuer, s.issuer+"/protocol/saml", s.issuer+"/protocol/saml", s.issuer+"/protocol/saml/descriptor"
		if r.ShareProfile {
			v.Give.Sent = append(v.Give.Sent, "email", "firstName", "lastName")
		}
		for name, on := range map[string]bool{"department": r.ShareDepartment, "phone": r.SharePhone, "groups": r.ShareGroups} {
			if on {
				v.Give.Sent = append(v.Give.Sent, name)
			}
		}
	} else {
		if len(r.RedirectUrls) > 0 {
			v.Host = host(r.RedirectUrls[0])
		}
		at := s.issuer + "/protocol/openid-connect"
		v.Give.Issuer, v.Give.Discovery = s.issuer, s.issuer+"/.well-known/openid-configuration"
		v.Give.AuthURL, v.Give.TokenURL, v.Give.UserInfoURL, v.Give.KeysURL, v.Give.SignOutURL = at+"/auth", at+"/token", at+"/userinfo", at+"/certs", at+"/logout"
		v.Give.Sent = append(v.Give.Sent, "sub")
		if r.ShareProfile {
			v.Give.Sent = append(v.Give.Sent, "email", "name", "given_name", "family_name", "preferred_username")
		}
		for name, on := range map[string]bool{"department": r.ShareDepartment, "phone_number": r.SharePhone, "groups": r.ShareGroups} {
			if on {
				v.Give.Sent = append(v.Give.Sent, name)
			}
		}
	}
	slices.Sort(v.Give.Sent[min(len(v.Give.Sent), 1):])
	return v
}

// address checks a web address. Plain HTTP is accepted only where Riwaq itself runs without TLS, which is a
// development computer: codes and answers must not cross a network in the clear.
func (s *Service) address(v string, required bool) string {
	if v == "" {
		if required {
			return "required"
		}
		return ""
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" || len(v) > 1000 || strings.Contains(v, "*") {
		return "unknown_url"
	}
	if u.Scheme != "https" && (u.Scheme != "http" || strings.HasPrefix(s.issuer, "https://")) {
		return "needs_https"
	}
	return ""
}

var (
	tokenMinutes = []int{0, 5, 15, 30, 60}
	keepMinutes  = []int{0, 60, 480, 1440}
)

func (s *Service) problems(ctx context.Context, q *db.Queries, in *Input, old *db.ConnectedApp) (map[string]string, error) {
	bad := map[string]string{}
	for _, v := range []*string{&in.Name, &in.EntityID, &in.ReplyURL, &in.SignOutURL} {
		*v = strings.TrimSpace(*v)
	}
	if in.Name == "" {
		bad["name"] = "required"
	} else if len([]rune(in.Name)) > 80 {
		bad["name"] = "too_long"
	}
	switch {
	case in.Kind != "oidc" && in.Kind != "oauth" && in.Kind != "saml":
		bad["kind"] = "unknown"
	case old != nil && (old.Kind == "saml") != (in.Kind == "saml"):
		bad["kind"] = "fixed" // The app would be a different client with a different name for itself.
	}
	if e := s.address(in.SignOutURL, false); e != "" {
		bad["signOutUrl"] = e
	}
	if in.Kind == "saml" {
		in.Public, in.RedirectURLs, in.TokenMinutes, in.KeepMinutes = false, []string{}, 0, 0
		if in.EntityID == "" {
			bad["entityId"] = "required"
		} else if len(in.EntityID) > 500 {
			bad["entityId"] = "too_long"
		}
		if e := s.address(in.ReplyURL, true); e != "" {
			bad["replyUrl"] = e
		}
		if in.NameID != "email" && in.NameID != "persistent" {
			bad["nameId"] = "unknown"
		} else if in.NameID == "email" && !in.ShareProfile {
			bad["nameId"] = "needs_profile" // The address is the name: it can't be sent and withheld at once.
		}
		for field, v := range map[string]*string{"certificate": &in.Certificate, "encryptWith": &in.EncryptWith} {
			if *v = strings.TrimSpace(*v); *v == "" {
				continue
			}
			kept, c, err := certificate(*v)
			if err != nil {
				bad[field] = "unknown_certificate"
			} else if time.Now().After(c.NotAfter) {
				bad[field] = "expired_certificate"
			}
			*v = kept
		}
		if !in.Encrypt {
			in.EncryptWith = ""
		} else if in.EncryptWith == "" {
			bad["encryptWith"] = "required"
		}
	} else {
		in.EntityID, in.ReplyURL, in.NameID, in.Certificate, in.Encrypt, in.EncryptWith = "", "", "email", "", false, ""
		urls := []string{}
		for _, u := range in.RedirectURLs {
			if u = strings.TrimSpace(u); u != "" && !slices.Contains(urls, u) {
				urls = append(urls, u)
			}
		}
		in.RedirectURLs = urls
		switch {
		case len(urls) == 0:
			bad["redirectUrls"] = "required"
		case len(urls) > 10:
			bad["redirectUrls"] = "too_many"
		}
		for _, u := range urls {
			if e := s.address(u, true); e != "" {
				bad["redirectUrls"] = e
			}
		}
		if !slices.Contains(tokenMinutes, in.TokenMinutes) {
			bad["tokenMinutes"] = "unknown"
		}
		if !slices.Contains(keepMinutes, in.KeepMinutes) {
			bad["keepMinutes"] = "unknown"
		}
	}
	switch in.Who {
	case "everyone", "no_one":
		in.GroupID = nil
	case "group":
		if in.GroupID == nil {
			bad["groupId"] = "required"
			break
		}
		g, err := q.GetGroup(ctx, *in.GroupID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && g.Kind == "everyone") {
			bad["groupId"] = "unknown"
		} else if err != nil {
			return nil, err
		}
	default:
		bad["who"] = "unknown"
	}
	return bad, nil
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

func random(bytes int) (string, error) {
	b := make([]byte, bytes)
	_, err := rand.Read(b)
	return hex.EncodeToString(b), err
}

// clientID is readable where the name allows it, and always unique.
func clientID(name, key string) string {
	slug := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(slug) > 24 {
		slug = strings.Trim(slug[:24], "-")
	}
	if slug == "" {
		slug = "app"
	}
	return "riwaq-" + slug + "-" + key[:4]
}

func (in Input) client(r db.ConnectedApp) keycloak.ConnectedApp {
	id := ""
	if r.KeycloakID != nil {
		id = *r.KeycloakID
	}
	return keycloak.ConnectedApp{ID: id, Key: r.Key, Name: in.Name, Kind: in.Kind, ClientID: r.ClientID, Enabled: in.Enabled, Public: in.Public, RedirectURLs: in.RedirectURLs,
		TokenMinutes: in.TokenMinutes, KeepMinutes: in.KeepMinutes, ReplyURL: in.ReplyURL, NameID: in.NameID, Certificate: in.Certificate, Encrypt: in.Encrypt, EncryptWith: in.EncryptWith,
		SignOutURL: in.SignOutURL, ShareProfile: in.ShareProfile, ShareDepartment: in.ShareDepartment, ShareGroups: in.ShareGroups, SharePhone: in.SharePhone}
}

func refusal(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch pe.ConstraintName {
		case "connected_apps_name":
			return httpx.Invalid(map[string]string{"name": "taken"})
		case "connected_apps_client_id_key":
			return httpx.Invalid(map[string]string{"entityId": "taken"})
		}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.ErrNotFound
	}
	if keycloak.IsStatus(err, http.StatusConflict) { // Keycloak already has a client with that name for itself.
		return httpx.Invalid(map[string]string{"entityId": "taken"})
	}
	return err
}

func (s *Service) record(ctx context.Context, q *db.Queries, a *authz.Actor, action string, id uuid.UUID, name string, before, after any) error {
	return audit.Write(ctx, q, a, audit.Event{Action: action, Type: "app", ResourceID: id.String(), Resource: name, Before: before, After: after})
}

func (s *Service) List(ctx context.Context, a *authz.Actor) ([]View, error) {
	if err := whole(a, authz.View); err != nil {
		return nil, err
	}
	rows, err := s.q.ListApps(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]View, 0, len(rows)+len(s.builtIn))
	for _, b := range s.builtIn {
		out = append(out, View{Input: Input{Name: b.Name, Kind: "oidc", Enabled: true, Who: "everyone", RedirectURLs: []string{}}, ClientID: b.ClientID, Status: "active", BuiltIn: true, Give: Give{Sent: []string{}}})
	}
	for _, r := range rows {
		out = append(out, s.view(r.ConnectedApp, r.GroupName))
	}
	return out, nil
}

func (s *Service) Get(ctx context.Context, a *authz.Actor, id uuid.UUID) (View, error) {
	if err := whole(a, authz.View); err != nil {
		return View{}, err
	}
	r, err := s.q.GetApp(ctx, id)
	if err != nil {
		return View{}, refusal(err)
	}
	v := s.view(r.ConnectedApp, r.GroupName)
	if r.ConnectedApp.Kind == "saml" {
		der, err := s.kc.SigningCertificate(ctx)
		if err != nil {
			return View{}, err
		}
		v.Give.Certificate = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: mustDecode(der)}))
	}
	return v, nil
}

func mustDecode(b64 string) []byte {
	der, _ := base64.StdEncoding.DecodeString(b64)
	return der
}

// rules is every app's rule, with one app replaced or left out.
func rules(all []db.ListAppRulesRow, key string, now *Input) []keycloak.AppRule {
	out := []keycloak.AppRule{}
	for _, r := range all {
		if r.Key != key {
			out = append(out, keycloak.AppRule{Key: r.Key, Restricted: r.Who != "everyone", SecondStep: r.SecondStep})
		}
	}
	if now != nil {
		out = append(out, keycloak.AppRule{Key: key, Restricted: now.Who != "everyone", SecondStep: now.SecondStep})
	}
	return out
}

// access gives the app's role to the chosen group, which Keycloak gets a copy of if it has none yet. Its members
// follow within seconds; until then they are refused, never let in.
func (s *Service) access(ctx context.Context, q *db.Queries, key string, in Input) error {
	group := ""
	if in.Who == "group" {
		var err error
		if group, err = q.MirroredGroup(ctx, *in.GroupID); errors.Is(err, pgx.ErrNoRows) {
			g, err := q.GetGroup(ctx, *in.GroupID)
			if err != nil {
				return err
			}
			if group, err = s.kc.PutGroup(ctx, "", g.Name); err != nil {
				return err
			}
			if err := q.PutMirroredGroup(ctx, db.PutMirroredGroupParams{GroupID: g.ID, KeycloakID: group, Name: g.Name}); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
	}
	return s.kc.AppRoleGroup(ctx, key, group)
}

func (s *Service) Create(ctx context.Context, a *authz.Actor, in Input) (View, error) {
	if err := whole(a, authz.Change); err != nil {
		return View{}, err
	}
	key, err := random(6)
	if err != nil {
		return View{}, err
	}
	var row db.ConnectedApp
	var made string // Keycloak's ID, once the client exists
	var before []db.ListAppRulesRow
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := q.LockAppRules(ctx); err != nil {
			return err
		}
		bad, err := s.problems(ctx, q, &in, nil)
		if err != nil {
			return err
		} else if len(bad) > 0 {
			return httpx.Invalid(bad)
		}
		name := in.EntityID
		if in.Kind != "saml" {
			name = clientID(in.Name, key)
		}
		var secretAt *time.Time
		if in.Kind != "saml" && !in.Public {
			now := time.Now()
			secretAt = &now
		}
		if row, err = q.InsertApp(ctx, db.InsertAppParams{Key: key, Name: in.Name, Kind: in.Kind, ClientID: name, Enabled: in.Enabled, Public: in.Public, RedirectUrls: in.RedirectURLs,
			TokenMinutes: int32(in.TokenMinutes), KeepMinutes: int32(in.KeepMinutes), ReplyUrl: in.ReplyURL, NameID: in.NameID, Certificate: in.Certificate, Encrypt: in.Encrypt,
			EncryptWith: in.EncryptWith, SignOutUrl: in.SignOutURL, ShareProfile: in.ShareProfile, ShareDepartment: in.ShareDepartment, ShareGroups: in.ShareGroups, SharePhone: in.SharePhone,
			Who: in.Who, GroupID: in.GroupID, SecondStep: in.SecondStep, SecretAt: secretAt, UpdatedBy: &a.ID}); err != nil {
			return err
		}
		if before, err = q.ListAppRules(ctx); err != nil {
			return err
		}
		// The rules come first: an app must never exist in Keycloak without them.
		if made, err = s.kc.PutApp(ctx, in.client(row)); err != nil {
			return err
		}
		if err := s.access(ctx, q, key, in); err != nil {
			return err
		}
		if err := s.kc.SetAppRules(ctx, rules(before, key, &in)); err != nil {
			return err
		}
		if err := q.SetAppKeycloakID(ctx, db.SetAppKeycloakIDParams{ID: row.ID, KeycloakID: &made}); err != nil {
			return err
		}
		return s.record(ctx, q, a, "app.create", row.ID, in.Name, nil, in)
	})
	if err != nil {
		if made != "" || before != nil { // Take back what reached Keycloak.
			undo := context.WithoutCancel(ctx)
			err = errors.Join(err, s.kc.SetAppRules(undo, rules(before, key, nil)), s.kc.DeleteApp(undo, made, key))
		}
		return View{}, refusal(err)
	}
	s.nudge()
	v, err := s.Get(ctx, a, row.ID)
	if err != nil || in.Kind == "saml" || in.Public {
		return v, err
	}
	v.Secret, err = s.kc.AppSecret(ctx, made, false)
	return v, err
}

func (s *Service) Update(ctx context.Context, a *authz.Actor, id uuid.UUID, in Input) (View, error) {
	if err := whole(a, authz.Change); err != nil {
		return View{}, err
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := q.LockAppRules(ctx); err != nil {
			return err
		}
		old, err := q.LockApp(ctx, id)
		if err != nil {
			return err
		}
		bad, err := s.problems(ctx, q, &in, &old)
		if err != nil {
			return err
		} else if len(bad) > 0 {
			return httpx.Invalid(bad)
		}
		next := old
		if in.Kind == "saml" {
			next.ClientID = in.EntityID
		}
		secretAt := old.SecretAt
		if in.Public || in.Kind == "saml" {
			secretAt = nil
		} else if secretAt == nil { // It keeps a secret from now on, and Keycloak has just made one.
			now := time.Now()
			secretAt = &now
		}
		row, err := q.UpdateApp(ctx, db.UpdateAppParams{ID: id, Name: in.Name, Kind: in.Kind, ClientID: next.ClientID, Enabled: in.Enabled, Public: in.Public, RedirectUrls: in.RedirectURLs,
			TokenMinutes: int32(in.TokenMinutes), KeepMinutes: int32(in.KeepMinutes), ReplyUrl: in.ReplyURL, NameID: in.NameID, Certificate: in.Certificate, Encrypt: in.Encrypt,
			EncryptWith: in.EncryptWith, SignOutUrl: in.SignOutURL, ShareProfile: in.ShareProfile, ShareDepartment: in.ShareDepartment, ShareGroups: in.ShareGroups, SharePhone: in.SharePhone,
			Who: in.Who, GroupID: in.GroupID, SecondStep: in.SecondStep, SecretAt: secretAt, UpdatedBy: &a.ID})
		if err != nil {
			return err
		}
		all, err := q.ListAppRules(ctx)
		if err != nil {
			return err
		}
		// Rules before the client, so that a tighter rule holds before anything else changes.
		if err := s.kc.SetAppRules(ctx, rules(all, old.Key, &in)); err != nil {
			return err
		}
		if err := s.access(ctx, q, old.Key, in); err != nil {
			return err
		}
		if _, err := s.kc.PutApp(ctx, in.client(next)); err != nil {
			return err
		}
		// Whoever is in the app now got in under the old rule.
		same := func(x, y *uuid.UUID) bool { return (x == nil) == (y == nil) && (x == nil || *x == *y) }
		narrowed := (old.Who != in.Who && in.Who != "everyone") || (in.Who == "group" && !same(old.GroupID, in.GroupID)) || (in.SecondStep && !old.SecondStep) || (old.Enabled && !in.Enabled)
		if old.KeycloakID != nil && narrowed {
			if err := s.kc.EndAppSessions(ctx, *old.KeycloakID, ""); err != nil {
				return err
			}
		}
		return s.record(ctx, q, a, "app.update", id, row.Name, s.input(old), in)
	})
	if err != nil {
		return View{}, refusal(err)
	}
	s.nudge()
	return s.Get(ctx, a, id)
}

// ReplaceSecret makes a new secret and shows it once. The old one stops working at once.
func (s *Service) ReplaceSecret(ctx context.Context, a *authz.Actor, id uuid.UUID) (View, error) {
	if err := whole(a, authz.Change); err != nil {
		return View{}, err
	}
	var secret string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		old, err := q.LockApp(ctx, id)
		if err != nil {
			return err
		}
		if old.Kind == "saml" || old.Public || old.KeycloakID == nil {
			return httpx.E(http.StatusConflict, "no_secret", "This app has no secret.")
		}
		if err := q.AppSecretReplaced(ctx, db.AppSecretReplacedParams{ID: id, UpdatedBy: &a.ID}); err != nil {
			return err
		}
		if err := s.record(ctx, q, a, "app.secret", id, old.Name, nil, nil); err != nil {
			return err
		}
		secret, err = s.kc.AppSecret(ctx, *old.KeycloakID, true)
		return err
	})
	if err != nil {
		return View{}, refusal(err)
	}
	v, err := s.Get(ctx, a, id)
	v.Secret = secret
	return v, err
}

func (s *Service) Delete(ctx context.Context, a *authz.Actor, id uuid.UUID) error {
	if err := whole(a, authz.Change); err != nil {
		return err
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := q.LockAppRules(ctx); err != nil {
			return err
		}
		old, err := q.LockApp(ctx, id)
		if err != nil {
			return err
		}
		if err := q.DeleteApp(ctx, id); err != nil {
			return err
		}
		if err := s.record(ctx, q, a, "app.delete", id, old.Name, s.input(old), nil); err != nil {
			return err
		}
		all, err := q.ListAppRules(ctx)
		if err != nil {
			return err
		}
		kc := ""
		if old.KeycloakID != nil {
			kc = *old.KeycloakID
			if err := s.kc.EndAppSessions(ctx, kc, ""); err != nil {
				return err
			}
		}
		// The client goes first: without it nobody can sign in to the app, whatever the rules say.
		if err := s.kc.DeleteApp(ctx, kc, old.Key); err != nil {
			return err
		}
		return s.kc.SetAppRules(ctx, rules(all, old.Key, nil))
	})
	if err == nil {
		s.nudge()
	}
	return refusal(err)
}

// Metadata is what a SAML app says about itself.
type Metadata struct {
	EntityID    string `json:"entityId"`
	ReplyURL    string `json:"replyUrl"`
	SignOutURL  string `json:"signOutUrl"`
	NameID      string `json:"nameId"`
	Certificate string `json:"certificate"`
	EncryptWith string `json:"encryptWith"`
}

const (
	bindingPost = "urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST"
	maxMetadata = 1 << 20
)

var ErrMetadata = httpx.E(http.StatusConflict, "metadata_unreadable", "The file is not the metadata of a SAML app.")

// ReadMetadata reads the file that a SAML app's administrator exports, so that nobody has to copy addresses and
// certificates by hand. Nothing is stored and nothing is fetched: the file is uploaded.
func (s *Service) ReadMetadata(ctx context.Context, a *authz.Actor, file string) (Metadata, error) {
	if err := whole(a, authz.Change); err != nil {
		return Metadata{}, err
	}
	if len(file) > maxMetadata {
		return Metadata{}, ErrMetadata
	}
	type endpoint struct {
		Binding  string `xml:"Binding,attr"`
		Location string `xml:"Location,attr"`
		Default  bool   `xml:"isDefault,attr"`
	}
	var doc struct {
		XMLName  xml.Name
		EntityID string `xml:"entityID,attr"`
		SP       *struct {
			Keys []struct {
				Use  string `xml:"use,attr"`
				Cert string `xml:"KeyInfo>X509Data>X509Certificate"`
			} `xml:"KeyDescriptor"`
			NameIDs []string   `xml:"NameIDFormat"`
			Replies []endpoint `xml:"AssertionConsumerService"`
			SignOut []endpoint `xml:"SingleLogoutService"`
		} `xml:"SPSSODescriptor"`
	}
	if err := xml.Unmarshal([]byte(file), &doc); err != nil || doc.XMLName.Local != "EntityDescriptor" || doc.SP == nil || doc.EntityID == "" {
		return Metadata{}, ErrMetadata
	}
	m := Metadata{EntityID: strings.TrimSpace(doc.EntityID), NameID: "email"}
	pick := func(all []endpoint) (out string) {
		for _, e := range all {
			if e.Binding == bindingPost && (out == "" || e.Default) {
				out = strings.TrimSpace(e.Location)
			}
		}
		return out
	}
	m.ReplyURL, m.SignOutURL = pick(doc.SP.Replies), pick(doc.SP.SignOut)
	if m.ReplyURL == "" { // Riwaq answers by POST only.
		return Metadata{}, ErrMetadata
	}
	for _, f := range doc.SP.NameIDs {
		if strings.HasSuffix(strings.TrimSpace(f), ":persistent") {
			m.NameID = "persistent"
		}
		if strings.HasSuffix(strings.TrimSpace(f), ":emailAddress") {
			m.NameID = "email"
			break
		}
	}
	for _, k := range doc.SP.Keys {
		kept, _, err := certificate(k.Cert)
		if err != nil {
			continue
		}
		if k.Use != "encryption" && m.Certificate == "" {
			m.Certificate = kept
		}
		if k.Use != "signing" && m.EncryptWith == "" {
			m.EncryptWith = kept
		}
	}
	return m, nil
}
