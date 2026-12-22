package ops

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"riwaq/agent/internal/backup"
	"riwaq/agent/internal/settings"
	"riwaq/agent/release"
)

// BackupDocker is what backup and restore need from Docker.
type BackupDocker interface {
	Docker
	Exec(ctx context.Context, service string, cmd, env []string, stdin io.Reader, stdout, stderr io.Writer) (int, error)
	ImageID(ctx context.Context, ref string) (string, error)
	Remove(ctx context.Context, name string) error
}

// Backups holds the backup and restore operations.
type Backups struct {
	Dir      string // /opt/riwaq
	Store    backup.Store
	Docker   BackupDocker
	Compose  Compose
	Stream   Streamer // runs Drive's one-off commands that read and write its stored files
	Settings string   // the backup settings file, in the Agent's state
	Now      func() time.Time
	Wait     time.Duration
	// Keep stopped during a restore: everything but the database, the session store, the web server (which
	// shows the maintenance page meanwhile) and the Agent.
	Untouched []string
}

// The files of the installation that a backup holds, relative to its directory. The Agent's secret and the backup
// key itself are not among them: the first belongs to this server, the second is needed to read the backup.
var backupFiles = regexp.MustCompile(`^(config/riwaq\.env|secrets/secrets\.env|compose\.yaml|release\.json|release\.json\.sig|postgres/init\.sh|caddy/[a-z0-9-]+\.caddy|certs/[a-z0-9.-]+\.(pem|key)|trust/[0-9a-f]{64}\.pem)$`)

// The database roles and the secret holding each one's password.
var rolePasswords = map[string]string{
	"riwaq_keycloak": "KEYCLOAK_DB_PASSWORD", "riwaq_admin_owner": "ADMIN_DB_OWNER_PASSWORD", "riwaq_admin_app": "ADMIN_DB_PASSWORD",
	"riwaq_portal_owner": "PORTAL_DB_OWNER_PASSWORD", "riwaq_portal_app": "PORTAL_DB_PASSWORD",
	"riwaq_drive_owner": "DRIVE_DB_OWNER_PASSWORD", "riwaq_drive_app": "DRIVE_DB_PASSWORD",
	"riwaq_meet_owner": "MEET_DB_OWNER_PASSWORD", "riwaq_meet_app": "MEET_DB_PASSWORD",
}

var images = map[string]string{"admin": "RIWAQ_ADMIN_IMAGE", "agent": "RIWAQ_AGENT_IMAGE", "keycloak": "RIWAQ_KEYCLOAK_IMAGE", "portal": "RIWAQ_PORTAL_IMAGE", "drive": "RIWAQ_DRIVE_IMAGE",
	"drive-preview": "RIWAQ_DRIVE_PREVIEW_IMAGE", "meet": "RIWAQ_MEET_IMAGE", "meet-relay": "RIWAQ_MEET_RELAY_IMAGE", "livekit": "RIWAQ_LIVEKIT_IMAGE",
	"egress": "RIWAQ_EGRESS_IMAGE", "meet-captions": "RIWAQ_MEET_CAPTIONS_IMAGE"}

func (b Backups) pg() Postgres { return Postgres{Docker: b.Docker} }

// installedVersion reads the version of the installed release.
func installedVersion(dir string) string {
	raw, err := os.ReadFile(filepath.Join(dir, "release.json"))
	if err != nil {
		return ""
	}
	var v struct{ Version string }
	_ = json.Unmarshal(raw, &v)
	return v.Version
}

// components names the image content ID of each component, as the settings name them.
func (b Backups) components(ctx context.Context) map[string]string {
	out := map[string]string{}
	env := filepath.Join(b.Dir, "config", "riwaq.env")
	for c, key := range images {
		ref, err := settings.Get(env, key)
		if err != nil || ref == "" {
			continue
		}
		if id, err := b.Docker.ImageID(ctx, ref); err == nil {
			out[c] = id
		}
	}
	return out
}

// CreateKind makes a backup on request or on schedule.
func (b Backups) CreateKind() Kind {
	return Kind{
		Steps: []string{"prepare", "databases", "files", "storage", "verify", "copy", "retention"},
		Check: func(_ context.Context, p map[string]string) error {
			if (p["scope"] != backup.Everything && p["scope"] != backup.Database) || (p["reason"] != backup.Manual && p["reason"] != backup.Scheduled) ||
				(p["reason"] == backup.Scheduled) != (p["schedule"] != "") || len(p["schedule"]) > 31 {
				return &Refused{"bad_params", "Say what to back up and why."}
			}
			for k := range p {
				if k != "scope" && k != "reason" && k != "schedule" {
					return &Refused{"bad_params", "Unknown parameter."}
				}
			}
			return nil
		},
		Run: func(ctx context.Context, r *Run) error {
			_, err := b.Create(ctx, r, r.Params["scope"], r.Params["reason"], r.Params["schedule"], "")
			return err
		},
	}
}

// Create makes one backup with the steps above. Update and restore call it too, before they change anything.
func (b Backups) Create(ctx context.Context, r *Run, scope, reason, schedule, note string) (backup.Description, error) {
	step := func(name string) {
		if r != nil {
			r.Step(name, "")
		}
	}
	named := func(name, detail string) {
		if r != nil {
			r.Step(name, detail)
		}
	}
	step("prepare")
	key, err := b.Store.LoadKey(true)
	if err != nil {
		return backup.Description{}, fmt.Errorf("the backup key can't be read or made: %w", err)
	}
	if err := os.MkdirAll(b.Store.Dir, 0o700); err != nil {
		return backup.Description{}, err
	}
	need, err := b.pg().Size(ctx)
	if err != nil {
		return backup.Description{}, &Refused{"database_unavailable", "The database does not answer: " + err.Error()}
	}
	// Drive's stored files are part of everything: a backup without them, while Drive is installed, is not made.
	// Except the one before a restore: a restore only adds stored files and never changes or removes one, so there
	// is nothing of them to undo, and the store may be the very thing lost.
	objects := scope == backup.Everything && reason != backup.Safety && b.driveInstalled()
	if objects {
		size, err := b.storageSize(ctx, r)
		if err != nil {
			return backup.Description{}, &Refused{"storage_unavailable", "Drive's stored files can't be read: " + err.Error()}
		}
		need += size
	}
	if space, err := backup.SpaceOf(b.Store.Dir); err == nil && space.Free < need+512<<20 {
		return backup.Description{}, &Refused{"no_space", fmt.Sprintf("The backup needs about %d MB and %d MB are free.", (need+512<<20)>>20, space.Free>>20)}
	}
	now := b.Now().UTC()
	id := backup.NewID(now)
	d := backup.Description{ID: id, Created: now, Reason: reason, Scope: scope, Schedule: schedule, Note: note, Version: installedVersion(b.Dir),
		Components: b.components(ctx), Copies: map[string]backup.Copy{}, Rows: map[string]map[string]int64{}}
	if r != nil {
		d.OpID = r.ID()
	}
	keyID := backup.KeyID(key)
	d.KeyID = hex.EncodeToString(keyID[:])
	partial := filepath.Join(b.Store.Dir, "."+id+".partial")
	f, err := os.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return d, err
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(partial)
		}
	}()
	w, err := backup.NewWriter(f, key)
	if err != nil {
		return d, err
	}
	step("databases")
	dbs, err := b.pg().Databases(ctx)
	if err != nil {
		return d, err
	}
	for _, db := range dbs {
		pr, pw := io.Pipe()
		counted := make(chan error, 1)
		go func() {
			rows, err := b.pg().Dump(ctx, db, pw)
			d.Rows[db] = rows
			pw.CloseWithError(err)
			counted <- err
		}()
		e, err := w.Add("databases/"+db+".pgdump", 0o600, pr)
		pr.CloseWithError(err)
		if dumpErr := <-counted; dumpErr != nil {
			return d, fmt.Errorf("database %s: %w", db, dumpErr)
		}
		if err != nil {
			return d, err
		}
		d.Databases = append(d.Databases, db)
		logf(r, "info", "Database %s: %d MB, %d tables", db, e.Size>>20, len(d.Rows[db]))
	}
	step("files")
	if scope == backup.Everything {
		n, err := b.addFiles(w)
		if err != nil {
			return d, err
		}
		d.Files = n
		logf(r, "info", "%d files of settings, secrets and certificates", n)
	} else {
		// The release's description, so that a restore can tell which version the databases belong to.
		if file, err := os.Open(filepath.Join(b.Dir, "release.json")); err == nil {
			_, err = w.Add("files/release.json", 0o644, file)
			file.Close()
			if err != nil {
				return d, err
			}
		}
	}
	step("storage")
	if objects {
		n, size, err := b.addObjects(ctx, r, w)
		if err != nil {
			return d, err
		}
		d.Objects = n
		logf(r, "info", "%d stored files of Drive, %d MB", n, size>>20)
	}
	if _, err := w.Close(); err != nil {
		return d, err
	}
	if err := f.Sync(); err != nil {
		return d, err
	}
	if err := f.Close(); err != nil {
		return d, err
	}
	if err := os.Rename(partial, b.Store.File(id)); err != nil {
		return d, err
	}
	ok = true
	d.Ended = b.Now().UTC()
	named("verify", id) // the backup's ID, for the page that follows the operation
	// Read back from the disk and decrypt every byte: a backup is "verified" only once that has worked.
	if d.SHA256, err = backup.FileSum(b.Store.File(id)); err != nil {
		return d, err
	}
	info, _ := os.Stat(b.Store.File(id))
	d.Size = info.Size()
	file, err := os.Open(b.Store.File(id))
	if err != nil {
		return d, err
	}
	_, err = backup.Check(file, key)
	file.Close()
	if err != nil {
		d.Copies["local"] = backup.Copy{State: "failed", At: b.Now().UTC(), Detail: err.Error()}
		_ = b.Store.Save(d)
		return d, &Refused{"verify_failed", "The backup was written but does not read back intact: " + err.Error()}
	}
	at := b.Now().UTC()
	d.VerifiedAt = &at
	d.Copies["local"] = backup.Copy{State: "done", At: at}
	if err := b.Store.Save(d); err != nil {
		return d, err
	}
	logf(r, "info", "Backup %s: %d MB, read back and checked", id, d.Size>>20)
	step("copy")
	set, _ := backup.LoadSettings(b.Settings)
	if set.Second {
		if ready, why := b.Store.SecondReady(); !ready {
			d.Copies["second"] = backup.Copy{State: "failed", At: b.Now().UTC(), Detail: why}
			logf(r, "warn", "No second copy: the second destination is not usable (%s)", why)
		} else if err := b.Store.CopySecond(d); err != nil {
			d.Copies["second"] = backup.Copy{State: "failed", At: b.Now().UTC(), Detail: err.Error()}
			logf(r, "warn", "The second copy failed: %v", err)
		} else {
			d.Copies["second"] = backup.Copy{State: "done", At: b.Now().UTC()}
			logf(r, "info", "Copied to the second destination and checked")
		}
		if err := b.Store.Save(d); err != nil {
			return d, err
		}
	}
	step("retention")
	if err := b.applyRetention(r, set); err != nil {
		logf(r, "warn", "Old backups were not removed: %v", err)
	}
	return d, nil
}

func logf(r *Run, level, format string, a ...any) {
	if r != nil {
		r.Log(level, format, a...)
	}
}

func (b Backups) addFiles(w *backup.Writer) (int, error) {
	n := 0
	err := filepath.WalkDir(b.Dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(b.Dir, path)
		rel = filepath.ToSlash(rel)
		if e.IsDir() {
			// Only the directories that can hold backed-up files are entered.
			if rel != "." && !slices.Contains([]string{"config", "secrets", "postgres", "caddy", "certs", "trust"}, rel) {
				return filepath.SkipDir
			}
			return nil
		}
		if !e.Type().IsRegular() || !backupFiles.MatchString(rel) {
			return nil
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		if _, err := w.Add("files/"+rel, uint32(info.Mode().Perm()), f); err != nil {
			return err
		}
		n++
		return nil
	})
	return n, err
}

func (b Backups) applyRetention(r *Run, set backup.Settings) error {
	all, err := b.Store.List()
	if err != nil {
		return err
	}
	loc, err := time.LoadLocation(set.TimeZone)
	if err != nil {
		loc = time.UTC
	}
	for _, id := range backup.Expired(all, set.Keep, b.Now(), loc) {
		if err := b.Store.Delete(id); err != nil {
			return err
		}
		logf(r, "info", "Removed backup %s: past its retention", id)
	}
	return nil
}

// DeleteKind removes one backup on request.
func (b Backups) DeleteKind() Kind {
	return Kind{
		Steps: []string{"remove"},
		Check: func(_ context.Context, p map[string]string) error {
			if len(p) != 1 || !backup.ValidID(p["id"]) {
				return &Refused{"bad_params", "Name the backup."}
			}
			if _, err := b.Store.Get(p["id"]); err != nil {
				return &Refused{"not_found", "There is no such backup."}
			}
			return nil
		},
		Run: func(_ context.Context, r *Run) error {
			r.Step("remove", "")
			if err := b.Store.Delete(r.Params["id"]); err != nil {
				return err
			}
			r.Log("info", "Backup %s removed from every destination", r.Params["id"])
			return nil
		},
	}
}

// RestoreKind puts a backup back. Before it replaces anything it takes a backup of the present state, so that a
// restore can itself be undone.
func (b Backups) RestoreKind() Kind {
	return Kind{
		Steps: []string{"check", "safety", "stop", "files", "databases", "storage", "start", "validate"},
		Check: func(ctx context.Context, p map[string]string) error {
			if len(p) != 2 || !backup.ValidID(p["id"]) || (p["scope"] != backup.Everything && p["scope"] != backup.Database) {
				return &Refused{"bad_params", "Name the backup and what to restore."}
			}
			d, err := b.Store.Get(p["id"])
			if err != nil {
				return &Refused{"not_found", "There is no such backup."}
			}
			return b.compatible(ctx, d, p["scope"])
		},
		Run: func(ctx context.Context, r *Run) error { return b.restore(ctx, r, r.Params["id"], r.Params["scope"]) },
	}
}

// compatible refuses a restore this installation can't run: a backup of everything needs the images of its own
// version on this server, and databases alone can only go back into the version that wrote them.
func (b Backups) compatible(ctx context.Context, d backup.Description, scope string) error {
	if scope == backup.Everything && d.Scope != backup.Everything {
		return &Refused{"scope", "This backup holds the databases only."}
	}
	installed := installedVersion(b.Dir)
	if d.Version == installed {
		return nil
	}
	if scope == backup.Database {
		return &Refused{"version", fmt.Sprintf("These databases belong to Riwaq %s and this server runs %s. Restore everything instead, which brings back %s as well.", d.Version, installed, d.Version)}
	}
	for c, want := range d.Components {
		if c == "agent" {
			continue
		}
		ok := false
		for _, id := range b.localImages(ctx, c) {
			ok = ok || id == want
		}
		if !ok {
			return &Refused{"images_missing", fmt.Sprintf("The images of Riwaq %s are no longer on this server (%s is missing). Import the offline package of %s first.", d.Version, c, d.Version)}
		}
	}
	return nil
}

// localImages lists the content IDs of the images the Agent named for a component.
func (b Backups) localImages(ctx context.Context, component string) []string {
	var out []string
	for _, f := range []string{filepath.Join(b.Dir, "config", "riwaq.env")} {
		if ref, err := settings.Get(f, images[component]); err == nil && ref != "" {
			if id, err := b.Docker.ImageID(ctx, ref); err == nil {
				out = append(out, id)
			}
		}
	}
	for _, v := range knownVersions(b.Dir) {
		if id, err := b.Docker.ImageID(ctx, "riwaq/"+component+":"+v); err == nil {
			out = append(out, id)
		}
	}
	return out
}

// knownVersions are the versions whose manifests the Agent kept.
func knownVersions(dir string) []string {
	names, _ := filepath.Glob(filepath.Join(dir, "state", "releases", "*.json"))
	var out []string
	for _, n := range names {
		if v := strings.TrimSuffix(filepath.Base(n), ".json"); regexp.MustCompile(`^[0-9A-Za-z.-]{1,64}$`).MatchString(v) {
			out = append(out, v)
		}
	}
	return out
}

func (b Backups) restore(ctx context.Context, r *Run, id, scope string) error {
	r.Step("check", "")
	d, err := b.Store.Get(id)
	if err != nil {
		return &Refused{"not_found", "There is no such backup."}
	}
	if err := b.compatible(ctx, d, scope); err != nil {
		return err
	}
	key, err := b.Store.LoadKey(false)
	if err != nil {
		return &Refused{"no_key", "This server has no backup key. Put the recovery key in place first."}
	}
	if sum, err := backup.FileSum(b.Store.File(id)); err != nil || sum != d.SHA256 {
		return &Refused{"damaged", "The backup file has changed since it was made."}
	}
	file, err := os.Open(b.Store.File(id))
	if err != nil {
		return err
	}
	entries, err := backup.Check(file, key)
	file.Close()
	if err != nil {
		return &Refused{"damaged", "The backup does not read back intact: " + err.Error()}
	}
	r.Log("info", "Backup %s of Riwaq %s read back intact: %d parts", id, d.Version, len(entries))

	r.Step("safety", "")
	safety, err := b.Create(ctx, nil, backup.Everything, backup.Safety, "", "Before restoring "+id)
	if err != nil {
		return fmt.Errorf("the backup of the present state failed, so nothing was restored: %w", err)
	}
	safety.OpID = r.ID()
	_ = b.Store.Save(safety)
	r.Log("info", "The present state is kept as backup %s; restoring that one undoes this restore", safety.ID)

	r.Step("stop", "")
	before := appServices(b.Dir)
	services, err := b.Docker.Services(ctx)
	if err != nil {
		return err
	}
	var stopped []string
	for _, s := range services {
		if slices.Contains(b.Untouched, s.Name) || s.State == "stopped" {
			continue
		}
		if err := b.Docker.Stop(ctx, s.Name, 30*time.Second); err != nil {
			return fmt.Errorf("%s did not stop: %w", s.Name, err)
		}
		stopped = append(stopped, s.Name)
	}
	r.Log("info", "Stopped: %s. Riwaq shows its maintenance page meanwhile.", strings.Join(stopped, ", "))
	failed := func(err error) error {
		return &Refused{"restore_failed", fmt.Sprintf("%v. The installation is stopped. Restore backup %s to return to the state before this restore.", err, safety.ID)}
	}

	file, err = os.Open(b.Store.File(id))
	if err != nil {
		return failed(err)
	}
	defer file.Close()
	br, err := backup.NewReader(file, key)
	if err != nil {
		return failed(err)
	}
	r.Step("files", "")
	restoredDBs, trusted := []string{}, []string{}
	files := 0
	sizes := map[string]int64{}
	for _, e := range entries {
		sizes[e.Name] = e.Size
	}
	var objects *objectsImport
	defer func() {
		// A restore that stops halfway lets the import end instead of waiting for more.
		if objects != nil {
			objects.pw.CloseWithError(errors.New("the restore stopped"))
		}
	}()
	for {
		e, data, err := br.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return failed(err)
		}
		switch {
		case strings.HasPrefix(e.Name, "files/") && scope == backup.Everything:
			rel := strings.TrimPrefix(e.Name, "files/")
			if !backupFiles.MatchString(rel) {
				r.Log("warn", "Skipped %s: not a file a backup restores", rel)
				continue
			}
			if err := b.writeFile(rel, e.Mode, data); err != nil {
				return failed(err)
			}
			files++
			if strings.HasPrefix(rel, "trust/") {
				trusted = append(trusted, strings.TrimPrefix(rel, "trust/"))
			}
			if rel == "secrets/secrets.env" {
				// The roles get the passwords of the restored secrets before the databases come back.
				if err := b.pg().Roles(ctx, b.passwords()); err != nil {
					return failed(fmt.Errorf("database roles: %w", err))
				}
			}
		case strings.HasPrefix(e.Name, "databases/"):
			r.Step("databases", "")
			db := strings.TrimSuffix(strings.TrimPrefix(e.Name, "databases/"), ".pgdump")
			if err := b.pg().Restore(ctx, db, data); err != nil {
				return failed(fmt.Errorf("database %s: %w", db, err))
			}
			restoredDBs = append(restoredDBs, db)
			r.Log("info", "Database %s restored", db)
		case strings.HasPrefix(e.Name, storagePrefix) && scope == backup.Everything:
			// Last in a backup: the settings and secrets of the store are already back.
			if objects == nil {
				r.Step("storage", "")
				if objects, err = b.startImport(ctx, r); err != nil {
					return failed(err)
				}
			}
			if err := objects.add(strings.TrimPrefix(e.Name, storagePrefix), sizes[e.Name], data); err != nil {
				return failed(err)
			}
		}
	}
	if objects != nil {
		n, err := objects.finish()
		if err != nil {
			return failed(err)
		}
		r.Log("info", "%d stored files of Drive in place", n)
	}
	if scope == backup.Everything {
		r.Log("info", "%d files of settings, secrets and certificates restored", files)
	}
	// The rows must be exactly those of the backup's snapshot, table by table.
	for _, db := range restoredDBs {
		got, err := b.pg().Count(ctx, db)
		if err != nil {
			return failed(err)
		}
		if want := d.Rows[db]; want != nil && !maps.Equal(got, want) {
			return failed(fmt.Errorf("database %s does not hold what the backup recorded", db))
		}
		total := int64(0)
		for _, n := range got {
			total += n
		}
		r.Log("info", "Database %s: %d tables and %d rows, as recorded in the backup", db, len(got), total)
	}
	// Sessions of the present belong to people and permissions that may not exist in the restored state.
	if _, err := b.Docker.Exec(ctx, "valkey", []string{"valkey-cli", "FLUSHALL"}, nil, nil, io.Discard, io.Discard); err != nil {
		r.Log("warn", "Sessions were not cleared: %v", err)
	} else {
		r.Log("info", "Everybody is signed out")
	}

	if scope == backup.Everything {
		// The organization's authorities are exactly those of the backup.
		names, _ := filepath.Glob(filepath.Join(b.Dir, "trust", "*.pem"))
		for _, n := range names {
			if !slices.Contains(trusted, filepath.Base(n)) {
				if err := os.Remove(n); err != nil {
					return failed(err)
				}
			}
		}
	}

	r.Step("start", "")
	// The restored settings say which products are installed. One that was not running here starts too; one that was
	// installed after the backup is taken away, since nothing of the restored state knows it.
	if scope == backup.Everything {
		after := appServices(b.Dir)
		for _, s := range before {
			if i := slices.Index(stopped, s); i >= 0 && !slices.Contains(after, s) {
				stopped = slices.Delete(stopped, i, i+1)
				if err := b.Docker.Remove(ctx, s); err != nil {
					return failed(err)
				}
				r.Log("info", "%s was installed after this backup and is removed", s)
			}
		}
		for _, s := range after {
			if !slices.Contains(stopped, s) {
				stopped = append(stopped, s)
			}
		}
	}
	// Named one by one: Compose given no names would start everything, the Agent included.
	if len(stopped) > 0 {
		if err := b.Compose.Up(ctx, func(s string) { r.Log("info", "%s", s) }, stopped...); err != nil {
			return failed(err)
		}
	}
	r.Step("validate", "")
	all, err := b.Docker.Services(ctx)
	if err != nil {
		return failed(err)
	}
	for _, s := range all {
		if slices.Contains(stopped, s.Name) && s.State != "running" {
			return failed(fmt.Errorf("%s is %s after the restore", s.Name, s.State))
		}
	}
	r.Log("info", "Every service is running and healthy")
	return nil
}

// appServices are the services of the products installed, by the settings and the release in place.
func appServices(dir string) []string {
	raw, err := os.ReadFile(filepath.Join(dir, "release.json"))
	if err != nil {
		return nil
	}
	var m struct{ Catalog []release.App }
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	installed := (Updates{Dir: dir}).installedApps()
	var out []string
	for _, a := range m.Catalog {
		if slices.Contains(installed, a.ID) {
			out = append(out, a.Services...)
		}
	}
	return out
}

func (b Backups) passwords() map[string]string {
	out := map[string]string{}
	for role, key := range rolePasswords {
		if v, err := settings.Get(filepath.Join(b.Dir, "secrets", "secrets.env"), key); err == nil && v != "" {
			out[role] = v
		}
	}
	return out
}

// writeFile puts one file back. The name has been checked against the list of backed-up files, so it can't leave
// the installation's directory; a link in its place is replaced, never followed.
func (b Backups) writeFile(rel string, mode uint32, data io.Reader) error {
	path := filepath.Join(b.Dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	perm := os.FileMode(mode & 0o644)
	if strings.HasPrefix(rel, "secrets/") || strings.HasSuffix(rel, ".key") {
		perm = 0o600
	}
	tmp := path + ".restore"
	os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, io.LimitReader(data, 8<<20))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// restoreDatabases puts back only the databases of a backup, checks them against its row counts, and signs
// everybody out. A failed update uses it once migrations may have changed a database.
func (b Backups) restoreDatabases(ctx context.Context, r *Run, id string) error {
	d, err := b.Store.Get(id)
	if err != nil {
		return err
	}
	key, err := b.Store.LoadKey(false)
	if err != nil {
		return err
	}
	f, err := os.Open(b.Store.File(id))
	if err != nil {
		return err
	}
	defer f.Close()
	br, err := backup.NewReader(f, key)
	if err != nil {
		return err
	}
	for {
		e, data, err := br.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if !strings.HasPrefix(e.Name, "databases/") {
			continue
		}
		db := strings.TrimSuffix(strings.TrimPrefix(e.Name, "databases/"), ".pgdump")
		if err := b.pg().Restore(ctx, db, data); err != nil {
			return fmt.Errorf("database %s: %w", db, err)
		}
		got, err := b.pg().Count(ctx, db)
		if err != nil {
			return err
		}
		if want := d.Rows[db]; want != nil && !maps.Equal(got, want) {
			return fmt.Errorf("database %s does not hold what the backup recorded", db)
		}
		logf(r, "info", "Database %s restored from backup %s and checked", db, id)
	}
	_, _ = b.Docker.Exec(ctx, "valkey", []string{"valkey-cli", "FLUSHALL"}, nil, nil, io.Discard, io.Discard)
	return nil
}
