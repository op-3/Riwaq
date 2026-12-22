package release

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

func digest(c byte) string { return "sha256:" + strings.Repeat(string(c), 64) }

// Sample is a valid manifest for tests elsewhere too.
func sample(version string) *Manifest {
	comp := func(name string, c byte) Component {
		return Component{Version: version, Image: "ghcr.io/example/riwaq-" + name + "@" + digest(c), ID: digest(c + 1), Size: 1000}
	}
	m := &Manifest{Schema: 1, Version: version, Release: "v" + version, Commit: strings.Repeat("a", 40), Channel: "stable",
		Published: now.Add(-time.Hour), UpgradeFrom: "1.0.0", RestoresFrom: "1.0.0", Recovery: "Restores the backup taken before the update.",
		Notes:        map[string][]Note{"en": {{Title: "Faster uploads", Kind: "feature"}}, "ar": {{Title: "رفع أسرع"}}},
		Components:   map[string]Component{"admin": comp("admin", 'a'), "agent": comp("agent", 'c'), "keycloak": comp("keycloak", 'e'), "portal": comp("portal", '0')},
		Requirements: Requirements{CPUs: 2, MemoryMB: 4096, DiskMB: 2048, Docker: "27.0", Downtime: "2-3", Duration: "10"},
		Files:        map[string]string{"compose.yaml": "services: {}\n", "caddy/common.caddy": "# common\n"},
	}
	m.Components["admin"] = Component{Version: version, Image: "ghcr.io/example/riwaq-admin@" + digest('a'), ID: digest('b'), Size: 1000, Migrations: &Migrations{Database: "riwaq_admin", Latest: 18}}
	return m
}

func keyPair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func TestVerify(t *testing.T) {
	pub, priv := keyPair(t)
	other, otherPriv := keyPair(t)
	keys, err := ParseKeys("riwaq-2026=" + base64.StdEncoding.EncodeToString(pub) + ", next=" + base64.StdEncoding.EncodeToString(other) + "@2027-01-01")
	if err != nil || len(keys) != 2 {
		t.Fatal(keys, err)
	}
	body, _ := json.Marshal(sample("1.5.0"))
	sig, err := Sign(body, "riwaq-2026", priv)
	if err != nil {
		t.Fatal(err)
	}
	m, err := Verify(body, sig, keys, now)
	if err != nil || m.Version != "1.5.0" || m.Components["admin"].Migrations.Latest != 18 {
		t.Fatal(m, err)
	}

	// One changed byte anywhere, including in a deployment file, breaks the signature.
	tampered := []byte(strings.Replace(string(body), "services: {}", "services: {x}", 1))
	if _, err := Verify(tampered, sig, keys, now); !errors.Is(err, ErrBadSig) {
		t.Errorf("tampered file: %v", err)
	}
	if _, err := Verify(body, []byte(strings.Replace(string(sig), "riwaq-2026", "stranger", 1)), keys, now); !errors.Is(err, ErrUnknownKey) {
		t.Errorf("unknown key: %v", err)
	}
	strangerSig, _ := Sign(body, "riwaq-2026", otherPriv)
	if _, err := Verify(body, strangerSig, keys, now); !errors.Is(err, ErrBadSig) {
		t.Errorf("signed by another key under a trusted ID: %v", err)
	}
	for _, s := range []string{"", "{}", `{"keyId":"riwaq-2026","algorithm":"rsa","signature":"AA=="}`, `{"keyId":"riwaq-2026","algorithm":"ed25519","signature":"!!"}`} {
		if _, err := Verify(body, []byte(s), keys, now); !errors.Is(err, ErrUnsigned) {
			t.Errorf("signature %q: %v", s, err)
		}
	}
	// A key is trusted only for manifests published in its period.
	early, _ := Sign(body, "next", otherPriv)
	if _, err := Verify(body, early, keys, now); !errors.Is(err, ErrKeyExpired) {
		t.Errorf("key before its period: %v", err)
	}
	retired, _ := ParseKeys("riwaq-2026=" + base64.StdEncoding.EncodeToString(pub) + "@~2026-06-30")
	if _, err := Verify(body, sig, retired, now); !errors.Is(err, ErrKeyExpired) {
		t.Errorf("retired key: %v", err)
	}
}

func TestInvalidManifests(t *testing.T) {
	pub, priv := keyPair(t)
	keys := []Key{{ID: "k", Public: pub}}
	cases := map[string]func(m *Manifest){
		"a tag instead of a digest": func(m *Manifest) {
			c := m.Components["agent"]
			c.Image = "ghcr.io/example/riwaq-agent:latest"
			m.Components["agent"] = c
		},
		"a digest and a tag": func(m *Manifest) {
			c := m.Components["agent"]
			c.Image = "ghcr.io/example/riwaq-agent:1@" + digest('c')
			m.Components["agent"] = c
		},
		"a missing component":             func(m *Manifest) { delete(m.Components, "keycloak") },
		"a bad content ID":                func(m *Manifest) { c := m.Components["agent"]; c.ID = "sha256:abc"; m.Components["agent"] = c },
		"a file outside the list":         func(m *Manifest) { m.Files["../../etc/cron.d/x"] = "x" },
		"a script as a file":              func(m *Manifest) { m.Files["install.sh"] = "x" },
		"no compose file":                 func(m *Manifest) { delete(m.Files, "compose.yaml") },
		"a release that is not v+version": func(m *Manifest) { m.Release = "1.5.0" },
		"an upgrade path past itself":     func(m *Manifest) { m.UpgradeFrom = "2.0.0" },
		"another schema":                  func(m *Manifest) { m.Schema = 2 },
		"a future publication":            func(m *Manifest) { m.Published = now.Add(72 * time.Hour) },
		"an app with an outside path": func(m *Manifest) {
			m.Catalog = []App{{ID: "drive", Component: "admin", Name: map[string]string{"en": "D", "ar": "د"}, Path: "https://evil.example/", Services: []string{"drive"}}}
		},
		"an app of no component": func(m *Manifest) {
			m.Catalog = []App{{ID: "drive", Component: "nothing", Name: map[string]string{"en": "D", "ar": "د"}, Path: "/drive/", Services: []string{"drive"}}}
		},
	}
	for name, change := range cases {
		m := sample("1.5.0")
		change(m)
		body, _ := json.Marshal(m)
		sig, _ := Sign(body, "k", priv)
		var invalid *Invalid
		if _, err := Verify(body, sig, keys, now); !errors.As(err, &invalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A field this version does not know is refused rather than ignored.
	body, _ := json.Marshal(sample("1.5.0"))
	body = []byte(strings.Replace(string(body), `{"schema":1,`, `{"schema":1,"runAsRoot":true,`, 1))
	sig, _ := Sign(body, "k", priv)
	if _, err := Verify(body, sig, keys, now); err == nil {
		t.Error("unknown field accepted")
	}
}

func TestCanUpdate(t *testing.T) {
	m := sample("1.5.0")
	m.UpgradeFrom = "1.4.0"
	for installed, code := range map[string]string{"1.4.2": "", "1.4.0": "", "1.5.0": "same_version", "1.6.0": "older_version", "1.3.9": "upgrade_path", "1.5.0-rc.1": ""} {
		err := m.CanUpdate(installed)
		var r *Refused
		if code == "" && err != nil || code != "" && (!errors.As(err, &r) || r.Code != code) {
			t.Errorf("%s: %v", installed, err)
		}
	}
}

func TestCompare(t *testing.T) {
	order := []string{"0.9.9", "1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "1.0.1", "1.10.0", "2.0.0"}
	for i := range order {
		for j := range order {
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got := Compare(order[i], order[j]); got != want {
				t.Errorf("Compare(%s, %s) = %d", order[i], order[j], got)
			}
		}
	}
}

func TestComponentIDs(t *testing.T) {
	cfg, manifest := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64)
	c := Component{Image: "ghcr.io/op-3/riwaq-admin@" + manifest, ID: cfg}
	if got := c.IDs(); !slices.Equal(got, []string{cfg, manifest}) {
		t.Errorf("IDs: %v", got)
	}
	// An image named by its ID alone has one.
	if got := (Component{Image: "riwaq/admin@" + cfg, ID: cfg}).IDs(); !slices.Equal(got, []string{cfg}) {
		t.Errorf("IDs of the same digest: %v", got)
	}
}

func TestOptionalImages(t *testing.T) {
	pub, priv := keyPair(t)
	keys := []Key{{ID: "k", Public: pub}}
	good := `{"livekit":{"version":"1.5.0","image":"docker.io/livekit/livekit-server@` + digest('2') + `","id":"` + digest('3') + `","size":5,"app":"meet"}}`
	read := func(compose string) (*Manifest, error) {
		m := sample("1.5.0")
		m.Catalog = []App{{ID: "meet", Component: "portal", Name: map[string]string{"en": "M", "ar": "م"}, Path: "/meet/", Services: []string{"meet", "livekit"}}}
		m.Files["compose.yaml"] = compose
		body, _ := json.Marshal(m)
		sig, _ := Sign(body, "k", priv)
		return Verify(body, sig, keys, now)
	}
	m, err := read("name: riwaq\n" + OptionalLine + good + "\nservices: {}\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := m.AppImages(m.Catalog[0]); !slices.Equal(got, []string{"portal", "livekit"}) {
		t.Errorf("images of the app: %v", got)
	}
	if c, ok := m.Image("livekit"); !ok || c.Size != 5 {
		t.Errorf("livekit: %+v %v", c, ok)
	}
	if _, ok := m.Components["livekit"]; ok {
		t.Error("an optional image counts as a component, which every offline package must hold")
	}
	if m, err := read("name: riwaq\nservices: {}\n"); err != nil || len(m.Optional()) != 0 {
		t.Errorf("a release without any: %v", err)
	}
	for name, line := range map[string]string{
		"a tag":              strings.Replace(good, "@"+digest('2'), ":latest", 1),
		"of no app":          strings.Replace(good, `"app":"meet"`, `"app":"chat"`, 1),
		"a component's name": strings.Replace(good, `"livekit":{`, `"admin":{`, 1),
		"another field":      strings.Replace(good, `"size":5`, `"size":5,"run":"x"`, 1),
		"twice":              good + "\n" + OptionalLine + good,
	} {
		if _, err := read("name: riwaq\n" + OptionalLine + line + "\n"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
