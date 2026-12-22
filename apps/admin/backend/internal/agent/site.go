package agent

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	"riwaq/common/httpx"
)

// Domain is one address of the installation and what it serves.
type Domain struct {
	Part string `json:"part"` // admin, sso, portal, drive or meet
	URL  string `json:"url"`
}

type Domains struct {
	Layout      string     `json:"layout"` // single-domain or subdomains
	Domains     []Domain   `json:"domains"`
	Certificate string     `json:"certificate"`     // public, uploaded, or unknown where the installer did not run
	Email       string     `json:"email,omitempty"` // public: where the certificate authority may write
	Agent       Connection `json:"agent"`
}

// Domains lists the addresses as this Admin was started with them.
func (s *Admin) Domains(ctx context.Context, a *authz.Actor) (Domains, error) {
	if err := whole(a, "settings", authz.View); err != nil {
		return Domains{}, err
	}
	d := Domains{Layout: "subdomains", Domains: []Domain{}, Certificate: "public", Email: s.TLS}
	switch {
	case s.TLS == "": // not set up by the installer (a development machine)
		d.Certificate = "unknown"
	case s.TLS[0] == '/':
		d.Certificate, d.Email = "uploaded", ""
	}
	if u, err := url.Parse(s.AdminURL); err == nil && u.Path != "" && u.Path != "/" {
		d.Layout = "single-domain" // Admin under a path of the one address
	}
	for _, p := range []Domain{{"portal", s.PortalURL}, {"admin", s.AdminURL}, {"sso", s.SSOURL}, {"drive", s.DriveURL}, {"meet", s.MeetURL}} {
		if p.URL != "" {
			d.Domains = append(d.Domains, p)
		}
	}
	d.Agent, _, _ = s.connection(ctx)
	return d, nil
}

// SiteInput is a new set of addresses: one address, or one per part. The kind of certificate stays as it is.
type SiteInput struct {
	Layout     string    `json:"layout"`
	Site       string    `json:"site"`
	AdminHost  string    `json:"adminHost"`
	SSOHost    string    `json:"ssoHost"`
	PortalHost string    `json:"portalHost"`
	DriveHost  string    `json:"driveHost"`
	MeetHost   string    `json:"meetHost"`
	Email      string    `json:"email"`
	Key        uuid.UUID `json:"key"`
}

var errStale = httpx.E(http.StatusForbidden, "fresh_signin_required", "Sign in again to make this change.")

// ChangeSite asks the Agent to move the installation to new addresses (site.change). Everybody, the person asking
// included, signs in again afterwards, so it needs a recent sign-in. The Agent checks the addresses and the
// certificate; Admin passes them on as they are, with the port people use now.
func (s *Admin) ChangeSite(ctx context.Context, a *authz.Actor, in SiteInput) (Operation, error) {
	if err := whole(a, "settings", authz.Change); err != nil {
		return Operation{}, err
	}
	if time.Since(a.AuthTime) > authz.FreshFor {
		return Operation{}, errStale
	}
	if err := needKey(in.Key); err != nil {
		return Operation{}, err
	}
	p := map[string]string{"layout": in.Layout, "tls": "auto", "email": in.Email}
	if len(s.TLS) > 0 && s.TLS[0] == '/' {
		p["tls"] = "own"
		delete(p, "email")
	}
	if u, err := url.Parse(s.AdminURL); err == nil && u.Port() != "" {
		p["port"] = u.Port()
	}
	set := func(k, v string) {
		if v != "" {
			p[k] = v
		}
	}
	set("site", in.Site)
	set("adminHost", in.AdminHost)
	set("ssoHost", in.SSOHost)
	set("portalHost", in.PortalHost)
	set("driveHost", in.DriveHost)
	set("meetHost", in.MeetHost)
	op, err := s.c.Start(ctx, "site.change", p, in.Key, by(a))
	return op, s.recordAs(ctx, a, "site.change", "settings", "addresses", op, err, map[string]any{"layout": in.Layout, "site": in.Site,
		"adminHost": in.AdminHost, "ssoHost": in.SSOHost, "portalHost": in.PortalHost, "driveHost": in.DriveHost, "meetHost": in.MeetHost})
}
