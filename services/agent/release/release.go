// Package release reads and authenticates Riwaq's release manifests. A manifest names every image of a release
// by digest and by content ID, and carries the deployment files themselves, so that one Ed25519 signature
// covers everything an update changes. Nothing in a manifest is used before Verify has accepted it.
package release

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	Schema         = 1
	MaxManifest    = 2 << 20 // a manifest with its files stays far below this
	ManifestAsset  = "riwaq-release.json"
	SignatureAsset = "riwaq-release.json.sig"
	PackageSuffix  = ".riwaq-offline.tar"
)

// Assets are the names of a release's manifest and signature on GitHub for one processor architecture (Go's
// name: amd64, arm64). An image's content ID differs between architectures, so each has its own manifest. Inside
// a bundle or an offline package, which are made for one architecture, they are ManifestAsset and SignatureAsset.
func Assets(arch string) (manifest, signature string) {
	return "riwaq-release-" + arch + ".json", "riwaq-release-" + arch + ".json.sig"
}

var (
	versionForm = regexp.MustCompile(`^(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)
	commitForm  = regexp.MustCompile(`^[0-9a-f]{40}$`)
	digestForm  = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	// A registry, a repository and a digest: never a tag, which can be moved.
	imageForm = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?(/[a-z0-9]([a-z0-9._-]*[a-z0-9])?)+@sha256:[0-9a-f]{64}$`)
	idForm    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)
	keyIDForm = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,40}$`)
	fileForm  = regexp.MustCompile(`^(compose\.yaml|caddy/[a-z0-9-]+\.caddy|caddy/maintenance/index\.html|postgres/init\.sh|prometheus/prometheus\.yml)$`)
	channels  = []string{"stable", "candidate"}
)

// Component is one image of the release.
type Component struct {
	Version string `json:"version"`
	Image   string `json:"image"` // registry/repository@sha256:… (the manifest digest the registry serves)
	ID      string `json:"id"`    // sha256:… of the image's configuration: its ID in Docker's classic image store (see IDs)
	Size    int64  `json:"size"`  // bytes to download, compressed
	// Migrations of the component's database, when it has one. Riwaq never runs a migration backwards on its own:
	// a failed update that has changed the database is undone by restoring the backup taken before it.
	Migrations *Migrations `json:"migrations,omitempty"`
}

// IDs are the IDs Docker may give the image: its configuration's digest in Docker's classic image store, or the
// manifest digest in the containerd image store. Both are content digests the signed manifest names.
func (c Component) IDs() []string {
	ids := []string{c.ID}
	if _, digest, ok := strings.Cut(c.Image, "@"); ok && digest != c.ID {
		ids = append(ids, digest)
	}
	return ids
}

func (c Component) valid(name string) bool {
	return idForm.MatchString(name) && versionForm.MatchString(c.Version) && imageForm.MatchString(c.Image) && digestForm.MatchString(c.ID) && c.Size >= 0
}

type Migrations struct {
	Database string `json:"database"`
	Latest   int64  `json:"latest"`
}

// Notes are the release notes in each language; each item is a short title and an optional sentence.
type Note struct {
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	Kind   string `json:"kind,omitempty"` // feature, fix, security
}

type Requirements struct {
	CPUs     int    `json:"cpus"`
	MemoryMB int64  `json:"memoryMB"`
	DiskMB   int64  `json:"diskMB"`   // free space the update needs on the installation's disk, backup included
	Docker   string `json:"docker"`   // lowest Docker Engine version, major.minor
	Downtime string `json:"downtime"` // what people notice, in minutes: "2-3"
	Duration string `json:"duration"` // how long the whole update takes, in minutes
}

// App is an entry of the Application Center: a product that can be installed from this release.
type App struct {
	ID        string            `json:"id"`
	Component string            `json:"component"`
	Extra     []string          `json:"extra,omitempty"` // other images it runs, such as Drive's document converter
	Core      bool              `json:"core"`
	Name      map[string]string `json:"name"`
	Summary   map[string]string `json:"summary"`
	Path      string            `json:"path"`            // where it lives in the single-domain layout, e.g. /drive/
	Needs     []string          `json:"needs,omitempty"` // other apps it needs
	Services  []string          `json:"services"`        // its Compose services (profile = ID)
	Database  string            `json:"database,omitempty"`
}

// Images are the components the app runs: its own and the extra ones. See Manifest.AppImages for all its images.
func (a App) Images() []string { return append([]string{a.Component}, a.Extra...) }

// Optional is an image that only some installations have: the media server of Meet, for one. A release names these in
// its compose.yaml, which the signature covers like everything else, and not among its components: every component is
// in the offline package and is loaded when the package is imported, wanted or not. Agents of 0.1 refuse a manifest
// with a field they don't know, and read past this.
type Optional struct {
	Component
	App string `json:"app"` // the entry of the catalog that runs it
}

// OptionalLine is the line of compose.yaml that holds them, as JSON.
const OptionalLine = "x-riwaq-optional: "

// Optional are the release's optional images by name.
func (m *Manifest) Optional() map[string]Optional { return m.optional }

// Describe reads the optional images of a manifest that was checked when it was written and is only shown.
func (m *Manifest) Describe() error { return m.readOptional() }

func (m *Manifest) readOptional() error {
	for line := range strings.Lines(m.Files["compose.yaml"]) {
		text, ok := strings.CutPrefix(line, OptionalLine)
		if !ok {
			continue
		}
		if m.optional != nil {
			return &Invalid{"the optional images are named twice"}
		}
		d := json.NewDecoder(strings.NewReader(text))
		d.DisallowUnknownFields()
		if err := d.Decode(&m.optional); err != nil {
			return &Invalid{"optional images: " + err.Error()}
		}
	}
	for name, o := range m.optional {
		if _, taken := m.Components[name]; taken || !o.Component.valid(name) || o.Migrations != nil {
			return &Invalid{fmt.Sprintf("optional image %q", name)}
		}
		if !slices.ContainsFunc(m.Catalog, func(a App) bool { return a.ID == o.App }) {
			return &Invalid{fmt.Sprintf("optional image %q is of no app", name)}
		}
	}
	return nil
}

// AppImages are the names of every image an app runs.
func (m *Manifest) AppImages(a App) []string {
	out := a.Images()
	for _, name := range slices.Sorted(maps.Keys(m.optional)) {
		if m.optional[name].App == a.ID {
			out = append(out, name)
		}
	}
	return out
}

// Image is a component or an optional image by its name.
func (m *Manifest) Image(name string) (Component, bool) {
	if c, ok := m.Components[name]; ok {
		return c, true
	}
	o, ok := m.optional[name]
	return o.Component, ok
}

type Manifest struct {
	Schema       int                  `json:"schema"`
	Version      string               `json:"version"`
	Release      string               `json:"release"` // the Git tag: v + version
	Commit       string               `json:"commit"`
	Channel      string               `json:"channel"`
	Published    time.Time            `json:"published"`
	Notes        map[string][]Note    `json:"notes"`
	UpgradeFrom  string               `json:"upgradeFrom"` // the oldest installed version this release updates in one step
	Components   map[string]Component `json:"components"`
	Requirements Requirements         `json:"requirements"`
	// Backup: an update always takes a full backup first; this says which backups of older versions can still be
	// restored after it (the oldest version whose backup this release can restore).
	RestoresFrom string            `json:"restoresFrom"`
	Recovery     string            `json:"recovery"` // how a failed update is recovered, in plain words
	Catalog      []App             `json:"catalog"`
	Files        map[string]string `json:"files"` // compose.yaml, caddy/*.caddy, postgres/init.sh, prometheus/prometheus.yml: their full text

	optional map[string]Optional
}

// Signature is the detached signature file next to a manifest.
type Signature struct {
	KeyID     string `json:"keyId"`
	Algorithm string `json:"algorithm"`
	Value     string `json:"signature"` // base64 of the Ed25519 signature of the manifest's exact bytes
}

// Trusted is the set of keys this build trusts, compiled in by the release workflow:
//
//	-ldflags "-X riwaq/agent/release.Trusted=riwaq-2027=BASE64…"
//
// A build without keys trusts no release at all.
var Trusted = ""

// TrustedKeys reads Trusted.
func TrustedKeys() ([]Key, error) { return ParseKeys(Trusted) }

// Key is a public key trusted to sign releases during a period.
type Key struct {
	ID        string
	Public    ed25519.PublicKey
	NotBefore time.Time // zero: always
	NotAfter  time.Time // zero: until revoked by a later release of the Agent
}

var (
	ErrUnsigned   = errors.New("release: the manifest has no valid signature")
	ErrUnknownKey = errors.New("release: the manifest is signed with a key this installation does not trust")
	ErrBadSig     = errors.New("release: the signature does not match the manifest")
	ErrKeyExpired = errors.New("release: the signing key was not valid when the manifest was published")
)

// Invalid is a manifest that is signed but malformed or unsafe.
type Invalid struct{ Reason string }

func (e *Invalid) Error() string { return "release: invalid manifest: " + e.Reason }

// ParseKeys reads the trusted keys as they are compiled in: "id=base64[@notBefore[~notAfter]],…" with dates as
// YYYY-MM-DD.
func ParseKeys(s string) ([]Key, error) {
	var keys []Key
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, rest, ok := strings.Cut(part, "=")
		if !ok || !keyIDForm.MatchString(id) {
			return nil, fmt.Errorf("release: bad key %q", part)
		}
		pub, period, _ := strings.Cut(rest, "@")
		raw, err := base64.StdEncoding.DecodeString(pub)
		if err != nil || len(raw) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("release: key %s is not an Ed25519 public key", id)
		}
		k := Key{ID: id, Public: raw}
		if period != "" {
			from, to, _ := strings.Cut(period, "~")
			if from != "" {
				if k.NotBefore, err = time.Parse(time.DateOnly, from); err != nil {
					return nil, fmt.Errorf("release: key %s: %w", id, err)
				}
			}
			if to != "" {
				if k.NotAfter, err = time.Parse(time.DateOnly, to); err != nil {
					return nil, fmt.Errorf("release: key %s: %w", id, err)
				}
			}
		}
		if slices.ContainsFunc(keys, func(o Key) bool { return o.ID == id }) {
			return nil, fmt.Errorf("release: key %s is listed twice", id)
		}
		keys = append(keys, k)
	}
	return keys, nil
}

// Sign signs a manifest's exact bytes.
func Sign(manifest []byte, id string, private ed25519.PrivateKey) ([]byte, error) {
	if !keyIDForm.MatchString(id) {
		return nil, errors.New("release: bad key ID")
	}
	return json.MarshalIndent(Signature{KeyID: id, Algorithm: "ed25519", Value: base64.StdEncoding.EncodeToString(ed25519.Sign(private, manifest))}, "", "  ")
}

// Verify checks the signature of the manifest's exact bytes against the trusted keys, then reads and checks the
// manifest. The signing key must have been valid at the manifest's publication date and must not have been
// replaced before now.
func Verify(manifest, signature []byte, keys []Key, now time.Time) (*Manifest, error) {
	if len(manifest) == 0 || len(manifest) > MaxManifest || len(signature) > 4096 {
		return nil, ErrUnsigned
	}
	var sig Signature
	d := json.NewDecoder(bytes.NewReader(signature))
	d.DisallowUnknownFields()
	if err := d.Decode(&sig); err != nil || sig.Algorithm != "ed25519" {
		return nil, ErrUnsigned
	}
	raw, err := base64.StdEncoding.DecodeString(sig.Value)
	if err != nil || len(raw) != ed25519.SignatureSize {
		return nil, ErrUnsigned
	}
	i := slices.IndexFunc(keys, func(k Key) bool { return k.ID == sig.KeyID })
	if i < 0 {
		return nil, ErrUnknownKey
	}
	key := keys[i]
	if !ed25519.Verify(key.Public, manifest, raw) {
		return nil, ErrBadSig
	}
	m, err := parse(manifest)
	if err != nil {
		return nil, err
	}
	if (!key.NotBefore.IsZero() && m.Published.Before(key.NotBefore)) || (!key.NotAfter.IsZero() && m.Published.After(key.NotAfter.Add(24*time.Hour))) {
		return nil, ErrKeyExpired
	}
	if m.Published.After(now.Add(24 * time.Hour)) {
		return nil, &Invalid{"published in the future"}
	}
	return m, nil
}

func parse(b []byte) (*Manifest, error) {
	var m Manifest
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&m); err != nil {
		return nil, &Invalid{"not a manifest: " + err.Error()}
	}
	if d.More() {
		return nil, &Invalid{"trailing data"}
	}
	if err := m.check(); err != nil {
		return nil, err
	}
	return &m, m.readOptional()
}

func (m *Manifest) check() error {
	bad := func(f string, a ...any) error { return &Invalid{fmt.Sprintf(f, a...)} }
	switch {
	case m.Schema != Schema:
		return bad("schema %d is not understood by this version", m.Schema)
	case !versionForm.MatchString(m.Version):
		return bad("version")
	case m.Release != "v"+m.Version:
		return bad("release identifier")
	case !commitForm.MatchString(m.Commit):
		return bad("commit")
	case !slices.Contains(channels, m.Channel):
		return bad("channel")
	case m.Published.IsZero():
		return bad("publication date")
	case !versionForm.MatchString(m.UpgradeFrom) || Compare(m.UpgradeFrom, m.Version) > 0:
		return bad("upgrade path")
	case !versionForm.MatchString(m.RestoresFrom) || Compare(m.RestoresFrom, m.Version) > 0:
		return bad("oldest restorable backup")
	case m.Recovery == "" || len(m.Recovery) > 2000:
		return bad("recovery information")
	}
	for _, need := range []string{"admin", "agent", "keycloak", "portal"} {
		if _, ok := m.Components[need]; !ok {
			return bad("component %s is missing", need)
		}
	}
	for name, c := range m.Components {
		if !c.valid(name) {
			return bad("component %q", name)
		}
		if c.Migrations != nil && (!idForm.MatchString(strings.ReplaceAll(c.Migrations.Database, "_", "-")) || c.Migrations.Latest < 1) {
			return bad("migrations of %q", name)
		}
	}
	for lang, notes := range m.Notes {
		if lang != "en" && lang != "ar" || len(notes) > 50 {
			return bad("notes")
		}
		for _, n := range notes {
			if n.Title == "" || len(n.Title) > 200 || len(n.Detail) > 1000 || !slices.Contains([]string{"", "feature", "fix", "security"}, n.Kind) {
				return bad("a note")
			}
		}
	}
	r := m.Requirements
	if r.CPUs < 1 || r.MemoryMB < 512 || r.DiskMB < 1 || !regexp.MustCompile(`^[0-9]{2}\.[0-9]{1,2}$`).MatchString(r.Docker) {
		return bad("requirements")
	}
	for name, text := range m.Files {
		if !fileForm.MatchString(name) || len(text) == 0 || len(text) > 256<<10 || path.Clean(name) != name {
			return bad("file %q", name)
		}
	}
	if _, ok := m.Files["compose.yaml"]; !ok {
		return bad("compose.yaml is missing")
	}
	seen := map[string]bool{}
	for _, a := range m.Catalog {
		_, ok := m.Components[a.Component]
		if !idForm.MatchString(a.ID) || seen[a.ID] || !ok || a.Name["en"] == "" || a.Name["ar"] == "" || !regexp.MustCompile(`^/([a-z0-9-]+/)?$`).MatchString(a.Path) || len(a.Services) == 0 {
			return bad("app %q", a.ID)
		}
		for _, s := range a.Services {
			if !idForm.MatchString(s) {
				return bad("app %q", a.ID)
			}
		}
		for _, c := range a.Extra {
			if _, ok := m.Components[c]; !ok {
				return bad("app %q: image %q is missing", a.ID, c)
			}
		}
		seen[a.ID] = true
	}
	for _, a := range m.Catalog {
		for _, n := range a.Needs {
			if !seen[n] && n != "admin" && n != "sso" {
				return bad("app %q needs unknown %q", a.ID, n)
			}
		}
	}
	return nil
}

// CanUpdate says whether this release may replace the installed version in one step.
func (m *Manifest) CanUpdate(installed string) error {
	if !versionForm.MatchString(installed) {
		return &Invalid{"the installed version is unknown"}
	}
	switch c := Compare(m.Version, installed); {
	case c == 0:
		return &Refused{"same_version", "This version is already installed."}
	case c < 0:
		return &Refused{"older_version", "This release is older than the installed version. Going back to an older version is done by restoring the backup taken before the update."}
	}
	if Compare(installed, m.UpgradeFrom) < 0 {
		return &Refused{"upgrade_path", fmt.Sprintf("Riwaq %s updates installations of %s or later. Update to an intermediate version first.", m.Version, m.UpgradeFrom)}
	}
	return nil
}

// Refused is a release that is authentic but cannot be applied here, with a reason an administrator can act on.
type Refused struct{ Code, Detail string }

func (r *Refused) Error() string { return r.Code + ": " + r.Detail }

// Compare orders two versions by Semantic Versioning (a pre-release sorts before its release).
func Compare(a, b string) int {
	pa, preA, _ := strings.Cut(a, "-")
	pb, preB, _ := strings.Cut(b, "-")
	na, nb := strings.Split(pa, "."), strings.Split(pb, ".")
	for i := 0; i < 3; i++ {
		x, _ := strconv.Atoi(at(na, i))
		y, _ := strconv.Atoi(at(nb, i))
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	switch {
	case preA == preB:
		return 0
	case preA == "":
		return 1
	case preB == "":
		return -1
	}
	ia, ib := strings.Split(preA, "."), strings.Split(preB, ".")
	for i := 0; i < len(ia) && i < len(ib); i++ {
		x, errX := strconv.Atoi(ia[i])
		y, errY := strconv.Atoi(ib[i])
		switch {
		case errX == nil && errY == nil && x != y:
			if x < y {
				return -1
			}
			return 1
		case errX == nil && errY != nil:
			return -1
		case errX != nil && errY == nil:
			return 1
		case ia[i] != ib[i]:
			return strings.Compare(ia[i], ib[i])
		}
	}
	switch {
	case len(ia) < len(ib):
		return -1
	case len(ia) > len(ib):
		return 1
	}
	return 0
}

func at(s []string, i int) string {
	if i < len(s) {
		return s[i]
	}
	return "0"
}

// ValidVersion reports whether s is a version this package accepts.
func ValidVersion(s string) bool { return versionForm.MatchString(s) }

// Digest is the SHA-256 of b as the manifest writes it.
func Digest(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
