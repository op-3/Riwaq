package ops

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"riwaq/agent/internal/backup"
	"riwaq/agent/internal/settings"
	"riwaq/agent/release"
)

// A product the Application Center can install, or an optional part of one: what the Agent must prepare for it besides
// its images and Compose services, which the release names.
type product struct {
	// Generated once, at the first installation, and never replaced: hex passwords and base64 keys.
	passwords, keys []string
	accessKey       string // an object storage access key, "riwaq-" and hex
	database        string // none: a part, which works with its product's
	owner, app      string // the database's roles and the secrets holding their passwords
	ownerSecret     string
	appSecret       string
	urlSetting      string // the product's address in the settings; none: a part, which people don't open
	hostSetting     string // its own domain in the subdomain layout
	path            string // its path in the single-domain layout
	removable       bool
	volumes         []string // what else holds its data, deleted only when that is asked for
}

var products = map[string]product{
	"drive": {
		passwords: []string{"DRIVE_DB_OWNER_PASSWORD", "DRIVE_DB_PASSWORD", "DRIVE_OIDC_CLIENT_SECRET", "DRIVE_FEED_SECRET", "STORAGE_SECRET_KEY", "DRIVE_PREVIEW_TOKEN"},
		keys:      []string{"DRIVE_SESSION_KEY"}, accessKey: "STORAGE_ACCESS_KEY",
		database: "riwaq_drive", owner: "riwaq_drive_owner", app: "riwaq_drive_app", ownerSecret: "DRIVE_DB_OWNER_PASSWORD", appSecret: "DRIVE_DB_PASSWORD",
		urlSetting: "DRIVE_URL", hostSetting: "RIWAQ_DRIVE_HOST", path: "/drive",
	},
	"meet": {
		passwords: []string{"MEET_DB_OWNER_PASSWORD", "MEET_DB_PASSWORD", "MEET_OIDC_CLIENT_SECRET", "MEET_FEED_SECRET", "MEET_TURN_SECRET", "MEET_DRIVE_SECRET"},
		keys:      []string{"MEET_SESSION_KEY"},
		database:  "riwaq_meet", owner: "riwaq_meet_owner", app: "riwaq_meet_app", ownerSecret: "MEET_DB_OWNER_PASSWORD", appSecret: "MEET_DB_PASSWORD",
		urlSetting: "MEET_URL", hostSetting: "RIWAQ_MEET_HOST", path: "/meet", removable: true,
		volumes: []string{"meet-recordings"}, // films on their way into Drive; Meet has it whether or not it records
	},
	"meet-media":     {passwords: []string{"MEET_LIVEKIT_SECRET"}, removable: true},
	"meet-recording": {passwords: []string{"MEET_BUS_PASSWORD"}, removable: true},
	"meet-captions":  {passwords: []string{"MEET_CAPTIONS_SECRET"}, removable: true, volumes: []string{"meet-models"}},
}

// wiring are the settings that tell the installed products of each other. They follow from which are installed, so
// that installing or removing one leaves the others right.
func wiring(apps []string) map[string]string {
	has := func(id string) bool { return slices.Contains(apps, id) }
	when := func(on bool, v string) string {
		if on {
			return v
		}
		return ""
	}
	return map[string]string{
		"MEET_DRIVE_URL":      when(has("meet") && has("drive"), "http://drive:8090"),
		"MEET_LIVEKIT_URL":    when(has("meet-media"), "/media"),
		"MEET_RECORDINGS_DIR": when(has("meet-recording"), "/recordings"),
		"MEET_BUS_ADDR":       when(has("meet-recording"), "meet-bus:6379"),
		"MEET_CAPTIONS_URL":   when(has("meet-captions"), "http://meet-captions:8095"),
	}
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
	if p.urlSetting == "" {
		if host != "" {
			return target{}, &Refused{"bad_params", "This part is not opened by people and takes no address."}
		}
		return target{}, nil
	}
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
		if host == "" {
			host = get(p.hostSetting) // installed again, to repair it: it keeps its address
		}
		if !settings.ValidHost(host) {
			return target{}, &Refused{"bad_params", "Give the app its own address, such as " + strings.TrimPrefix(p.path, "/") + ".example.com."}
		}
		taken := []string{"RIWAQ_ADMIN_HOST", "RIWAQ_SSO_HOST", "RIWAQ_PORTAL_HOST"}
		for _, o := range products {
			if o.hostSetting != "" && o.hostSetting != p.hostSetting {
				taken = append(taken, o.hostSetting)
			}
		}
		for _, k := range taken {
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

// chosen are the app and the optional parts asked for with it ("with"), in the order they are installed, with what
// each needs there already or among them.
func (a Apps) chosen(p map[string]string) (*release.Manifest, []release.App, error) {
	ids := []string{p["app"]}
	for id := range strings.SplitSeq(p["with"], ",") {
		if id != "" {
			ids = append(ids, id)
		}
	}
	installed := a.Updates.installedApps()
	var m *release.Manifest
	var out []release.App
	for i, id := range ids {
		if slices.Contains(ids[:i], id) {
			return nil, nil, &Refused{"bad_params", "The same app is named twice."}
		}
		var app release.App
		var err error
		if m, app, err = a.catalogApp(id); err != nil {
			return nil, nil, err
		}
		if i > 0 && !slices.Contains(app.Needs, ids[0]) && !slices.ContainsFunc(app.Needs, func(n string) bool { return slices.Contains(ids[:i], n) }) {
			return nil, nil, &Refused{"bad_params", fmt.Sprintf("%s is not a part of %s.", app.Name["en"], ids[0])}
		}
		for _, n := range app.Needs {
			if _, optional := products[n]; optional && !slices.Contains(installed, n) && !slices.Contains(ids[:i], n) {
				return nil, nil, &Refused{"needs_app", fmt.Sprintf("%s needs %s, which is not installed.", app.Name["en"], n)}
			}
		}
		out = append(out, app)
	}
	return m, out, nil
}

// mediaAddress is the address people's devices send meetings' sound and picture to. It has to be a number: it is
// announced to them as it is. The one set before stays when none is given.
func (a Apps) mediaAddress(p map[string]string) (string, error) {
	v := p["mediaIP"]
	if v == "" {
		v, _ = settings.Get(filepath.Join(a.Updates.Dir, "config", "riwaq.env"), "MEET_MEDIA_IP")
	}
	ip, err := netip.ParseAddr(v)
	if err != nil || !ip.Is4() || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
		return "", &Refused{"bad_params", "Give the IPv4 address at which people reach this server for meetings."}
	}
	return ip.String(), nil
}

func (a Apps) check(_ context.Context, p map[string]string) error {
	for k := range p {
		if !slices.Contains([]string{"app", "host", "backup", "with", "mediaIP"}, k) {
			return &Refused{"bad_params", fmt.Sprintf("Unknown parameter %q.", k)}
		}
	}
	if b := p["backup"]; b != "" && b != "yes" && b != "no" {
		return &Refused{"bad_params", "Say yes or no to the backup."}
	}
	if _, _, err := a.chosen(p); err != nil {
		return err
	}
	if p["app"] == "meet" {
		if _, err := a.mediaAddress(p); err != nil {
			return err
		}
	} else if p["mediaIP"] != "" {
		return &Refused{"bad_params", "Only Meet takes an address for meetings."}
	}
	_, err := a.where(products[p["app"]], p["host"])
	return err
}

// InstallKind installs a product of the catalog: its images, its secrets, its database, its services, and then the
// services that work with it again, which pick it up from the settings. Each step leaves the same result when it runs
// again, so a failed installation is retried from the start, and an installed product is repaired the same way.
func (a Apps) InstallKind() Kind {
	return Kind{
		Steps:      []string{"verify", "backup", "download", "secrets", "database", "start", "connect", "test"},
		Repeatable: true,
		Check:      a.check,
		Run:        a.install,
	}
}

// update writes the settings that are not yet as they should be.
func (a Apps) update(set map[string]string) error {
	env := filepath.Join(a.Updates.Dir, "config", "riwaq.env")
	for k, v := range set {
		if old, _ := settings.Get(env, k); old == v {
			delete(set, k)
		}
	}
	if len(set) == 0 {
		return nil
	}
	return settings.Update(env, set)
}

// connect starts the installed products and then Admin, Portal and the web server again, those whose settings changed:
// Admin registers a product and makes its sign-in client when it starts with its address; Portal lists its health; the
// web server routes its address.
func (a Apps) connect(ctx context.Context, r *Run, m *release.Manifest, apps []string) error {
	var services [][]string
	for _, app := range m.Catalog {
		if slices.Contains(apps, app.ID) {
			services = append(services, app.Services)
		}
	}
	for _, s := range append(services, []string{"admin"}, []string{"portal"}, []string{"caddy"}) {
		if err := a.up(ctx, r, s...); err != nil {
			return err
		}
	}
	return nil
}

// Compose's words for a service that did not come up: "container riwaq-meet-relay-1 is unhealthy" or "exited (1)".
var fallen = regexp.MustCompile(`container riwaq-([a-z][a-z-]*)-\d+ (?:is unhealthy|exited \(\d+\))`)

// up starts services. What the administrator can look at or put right is said plainly: a port of the server that
// something else holds, and which service did not come up.
func (a Apps) up(ctx context.Context, r *Run, services ...string) error {
	taken, down := false, ""
	err := a.Updates.Compose.Up(ctx, func(s string) {
		r.Log("info", "%s", s)
		taken = taken || strings.Contains(s, "port is already allocated") || strings.Contains(s, "address already in use") || strings.Contains(s, "ports are not available")
		if g := fallen.FindStringSubmatch(s); g != nil {
			down = g[1]
		}
	}, services...)
	if err != nil && taken {
		return &Refused{"port_taken", "Another program on this server holds a port that is needed. The log names it. Stop that program, then try again."}
	}
	if err != nil && down != "" {
		return &Refused{"not_healthy", fmt.Sprintf("The service %s does not start as it should. Its own log, in Admin under Monitoring, says why.", down)}
	}
	return err
}

func (a Apps) install(ctx context.Context, r *Run) error {
	r.Step("verify", "")
	id := r.Params["app"]
	m, chosen, err := a.chosen(r.Params)
	if err != nil {
		return err
	}
	name := chosen[0].Name["en"]
	to, err := a.where(products[id], r.Params["host"])
	if err != nil {
		return err
	}
	mediaIP := ""
	if id == "meet" {
		if mediaIP, err = a.mediaAddress(r.Params); err != nil {
			return err
		}
	}
	r.Log("info", "%s comes with Riwaq %s, whose signature is valid", name, m.Version)
	if to.url != "" {
		r.Log("info", "It will be at %s", to.url)
	}

	r.Step("backup", "")
	if err := a.backup(ctx, r, "Before installing "+name); err != nil {
		return err
	}

	r.Step("download", "")
	var components []string
	for _, app := range chosen {
		for _, c := range m.AppImages(app) {
			if !slices.Contains(components, c) {
				components = append(components, c)
			}
		}
	}
	if err := a.Updates.fetch(ctx, r, m, components); err != nil {
		return err
	}

	r.Step("secrets", "")
	secrets := filepath.Join(a.Updates.Dir, "secrets", "secrets.env")
	made := 0
	for _, app := range chosen {
		n, err := generate(secrets, products[app.ID])
		if err != nil {
			return err
		}
		made += n
	}
	r.Log("info", "%d secrets made for %s, none shown", made, name)

	r.Step("database", "")
	pg := Postgres{Docker: a.Updates.Docker}
	for _, app := range chosen {
		p := products[app.ID]
		if p.database == "" {
			continue
		}
		owner, _ := settings.Get(secrets, p.ownerSecret)
		user, _ := settings.Get(secrets, p.appSecret)
		if err := pg.Roles(ctx, map[string]string{p.owner: owner, p.app: user}); err != nil {
			return err
		}
		if err := pg.Database(ctx, p.database, p.owner, p.app); err != nil {
			return err
		}
		r.Log("info", "Database %s is ready", p.database)
	}

	r.Step("start", "")
	apps := a.Updates.installedApps()
	for _, app := range chosen {
		if !slices.Contains(apps, app.ID) {
			apps = append(apps, app.ID)
		}
	}
	set := wiring(apps)
	set["RIWAQ_APPS"] = strings.Join(apps, ",")
	if to.url != "" {
		p := products[id]
		health, _ := settings.Get(filepath.Join(a.Updates.Dir, "config", "riwaq.env"), "RIWAQ_APP_HEALTH")
		set[p.urlSetting], set[p.hostSetting] = to.url, to.host
		set["RIWAQ_APP_HEALTH"] = withEntry(health, id, "http://"+chosen[0].Services[0]+":8080/readyz")
	}
	if mediaIP != "" {
		set["MEET_MEDIA_IP"] = mediaIP
	}
	for _, c := range components {
		set[images[c]] = local(c, m.Version)
	}
	if err := a.update(set); err != nil {
		return err
	}
	for _, app := range chosen {
		if err := a.up(ctx, r, app.Services...); err != nil {
			return err
		}
	}

	r.Step("connect", "")
	if err := a.connect(ctx, r, m, apps); err != nil {
		return err
	}

	r.Step("test", "")
	var services []string
	for _, app := range chosen {
		services = append(services, app.Services...)
	}
	if err := a.Updates.Healthy(ctx, services); err != nil {
		return &Refused{"not_healthy", name + " was installed but does not run as it should: " + err.Error() + ". Its log says why."}
	}
	if slices.Contains(apps, "meet") && !slices.Contains([]string{"drive"}, id) {
		a.tryMedia(ctx, r)
	}
	r.Log("info", "%s is installed. Give people access in Apps.", name)
	return nil
}

// tryMedia asks Meet whether the ports of meetings answer at the address people use. What it can't reach from inside
// is a warning, not a failure: many networks don't lead a server back to its own public address.
func (a Apps) tryMedia(ctx context.Context, r *Run) {
	reached, missed := 0, 0
	err := a.Updates.Compose.Run(ctx, func(s string) {
		switch {
		case strings.HasSuffix(s, " ok"):
			reached++
			r.Log("info", "Reached: %s", strings.TrimSuffix(s, " ok"))
		case strings.HasPrefix(s, "media ") || strings.HasPrefix(s, "relay "):
			missed++
			r.Log("warn", "Not reached from this server: %s", s)
		}
	}, "meet", "media")
	switch {
	case err != nil:
		r.Log("warn", "The ports of meetings could not be tried: %v", err)
	case missed > 0:
		r.Log("warn", "Check from another network that these ports are open to this server. Meetings work without them only for people nearby.")
	case reached > 0:
		r.Log("info", "The ports answer from inside this server. A firewall in front of it can still close them to people outside.")
	}
}

// backup takes one first when it was asked for.
func (a Apps) backup(ctx context.Context, r *Run, note string) error {
	if r.Params["backup"] != "yes" {
		r.Log("info", "No backup was asked for")
		return nil
	}
	d, err := a.Updates.Backups.Create(ctx, nil, backup.Everything, backup.Manual, "", note)
	if err != nil {
		return &Refused{"backup_failed", "The backup failed, so nothing was changed: " + err.Error()}
	}
	d.OpID = r.ID()
	_ = a.Updates.Backups.Store.Save(d)
	r.Log("info", "Backup %s taken and checked (%d MB)", d.ID, d.Size>>20)
	return nil
}

// RemoveKind stops a product and takes it out of the installation, with the parts that need it. Its data stays, for
// when it is installed again, unless data=delete says otherwise.
func (a Apps) RemoveKind() Kind {
	return Kind{
		Steps:      []string{"verify", "backup", "disconnect", "stop", "data"},
		Repeatable: true,
		Check: func(_ context.Context, p map[string]string) error {
			for k := range p {
				if k != "app" && k != "data" && k != "backup" {
					return &Refused{"bad_params", fmt.Sprintf("Unknown parameter %q.", k)}
				}
			}
			if p["data"] != "keep" && p["data"] != "delete" {
				return &Refused{"bad_params", "Say whether its data is kept or deleted."}
			}
			if b := p["backup"]; b != "" && b != "yes" && b != "no" {
				return &Refused{"bad_params", "Say yes or no to the backup."}
			}
			if !products[p["app"]].removable {
				return &Refused{"not_removable", "This app can't be removed."}
			}
			if !slices.Contains(a.Updates.installedApps(), p["app"]) {
				return &Refused{"not_installed", "This app is not installed."}
			}
			return nil
		},
		Run: a.remove,
	}
}

// leaving are the app and the installed parts that need it, the last ones first.
func leaving(m *release.Manifest, installed []string, id string) []release.App {
	gone := []string{id}
	var out []release.App
	for _, app := range m.Catalog { // a release lists an app after what it needs
		if app.ID == id || slices.Contains(installed, app.ID) && slices.ContainsFunc(app.Needs, func(n string) bool { return slices.Contains(gone, n) }) {
			gone = append(gone, app.ID)
			out = append([]release.App{app}, out...)
		}
	}
	return out
}

func (a Apps) remove(ctx context.Context, r *Run) error {
	r.Step("verify", "")
	m, app, err := a.catalogApp(r.Params["app"])
	if err != nil {
		return err
	}
	installed := a.Updates.installedApps()
	going := leaving(m, installed, app.ID)
	for _, g := range going {
		r.Log("info", "%s is removed", g.Name["en"])
	}

	r.Step("backup", "")
	if err := a.backup(ctx, r, "Before removing "+app.Name["en"]); err != nil {
		return err
	}

	// First nothing leads to it any more, then it stops. The list of apps is written last, so that a removal cut
	// short in the middle is still one of an installed app and can be run again.
	r.Step("disconnect", "")
	env := filepath.Join(a.Updates.Dir, "config", "riwaq.env")
	stay := slices.DeleteFunc(slices.Clone(installed), func(id string) bool {
		return slices.ContainsFunc(going, func(g release.App) bool { return g.ID == id })
	})
	set := wiring(stay)
	health, _ := settings.Get(env, "RIWAQ_APP_HEALTH")
	for _, g := range going {
		if p := products[g.ID]; p.urlSetting != "" {
			set[p.urlSetting], set[p.hostSetting] = "", ""
			health = withoutEntry(health, g.ID)
		}
	}
	set["RIWAQ_APP_HEALTH"] = health
	if err := a.update(set); err != nil {
		return err
	}
	if err := a.connect(ctx, r, m, stay); err != nil {
		return err
	}

	r.Step("stop", "")
	for _, g := range going {
		if err := a.Updates.Compose.Remove(ctx, a.Updates.log(r), g.ID, g.Services...); err != nil {
			return err
		}
	}
	if err := a.update(map[string]string{"RIWAQ_APPS": strings.Join(stay, ",")}); err != nil {
		return err
	}
	// The web server decides by the list which parts are routed.
	if err := a.up(ctx, r, "caddy"); err != nil {
		return err
	}
	r.Log("info", "Its services are stopped and removed")

	r.Step("data", "")
	if r.Params["data"] != "delete" {
		r.Log("info", "Its data is kept. Installing it again brings it back.")
		return nil
	}
	secrets := filepath.Join(a.Updates.Dir, "secrets", "secrets.env")
	for _, g := range going {
		p := products[g.ID]
		if p.database != "" {
			if err := (Postgres{Docker: a.Updates.Docker}).Drop(ctx, p.database, p.owner, p.app); err != nil {
				return err
			}
			r.Log("info", "Database %s is deleted", p.database)
		}
		for _, v := range p.volumes {
			if err := a.Updates.Docker.RemoveVolume(ctx, v); err != nil {
				return err
			}
			r.Log("info", "Volume %s is deleted", v)
		}
		// Keys of data that is gone open nothing. A new installation makes new ones.
		blank := map[string]string{}
		for _, k := range append(slices.Clone(p.passwords), p.keys...) {
			if v, _ := settings.Get(secrets, k); v != "" {
				blank[k] = ""
			}
		}
		if len(blank) > 0 {
			if err := settings.Update(secrets, blank); err != nil {
				return err
			}
		}
	}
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

// withoutEntry takes id=value out of such a list.
func withoutEntry(list, id string) string {
	var out []string
	for e := range strings.SplitSeq(list, ",") {
		if e = strings.TrimSpace(e); e != "" && !strings.HasPrefix(e, id+"=") {
			out = append(out, e)
		}
	}
	return strings.Join(out, ",")
}

// withEntry sets id=value in a list "id=value,...", keeping the other entries.
func withEntry(list, id, value string) string {
	if list = withoutEntry(list, id); list != "" {
		list += ","
	}
	return list + id + "=" + value
}
