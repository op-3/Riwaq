// Package providers connects other organizations' sign-in services: OpenID Connect and SAML 2.0.
//
// A provider never creates people and never decides who someone is in Riwaq. A person signs in there, proves once who
// they are in Riwaq with their own password and second step, and from then on the provider's sign-in is enough.
package providers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"net/http"
	"net/url"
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
	ReadProvider(ctx context.Context, kind, from string, file []byte) (keycloak.Provider, error)
	CreateProvider(context.Context, keycloak.Provider) error
	UpdateProvider(context.Context, keycloak.Provider) error
	DeleteProvider(ctx context.Context, alias string) error
	GetProvider(ctx context.Context, alias string) (*keycloak.Provider, error)
	Linked(ctx context.Context, alias string) ([]string, error)
	EndSessions(ctx context.Context, id string) error
}

type Service struct {
	pool   *pgxpool.Pool
	q      *db.Queries
	kc     identity
	issuer string // the public address of Riwaq's realm, which providers send people back to
}

func New(pool *pgxpool.Pool, kc identity, issuer string) *Service {
	return &Service{pool, db.New(pool), kc, strings.TrimSuffix(issuer, "/")}
}

// whole checks the permission: a provider always concerns the whole organization.
func whole(a *authz.Actor, action authz.Action) error {
	r, err := a.Can("signin", action)
	if err == nil && !r.All {
		return httpx.ErrForbidden
	}
	return err
}

type Input struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Enabled    bool   `json:"enabled"`
	SecondStep bool   `json:"secondStep"`
	Main       bool   `json:"main"` // offered first on the sign-in page; one provider at most

	Issuer      string  `json:"issuer"`
	AuthURL     string  `json:"authUrl"`
	TokenURL    string  `json:"tokenUrl"`
	UserInfoURL string  `json:"userInfoUrl"`
	KeysURL     string  `json:"keysUrl"`
	SignOutURL  string  `json:"signOutUrl"`
	ClientID    string  `json:"clientId"`
	Secret      *string `json:"secret,omitempty"` // null keeps the stored one

	EntityID     string   `json:"entityId"`
	SignInURL    string   `json:"signInUrl"`
	Certificates []string `json:"certificates"` // PEM or bare base64
	// NameID is "email" when the provider names people by address, or "persistent" when it uses an ID of its own
	// and sends the address in the attribute EmailAttribute.
	NameID         string `json:"nameId"`
	EmailAttribute string `json:"emailAttribute"`
}

// Certificate describes a signing certificate of a SAML provider.
type Certificate struct {
	Subject     string    `json:"subject"`
	NotBefore   time.Time `json:"notBefore"`
	NotAfter    time.Time `json:"notAfter"`
	Fingerprint string    `json:"fingerprint"` // SHA-256
}

// Give is what the administrator of the provider needs from Riwaq.
type Give struct {
	RedirectURL string `json:"redirectUrl,omitempty"` // OpenID Connect
	EntityID    string `json:"entityId,omitempty"`    // SAML: who Riwaq is
	ReplyURL    string `json:"replyUrl,omitempty"`    // SAML: assertion consumer service
	MetadataURL string `json:"metadataUrl,omitempty"`
}

type View struct {
	ID uuid.UUID `json:"id"`
	Input
	Host   string `json:"host"`
	Status string `json:"status"` // off, unused, working or failing
	// People who have linked their account. Nil when Keycloak could not be asked.
	People      *int          `json:"people"`
	LastOkAt    *time.Time    `json:"lastOkAt"`
	LastErrorAt *time.Time    `json:"lastErrorAt"`
	LastError   string        `json:"lastError"`
	Signing     []Certificate `json:"signing"`
	Give        Give          `json:"give"`
}

func status(p db.IdentityProvider) string {
	switch {
	case !p.Enabled:
		return "off"
	case p.LastErrorAt != nil && p.LastErrorAt.After(p.UpdatedAt) && (p.LastOkAt == nil || p.LastErrorAt.After(*p.LastOkAt)):
		return "failing"
	case p.LastOkAt != nil:
		return "working"
	}
	return "unused"
}

func (s *Service) give(p db.IdentityProvider) Give {
	endpoint := s.issuer + "/broker/" + url.PathEscape(p.Alias) + "/endpoint"
	if p.Kind == "saml" {
		return Give{EntityID: s.issuer, ReplyURL: endpoint, MetadataURL: endpoint + "/descriptor"}
	}
	return Give{RedirectURL: endpoint}
}

func (s *Service) view(p db.IdentityProvider, k *keycloak.Provider, people *int) View {
	v := View{ID: p.ID, Host: p.Host, Status: status(p), People: people, LastOkAt: p.LastOkAt, LastErrorAt: p.LastErrorAt, LastError: p.LastError, Give: s.give(p),
		Signing: []Certificate{}, Input: Input{Name: p.Name, Kind: p.Kind, Enabled: p.Enabled, SecondStep: p.SecondStep, Main: p.Main, Certificates: []string{}}}
	if v.Status != "failing" {
		v.LastError = ""
	}
	if k != nil {
		v.Issuer, v.AuthURL, v.TokenURL, v.UserInfoURL, v.KeysURL, v.SignOutURL, v.ClientID = k.Issuer, k.AuthURL, k.TokenURL, k.UserInfoURL, k.KeysURL, k.SignOutURL, k.ClientID
		v.EntityID, v.SignInURL, v.NameID, v.EmailAttribute = k.EntityID, k.SignInURL, k.NameID, k.EmailAttribute
		v.Certificates = append(v.Certificates, k.Certificates...)
		for _, c := range k.Certificates {
			if d, err := describe(c); err == nil {
				v.Signing = append(v.Signing, d)
			}
		}
	}
	return v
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

func describe(in string) (Certificate, error) {
	_, c, err := certificate(in)
	if err != nil {
		return Certificate{}, err
	}
	sum := sha256.Sum256(c.Raw)
	return Certificate{Subject: c.Subject.String(), NotBefore: c.NotBefore, NotAfter: c.NotAfter, Fingerprint: hex.EncodeToString(sum[:])}, nil
}

// address checks a web address. Plain HTTP is accepted only where Riwaq itself runs without TLS, which is a
// development computer: a secret or a sign-in answer must not cross a network in the clear.
func (s *Service) address(v string, required bool) string {
	if v == "" {
		if required {
			return "required"
		}
		return ""
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" || len(v) > 1000 {
		return "unknown_url"
	}
	if u.Scheme != "https" && (u.Scheme != "http" || strings.HasPrefix(s.issuer, "https://")) {
		return "needs_https"
	}
	return ""
}

func (s *Service) problems(in *Input, create bool) map[string]string {
	bad := map[string]string{}
	text := map[string]*string{"name": &in.Name, "issuer": &in.Issuer, "authUrl": &in.AuthURL, "tokenUrl": &in.TokenURL, "userInfoUrl": &in.UserInfoURL, "keysUrl": &in.KeysURL,
		"signOutUrl": &in.SignOutURL, "clientId": &in.ClientID, "entityId": &in.EntityID, "signInUrl": &in.SignInURL, "emailAttribute": &in.EmailAttribute}
	for _, v := range text {
		*v = strings.TrimSpace(*v)
	}
	if in.Main && !in.Enabled {
		bad["main"] = "needs_enabled"
	}
	if in.Name == "" {
		bad["name"] = "required"
	} else if len([]rune(in.Name)) > 100 {
		bad["name"] = "too_long"
	}
	check := func(field string, required bool) {
		if why := s.address(*text[field], required); why != "" {
			bad[field] = why
		}
	}
	switch in.Kind {
	case "oidc":
		in.EntityID, in.SignInURL, in.Certificates, in.NameID, in.EmailAttribute = "", "", nil, "", ""
		check("authUrl", true)
		check("tokenUrl", true)
		check("keysUrl", true) // Without the provider's keys a signature can't be checked.
		check("userInfoUrl", false)
		check("signOutUrl", false)
		if in.Issuer == "" {
			bad["issuer"] = "required"
		} else if len(in.Issuer) > 1000 {
			bad["issuer"] = "too_long"
		}
		if in.ClientID == "" {
			bad["clientId"] = "required"
		} else if len(in.ClientID) > 255 {
			bad["clientId"] = "too_long"
		}
		if in.Secret != nil && (*in.Secret == "" || len(*in.Secret) > 1000) || in.Secret == nil && create {
			bad["secret"] = "required"
		}
	case "saml":
		in.Issuer, in.AuthURL, in.TokenURL, in.UserInfoURL, in.KeysURL, in.ClientID, in.Secret = "", "", "", "", "", "", nil
		check("signInUrl", true)
		check("signOutUrl", false)
		if in.EntityID == "" {
			bad["entityId"] = "required"
		} else if len(in.EntityID) > 1000 {
			bad["entityId"] = "too_long"
		}
		// Without an address in the answer there is nobody to offer, and every sign-in would fail.
		switch {
		case in.NameID != "email" && in.NameID != "persistent":
			bad["nameId"] = "unknown"
		case in.NameID == "persistent" && in.EmailAttribute == "":
			bad["emailAttribute"] = "required"
		case len(in.EmailAttribute) > 255:
			bad["emailAttribute"] = "too_long"
		}
		if len(in.Certificates) == 0 {
			bad["certificates"] = "required"
		} else if len(in.Certificates) > 5 {
			bad["certificates"] = "too_many"
		}
		for i, c := range in.Certificates {
			clean, parsed, err := certificate(c)
			if err != nil {
				bad["certificates"] = "unknown_certificate"
				break
			}
			if time.Now().After(parsed.NotAfter) {
				bad["certificates"] = "expired_certificate"
			}
			in.Certificates[i] = clean
		}
	default:
		bad["kind"] = "unknown"
	}
	return bad
}

func (in Input) provider(alias string) keycloak.Provider {
	p := keycloak.Provider{Alias: alias, Name: in.Name, Kind: in.Kind, Enabled: in.Enabled, SecondStep: in.SecondStep, Main: in.Main, Issuer: in.Issuer, AuthURL: in.AuthURL, TokenURL: in.TokenURL,
		UserInfoURL: in.UserInfoURL, KeysURL: in.KeysURL, SignOutURL: in.SignOutURL, ClientID: in.ClientID, EntityID: in.EntityID, SignInURL: in.SignInURL, Certificates: in.Certificates, NameID: in.NameID, EmailAttribute: in.EmailAttribute}
	if in.Secret != nil {
		p.Secret = *in.Secret
	}
	return p
}

func (in Input) host() string {
	at := in.AuthURL
	if in.Kind == "saml" {
		at = in.SignInURL
	}
	if u, err := url.Parse(at); err == nil {
		return u.Host
	}
	return ""
}

func withoutSecret(in Input) Input {
	in.Secret = nil
	return in
}

func refusal(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.ConstraintName == "identity_providers_name" {
		return httpx.Invalid(map[string]string{"name": "taken"})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.ErrNotFound
	}
	if errors.Is(err, keycloak.ErrProvider) {
		return httpx.E(http.StatusConflict, "provider_unreadable", "The provider's description could not be read.")
	}
	return err
}

func (s *Service) record(ctx context.Context, q *db.Queries, a *authz.Actor, action string, id uuid.UUID, name string, before, after any, more map[string]any) error {
	return audit.Write(ctx, q, a, audit.Event{Action: action, Type: "provider", ResourceID: id.String(), Resource: name, Before: before, After: after, Context: more})
}

func (s *Service) people(ctx context.Context, alias string) *int {
	ids, err := s.kc.Linked(ctx, alias)
	if err != nil {
		return nil
	}
	n := len(ids)
	return &n
}

func (s *Service) List(ctx context.Context, a *authz.Actor) ([]View, error) {
	if err := whole(a, authz.View); err != nil {
		return nil, err
	}
	rows, err := s.q.ListProviders(ctx)
	out := make([]View, len(rows))
	for i, r := range rows {
		out[i] = s.view(r, nil, s.people(ctx, r.Alias))
	}
	return out, err
}

func (s *Service) Get(ctx context.Context, a *authz.Actor, id uuid.UUID) (View, error) {
	if err := whole(a, authz.View); err != nil {
		return View{}, err
	}
	row, err := s.q.GetProvider(ctx, id)
	if err != nil {
		return View{}, refusal(err)
	}
	k, err := s.kc.GetProvider(ctx, row.Alias)
	if err != nil {
		return View{}, err
	}
	return s.view(row, k, s.people(ctx, row.Alias)), nil
}

// Read fetches a provider's own description, so that nobody has to copy addresses and certificates by hand.
// Nothing is stored. Keycloak does the fetching, with its own trusted certificates.
func (s *Service) Read(ctx context.Context, a *authz.Actor, kind, from, file string) (Input, error) {
	if err := whole(a, authz.Change); err != nil {
		return Input{}, err
	}
	bad := map[string]string{}
	if kind != "oidc" && kind != "saml" {
		bad["kind"] = "unknown"
	}
	from, file = strings.TrimSpace(from), strings.TrimSpace(file)
	switch {
	case file != "" && kind == "saml":
		if len(file) > 1<<20 {
			bad["file"] = "too_long"
		}
	case from == "":
		bad["from"] = "required"
	default:
		// People paste the issuer. The description lives at a fixed place below it.
		if kind == "oidc" && !strings.Contains(from, "/.well-known/") {
			from = strings.TrimSuffix(from, "/") + "/.well-known/openid-configuration"
		}
		if why := s.address(from, true); why != "" {
			bad["from"] = why
		}
	}
	if len(bad) > 0 {
		return Input{}, httpx.Invalid(bad)
	}
	var raw []byte
	if file != "" && kind == "saml" {
		raw, from = []byte(file), ""
	}
	p, err := s.kc.ReadProvider(ctx, kind, from, raw)
	if err != nil {
		return Input{}, refusal(err)
	}
	return Input{Kind: kind, Issuer: p.Issuer, AuthURL: p.AuthURL, TokenURL: p.TokenURL, UserInfoURL: p.UserInfoURL, KeysURL: p.KeysURL, SignOutURL: p.SignOutURL,
		EntityID: p.EntityID, SignInURL: p.SignInURL, Certificates: append([]string{}, p.Certificates...)}, nil
}

func (s *Service) Create(ctx context.Context, a *authz.Actor, in Input) (View, error) {
	if err := whole(a, authz.Change); err != nil {
		return View{}, err
	}
	if bad := s.problems(&in, true); len(bad) > 0 {
		return View{}, httpx.Invalid(bad)
	}
	random := make([]byte, 6)
	if _, err := rand.Read(random); err != nil {
		return View{}, err
	}
	alias := "p-" + hex.EncodeToString(random) // Not the name: the alias is part of public addresses and never changes.
	if err := s.kc.CreateProvider(ctx, in.provider(alias)); err != nil {
		return View{}, err
	}
	var id uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		q := s.q.WithTx(tx)
		if err := s.onlyMain(ctx, q, uuid.Nil, in.Main); err != nil {
			return err
		}
		if id, err = q.InsertProvider(ctx, db.InsertProviderParams{Alias: alias, Name: in.Name, Kind: in.Kind, Host: in.host(), Enabled: in.Enabled, SecondStep: in.SecondStep, Main: in.Main, UpdatedBy: &a.ID}); err != nil {
			return err
		}
		return s.record(ctx, q, a, "provider.create", id, in.Name, nil, withoutSecret(in), nil)
	})
	if err != nil {
		return View{}, refusal(errors.Join(err, s.kc.DeleteProvider(context.WithoutCancel(ctx), alias)))
	}
	return s.Get(ctx, a, id)
}

// onlyMain takes the first place away from the provider that had it, here and in Keycloak.
func (s *Service) onlyMain(ctx context.Context, q *db.Queries, id uuid.UUID, main bool) error {
	if !main {
		return nil
	}
	others, err := q.OtherMainProviders(ctx, id)
	if err != nil {
		return err
	}
	for _, o := range others {
		if err := q.NotMainProvider(ctx, o.ID); err != nil {
			return err
		}
		k, err := s.kc.GetProvider(ctx, o.Alias)
		if err != nil {
			return err
		}
		if k != nil {
			k.Main = false
			if err := s.kc.UpdateProvider(ctx, *k); err != nil {
				return err
			}
		}
	}
	return nil
}

// signOut ends the sessions of everyone who is linked to a provider that is switched off or removed: whoever asked
// for that no longer trusts sign-ins that came through it.
func (s *Service) signOut(ctx context.Context, alias string) (int, error) {
	ids, err := s.kc.Linked(ctx, alias)
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		if err := s.kc.EndSessions(ctx, id); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

func (s *Service) Update(ctx context.Context, a *authz.Actor, id uuid.UUID, in Input) (View, error) {
	if err := whole(a, authz.Change); err != nil {
		return View{}, err
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		old, err := q.LockProvider(ctx, id)
		if err != nil {
			return err
		}
		in.Kind = old.Kind
		if bad := s.problems(&in, false); len(bad) > 0 {
			return httpx.Invalid(bad)
		}
		was, err := s.kc.GetProvider(ctx, old.Alias)
		if err != nil {
			return err
		}
		if was == nil {
			return httpx.E(http.StatusConflict, "provider_missing", "Keycloak no longer has this provider. Remove it and add it again.")
		}
		// A secret belongs to the place it was made for. It is not sent to another token address.
		if in.Kind == "oidc" && in.Secret == nil && in.TokenURL != was.TokenURL {
			return httpx.Invalid(map[string]string{"secret": "secret_again"})
		}
		if err := s.onlyMain(ctx, q, id, in.Main); err != nil {
			return err
		}
		if err := q.UpdateProvider(ctx, db.UpdateProviderParams{ID: id, Name: in.Name, Host: in.host(), Enabled: in.Enabled, SecondStep: in.SecondStep, Main: in.Main, UpdatedBy: &a.ID}); err != nil {
			return err
		}
		more := map[string]any{}
		if in.Secret != nil {
			more["secret"] = "changed"
		}
		if old.Enabled && !in.Enabled {
			n, err := s.signOut(ctx, old.Alias)
			if err != nil {
				return err
			}
			more["signedOut"] = n
		}
		if err := s.record(ctx, q, a, "provider.update", id, in.Name, s.view(old, was, nil).Input, withoutSecret(in), more); err != nil {
			return err
		}
		return s.kc.UpdateProvider(ctx, in.provider(old.Alias))
	})
	if err != nil {
		return View{}, refusal(err)
	}
	return s.Get(ctx, a, id)
}

// Delete removes the provider and every link to it. The people stay, with the sign-in they had before.
func (s *Service) Delete(ctx context.Context, a *authz.Actor, id uuid.UUID) error {
	if err := whole(a, authz.Change); err != nil {
		return err
	}
	return refusal(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		old, err := q.LockProvider(ctx, id)
		if err != nil {
			return err
		}
		n, err := s.signOut(ctx, old.Alias)
		if err != nil {
			return err
		}
		if err := q.DeleteProvider(ctx, id); err != nil {
			return err
		}
		if err := s.record(ctx, q, a, "provider.delete", id, old.Name, map[string]any{"name": old.Name, "kind": old.Kind, "host": old.Host}, nil, map[string]any{"people": n}); err != nil {
			return err
		}
		return s.kc.DeleteProvider(ctx, old.Alias)
	}))
}
