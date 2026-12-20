package agent

import (
	"context"
	"errors"
	"net/url"
	"regexp"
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
	// single-domain: a product lives under its path at Address. subdomains: it needs an address of its own,
	// Suggested is one under the same domain as Portal.
	Layout    string       `json:"layout"`
	Address   string       `json:"address,omitempty"`
	Suggested string       `json:"suggested,omitempty"`
	Apps      []CatalogApp `json:"apps"`
	// The latest installation, running or ended.
	Last *Operation `json:"last"`
}

// Layout tells the Application Center where products are reached: Admin's own address says which layout the
// installation has (under /admin on the shared domain, or a domain of its own).
func (s *Admin) layout() (layout, address, suggested string) {
	admin, err1 := url.Parse(s.AdminURL)
	portal, err2 := url.Parse(s.PortalURL)
	if err1 != nil || err2 != nil || portal.Host == "" {
		return "", "", ""
	}
	if strings.TrimRight(admin.Path, "/") == "/admin" {
		return "single-domain", portal.Scheme + "://" + portal.Host, ""
	}
	host := portal.Hostname()
	if _, parent, ok := strings.Cut(host, "."); ok && strings.Contains(parent, ".") {
		suggested = "drive." + parent
	}
	return "subdomains", "", suggested
}

func (s *Admin) Catalog(ctx context.Context, a *authz.Actor) (CatalogView, error) {
	if err := whole(a, "apps", authz.View); err != nil {
		return CatalogView{}, err
	}
	out := CatalogView{Apps: []CatalogApp{}}
	out.Layout, out.Address, out.Suggested = s.layout()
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
		out.Apps = append(out.Apps, CatalogApp{App: app, Version: c.Version, Size: size, Installed: err == nil})
	}
	if r, err := s.c.Resources(ctx); err == nil {
		out.Resources = &r
	}
	if ops, err := s.c.Operations(ctx, "app.install", "", 1); err == nil && len(ops) > 0 {
		out.Last = &ops[0]
	}
	return out, nil
}

var catalogID = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)

// InstallApp asks the Agent to install a product of the catalog. The Agent checks everything again: the release's
// signature, the product, the address against the layout and the certificate.
func (s *Admin) InstallApp(ctx context.Context, a *authz.Actor, id, host string, backup bool, key uuid.UUID) (Operation, error) {
	if err := whole(a, "apps", authz.Create); err != nil {
		return Operation{}, err
	}
	// A backup first is a backup like any other: it needs the right to make one.
	if backup {
		if err := whole(a, "backup", authz.Create); err != nil {
			return Operation{}, err
		}
	}
	if !catalogID.MatchString(id) {
		return Operation{}, httpx.ErrNotFound
	}
	if err := needKey(key); err != nil {
		return Operation{}, err
	}
	params := map[string]string{"app": id, "backup": "no"}
	if backup {
		params["backup"] = "yes"
	}
	if host = strings.ToLower(strings.TrimSpace(host)); host != "" {
		params["host"] = host
	}
	op, err := s.c.Start(ctx, "app.install", params, key, by(a))
	return op, s.recordApp(ctx, a, id, op, err, map[string]any{"host": host, "backup": backup})
}

func (s *Admin) recordApp(ctx context.Context, a *authz.Actor, id string, op Operation, err error, extra map[string]any) error {
	return s.recordAs(ctx, a, "app.install", "installed_app", id, op, err, extra)
}
