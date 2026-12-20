package ops

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"riwaq/agent/internal/backup"
	"riwaq/agent/internal/settings"
	"riwaq/agent/release"
)

// A product the Application Center can install: what the Agent must prepare for it besides its Compose services,
// which the release's catalog names. Riwaq Drive is the only one in Phase 1.
type product struct {
	// Generated once, at the first installation, and never replaced: hex passwords and base64 keys.
	passwords, keys []string
	accessKey       string // an object storage access key, "riwaq-" and hex
	database        string
	owner, app      string // the database's roles and the secrets holding their passwords
	ownerSecret     string
	appSecret       string
	urlSetting      string // the product's address in the settings
	hostSetting     string // its own domain in the subdomain layout
	path            string // its path in the single-domain layout
}

var products = map[string]product{
	"drive": {
		passwords: []string{"DRIVE_DB_OWNER_PASSWORD", "DRIVE_DB_PASSWORD", "DRIVE_OIDC_CLIENT_SECRET", "DRIVE_FEED_SECRET", "STORAGE_SECRET_KEY", "DRIVE_PREVIEW_TOKEN"},
		keys:      []string{"DRIVE_SESSION_KEY"}, accessKey: "STORAGE_ACCESS_KEY",
		database: "riwaq_drive", owner: "riwaq_drive_owner", app: "riwaq_drive_app", ownerSecret: "DRIVE_DB_OWNER_PASSWORD", appSecret: "DRIVE_DB_PASSWORD",
		urlSetting: "DRIVE_URL", hostSetting: "RIWAQ_DRIVE_HOST", path: "/drive",
	},
}

// core are the secrets of the installation itself that the installer makes and an update adds when missing.
var core = product{passwords: []string{"METRICS_TOKEN"}}

// coreServices run on every installation; an update starts those an older version did not have.
var coreServices = []string{"prometheus"}

// Apps installs products from the catalog of the installed release.
type Apps struct {
	Updates Updates // the installation's directory, Docker, Compose, the release keys and the backups
}

// target is where a product will be reached, worked out from the installation's layout.
type target struct {
	url, host string
}

// where checks the address a product is given against the installation's layout: with one domain it lives under
// its path and takes no address of its own; with a domain per product it needs one that no other product uses and,
// with the organization's own certificate, one that certificate covers.
func (a Apps) where(p product, host string) (target, error) {
	env := filepath.Join(a.Updates.Dir, "config", "riwaq.env")
	get := func(k string) string { v, _ := settings.Get(env, k); return v }
	port := ""
	if p := get("RIWAQ_HTTPS_PORT"); p != "" && p != "443" {
		port = ":" + p
	}
	switch get("RIWAQ_CADDYFILE") {
	case "single-domain.caddy":
		if host != "" {
			return target{}, &Refused{"bad_params", "With one domain, the app lives under its path and takes no address of its own."}
		}
		return target{url: "https://" + get("RIWAQ_SITE") + port + p.path}, nil
	case "subdomains.caddy":
		if !settings.ValidHost(host) {
			return target{}, &Refused{"bad_params", "Give the app its own address, such as drive.example.com."}
		}
		for _, k := range []string{"RIWAQ_ADMIN_HOST", "RIWAQ_SSO_HOST", "RIWAQ_PORTAL_HOST"} {
			if get(k) == host {
				return target{}, &Refused{"address_taken", "Another part of Riwaq already uses " + host + "."}
			}
		}
		if strings.HasPrefix(get("RIWAQ_TLS"), "/certs/") {
			certPEM, err1 := os.ReadFile(filepath.Join(a.Updates.Dir, "certs", "site.pem"))
			keyPEM, err2 := os.ReadFile(filepath.Join(a.Updates.Dir, "certs", "site.key"))
			if err1 != nil || err2 != nil {
				return target{}, &Refused{"no_certificate", "The installation's certificate is not readable."}
			}
			if err := check(certPEM, keyPEM, []string{host}, a.Updates.Now()); err != nil {
				return target{}, &Refused{"bad_certificate", "The installation's certificate does not cover " + host + ". Upload one that does, or choose another address."}
			}
		}
		return target{url: "https://" + host + port, host: host}, nil
	}
	return target{}, &Refused{"not_configured", "The installation's address is not set yet."}
}

// catalogApp finds the product in the catalog of the installed release, whose signature is checked again.
func (a Apps) catalogApp(id string) (*release.Manifest, release.App, error) {
	if _, ok := products[id]; !ok {
		return nil, release.App{}, &Refused{"unknown_app", "This version of Riwaq can't install that app."}
	}
	m, _, _, err := a.Updates.Manifest(installedVersion(a.Updates.Dir))
	if err != nil {
		return nil, release.App{}, err
	}
	for _, app := range m.Catalog {
		if app.ID == id {
			return m, app, nil
		}
	}
	return nil, release.App{}, &Refused{"unknown_app", "The installed release does not offer that app."}
}

func (a Apps) check(_ context.Context, p map[string]string) error {
	for k := range p {
		if k != "app" && k != "host" && k != "backup" {
			return &Refused{"bad_params", fmt.Sprintf("Unknown parameter %q.", k)}
		}
	}
	if b := p["backup"]; b != "" && b != "yes" && b != "no" {
		return &Refused{"bad_params", "Say yes or no to the backup."}
	}
	if _, _, err := a.catalogApp(p["app"]); err != nil {
		return err
	}
	_, err := a.where(products[p["app"]], p["host"])
	return err
}

// InstallKind installs a product of the catalog: its image, its secrets, its database, its services, and then
// Admin, Portal and the web server again, which pick it up from the settings. Each step leaves the same result
// when it runs again, so a failed installation is retried from the start.
func (a Apps) InstallKind() Kind {
	return Kind{
		Steps:      []string{"verify", "backup", "download", "secrets", "database", "start", "connect"},
		Repeatable: true,
		Check:      a.check,
		Run:        a.install,
	}
}

func (a Apps) install(ctx context.Context, r *Run) error {
	r.Step("verify", "")
	id := r.Params["app"]
	m, app, err := a.catalogApp(id)
	if err != nil {
		return err
	}
	p := products[id]
	to, err := a.where(p, r.Params["host"])
	if err != nil {
		return err
	}
	r.Log("info", "%s comes with Riwaq %s, whose signature is valid. It will be at %s.", app.Name["en"], m.Version, to.url)

	r.Step("backup", "")
	if r.Params["backup"] == "yes" {
		d, err := a.Updates.Backups.Create(ctx, nil, backup.Everything, backup.Manual, "", "Before installing "+app.Name["en"])
		if err != nil {
			return &Refused{"backup_failed", "The backup before the installation failed, so nothing was changed: " + err.Error()}
		}
		d.OpID = r.ID()
		_ = a.Updates.Backups.Store.Save(d)
		r.Log("info", "Backup %s taken and checked (%d MB)", d.ID, d.Size>>20)
	} else {
		r.Log("info", "No backup was asked for")
	}

	r.Step("download", "")
	if err := a.Updates.fetch(ctx, r, m, app.Images()); err != nil {
		return err
	}

	r.Step("secrets", "")
	secrets := filepath.Join(a.Updates.Dir, "secrets", "secrets.env")
	made, err := generate(secrets, p)
	if err != nil {
		return err
	}
	r.Log("info", "%d secrets made for %s, none shown", made, app.Name["en"])

	r.Step("database", "")
	owner, _ := settings.Get(secrets, p.ownerSecret)
	user, _ := settings.Get(secrets, p.appSecret)
	pg := Postgres{Docker: a.Updates.Docker}
	if err := pg.Roles(ctx, map[string]string{p.owner: owner, p.app: user}); err != nil {
		return err
	}
	if err := pg.Database(ctx, p.database, p.owner, p.app); err != nil {
		return err
	}
	r.Log("info", "Database %s is ready", p.database)

	r.Step("start", "")
	env := filepath.Join(a.Updates.Dir, "config", "riwaq.env")
	apps := a.Updates.installedApps()
	if !slices.Contains(apps, id) {
		apps = append(apps, id)
	}
	health, _ := settings.Get(env, "RIWAQ_APP_HEALTH")
	set := map[string]string{
		p.urlSetting:       to.url,
		p.hostSetting:      to.host,
		"RIWAQ_APPS":       strings.Join(apps, ","),
		"RIWAQ_APP_HEALTH": withEntry(health, id, "http://"+app.Services[0]+":8080/readyz"),
	}
	for _, c := range app.Images() {
		set[images[c]] = local(c, m.Version)
	}
	if err := settings.Update(env, set); err != nil {
		return err
	}
	if err := a.Updates.Compose.Up(ctx, a.Updates.log(r), app.Services...); err != nil {
		return err
	}

	// Admin registers the product and makes its sign-in client when it starts with its address; Portal lists
	// its health; the web server routes its address.
	r.Step("connect", "")
	for _, s := range []string{"admin", "portal", "caddy"} {
		if err := a.Updates.Compose.Up(ctx, a.Updates.log(r), s); err != nil {
			return err
		}
	}
	r.Log("info", "%s is installed at %s. Give people access in Apps.", app.Name["en"], to.url)
	return nil
}

func (u Updates) log(r *Run) func(string) { return func(s string) { r.Log("info", "%s", s) } }

// generate adds the product's secrets that are still missing; it never replaces one.
func generate(path string, p product) (int, error) {
	set := map[string]string{}
	missing := func(k string) bool { v, err := settings.Get(path, k); return err == nil && v == "" }
	random := func(n int) []byte {
		b := make([]byte, n)
		_, _ = rand.Read(b)
		return b
	}
	for _, k := range p.passwords {
		if missing(k) {
			set[k] = hex.EncodeToString(random(24))
		}
	}
	for _, k := range p.keys {
		if missing(k) {
			set[k] = base64.StdEncoding.EncodeToString(random(32))
		}
	}
	if p.accessKey != "" && missing(p.accessKey) {
		set[p.accessKey] = "riwaq-" + hex.EncodeToString(random(8))
	}
	if len(set) == 0 {
		return 0, nil
	}
	if _, err := os.Stat(path); err != nil {
		return 0, errors.New("the installation's secrets file is missing")
	}
	return len(set), settings.Update(path, set)
}

// withEntry sets id=value in a list "id=value,...", keeping the other entries.
func withEntry(list, id, value string) string {
	var out []string
	for e := range strings.SplitSeq(list, ",") {
		if e = strings.TrimSpace(e); e != "" && !strings.HasPrefix(e, id+"=") {
			out = append(out, e)
		}
	}
	return strings.Join(append(out, id+"="+value), ",")
}
