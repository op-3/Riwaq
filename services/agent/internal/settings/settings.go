// Package settings checks and writes the installation's settings that are not secret (config/riwaq.env).
// Their values end up in Compose and in Caddy's configuration, so each one is checked against a strict pattern
// here, by the Agent, whatever Admin checked before.
package settings

import (
	"bufio"
	"errors"
	"fmt"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Install is what the setup wizard chose.
type Install struct {
	Layout    string // single-domain or subdomains
	Site      string // single-domain: the address people type
	AdminHost string // subdomains: Admin's address
	SSOHost   string // subdomains: the sign-in service's address
	// subdomains: Portal's address. With one domain, Portal is the site itself.
	PortalHost string
	TLS        string // auto: a public certificate is requested; own: an uploaded one
	Email      string // auto: the address the certificate authority may write to
	Lang       string // en or ar
	Port       int    // the HTTPS port people use, 443 unless the installer was told otherwise
}

var (
	host = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)
	key  = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
	// A value may not break the file's lines or Caddy's syntax.
	value = regexp.MustCompile(`^[A-Za-z0-9@._:/,+= -]{0,512}$`)
)

// Parse reads the parameters of install.configure. An unknown or malformed parameter refuses the whole.
func Parse(p map[string]string) (Install, error) {
	allowed := []string{"layout", "site", "adminHost", "ssoHost", "portalHost", "tls", "email", "lang", "port"}
	for k := range p {
		if !slices.Contains(allowed, k) {
			return Install{}, fmt.Errorf("unknown setting %q", k)
		}
	}
	in := Install{Layout: p["layout"], Site: p["site"], AdminHost: p["adminHost"], SSOHost: p["ssoHost"], PortalHost: p["portalHost"], TLS: p["tls"], Email: p["email"], Lang: p["lang"], Port: 443}
	if p["port"] != "" {
		n, err := strconv.Atoi(p["port"])
		if err != nil || n < 1 || n > 65535 {
			return Install{}, errors.New("the port is not a port number")
		}
		in.Port = n
	}
	switch in.Layout {
	case "single-domain":
		if !host.MatchString(in.Site) || in.AdminHost != "" || in.SSOHost != "" || in.PortalHost != "" {
			return Install{}, errors.New("one domain needs one valid address, and only that")
		}
	case "subdomains":
		if !host.MatchString(in.AdminHost) || !host.MatchString(in.SSOHost) || !host.MatchString(in.PortalHost) || in.Site != "" ||
			in.AdminHost == in.SSOHost || in.PortalHost == in.AdminHost || in.PortalHost == in.SSOHost {
			return Install{}, errors.New("a domain per product needs three different valid addresses: Portal, Admin and sign-in")
		}
	default:
		return Install{}, errors.New("the layout is single-domain or subdomains")
	}
	switch in.TLS {
	case "auto":
		a, err := mail.ParseAddress(in.Email)
		if err != nil || a.Address != in.Email || a.Name != "" || !value.MatchString(in.Email) {
			return Install{}, errors.New("a public certificate needs a valid email address")
		}
	case "own":
		if in.Email != "" {
			return Install{}, errors.New("an uploaded certificate takes no email address")
		}
	default:
		return Install{}, errors.New("the certificate is auto or own")
	}
	if in.Lang != "en" && in.Lang != "ar" {
		return Install{}, errors.New("the language is en or ar")
	}
	return in, nil
}

// ValidHost says whether h is a domain name this installation accepts as an address.
func ValidHost(h string) bool { return host.MatchString(h) }

// Hosts are the names a certificate must cover.
func (in Install) Hosts() []string {
	if in.Layout == "single-domain" {
		return []string{in.Site}
	}
	return []string{in.AdminHost, in.SSOHost, in.PortalHost}
}

// Env is what riwaq.env says for these settings. Caddy and Compose read nothing else of them.
func (in Install) Env() map[string]string {
	port := ""
	if in.Port != 443 {
		port = ":" + strconv.Itoa(in.Port)
	}
	e := map[string]string{"RIWAQ_CADDYFILE": in.Layout + ".caddy", "DEFAULT_LANG": in.Lang, "RIWAQ_HTTPS_PORT": strconv.Itoa(in.Port),
		"RIWAQ_SITE": "", "RIWAQ_ADMIN_HOST": "", "RIWAQ_SSO_HOST": "", "RIWAQ_PORTAL_HOST": ""}
	if in.Layout == "single-domain" {
		e["RIWAQ_SITE"], e["ADMIN_URL"], e["SSO_URL"], e["SSO_PATH"] = in.Site, "https://"+in.Site+port+"/admin", "https://"+in.Site+port+"/sso", "/sso"
		e["PORTAL_URL"] = "https://" + in.Site + port
	} else {
		e["RIWAQ_ADMIN_HOST"], e["RIWAQ_SSO_HOST"], e["ADMIN_URL"], e["SSO_URL"], e["SSO_PATH"] = in.AdminHost, in.SSOHost, "https://"+in.AdminHost+port, "https://"+in.SSOHost+port, ""
		e["RIWAQ_PORTAL_HOST"], e["PORTAL_URL"] = in.PortalHost, "https://"+in.PortalHost+port
	}
	// Where people land: Portal, which lists what they may open.
	e["RIWAQ_HOME"] = e["PORTAL_URL"] + "/"
	if in.TLS == "auto" {
		e["RIWAQ_TLS"] = in.Email
	} else {
		e["RIWAQ_TLS"] = "/certs/site.pem /certs/site.key"
	}
	return e
}

// Get reads one key of an env file: "" when the file or the key is not there.
func Get(path, k string) (string, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(raw)) {
		if v, ok := strings.CutPrefix(strings.TrimRight(line, "\r\n"), k+"="); ok {
			return v, nil
		}
	}
	return "", nil
}

// Update sets keys in an env file and leaves every other line as it was. An empty value with remove removes
// the key. The file is replaced atomically, so a crash leaves the old file or the new one.
func Update(path string, set map[string]string, remove ...string) error {
	for k, v := range set {
		if !key.MatchString(k) || !value.MatchString(v) {
			return fmt.Errorf("settings: refused %s", k)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var out []string
	done := map[string]bool{}
	s := bufio.NewScanner(strings.NewReader(string(raw)))
	for s.Scan() {
		line := s.Text()
		k, _, ok := strings.Cut(line, "=")
		if ok && !strings.HasPrefix(strings.TrimSpace(line), "#") {
			if slices.Contains(remove, k) {
				continue
			}
			if v, set := set[k]; set {
				line, done[k] = k+"="+v, true
			}
		}
		out = append(out, line)
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		if !done[k] {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		out = append(out, k+"="+set[k])
	}
	info, err := os.Stat(path)
	mode := os.FileMode(0o644)
	if err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".riwaq-env-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(strings.Join(out, "\n") + "\n"); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
