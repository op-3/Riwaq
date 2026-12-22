package ops

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"riwaq/agent/internal/backup"
	"riwaq/agent/internal/host"
	"riwaq/agent/internal/settings"
	"riwaq/agent/release"
)

// UpdateDocker is what updates need from Docker.
type UpdateDocker interface {
	BackupDocker
	Pull(ctx context.Context, ref string, progress func(string)) error
	Load(ctx context.Context, tar io.Reader, progress func(string)) error
	Tag(ctx context.Context, id, local string) error
	RemoveVolume(ctx context.Context, name string) error
	Version(ctx context.Context) (string, error)
	Helper(ctx context.Context, image string, cmd, env, binds []string) error
}

// UpdateCompose is what updates need from Docker Compose.
type UpdateCompose interface {
	Compose
	Run(ctx context.Context, log func(string), service string, args ...string) error
}

// Updates holds the operations that change Riwaq's version.
type Updates struct {
	Dir       string // /opt/riwaq
	Backups   Backups
	Docker    UpdateDocker
	Compose   UpdateCompose
	Keys      func() ([]release.Key, error)
	Resources func() host.Resources
	Now       func() time.Time
	Project   string // for the helper that replaces the Agent
	Untouched []string
}

var versionParam = regexp.MustCompile(`^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}(-[0-9A-Za-z.-]{1,40})?$`)

func (u Updates) releases() string { return filepath.Join(u.Dir, "state", "releases") }
func (u Updates) staged() string   { return filepath.Join(u.Dir, "run", "upload", "release") }

// Manifest returns a release this server knows, after checking its signature: one imported from an offline package
// or one Admin downloaded from GitHub and left for the Agent.
func (u Updates) Manifest(version string) (*release.Manifest, []byte, []byte, error) {
	if !versionParam.MatchString(version) {
		return nil, nil, nil, &Refused{"bad_params", "Name a version."}
	}
	keys, err := u.Keys()
	if err != nil || len(keys) == 0 {
		return nil, nil, nil, &Refused{"no_keys", "This build of Riwaq trusts no release key, so it installs no release."}
	}
	for _, dir := range []string{u.releases(), u.staged()} {
		body, err1 := readSmall(filepath.Join(dir, version+".json"), release.MaxManifest)
		sig, err2 := readSmall(filepath.Join(dir, version+".json.sig"), 4096)
		if err1 != nil || err2 != nil {
			continue
		}
		m, err := release.Verify(body, sig, keys, u.Now())
		if err != nil {
			return nil, nil, nil, &Refused{"bad_signature", "The release manifest is not authentic: " + err.Error()}
		}
		if m.Version != version {
			return nil, nil, nil, &Refused{"bad_signature", "The manifest describes another version."}
		}
		return m, body, sig, nil
	}
	return nil, nil, nil, &Refused{"unknown_release", "This server has no manifest of that version. Check for updates or import its offline package."}
}

// readSmall reads a plain file of at most limit bytes; a link or anything else is refused.
func readSmall(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("not a plain file of a sensible size")
	}
	return os.ReadFile(path)
}

// keep records a verified manifest among the releases this server knows.
func (u Updates) keep(m *release.Manifest, body, sig []byte) error {
	if err := os.MkdirAll(u.releases(), 0o755); err != nil {
		return err
	}
	if err := write(filepath.Join(u.releases(), m.Version+".json"), body, 0o644); err != nil {
		return err
	}
	return write(filepath.Join(u.releases(), m.Version+".json.sig"), sig, 0o644)
}

// local is the Agent's own name for a component's image of a version.
func local(component, version string) string { return "riwaq/" + component + ":" + version }

// installedApps are the products installed from the Application Center.
func (u Updates) installedApps() []string {
	v, _ := settings.Get(filepath.Join(u.Dir, "config", "riwaq.env"), "RIWAQ_APPS")
	var out []string
	for _, a := range strings.Split(v, ",") {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	return out
}

// wanted are the components this installation runs: the core and the products installed.
// InstalledApps are the products of the installation in dir, and their optional parts.
func InstalledApps(dir string) []string { return (Updates{Dir: dir}).installedApps() }

func (u Updates) wanted(m *release.Manifest) []string {
	out := []string{"admin", "agent", "keycloak", "portal"}
	for _, app := range m.Catalog {
		if slices.Contains(u.installedApps(), app.ID) {
			for _, c := range m.AppImages(app) {
				if !slices.Contains(out, c) {
					out = append(out, c)
				}
			}
		}
	}
	return out
}

// fetch makes sure Docker holds each image with exactly the content the manifest names, by digest from the
// registry when it is not there yet, and gives it the Agent's local name.
func (u Updates) fetch(ctx context.Context, r *Run, m *release.Manifest, components []string) error {
	for _, c := range components {
		comp, ok := m.Image(c)
		if !ok {
			return &Refused{"bad_release", fmt.Sprintf("The release has no %s.", c)}
		}
		name := local(c, m.Version)
		if id, err := u.Docker.ImageID(ctx, name); err == nil && slices.Contains(comp.IDs(), id) {
			r.Log("info", "%s %s is already on this server", c, comp.Version)
			continue
		}
		if _, ok := u.held(ctx, comp); !ok {
			r.Log("info", "Downloading %s %s (%d MB)", c, comp.Version, comp.Size>>20)
			if err := u.Docker.Pull(ctx, comp.Image, func(s string) { r.Log("info", "%s", s) }); err != nil {
				return &Refused{"download_failed", fmt.Sprintf("%s could not be downloaded: %v", c, err)}
			}
		}
		id, ok := u.held(ctx, comp)
		if !ok {
			return &Refused{"digest_mismatch", fmt.Sprintf("The image of %s does not have the content the signed release names.", c)}
		}
		if err := u.Docker.Tag(ctx, id, name); err != nil {
			return err
		}
	}
	return nil
}

// held is the ID under which Docker holds the component's image with the content the release names.
func (u Updates) held(ctx context.Context, comp release.Component) (string, bool) {
	for _, id := range comp.IDs() {
		if got, err := u.Docker.ImageID(ctx, id); err == nil && got == id {
			return id, true
		}
	}
	return "", false
}

// journal is the record of an update in progress, kept so that a failure or an interrupted Agent can put the
// previous version back.
type journal struct {
	Op       string            `json:"op"`
	From     string            `json:"from"`
	To       string            `json:"to"`
	Backup   string            `json:"backup"`
	Phase    string            `json:"phase"` // applying, migrated, started, done, restored
	Env      map[string]string `json:"env"`   // the image settings before
	Files    []string          `json:"files"` // the deployment files saved before
	Stopped  []string          `json:"stopped"`
	Migrated bool              `json:"migrated"`
}

func (u Updates) journalDir(op string) string { return filepath.Join(u.Dir, "state", "updates", op) }

func (u Updates) saveJournal(j journal) error {
	raw, _ := json.MarshalIndent(j, "", "  ")
	return write(filepath.Join(u.journalDir(j.Op), "journal.json"), raw, 0o600)
}

func (u Updates) loadJournal(op string) (journal, bool) {
	raw, err := os.ReadFile(filepath.Join(u.journalDir(op), "journal.json"))
	if err != nil {
		return journal{}, false
	}
	var j journal
	return j, json.Unmarshal(raw, &j) == nil
}

// deployFiles are the installation's files a release replaces.
func (u Updates) deployFiles() []string {
	out := []string{"compose.yaml", "release.json", "release.json.sig", "postgres/init.sh", "caddy/maintenance/index.html", "prometheus/prometheus.yml"}
	names, _ := filepath.Glob(filepath.Join(u.Dir, "caddy", "*.caddy"))
	for _, n := range names {
		out = append(out, "caddy/"+filepath.Base(n))
	}
	return out
}

// ApplyKind updates Riwaq to a release. It is repeatable: when the Agent stops in the middle, it starts again and
// first puts the previous version back.
func (u Updates) ApplyKind() Kind {
	return Kind{
		Steps:      []string{"verify", "check", "backup", "download", "maintenance", "apply", "migrate", "start", "health", "finish"},
		Repeatable: true,
		Check: func(_ context.Context, p map[string]string) error {
			if len(p) != 1 || !versionParam.MatchString(p["version"]) {
				return &Refused{"bad_params", "Name the version."}
			}
			m, _, _, err := u.Manifest(p["version"])
			if err != nil {
				return err
			}
			return u.canUpdate(m)
		},
		Run: u.apply,
	}
}

func (u Updates) canUpdate(m *release.Manifest) error {
	err := m.CanUpdate(installedVersion(u.Dir))
	var r *release.Refused
	if errors.As(err, &r) {
		return &Refused{r.Code, r.Detail}
	}
	return err
}

func (u Updates) apply(ctx context.Context, r *Run) error {
	// An update the Agent was in the middle of when it stopped is undone first, never continued blindly.
	if j, ok := u.loadJournal(r.ID()); ok && j.Phase != "done" && j.Phase != "restored" {
		r.Log("warn", "The Agent stopped during this update. Riwaq %s is put back.", j.From)
		return u.rollback(ctx, r, j, errors.New("the Agent was interrupted"))
	}
	r.Step("verify", "")
	m, body, sig, err := u.Manifest(r.Params["version"])
	if err != nil {
		return err
	}
	if err := u.canUpdate(m); err != nil {
		return err
	}
	from := installedVersion(u.Dir)
	r.Log("info", "Riwaq %s, published %s, is authentic (commit %s). Updating from %s.", m.Version, m.Published.Format(time.DateOnly), m.Commit[:12], from)
	if err := u.keep(m, body, sig); err != nil {
		return err
	}

	r.Step("check", from) // the version being replaced, for the page that follows the update
	if err := u.requirements(ctx, r, m); err != nil {
		return err
	}

	r.Step("backup", "")
	d, err := u.Backups.Create(ctx, nil, backup.Everything, backup.Update, "", "Before the update to "+m.Version)
	if err != nil {
		return &Refused{"backup_failed", "The backup before the update failed, so nothing was changed: " + err.Error()}
	}
	d.OpID = r.ID()
	_ = u.Backups.Store.Save(d)
	r.Log("info", "Backup %s taken and checked (%d MB)", d.ID, d.Size>>20)

	r.Step("download", "")
	components := u.wanted(m)
	if err := u.fetch(ctx, r, m, components); err != nil {
		return err
	}

	r.Step("maintenance", "")
	j := journal{Op: r.ID(), From: from, To: m.Version, Backup: d.ID, Phase: "applying", Env: map[string]string{}}
	env := filepath.Join(u.Dir, "config", "riwaq.env")
	for _, c := range components {
		v, _ := settings.Get(env, images[c])
		j.Env[images[c]] = v
	}
	saved := filepath.Join(u.journalDir(r.ID()), "previous")
	for _, f := range u.deployFiles() {
		raw, err := os.ReadFile(filepath.Join(u.Dir, filepath.FromSlash(f)))
		if errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(saved, f)), 0o700); err != nil {
			return err
		}
		if err := write(filepath.Join(saved, filepath.FromSlash(f)), raw, 0o600); err != nil {
			return err
		}
		j.Files = append(j.Files, f)
	}
	services, err := u.Docker.Services(ctx)
	if err != nil {
		return err
	}
	for _, s := range services {
		if !slices.Contains(u.Untouched, s.Name) && s.State != "stopped" {
			j.Stopped = append(j.Stopped, s.Name)
		}
	}
	if err := u.saveJournal(j); err != nil {
		return err
	}
	for _, s := range j.Stopped {
		if err := u.Docker.Stop(ctx, s, 30*time.Second); err != nil {
			return u.rollback(ctx, r, j, fmt.Errorf("%s did not stop: %w", s, err))
		}
	}
	r.Log("info", "Stopped %s; people see the maintenance page", strings.Join(j.Stopped, ", "))

	r.Step("apply", "")
	if err := u.write(m, body, sig, components); err != nil {
		return u.rollback(ctx, r, j, err)
	}
	r.Log("info", "Deployment files and image names of %s written", m.Version)
	// Secrets that a newer version needs and an older installation lacks; none is ever replaced.
	if made, err := generate(filepath.Join(u.Dir, "secrets", "secrets.env"), core); err != nil {
		return u.rollback(ctx, r, j, err)
	} else if made > 0 {
		r.Log("info", "%d secrets made, none shown", made)
	}

	r.Step("migrate", "")
	j.Migrated, j.Phase = true, "migrated"
	if err := u.saveJournal(j); err != nil {
		return u.rollback(ctx, r, j, err)
	}
	for _, c := range components {
		if comp := m.Components[c]; comp.Migrations != nil {
			r.Log("info", "Migrating %s to %d", comp.Migrations.Database, comp.Migrations.Latest)
			if err := u.Compose.Run(ctx, func(s string) { r.Log("info", "%s", s) }, c, "migrate"); err != nil {
				return u.rollback(ctx, r, j, fmt.Errorf("the migration of %s failed: %w", comp.Migrations.Database, err))
			}
		}
	}

	r.Step("start", "")
	start := j.Stopped
	for _, s := range coreServices {
		if !slices.Contains(start, s) {
			start = append(start, s) // a service the installation did not run before, such as Prometheus
		}
	}
	if err := u.Compose.Up(ctx, func(s string) { r.Log("info", "%s", s) }, start...); err != nil {
		return u.rollback(ctx, r, j, err)
	}
	j.Phase = "started"
	_ = u.saveJournal(j)

	r.Step("health", "")
	if err := u.healthy(ctx, j.Stopped); err != nil {
		return u.rollback(ctx, r, j, err)
	}
	r.Log("info", "Every service of %s is running and healthy", m.Version)

	r.Step("finish", "")
	j.Phase = "done"
	if err := u.saveJournal(j); err != nil {
		return err
	}
	// The Agent is replaced last, by a helper, after this operation is recorded as done.
	if id, _ := u.Docker.ImageID(ctx, local("agent", m.Version)); id != "" && id != u.runningAgent(ctx) {
		r.Log("info", "Riwaq Agent %s starts in a moment and replaces this one", m.Version)
		go u.replaceAgent(m.Version, r.Hold())
	}
	return nil
}

func (u Updates) runningAgent(ctx context.Context) string {
	s, err := u.Docker.Service(ctx, "agent")
	if err != nil {
		return ""
	}
	return s.ImageID
}

// replaceAgent starts the helper a few seconds after the operation is recorded, so that the record is complete
// before this Agent is stopped.
// Until then nothing else may start; if the helper can't start, this Agent stays and the lock is let go.
func (u Updates) replaceAgent(version string, release func()) {
	time.Sleep(3 * time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	err := u.Docker.Helper(ctx, local("agent", version), []string{"replace"},
		[]string{"AGENT_PROJECT=" + u.Project, "AGENT_INSTALL_DIR=" + u.Dir, "AGENT_STATE=" + filepath.Join(u.Dir, "state", "agent")},
		[]string{"/var/run/docker.sock:/var/run/docker.sock", u.Dir + ":" + u.Dir})
	if err != nil {
		slogError("the helper that replaces the Agent did not start", err)
		release()
	}
}

// write puts the release's deployment files and image names in place.
func (u Updates) write(m *release.Manifest, body, sig []byte, components []string) error {
	for name, text := range m.Files {
		path := filepath.Join(u.Dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(name, ".sh") {
			mode = 0o755
		}
		if err := write(path, []byte(text), mode); err != nil {
			return err
		}
	}
	set := map[string]string{}
	for _, c := range components {
		set[images[c]] = local(c, m.Version)
	}
	if err := settings.Update(filepath.Join(u.Dir, "config", "riwaq.env"), set); err != nil {
		return err
	}
	// A release may give an installed product a secret it did not have: only the missing ones are made.
	for _, id := range u.installedApps() {
		if p, ok := products[id]; ok {
			if _, err := generate(filepath.Join(u.Dir, "secrets", "secrets.env"), p); err != nil {
				return err
			}
		}
	}
	if err := write(filepath.Join(u.Dir, "release.json"), body, 0o644); err != nil {
		return err
	}
	return write(filepath.Join(u.Dir, "release.json.sig"), sig, 0o644)
}

// Healthy waits up to five minutes for the services to run, healthy where they have a check.
func (u Updates) Healthy(ctx context.Context, names []string) error { return u.healthy(ctx, names) }

func (u Updates) healthy(ctx context.Context, names []string) error {
	deadline := time.Now().Add(5 * time.Minute)
	for {
		services, err := u.Docker.Services(ctx)
		if err != nil {
			return err
		}
		bad := ""
		for _, s := range services {
			if slices.Contains(names, s.Name) && s.State != "running" {
				bad = s.Name + " is " + s.State
			}
		}
		if bad == "" {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New(bad)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

// requirements refuses an update this server can't take.
func (u Updates) requirements(ctx context.Context, r *Run, m *release.Manifest) error {
	req := m.Requirements
	v, err := u.Docker.Version(ctx)
	if err != nil {
		return err
	}
	if release.Compare(dockerVersion(v), req.Docker+".0") < 0 {
		return &Refused{"docker_too_old", fmt.Sprintf("Riwaq %s needs Docker %s or later; this server has %s.", m.Version, req.Docker, v)}
	}
	if res := u.Resources(); res.CPU != nil && res.Memory != nil {
		if res.CPU.Cores < req.CPUs || int64(res.Memory.TotalBytes>>20) < req.MemoryMB {
			return &Refused{"too_small", fmt.Sprintf("Riwaq %s needs %d processors and %d MB of memory.", m.Version, req.CPUs, req.MemoryMB)}
		}
	}
	if space, err := backup.SpaceOf(u.Dir); err == nil && space.Free>>20 < req.DiskMB {
		return &Refused{"no_space", fmt.Sprintf("The update needs %d MB free on the installation's disk; %d MB are free.", req.DiskMB, space.Free>>20)}
	}
	services, err := u.Docker.Services(ctx)
	if err != nil {
		return err
	}
	for _, s := range services {
		if s.Name == "postgres" && s.State != "running" {
			return &Refused{"database_unavailable", "The database is not running."}
		}
	}
	r.Log("info", "Docker %s, enough processors, memory and disk", v)
	return nil
}

// dockerVersion keeps the numeric part of Docker's version ("27.3.1" from "27.3.1-ce").
func dockerVersion(v string) string {
	m := regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+`).FindString(v)
	if m == "" {
		return "0.0.0"
	}
	return m
}

// rollback puts the previous version back: its files and image names, and, once migrations may have run, its
// databases from the backup taken before. It reports success only when the previous version is healthy again.
func (u Updates) rollback(ctx context.Context, r *Run, j journal, cause error) error {
	r.Log("error", "The update failed: %v", cause)
	r.Log("warn", "Putting Riwaq %s back", j.From)
	saved := filepath.Join(u.journalDir(j.Op), "previous")
	undo := func() error {
		for _, f := range j.Files {
			raw, err := os.ReadFile(filepath.Join(saved, filepath.FromSlash(f)))
			if err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if strings.HasSuffix(f, ".sh") {
				mode = 0o755
			}
			if err := write(filepath.Join(u.Dir, filepath.FromSlash(f)), raw, mode); err != nil {
				return err
			}
		}
		if err := settings.Update(filepath.Join(u.Dir, "config", "riwaq.env"), j.Env); err != nil {
			return err
		}
		for _, s := range j.Stopped {
			if err := u.Docker.Stop(ctx, s, 30*time.Second); err != nil && !errors.Is(err, errNotRunning) {
				r.Log("warn", "%s: %v", s, err)
			}
		}
		if j.Migrated {
			r.Log("warn", "The databases may have been migrated: they are restored from backup %s", j.Backup)
			if err := u.Backups.restoreDatabases(ctx, r, j.Backup); err != nil {
				return err
			}
		}
		if err := u.Compose.Up(ctx, func(s string) { r.Log("info", "%s", s) }, j.Stopped...); err != nil {
			return err
		}
		return u.healthy(ctx, j.Stopped)
	}
	if err := undo(); err != nil {
		j.Phase = "rollback-failed"
		_ = u.saveJournal(j)
		return &Refused{"rollback_failed", fmt.Sprintf("The update to %s failed (%v), and putting %s back failed too (%v). Riwaq stays in maintenance. Restore backup %s from Backup > Restore.", j.To, cause, j.From, err, j.Backup)}
	}
	j.Phase = "restored"
	_ = u.saveJournal(j)
	r.Log("info", "Riwaq %s is back and healthy", j.From)
	return &Refused{"rolled_back", fmt.Sprintf("The update to %s failed: %v. Riwaq %s was put back and is healthy.", j.To, cause, j.From)}
}

var errNotRunning = errors.New("not running")

// ImportKind reads an offline package: a signed manifest and the images it names. Nothing is extracted to disk:
// the manifest is read into memory and checked first, and the images stream straight into Docker, which keeps
// only what the manifest names under the Agent's names afterwards.
func (u Updates) ImportKind() Kind {
	return Kind{
		Steps: []string{"verify", "images", "finish"},
		Check: func(_ context.Context, p map[string]string) error {
			if len(p) != 1 || !packageName.MatchString(p["package"]) {
				return &Refused{"bad_params", "Name the uploaded package."}
			}
			if _, err := os.Lstat(u.packagePath(p["package"])); err != nil {
				return &Refused{"not_found", "The package was not uploaded."}
			}
			return nil
		},
		Run: u.importPackage,
	}
}

var packageName = regexp.MustCompile(`^[0-9a-f]{32}\.riwaq-offline\.tar$`)

func (u Updates) packagePath(name string) string {
	return filepath.Join(u.Dir, "run", "upload", "packages", name)
}

func (u Updates) importPackage(ctx context.Context, r *Run) error {
	path := u.packagePath(r.Params["package"])
	defer os.Remove(path)
	r.Step("verify", "")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return &Refused{"not_found", "The package is not a plain file."}
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	tr := tar.NewReader(f)
	next := func(want string, limit int64) (*tar.Header, error) {
		h, err := tr.Next()
		if err != nil {
			return nil, &Refused{"bad_package", "The package is not complete."}
		}
		if h.Name != want || h.Typeflag != tar.TypeReg || h.Size < 0 || h.Size > limit {
			return nil, &Refused{"bad_package", fmt.Sprintf("The package holds %q where %s belongs.", h.Name, want)}
		}
		return h, nil
	}
	if _, err := next(release.ManifestAsset, release.MaxManifest); err != nil {
		return err
	}
	body, err := io.ReadAll(io.LimitReader(tr, release.MaxManifest))
	if err != nil {
		return err
	}
	if _, err := next(release.SignatureAsset, 4096); err != nil {
		return err
	}
	sig, err := io.ReadAll(io.LimitReader(tr, 4096))
	if err != nil {
		return err
	}
	keys, err := u.Keys()
	if err != nil || len(keys) == 0 {
		return &Refused{"no_keys", "This build of Riwaq trusts no release key, so it imports no package."}
	}
	m, err := release.Verify(body, sig, keys, u.Now())
	if err != nil {
		return &Refused{"bad_signature", "The package's manifest is not authentic: " + err.Error()}
	}
	r.Log("info", "The package holds Riwaq %s, signed by a trusted key", m.Version)

	r.Step("images", "")
	space, _ := backup.SpaceOf(u.Dir)
	h, err := next("images.tar", 64<<30)
	if err != nil {
		return err
	}
	if space.Free > 0 && space.Free < 2*h.Size {
		return &Refused{"no_space", fmt.Sprintf("Loading the images needs about %d MB free.", 2*h.Size>>20)}
	}
	if err := u.Docker.Load(ctx, io.LimitReader(tr, h.Size), func(s string) { r.Log("info", "%s", s) }); err != nil {
		return &Refused{"bad_package", "Docker could not read the images: " + err.Error()}
	}
	if _, err := tr.Next(); !errors.Is(err, io.EOF) {
		return &Refused{"bad_package", "The package holds more than a manifest, its signature and the images."}
	}
	for c, comp := range m.Components {
		id, ok := u.held(ctx, comp)
		if !ok {
			return &Refused{"digest_mismatch", fmt.Sprintf("The package does not hold the image of %s the manifest names.", c)}
		}
		if err := u.Docker.Tag(ctx, id, local(c, m.Version)); err != nil {
			return err
		}
	}
	// The images of optional parts come in packages of their own; those that are there get their names too.
	for _, c := range slices.Sorted(maps.Keys(m.Optional())) {
		id, ok := u.held(ctx, m.Optional()[c].Component)
		if !ok {
			r.Log("info", "The image of %s is not on this server. It is needed only to install %s.", c, m.Optional()[c].App)
			continue
		}
		if err := u.Docker.Tag(ctx, id, local(c, m.Version)); err != nil {
			return err
		}
	}
	r.Step("finish", m.Version) // the version the package brought, for the page that follows the import
	if err := u.keep(m, body, sig); err != nil {
		return err
	}
	r.Log("info", "Riwaq %s is ready to install from this server", m.Version)
	return nil
}

func slogError(msg string, err error) { slog.Error(msg, "error", err) }
