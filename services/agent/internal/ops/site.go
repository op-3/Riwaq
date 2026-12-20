package ops

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"riwaq/agent/internal/settings"
)

// Site changes the installation's addresses after setup, as a maintenance operation (site.change). The parameters
// are those of install.configure without the language, which stays, and with "driveHost" when Drive is installed in
// the subdomain layout.
//
// The sign-in service's address is its issuer: tokens and sessions made under the old one are no longer valid, so
// everybody signs in again (Valkey, which keeps sessions only in memory, starts empty). Admin puts the sign-in
// clients' callback addresses in step with the new settings when it starts. When a service is not running within
// five minutes, the settings and certificate as they were are put back and the services started with them.
type Site struct {
	Install
	Healthy func(ctx context.Context, names []string) error
}

// Kind is site.change.
func (s Site) Kind() Kind {
	return Kind{Steps: []string{"check", "keep", "settings", "certificate", "services", "validate"}, Check: s.check, Run: s.run}
}

func (s Site) env() string { return filepath.Join(s.Dir, "config", "riwaq.env") }

func (s Site) get(k string) string { v, _ := settings.Get(s.env(), k); return v }

type siteChange struct {
	set   map[string]string
	hosts []string // what a certificate must cover
	drive bool
	own   bool
}

// plan reads the parameters into the settings to write, or refuses them.
func (s Site) plan(p map[string]string) (siteChange, error) {
	if _, err := os.Stat(s.env()); err != nil || s.get("RIWAQ_CADDYFILE") == "" {
		return siteChange{}, &Refused{"not_configured", "The installation's address is not set yet."}
	}
	if _, ok := p["lang"]; ok {
		return siteChange{}, &Refused{"bad_params", "The language is not changed here."}
	}
	params := maps.Clone(p)
	driveHost := params["driveHost"]
	delete(params, "driveHost")
	params["lang"] = s.get("DEFAULT_LANG")
	if params["lang"] == "" {
		params["lang"] = "en"
	}
	in, err := settings.Parse(params)
	if err != nil {
		return siteChange{}, &Refused{"bad_params", err.Error()}
	}
	c := siteChange{set: in.Env(), hosts: in.Hosts(), own: in.TLS == "own"}
	c.drive = slices.Contains((Updates{Dir: s.Dir}).installedApps(), "drive")
	port := ""
	if in.Port != 443 {
		port = fmt.Sprintf(":%d", in.Port)
	}
	switch {
	case c.drive && in.Layout == "subdomains":
		if !settings.ValidHost(driveHost) || slices.Contains(c.hosts, driveHost) {
			return siteChange{}, &Refused{"bad_params", "Give Drive its own address, different from the others, such as drive.example.com."}
		}
		c.set["RIWAQ_DRIVE_HOST"], c.set["DRIVE_URL"] = driveHost, "https://"+driveHost+port
		c.hosts = append(c.hosts, driveHost)
	case driveHost != "":
		return siteChange{}, &Refused{"bad_params", "Drive takes an address of its own only when installed, in the layout with an address per product."}
	case c.drive:
		c.set["RIWAQ_DRIVE_HOST"], c.set["DRIVE_URL"] = "", "https://"+in.Site+port+"/drive"
	}
	same := true
	for k, v := range c.set {
		if s.get(k) != v {
			same = false
		}
	}
	if same {
		return siteChange{}, &Refused{"unchanged", "These are the installation's addresses already."}
	}
	return c, nil
}

// check refuses before anything changes, including new names that the installed certificate does not cover.
func (s Site) check(_ context.Context, p map[string]string) error {
	c, err := s.plan(p)
	if err != nil || !c.own {
		return err
	}
	if _, err := os.Lstat(filepath.Join(s.Dir, "run", "upload", "site.pem")); err == nil {
		return nil // a new certificate waits; it is checked when it is installed
	}
	pem, err1 := os.ReadFile(filepath.Join(s.Dir, "certs", "site.pem"))
	key, err2 := os.ReadFile(filepath.Join(s.Dir, "certs", "site.key"))
	if err1 != nil || err2 != nil {
		return &Refused{"no_certificate", "The installation's certificate is not readable."}
	}
	if err := check(pem, key, c.hosts, s.Now()); err != nil {
		return &Refused{"bad_certificate", "The installation's certificate does not cover the new addresses. Choose addresses it covers, or a public certificate."}
	}
	return nil
}

func (s Site) run(ctx context.Context, r *Run) error {
	log := s.log(r)
	r.Step("check", "")
	c, err := s.plan(r.Params)
	if err != nil {
		return err
	}
	r.Log("info", "New addresses: %v", c.hosts)

	r.Step("keep", "")
	before, err := os.ReadFile(s.env())
	if err != nil {
		return err
	}
	certs := filepath.Join(s.Dir, "certs")
	oldCert, _ := os.ReadFile(filepath.Join(certs, "site.pem"))
	oldKey, _ := os.ReadFile(filepath.Join(certs, "site.key"))
	r.Log("info", "The present settings are kept to be put back if the change does not work")

	services := []string{"valkey", "keycloak", "admin", "portal", "caddy"}
	if c.drive {
		services = append(services, "drive")
	}
	undo := func(cause error) error {
		r.Log("error", "The change did not work (%v); putting the addresses back as they were", cause)
		if err := write(s.env(), before, 0o640); err != nil {
			return fmt.Errorf("%v; the settings could not be put back either: %w", cause, err)
		}
		if oldCert != nil && oldKey != nil {
			if err := errors.Join(write(filepath.Join(certs, "site.pem"), oldCert, 0o644), write(filepath.Join(certs, "site.key"), oldKey, 0o600)); err != nil {
				return fmt.Errorf("%v; the certificate could not be put back either: %w", cause, err)
			}
		}
		if err := s.Compose.Up(ctx, log, services...); err != nil {
			return fmt.Errorf("%v; the services did not start again with the old addresses: %w", cause, err)
		}
		return &Refused{"site_failed", fmt.Sprintf("The addresses were not changed: %v. Riwaq runs with the addresses it had.", cause)}
	}

	r.Step("settings", "")
	if err := settings.Update(s.env(), c.set); err != nil {
		return undo(err)
	}
	r.Step("certificate", "")
	if c.own {
		if err := s.certificate(c.hosts); err != nil {
			return undo(err)
		}
		r.Log("info", "The uploaded certificate covers %v and is installed", c.hosts)
	} else {
		r.Log("info", "The web server requests public certificates for the new addresses")
	}

	r.Step("services", "")
	// Sessions are kept only in Valkey's memory: removed and started again, it forgets them all.
	if err := s.Compose.Remove(ctx, log, "", "valkey"); err != nil {
		return undo(err)
	}
	if err := s.Compose.Up(ctx, log, services...); err != nil {
		return undo(err)
	}
	r.Step("validate", "")
	if err := s.Healthy(ctx, services); err != nil {
		return undo(err)
	}
	r.Log("info", "Riwaq answers at its new addresses; everybody signs in again")
	return nil
}
