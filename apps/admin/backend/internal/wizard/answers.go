package wizard

import (
	"crypto/tls"
	"crypto/x509"
	"net/mail"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"riwaq/admin/internal/people"
	"riwaq/common/trust"
)

// Answers is what the wizard collected, without secrets. Each step fills one part; a part is checked whole
// when it is saved and again before installing.
type Answers struct {
	Lang          string         `json:"lang"`
	Organization  *Organization  `json:"organization,omitempty"`
	Administrator *Administrator `json:"administrator,omitempty"`
	Address       *Address       `json:"address,omitempty"`
	Email         *Email         `json:"email,omitempty"`
	Security      *Security      `json:"security,omitempty"`
	// Authorities are the organization's own certificate authorities, as PEM. Optional.
	Authorities *Authorities `json:"authorities,omitempty"`
	// Apps are the products installed with Riwaq. Without an answer, none is.
	Apps *Apps `json:"apps,omitempty"`
	// Meetings is asked for only with Riwaq Meet.
	Meetings *Meetings `json:"meetings,omitempty"`
}

// Apps are Riwaq Drive and Riwaq Meet. With a domain per product, each needs a domain of its own.
type Apps struct {
	Drive     bool   `json:"drive"`
	DriveHost string `json:"driveHost,omitempty"`
	Meet      bool   `json:"meet,omitempty"`
	MeetHost  string `json:"meetHost,omitempty"`
}

func (p *Apps) check(ad *Address) map[string]string {
	bad := map[string]string{}
	own := ad != nil && ad.Layout == "subdomains"
	taken := []string{}
	if own {
		taken = append(taken, ad.AdminHost, ad.SSOHost, ad.PortalHost)
	}
	for _, x := range []struct {
		field  string
		chosen bool
		host   *string
	}{{"driveHost", p.Drive, &p.DriveHost}, {"meetHost", p.Meet, &p.MeetHost}} {
		*x.host = strings.ToLower(strings.TrimSpace(*x.host))
		switch {
		case !x.chosen || !own:
			*x.host = ""
		case !hostName.MatchString(*x.host):
			bad[x.field] = "unknown_host"
		case slices.Contains(taken, *x.host):
			bad[x.field] = "same_host"
		default:
			taken = append(taken, *x.host)
		}
	}
	return bad
}

// Meetings is how Riwaq Meet is set up: the address people's devices send sound and picture to, and its optional parts.
type Meetings struct {
	MediaAddress string `json:"mediaAddress"`
	Media        bool   `json:"media"`     // the media server on this server; without it, the organization adds its own later
	Recording    bool   `json:"recording"` // needs the media server and Drive
	Captions     bool   `json:"captions"`
}

func (m *Meetings) check(apps *Apps) map[string]string {
	bad := map[string]string{}
	m.MediaAddress = strings.TrimSpace(m.MediaAddress)
	ip, err := netip.ParseAddr(m.MediaAddress)
	if err != nil || !ip.Is4() || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
		bad["mediaAddress"] = "not_ipv4"
	}
	m.Recording = m.Recording && m.Media && apps != nil && apps.Drive
	return bad
}

// with are the parts to install together with Meet.
func (m *Meetings) with() string {
	var out []string
	for _, p := range []struct {
		on bool
		id string
	}{{m.Media, "meet-media"}, {m.Recording, "meet-recording"}, {m.Captions, "meet-captions"}} {
		if p.on {
			out = append(out, p.id)
		}
	}
	return strings.Join(out, ",")
}

// CertHosts are the names an uploaded certificate has to cover: Riwaq's own, and each product's when it has a domain.
func (a Answers) CertHosts() []string {
	if a.Address == nil {
		return nil
	}
	hosts := a.Address.Hosts()
	if a.Apps != nil && a.Address.Layout == "subdomains" {
		for _, h := range []string{a.Apps.DriveHost, a.Apps.MeetHost} {
			if h != "" {
				hosts = append(hosts, h)
			}
		}
	}
	return hosts
}

type Authorities struct {
	PEM string `json:"pem"`
}

// parsed reads the authorities again: one may have expired since it was saved.
func (a *Authorities) parsed(now time.Time) ([]trust.Authority, map[string]string) {
	if a == nil || strings.TrimSpace(a.PEM) == "" {
		return nil, map[string]string{}
	}
	list, err := trust.Parse([]byte(a.PEM), now)
	if p, ok := err.(*trust.Problem); ok {
		return nil, map[string]string{"pem": "authority_" + p.Code}
	} else if err != nil {
		return nil, map[string]string{"pem": "unknown"}
	}
	return list, map[string]string{}
}

// roots are the public authorities and the ones given to setup, for the mail test.
func (a *Authorities) roots(now time.Time) *x509.CertPool {
	list, _ := a.parsed(now)
	if len(list) == 0 {
		return nil
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	for _, x := range list {
		pool.AppendCertsFromPEM(x.PEM)
	}
	return pool
}

type Organization struct {
	NameEn   string `json:"nameEn"`
	NameAr   string `json:"nameAr"`
	TimeZone string `json:"timeZone"`
}

type Administrator struct {
	FirstName string `json:"firstName"`
	LastName  string `json:"lastName"`
	Email     string `json:"email"`
	Password  string `json:"password,omitempty"` // only on the way in; it is sealed, never stored here
}

type Address struct {
	Layout    string `json:"layout"` // single-domain or subdomains
	Site      string `json:"site,omitempty"`
	AdminHost string `json:"adminHost,omitempty"`
	SSOHost   string `json:"ssoHost,omitempty"`
	// PortalHost is Portal's own address in the subdomain layout. In the single-domain layout Portal is the site itself.
	PortalHost string `json:"portalHost,omitempty"`
	TLS        string `json:"tls"` // auto or own
}

type Email struct {
	Skip        bool   `json:"skip"`
	Host        string `json:"host,omitempty"`
	Port        int    `json:"port,omitempty"`
	Security    string `json:"security,omitempty"` // starttls, tls or none
	Username    string `json:"username,omitempty"`
	Password    string `json:"password,omitempty"` // only on the way in
	FromAddress string `json:"fromAddress,omitempty"`
	FromName    string `json:"fromName,omitempty"`
}

type Security struct {
	Level string `json:"level"` // standard or government
}

// secrets are sealed with the installation's key and removed when setup is done.
type secrets struct {
	AdminPassword string `json:"adminPassword,omitempty"`
	MailPassword  string `json:"mailPassword,omitempty"`
}

var (
	hostName = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)
	mailHost = regexp.MustCompile(`^[A-Za-z0-9.-]{1,253}$`)
)

func text(bad map[string]string, field, v string, max int) {
	switch {
	case strings.TrimSpace(v) == "":
		bad[field] = "required"
	case utf8.RuneCountInString(v) > max:
		bad[field] = "too_long"
	case strings.ContainsAny(v, "\r\n\t\x00"):
		bad[field] = "unknown"
	}
}

func (o *Organization) check() map[string]string {
	o.NameEn, o.NameAr, o.TimeZone = strings.TrimSpace(o.NameEn), strings.TrimSpace(o.NameAr), strings.TrimSpace(o.TimeZone)
	bad := map[string]string{}
	text(bad, "nameEn", o.NameEn, 120)
	text(bad, "nameAr", o.NameAr, 120)
	if _, err := time.LoadLocation(o.TimeZone); err != nil || o.TimeZone == "" || o.TimeZone == "Local" {
		bad["timeZone"] = "unknown"
	}
	return bad
}

// minLength is the shortest password a security level allows; the wizard checks it before Keycloak does.
func minLength(level string) int {
	if level == "government" {
		return 12
	}
	return 10
}

func (a *Administrator) check(level string, hasPassword bool) map[string]string {
	a.FirstName, a.LastName = strings.TrimSpace(a.FirstName), strings.TrimSpace(a.LastName)
	bad := map[string]string{}
	text(bad, "firstName", a.FirstName, 100)
	text(bad, "lastName", a.LastName, 100)
	if email, ok := people.CleanEmail(a.Email); ok {
		a.Email = email
	} else {
		bad["email"] = "incomplete"
	}
	switch n := utf8.RuneCountInString(a.Password); {
	case a.Password == "" && !hasPassword:
		bad["password"] = "required"
	case a.Password != "" && n < minLength(level):
		bad["password"] = "too_short"
	case n > 128:
		bad["password"] = "too_long"
	}
	return bad
}

func (a *Address) check() map[string]string {
	bad := map[string]string{}
	a.Site, a.AdminHost, a.SSOHost = strings.ToLower(strings.TrimSpace(a.Site)), strings.ToLower(strings.TrimSpace(a.AdminHost)), strings.ToLower(strings.TrimSpace(a.SSOHost))
	a.PortalHost = strings.ToLower(strings.TrimSpace(a.PortalHost))
	switch a.Layout {
	case "single-domain":
		a.AdminHost, a.SSOHost, a.PortalHost = "", "", ""
		if !hostName.MatchString(a.Site) {
			bad["site"] = "unknown_host"
		}
	case "subdomains":
		a.Site = ""
		if !hostName.MatchString(a.AdminHost) {
			bad["adminHost"] = "unknown_host"
		}
		if !hostName.MatchString(a.SSOHost) {
			bad["ssoHost"] = "unknown_host"
		} else if a.SSOHost == a.AdminHost {
			bad["ssoHost"] = "same_host"
		}
		if !hostName.MatchString(a.PortalHost) {
			bad["portalHost"] = "unknown_host"
		} else if a.PortalHost == a.AdminHost || a.PortalHost == a.SSOHost {
			bad["portalHost"] = "same_host"
		}
	default:
		bad["layout"] = "unknown"
	}
	if a.TLS != "auto" && a.TLS != "own" {
		bad["tls"] = "unknown"
	}
	return bad
}

// Hosts are the names people open, which a certificate has to cover.
func (a *Address) Hosts() []string {
	if a.Layout == "single-domain" {
		return []string{a.Site}
	}
	return []string{a.AdminHost, a.SSOHost, a.PortalHost}
}

// URLs are where Admin and the sign-in service will answer.
func (a *Address) URLs() (admin, sso, ssoPath string) {
	if a.Layout == "single-domain" {
		return "https://" + a.Site + "/admin", "https://" + a.Site + "/sso", "/sso"
	}
	return "https://" + a.AdminHost, "https://" + a.SSOHost, ""
}

// PortalURL is where Portal will answer: the site itself, or its own address.
func (a *Address) PortalURL() string {
	if a.Layout == "single-domain" {
		return "https://" + a.Site
	}
	return "https://" + a.PortalHost
}

func (e *Email) check() map[string]string {
	bad := map[string]string{}
	if e.Skip {
		*e = Email{Skip: true}
		return bad
	}
	e.Host, e.Username, e.FromAddress, e.FromName = strings.TrimSpace(e.Host), strings.TrimSpace(e.Username), strings.TrimSpace(e.FromAddress), strings.TrimSpace(e.FromName)
	if !mailHost.MatchString(e.Host) {
		bad["host"] = "unknown_host"
	}
	if e.Port < 1 || e.Port > 65535 {
		bad["port"] = "unknown_port"
	}
	switch e.Security {
	case "starttls", "tls":
	case "none":
		if e.Username != "" {
			bad["security"] = "needs_encryption"
		}
	default:
		bad["security"] = "unknown"
	}
	if at, err := mail.ParseAddress(e.FromAddress); err != nil || at.Address != e.FromAddress || !strings.Contains(e.FromAddress, ".") {
		bad["fromAddress"] = "incomplete"
	}
	if utf8.RuneCountInString(e.FromName) > 100 || strings.ContainsAny(e.FromName, "\r\n") {
		bad["fromName"] = "unknown"
	}
	if len(e.Username) > 254 {
		bad["username"] = "too_long"
	}
	if len(e.Password) > 500 {
		bad["password"] = "too_long"
	}
	return bad
}

func (s *Security) check() map[string]string {
	if s.Level != "standard" && s.Level != "government" {
		return map[string]string{"level": "unknown"}
	}
	return map[string]string{}
}

// checkCertificate is the same check the Agent makes before it installs an uploaded certificate. It is made
// here too, so that the person who uploaded it hears at once what is wrong.
func checkCertificate(certPEM, keyPEM []byte, hosts []string, now time.Time) string {
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return "pair"
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return "pair"
	}
	if now.After(leaf.NotAfter) || now.Before(leaf.NotBefore) {
		return "expired"
	}
	for _, h := range hosts {
		if leaf.VerifyHostname(h) != nil {
			return "names"
		}
	}
	return ""
}
