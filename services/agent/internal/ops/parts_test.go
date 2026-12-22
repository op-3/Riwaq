package ops

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"riwaq/agent/internal/engine"
	"riwaq/agent/internal/settings"
	"riwaq/agent/release"
)

// appDocker is a Docker that can pull any image a release names, and a database that takes any statement.
type appDocker struct {
	fakeDocker
	refs    map[string]string // image → content ID
	images  map[string]bool
	pulled  []string
	sql     []string
	volumes []string // deleted
}

func (d *appDocker) ImageID(_ context.Context, ref string) (string, error) {
	if d.images[ref] {
		return ref, nil
	}
	return "", engine.ErrNoImage
}
func (d *appDocker) Pull(_ context.Context, ref string, _ func(string)) error {
	d.pulled = append(d.pulled, ref)
	d.images[d.refs[ref]] = true
	return nil
}
func (d *appDocker) Load(context.Context, io.Reader, func(string)) error { return nil }
func (d *appDocker) Tag(context.Context, string, string) error           { return nil }
func (d *appDocker) RemoveVolume(_ context.Context, name string) error {
	d.volumes = append(d.volumes, name)
	return nil
}
func (d *appDocker) Version(context.Context) (string, error) { return "29.0.0", nil }
func (d *appDocker) Helper(context.Context, string, []string, []string, []string) error {
	return nil
}
func (d *appDocker) Exec(_ context.Context, _ string, _, _ []string, stdin io.Reader, _, _ io.Writer) (int, error) {
	b, _ := io.ReadAll(stdin)
	d.sql = append(d.sql, string(b))
	return 0, nil
}

// appCompose answers "meet media" as Meet does.
type appCompose struct{ fakeCompose }

func (c *appCompose) Run(_ context.Context, log func(string), service string, args ...string) error {
	c.calls = append(c.calls, "run "+service+" "+strings.Join(args, " "))
	log("media tcp 203.0.113.9:7881 ok")
	return nil
}

// offered is an installation of the release this repository describes, with images that only have a digest.
func offered(t *testing.T, env string) (Apps, *appDocker, *appCompose) {
	t.Helper()
	a := appsDir(t, env)
	raw, err := os.ReadFile("../../../../release/release.json")
	if err != nil {
		t.Fatal(err)
	}
	var def struct {
		Version, Channel, UpgradeFrom, RestoresFrom, Recovery string
		Requirements                                          release.Requirements
		Catalog                                               []release.App
	}
	if err := json.Unmarshal(raw, &def); err != nil {
		t.Fatal(err)
	}
	d := &appDocker{refs: map[string]string{}, images: map[string]bool{}}
	n := 0
	image := func(name string) release.Component {
		n += 2
		c := release.Component{Version: def.Version, Image: fmt.Sprintf("ghcr.io/example/riwaq-%s@sha256:%064x", name, n), ID: fmt.Sprintf("sha256:%064x", n+1), Size: 1 << 20}
		d.refs[c.Image] = c.ID
		return c
	}
	m := release.Manifest{Schema: release.Schema, Version: def.Version, Release: "v" + def.Version, Commit: strings.Repeat("a", 40), Channel: def.Channel, Published: time.Now().UTC().Add(-time.Hour),
		UpgradeFrom: def.UpgradeFrom, RestoresFrom: def.RestoresFrom, Recovery: def.Recovery, Requirements: def.Requirements, Catalog: def.Catalog, Components: map[string]release.Component{}}
	for _, c := range []string{"admin", "agent", "keycloak", "portal", "drive", "drive-preview", "meet"} {
		m.Components[c] = image(c)
	}
	optional := map[string]release.Optional{}
	for name, app := range map[string]string{"meet-relay": "meet", "livekit": "meet-media", "egress": "meet-recording", "meet-captions": "meet-captions"} {
		optional[name] = release.Optional{Component: image(name), App: app}
	}
	line, _ := json.Marshal(optional)
	m.Files = map[string]string{"compose.yaml": "name: riwaq\n" + release.OptionalLine + string(line) + "\n"}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	body, _ := json.Marshal(m)
	sig, _ := release.Sign(body, "test", priv)
	a.Updates.Keys = func() ([]release.Key, error) { return []release.Key{{ID: "test", Public: pub}}, nil }
	c := &appCompose{}
	a.Updates.Docker, a.Updates.Compose = d, c
	if err := a.Updates.keep(&m, body, sig); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(a.Updates.Dir, "release.json"), body, 0o644)
	os.WriteFile(filepath.Join(a.Updates.Dir, "secrets", "secrets.env"), []byte("SESSION_KEY=k\n"), 0o600)
	return a, d, c
}

// perform runs one operation to its end.
func perform(t *testing.T, a Apps, kind Kind, params map[string]string) Operation {
	t.Helper()
	m, err := Open(context.Background(), t.TempDir(), map[string]Kind{"app.do": kind})
	if err != nil {
		t.Fatal(err)
	}
	o, err := m.Start(context.Background(), "app.do", params, k1, who, "")
	if err != nil {
		t.Fatal(err)
	}
	m.Wait()
	got, _ := m.Get(o.ID)
	return got
}

func TestMeetIsInstalledAndRemoved(t *testing.T) {
	a, d, c := offered(t, "RIWAQ_CADDYFILE=single-domain.caddy\nRIWAQ_SITE=work.example.test\nRIWAQ_HTTPS_PORT=443\nRIWAQ_APPS=drive\nDRIVE_URL=https://work.example.test/drive\nRIWAQ_APP_HEALTH=drive=http://drive:8080/readyz\n")
	env, secrets := filepath.Join(a.Updates.Dir, "config", "riwaq.env"), filepath.Join(a.Updates.Dir, "secrets", "secrets.env")
	get := func(k string) string { v, _ := settings.Get(env, k); return v }
	secret := func(k string) string { v, _ := settings.Get(secrets, k); return v }

	for name, x := range map[string]struct {
		p    map[string]string
		code string
	}{
		"no address for media":           {map[string]string{"app": "meet"}, "bad_params"},
		"a name instead of an address":   {map[string]string{"app": "meet", "mediaIP": "meet.example.test"}, "bad_params"},
		"this machine's own address":     {map[string]string{"app": "meet", "mediaIP": "127.0.0.1"}, "bad_params"},
		"a part before Meet":             {map[string]string{"app": "meet-media"}, "needs_app"},
		"recording without media server": {map[string]string{"app": "meet", "mediaIP": "203.0.113.9", "with": "meet-recording"}, "bad_params"},
		"Drive as a part of Meet":        {map[string]string{"app": "meet", "mediaIP": "203.0.113.9", "with": "drive"}, "bad_params"},
		"the same part twice":            {map[string]string{"app": "meet", "mediaIP": "203.0.113.9", "with": "meet-media,meet-media"}, "bad_params"},
		"an unknown part":                {map[string]string{"app": "meet", "mediaIP": "203.0.113.9", "with": "../x"}, "unknown_app"},
		"an address for media for Drive": {map[string]string{"app": "drive", "mediaIP": "203.0.113.9"}, "bad_params"},
	} {
		if err := a.check(context.Background(), x.p); refusedCode(err) != x.code {
			t.Errorf("%s: %v", name, err)
		}
	}

	o := perform(t, a, a.InstallKind(), map[string]string{"app": "meet", "mediaIP": "203.0.113.9", "with": "meet-media,meet-recording", "backup": "no"})
	if o.State != Done {
		t.Fatalf("install: %s %+v", o.State, o.Failure)
	}
	for k, want := range map[string]string{
		"RIWAQ_APPS": "drive,meet,meet-media,meet-recording", "MEET_URL": "https://work.example.test/meet", "RIWAQ_MEET_HOST": "", "MEET_MEDIA_IP": "203.0.113.9",
		"MEET_LIVEKIT_URL": "/media", "MEET_BUS_ADDR": "meet-bus:6379", "MEET_RECORDINGS_DIR": "/recordings", "MEET_DRIVE_URL": "http://drive:8090", "MEET_CAPTIONS_URL": "",
		"RIWAQ_APP_HEALTH": "drive=http://drive:8080/readyz,meet=http://meet:8080/readyz", "RIWAQ_LIVEKIT_IMAGE": "riwaq/livekit:0.2.0", "RIWAQ_MEET_RELAY_IMAGE": "riwaq/meet-relay:0.2.0",
		"RIWAQ_EGRESS_IMAGE": "riwaq/egress:0.2.0", "RIWAQ_MEET_CAPTIONS_IMAGE": "", "DRIVE_URL": "https://work.example.test/drive",
	} {
		if get(k) != want {
			t.Errorf("%s = %q, want %q", k, get(k), want)
		}
	}
	// Only what was asked for is downloaded.
	if len(d.pulled) != 4 || slices.ContainsFunc(d.pulled, func(s string) bool { return strings.Contains(s, "captions") }) {
		t.Errorf("pulled %v", d.pulled)
	}
	for _, want := range []string{"up meet meet-relay", "up livekit", "up meet-bus egress", "up drive rustfs drive-preview", "up admin", "up portal", "up caddy", "run meet media"} {
		if !slices.Contains(c.calls, want) {
			t.Errorf("not done: %s in %v", want, c.calls)
		}
	}
	key, feed := secret("MEET_SESSION_KEY"), secret("MEET_FEED_SECRET")
	if key == "" || len(feed) < 32 || secret("MEET_LIVEKIT_SECRET") == "" || secret("MEET_BUS_PASSWORD") == "" || secret("MEET_CAPTIONS_SECRET") != "" {
		t.Error("the secrets are not those of what is installed")
	}
	for _, w := range []string{key, feed, secret("MEET_DB_PASSWORD")} {
		if raw, _ := json.Marshal(o); strings.Contains(string(raw), w) {
			t.Error("a secret is in the operation's record")
		}
	}

	// Again, to repair it: the same address and secrets, nothing downloaded twice.
	c.calls, d.pulled = nil, nil
	if o := perform(t, a, a.InstallKind(), map[string]string{"app": "meet", "backup": "no"}); o.State != Done {
		t.Fatalf("repair: %+v", o.Failure)
	}
	if len(d.pulled) != 0 || secret("MEET_SESSION_KEY") != key || get("MEET_MEDIA_IP") != "203.0.113.9" || get("RIWAQ_APPS") != "drive,meet,meet-media,meet-recording" {
		t.Error("a repair changed the installation")
	}

	// The media server leaves with the recorder, which needs it. Meet stays.
	c.calls = nil
	if o := perform(t, a, a.RemoveKind(), map[string]string{"app": "meet-media", "data": "keep"}); o.State != Done {
		t.Fatalf("removing a part: %+v", o.Failure)
	}
	if get("RIWAQ_APPS") != "drive,meet" || get("MEET_LIVEKIT_URL") != "" || get("MEET_BUS_ADDR") != "" || get("MEET_URL") == "" {
		t.Errorf("after removing the media server: %s", get("RIWAQ_APPS"))
	}
	if i, j := slices.Index(c.calls, "rm meet-recording meet-bus egress"), slices.Index(c.calls, "rm meet-media livekit"); i < 0 || j < i {
		t.Errorf("order: %v", c.calls)
	}

	// Kept data: the secrets that open it stay. Nothing is deleted.
	d.sql, c.calls = nil, nil
	if o := perform(t, a, a.RemoveKind(), map[string]string{"app": "meet", "data": "keep"}); o.State != Done {
		t.Fatalf("remove: %+v", o.Failure)
	}
	if get("RIWAQ_APPS") != "drive" || get("MEET_URL") != "" || get("RIWAQ_APP_HEALTH") != "drive=http://drive:8080/readyz" || get("MEET_DRIVE_URL") != "" {
		t.Error("Meet is still in the settings")
	}
	if len(d.sql) != 0 || len(d.volumes) != 0 || secret("MEET_SESSION_KEY") != key {
		t.Errorf("data was touched: %v %v", d.sql, d.volumes)
	}
	// Admin forgets Meet before its services stop, so that nobody is sent to it.
	if i, j := slices.Index(c.calls, "up admin"), slices.Index(c.calls, "rm meet meet meet-relay"); i < 0 || j < i {
		t.Errorf("order: %v", c.calls)
	}

	// Installed again and removed with its data.
	if o := perform(t, a, a.InstallKind(), map[string]string{"app": "meet", "with": "meet-captions"}); o.State != Done {
		t.Fatalf("again: %+v", o.Failure)
	}
	d.sql = nil
	if o := perform(t, a, a.RemoveKind(), map[string]string{"app": "meet", "data": "delete"}); o.State != Done {
		t.Fatalf("remove with data: %+v", o.Failure)
	}
	if len(d.sql) != 1 || !strings.Contains(d.sql[0], "DROP DATABASE IF EXISTS riwaq_meet ") || strings.Contains(d.sql[0], "drive") {
		t.Errorf("statements: %v", d.sql)
	}
	slices.Sort(d.volumes)
	if !slices.Equal(d.volumes, []string{"meet-models", "meet-recordings"}) {
		t.Errorf("volumes: %v", d.volumes)
	}
	if secret("MEET_SESSION_KEY") != "" || secret("SESSION_KEY") != "k" || get("RIWAQ_APPS") != "drive" {
		t.Error("the secrets are not right")
	}
}

func TestRemoveRefuses(t *testing.T) {
	a, _, _ := offered(t, "RIWAQ_APPS=drive\n")
	check := a.RemoveKind().Check
	for name, x := range map[string]struct {
		p    map[string]string
		code string
	}{
		"Drive, whose files are the organization's": {map[string]string{"app": "drive", "data": "keep"}, "not_removable"},
		"Admin":                    {map[string]string{"app": "admin", "data": "keep"}, "not_removable"},
		"not installed":            {map[string]string{"app": "meet", "data": "keep"}, "not_installed"},
		"nothing said of its data": {map[string]string{"app": "meet"}, "bad_params"},
		"another parameter":        {map[string]string{"app": "meet", "data": "keep", "volume": "x"}, "bad_params"},
	} {
		if err := check(context.Background(), x.p); refusedCode(err) != x.code {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAppServices(t *testing.T) {
	a, _, _ := offered(t, "RIWAQ_APPS=drive,meet,meet-media\n")
	if got := appServices(a.Updates.Dir); !slices.Equal(got, []string{"drive", "rustfs", "drive-preview", "meet", "meet-relay", "livekit"}) {
		t.Errorf("%v", got)
	}
}

func TestWiringNamesEverySetting(t *testing.T) {
	all, none := wiring([]string{"drive", "meet", "meet-media", "meet-recording", "meet-captions"}), wiring(nil)
	for _, k := range slices.Sorted(maps.Keys(all)) {
		if v, ok := none[k]; all[k] == "" || !ok || v != "" {
			t.Errorf("%s: %q and %q", k, all[k], v)
		}
	}
}

// brokenCompose is Compose when a service does not come up: it names the container and gives an error.
type brokenCompose struct {
	appCompose
	says string
}

func (c *brokenCompose) Up(_ context.Context, log func(string), _ ...string) error {
	log(c.says)
	return errors.New("docker compose up ended with code 1")
}

func TestAServiceThatDoesNotStartIsNamed(t *testing.T) {
	for says, want := range map[string][2]string{
		"container riwaq-meet-relay-1 is unhealthy":                          {"not_healthy", "meet-relay"},
		"container riwaq-meet-1 exited (1)":                                  {"not_healthy", "The service meet "},
		"Bind for 0.0.0.0:3478 failed: port is already allocated":            {"port_taken", "holds a port"},
		"Error response from daemon: something nobody has seen before today": {"failed", ""},
	} {
		a, _, _ := offered(t, "RIWAQ_CADDYFILE=single-domain.caddy\nRIWAQ_SITE=riwaq.wahat.example\nADMIN_URL=https://riwaq.wahat.example/admin\nPORTAL_URL=https://riwaq.wahat.example\n")
		a.Updates.Compose = &brokenCompose{says: says}
		o := perform(t, a, a.InstallKind(), map[string]string{"app": "meet", "mediaIP": "203.0.113.9"})
		if o.State != Failed || o.Failure.Code != want[0] || !strings.Contains(o.Failure.Detail, want[1]) {
			t.Errorf("%s: %+v", says, o.Failure)
		}
	}
}
