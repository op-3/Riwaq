package agent

import (
	"context"
	"errors"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/agent/release"
	"riwaq/common/httpx"
)

// The Application Center: the products the installed release can install, read from its verified manifest
// through the Agent, and their installation by the Agent.

// CatalogApp is one product of the catalog as Admin shows it.
type CatalogApp struct {
	release.App
	Version   string `json:"version"`
	Size      int64  `json:"size"` // bytes to download when its image is not on the server yet
	Installed bool   `json:"installed"`
	// The address offered for it in the layout with an address per product. A part has none.
	Suggested string `json:"suggested,omitempty"`
}

type CatalogView struct {
	Agent Connection `json:"agent"`
	// The installed release the catalog comes from.
	Release *struct {
		Version   string    `json:"version"`
		Published time.Time `json:"published"`
	} `json:"release"`
	Requirements release.Requirements `json:"requirements"`
	Resources    *Resources           `json:"resources"`
	// single-domain: a product lives under its path at Address. subdomains: it needs an address of its own; each app
	// suggests one under the same domain as Portal.
	Layout  string       `json:"layout"`
	Address string       `json:"address,omitempty"`
	Apps    []CatalogApp `json:"apps"`
	// Where people's devices would send the sound and picture of meetings: what this server's own name leads to, when
	// it can be looked up. The person who installs Meet confirms or corrects it.
	MediaAddress string `json:"mediaAddress,omitempty"`
	// The latest installation or removal, running or ended.
	Last *Operation `json:"last"`
}

// Layout tells the Application Center where products are reached: Admin's own address says which layout the
// installation has (under /admin on the shared domain, or a domain of its own).
func (s *Admin) layout() (layout, address, parent string) {
	admin, err1 := url.Parse(s.AdminURL)
	portal, err2 := url.Parse(s.PortalURL)
	if err1 != nil || err2 != nil || portal.Host == "" {
		return "", "", ""
	}
	if strings.TrimRight(admin.Path, "/") == "/admin" {
		return "single-domain", portal.Scheme + "://" + portal.Host, ""
	}
	if _, p, ok := strings.Cut(portal.Hostname(), "."); ok && strings.Contains(p, ".") {
		parent = p
	}
	return "subdomains", "", parent
}

// mediaAddress looks up the server's own name, for a moment only.
func (s *Admin) mediaAddress(ctx context.Context) string {
	u, err := url.Parse(s.PortalURL)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", u.Hostname())
	if err != nil {
		return ""
	}
	for _, ip := range ips {
		if ip = ip.Unmap(); !ip.IsLoopback() && !ip.IsUnspecified() {
			return ip.String()
		}
	}
	return ""
}

func (s *Admin) Catalog(ctx context.Context, a *authz.Actor) (CatalogView, error) {
	if err := whole(a, "apps", authz.View); err != nil {
		return CatalogView{}, err
	}
	out := CatalogView{Apps: []CatalogApp{}}
	var parent string
	out.Layout, out.Address, parent = s.layout()
	// Without the Agent there is no verified catalog, and nothing could install a product: the page says so.
	var err error
	if out.Agent, _, err = s.connection(ctx); err != nil || out.Agent.State != "connected" {
		return out, err
	}
	st, err := s.c.Status(ctx)
	if err != nil {
		return out, err
	}
	if st.Release == nil {
		return out, nil
	}
	out.Release = &struct {
		Version   string    `json:"version"`
		Published time.Time `json:"published"`
	}{st.Release.Version, st.Release.Published}
	out.Requirements = st.Release.Requirements
	q := db.New(s.pool)
	for _, app := range st.Release.Catalog {
		c := st.Release.Components[app.Component]
		// The download is every image it runs, Drive's document converter included.
		var size int64
		for _, name := range app.Images() {
			size += st.Release.Components[name].Size
		}
		_, err := q.GetInstalled(ctx, app.ID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return out, err
		}
		view := CatalogApp{App: app, Version: c.Version, Size: size, Installed: err == nil || slices.Contains(st.Release.Apps, app.ID)}
		if parent != "" && app.Path != "/" {
			view.Suggested = app.ID + "." + parent
		}
		out.Apps = append(out.Apps, view)
		if app.ID == "meet" {
			out.MediaAddress = s.mediaAddress(ctx)
		}
	}
	if r, err := s.c.Resources(ctx); err == nil {
		out.Resources = &r
	}
	for _, kind := range []string{"app.install", "app.remove"} {
		if ops, err := s.c.Operations(ctx, kind, "", 1); err == nil && len(ops) > 0 && (out.Last == nil || ops[0].CreatedAt.After(out.Last.CreatedAt)) {
			out.Last = &ops[0]
		}
	}
	return out, nil
}

var catalogID = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)

// AppInput is how a product is installed: with an address of its own or none, the optional parts wanted with it, for
// Meet the address of its media, and whether to back up first.
type AppInput struct {
	Host         string    `json:"host"`
	With         []string  `json:"with"`
	MediaAddress string    `json:"mediaAddress"`
	Backup       bool      `json:"backup"`
	Key          uuid.UUID `json:"key"`
}

// InstallApp asks the Agent to install a product of the catalog, or an optional part of one, or to repair one that is
// installed. The Agent checks everything again: the release's signature, the products and what they need, the address
// against the layout and the certificate.
func (s *Admin) InstallApp(ctx context.Context, a *authz.Actor, id string, in AppInput) (Operation, error) {
	if err := s.mayChangeApps(a, authz.Create, in.Backup); err != nil {
		return Operation{}, err
	}
	for _, x := range append([]string{id}, in.With...) {
		if !catalogID.MatchString(x) {
			return Operation{}, httpx.ErrNotFound
		}
	}
	if err := needKey(in.Key); err != nil {
		return Operation{}, err
	}
	params := map[string]string{"app": id, "backup": yesNo(in.Backup)}
	host, media := strings.ToLower(strings.TrimSpace(in.Host)), strings.TrimSpace(in.MediaAddress)
	for k, v := range map[string]string{"host": host, "with": strings.Join(in.With, ","), "mediaIP": media} {
		if v != "" {
			params[k] = v
		}
	}
	op, err := s.c.Start(ctx, "app.install", params, in.Key, by(a))
	return op, s.recordAs(ctx, a, "app.install", "installed_app", id, op, err, map[string]any{"host": host, "with": in.With, "backup": in.Backup})
}

// RemoveApp asks the Agent to stop a product and take it out of the installation. Its data is kept unless its deletion
// is asked for, which can't be undone and therefore needs a recent sign-in.
func (s *Admin) RemoveApp(ctx context.Context, a *authz.Actor, id string, deleteData, backup bool, key uuid.UUID) (Operation, error) {
	if err := s.mayChangeApps(a, authz.Delete, backup); err != nil {
		return Operation{}, err
	}
	if deleteData && time.Since(a.AuthTime) > authz.FreshFor {
		return Operation{}, errStale
	}
	if !catalogID.MatchString(id) {
		return Operation{}, httpx.ErrNotFound
	}
	if err := needKey(key); err != nil {
		return Operation{}, err
	}
	data := "keep"
	if deleteData {
		data = "delete"
	}
	op, err := s.c.Start(ctx, "app.remove", map[string]string{"app": id, "data": data, "backup": yesNo(backup)}, key, by(a))
	return op, s.recordAs(ctx, a, "app.remove", "installed_app", id, op, err, map[string]any{"data": data, "backup": backup})
}

// mayChangeApps: a backup first is a backup like any other, so it needs the right to make one.
func (s *Admin) mayChangeApps(a *authz.Actor, action authz.Action, backup bool) error {
	if err := whole(a, "apps", action); err != nil {
		return err
	}
	if backup {
		return whole(a, "backup", authz.Create)
	}
	return nil
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
