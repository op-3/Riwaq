package updates

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/agent"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/testdb"
	"riwaq/agent/release"
	"riwaq/common/httpx"
)

var now = time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)

// The manifest of this server's architecture; the fake GitHub lists another architecture's too, which must be ignored.
var manifestAsset, signatureAsset = release.Assets(runtime.GOARCH)

func digest(c byte) string { return "sha256:" + strings.Repeat(string(c), 64) }

func manifest(version string) []byte {
	comp := func(name string, c byte) release.Component {
		return release.Component{Version: version, Image: "ghcr.io/example/riwaq-" + name + "@" + digest(c), ID: digest(c + 1), Size: 1000}
	}
	m := release.Manifest{Schema: 1, Version: version, Release: "v" + version, Commit: strings.Repeat("a", 40), Channel: "stable",
		Published: now.Add(-time.Hour), UpgradeFrom: "1.0.0", RestoresFrom: "1.0.0", Recovery: "Restores the backup taken before the update.",
		Notes:        map[string][]release.Note{"en": {{Title: "Faster uploads", Kind: "feature"}}, "ar": {{Title: "رفع أسرع"}}},
		Components:   map[string]release.Component{"admin": comp("admin", 'a'), "agent": comp("agent", 'c'), "keycloak": comp("keycloak", 'e'), "portal": comp("portal", '0')},
		Requirements: release.Requirements{CPUs: 2, MemoryMB: 4096, DiskMB: 2048, Docker: "27.0", Downtime: "2-3", Duration: "10"},
		Files:        map[string]string{"compose.yaml": "services: {}\n"},
	}
	b, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	return b
}

// github is the part of the GitHub API the update check uses, over TLS like the real one.
type github struct {
	mu      sync.Mutex
	srv     *httptest.Server
	assets  map[string][]byte
	asked   []string // If-None-Match of each list request
	limited bool
	missing string // an asset that answers 404
}

func (g *github) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if r.Header.Get("User-Agent") != "riwaq-update-check" {
		http.Error(w, "no user agent", http.StatusForbidden)
		return
	}
	if r.URL.Path == "/repos/nahj/riwaq/releases" {
		g.asked = append(g.asked, r.Header.Get("If-None-Match"))
		if g.limited {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", fmt.Sprint(now.Add(40*time.Minute).Unix()))
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Header.Get("If-None-Match") == `"list-1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		asset := func(tag, name string) map[string]any {
			return map[string]any{"name": name, "browser_download_url": g.srv.URL + "/download/" + tag + "/" + name, "size": 100}
		}
		both := func(tag string) []any {
			return []any{asset(tag, "riwaq-release-other.json"), asset(tag, manifestAsset), asset(tag, signatureAsset)}
		}
		w.Header().Set("ETag", `"list-1"`)
		json.NewEncoder(w).Encode([]map[string]any{
			{"tag_name": "v1.5.0", "published_at": now.Add(-48 * time.Hour), "assets": both("v1.5.0")},
			{"tag_name": "v1.4.9", "published_at": now.Add(-24 * time.Hour), "assets": both("v1.4.9")},
			{"tag_name": "v1.4.8", "published_at": now.Add(-72 * time.Hour), "assets": []any{}},
			{"tag_name": "v1.6.0", "published_at": now.Add(-time.Hour), "assets": both("v1.6.0")},
			{"tag_name": "v2.0.0", "draft": true, "assets": both("v2.0.0")},
			{"tag_name": "nightly", "assets": both("nightly")},
		})
		return
	}
	if r.URL.Path == g.missing {
		http.NotFound(w, r)
		return
	}
	b, ok := g.assets[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Write(b)
}

func signed(t *testing.T, version, id string, key ed25519.PrivateKey) (body, sig []byte) {
	body = manifest(version)
	sig, err := release.Sign(body, id, key)
	if err != nil {
		t.Fatal(err)
	}
	return body, sig
}

func newService(t *testing.T) (*Service, *github, *authz.Actor) {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	_, stranger, _ := ed25519.GenerateKey(rand.Reader)
	keys, err := release.ParseKeys("riwaq-test=" + base64.StdEncoding.EncodeToString(pub))
	if err != nil {
		t.Fatal(err)
	}
	g := &github{assets: map[string][]byte{}}
	for tag, k := range map[string]ed25519.PrivateKey{"v1.5.0": priv, "v1.4.9": stranger, "v1.6.0": priv} {
		id := "riwaq-test"
		body, sig := signed(t, strings.TrimPrefix(tag, "v"), id, k)
		g.assets["/download/"+tag+"/"+manifestAsset], g.assets["/download/"+tag+"/"+signatureAsset] = body, sig
	}
	g.srv = httptest.NewTLSServer(g)
	t.Cleanup(g.srv.Close)
	pool := testdb.New(t)
	s := New(pool, agent.New("", ""), Config{Repository: "nahj/riwaq", API: g.srv.URL, Keys: keys, Upload: t.TempDir()})
	s.http.Transport = g.srv.Client().Transport
	s.now = func() time.Time { return now }
	a := testdb.Actor(t, pool, authz.Actor{ID: testdb.Admin(t, pool, "noura@example.com", "super_admin", nil), Name: "Noura", AuthTime: time.Now()})
	return s, g, a
}

func TestCheck(t *testing.T) {
	ctx := context.Background()
	s, g, a := newService(t)
	g.missing = "/download/v1.6.0/" + signatureAsset // GitHub fails on one file this time

	if err := s.Check(ctx); err != nil {
		t.Fatal(err)
	}
	v, err := s.View(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if v.Check.State != "ok" || v.Agent.State != "absent" {
		t.Fatalf("check %+v, agent %+v", v.Check, v.Agent)
	}
	got := map[string]string{}
	for _, r := range v.Releases {
		got[r.Version] = fmt.Sprintf("%v/%s", r.Verified, r.Problem)
	}
	// 1.5.0 is authentic, but with no installed version known it is not offered (no Agent here).
	want := map[string]string{"1.5.0": "true/installed_unknown", "1.4.9": "false/not_authentic", "1.4.8": "false/unsigned"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("releases %v, want %v (drafts, odd tags and an unreadable release are left out)", got, want)
	}
	if v.Latest != nil {
		t.Errorf("latest %+v offered without a known installed version", v.Latest)
	}

	// The failed file means the list is asked for again in full, not "not modified".
	g.missing = ""
	if err := s.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(g.asked) != `[  "list-1"]` {
		t.Errorf("If-None-Match sent %q", g.asked)
	}
	if v, _ = s.View(ctx, a); len(v.Releases) != 4 || v.Releases[0].Version != "1.6.0" {
		t.Errorf("after the retry: %+v", v.Releases)
	}

	// What a page shows against an installed version: what changes and how much is downloaded.
	r, err := db.New(s.pool).GetRelease(ctx, "1.6.0")
	if err != nil {
		t.Fatal(err)
	}
	installed := &agent.Installed{Version: "1.4.2", Components: map[string]agent.Component{
		"admin": {Version: "1.4.2", ID: "sha256:old"}, "agent": {Version: "1.6.0", ID: digest('d')}, "keycloak": {Version: "1.4.2", ID: "sha256:old"}}}
	d := s.describe(r.Version, r.Channel, r.Published, r.Verified, r.Problem, r.Manifest, r.Signature, installed)
	// Portal, part of every installation, comes with the update to a server that does not run it yet.
	if d.Problem != "" || len(d.Changes) != 3 || d.Changes[2] != (Change{Component: "portal", To: "1.6.0"}) || d.Download != 3000 || d.Requirements == nil || len(d.Notes["ar"]) != 1 {
		t.Errorf("described %+v", d)
	}
	// Signed for a version this one can't be updated from.
	installed.Version = "1.7.0"
	if d := s.describe(r.Version, r.Channel, r.Published, r.Verified, r.Problem, r.Manifest, r.Signature, installed); d.Problem != "older_version" {
		t.Errorf("older release: %q", d.Problem)
	}
	// A manifest changed in the database after it was checked no longer counts.
	if d := s.describe(r.Version, r.Channel, r.Published, true, "", bytes.Replace(r.Manifest, []byte("Faster"), []byte("Slower"), 1), r.Signature, installed); d.Problem != "not_authentic" {
		t.Errorf("tampered stored manifest: %q", d.Problem)
	}
}

func TestRateLimit(t *testing.T) {
	ctx := context.Background()
	s, g, a := newService(t)
	g.limited = true
	if err := s.Check(ctx); err != nil {
		t.Fatal(err)
	}
	v, _ := s.View(ctx, a)
	if v.Check.State != "rate_limited" || v.Check.RetryAfter == nil || !v.Check.RetryAfter.Equal(now.Add(40*time.Minute)) {
		t.Fatalf("check %+v", v.Check)
	}
	// Until GitHub's time, nothing is asked, by the schedule or by a person.
	if err := s.Check(ctx); err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return now.Add(10 * time.Minute) }
	if err := s.CheckNow(ctx, a); err == nil {
		t.Error("checked by hand inside GitHub's limit")
	}
	if len(g.asked) != 1 {
		t.Errorf("asked GitHub %d times", len(g.asked))
	}
	g.limited = false
	s.now = func() time.Time { return now.Add(41 * time.Minute) }
	if err := s.CheckNow(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckNow(ctx, a); !errors.Is(err, ErrThrottled) {
		t.Errorf("second check within a minute: %v", err)
	}
}

// Turned off for an isolated network: GitHub is not asked, by the schedule or by a person, and a change of the other
// settings that leaves the switch out keeps it off.
func TestLookOff(t *testing.T) {
	ctx := context.Background()
	s, g, a := newService(t)
	off := false
	if err := s.PutSettings(ctx, a, Settings{Channel: "stable", WindowAt: "02:00", WindowHours: 3, Look: &off}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSettings(ctx, a, Settings{Channel: "candidate", WindowAt: "03:00", WindowHours: 3}); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckNow(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(ctx); err != nil {
		t.Fatal(err)
	}
	v, _ := s.View(ctx, a)
	if len(g.asked) != 0 || v.Check.State != "off" || v.Settings.Look == nil || *v.Settings.Look {
		t.Fatalf("asked %d times, check %+v, look %v", len(g.asked), v.Check, v.Settings.Look)
	}
}

func TestSettingsAndPlan(t *testing.T) {
	ctx := context.Background()
	s, _, a := newService(t)
	var he *httpx.Error
	if err := s.PutSettings(ctx, a, Settings{Channel: "nightly", WindowDay: 9, WindowAt: "25:00", WindowHours: 0}); !errors.As(err, &he) || len(he.Fields) != 4 {
		t.Errorf("invalid settings: %v", err)
	}
	if err := s.PutSettings(ctx, a, Settings{Channel: "candidate", Automatic: true, WindowDay: 7, WindowAt: "01:00", WindowHours: 3}); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.View(ctx, a); v.Settings.Look == nil || !*v.Settings.Look || (Settings{v.Settings.Channel, v.Settings.Automatic, v.Settings.WindowDay, v.Settings.WindowAt, v.Settings.WindowHours, nil}) != (Settings{"candidate", true, 7, "01:00", 3, nil}) {
		t.Errorf("saved %+v", v.Settings)
	}
	if err := s.Plan(ctx, a, "1.5.0", now.Add(-time.Hour)); !errors.As(err, &he) || he.Fields["at"] != "range" {
		t.Errorf("plan in the past: %v", err)
	}
	if err := s.Plan(ctx, a, "1.5.0", now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.View(ctx, a); v.Planned == nil || v.Planned.Version != "1.5.0" {
		t.Errorf("planned %+v", v.Planned)
	}
	if err := s.Plan(ctx, a, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.View(ctx, a); v.Planned != nil {
		t.Errorf("cancelled plan still there: %+v", v.Planned)
	}
	// The window is the organization's, every day here from 01:00 for 3 hours.
	st, err := db.New(s.pool).UpdateSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		at   time.Time
		want bool
	}{{time.Date(2026, 12, 20, 0, 59, 0, 0, time.UTC), false}, {time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC), true}, {time.Date(2026, 12, 20, 3, 59, 0, 0, time.UTC), true}, {time.Date(2026, 12, 20, 4, 0, 0, 0, time.UTC), false}} {
		s.now = func() time.Time { return c.at }
		if got := s.inWindow(st, time.UTC); got != c.want {
			t.Errorf("at %s: in window %v", c.at.Format(time.TimeOnly), got)
		}
	}
	// A viewer can't change anything.
	pool := s.pool
	viewer := testdb.Actor(t, pool, authz.Actor{ID: testdb.Admin(t, pool, "auditor@example.com", "auditor", nil), Name: "A", AuthTime: time.Now()})
	if err := s.PutSettings(ctx, viewer, Settings{Channel: "stable", WindowAt: "02:00", WindowHours: 1}); !errors.Is(err, httpx.ErrForbidden) {
		t.Errorf("auditor changed settings: %v", err)
	}
}

func TestPackageUpload(t *testing.T) {
	ctx := context.Background()
	s, _, a := newService(t)
	data := bytes.Repeat([]byte("riwaq-package-"), 300) // 4200 bytes
	if _, err := s.NewUpload(ctx, a, 10); err == nil {
		t.Error("accepted a package of 10 bytes")
	}
	u, err := s.NewUpload(ctx, a, int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if u, err = s.Append(ctx, a, u.ID, 0, bytes.NewReader(data[:1000])); err != nil || u.Offset != 1000 {
		t.Fatal(u, err)
	}
	// The same part sent again, after a lost answer, is refused and not added twice.
	var he *httpx.Error
	if _, err := s.Append(ctx, a, u.ID, 0, bytes.NewReader(data[:1000])); !errors.As(err, &he) || he.Code != "offset" {
		t.Errorf("repeated part: %v", err)
	}
	if st, _ := s.UploadState(ctx, a, u.ID); st.Offset != 1000 {
		t.Errorf("state %+v", st)
	}
	if _, err := s.Import(ctx, a, u.ID, uuid.New()); !errors.As(err, &he) || he.Code != "incomplete" {
		t.Errorf("import of half a package: %v", err)
	}
	if _, err := s.Append(ctx, a, u.ID, 1000, bytes.NewReader(append(data[1000:], 'x'))); !errors.As(err, &he) || he.Code != "too_large" {
		t.Errorf("more than the size: %v", err)
	}
	if st, _ := s.UploadState(ctx, a, u.ID); st.Offset != st.Size {
		t.Errorf("after the extra byte: %+v", st)
	}
	got, _ := os.ReadFile(s.part(u.ID))
	if !bytes.Equal(got, data) {
		t.Error("the package arrived changed")
	}
	// Without an Agent the import fails, and the complete package stays for a second attempt.
	if _, err := s.Import(ctx, a, u.ID, uuid.New()); err == nil {
		t.Error("imported without an Agent")
	}
	if st, err := s.UploadState(ctx, a, u.ID); err != nil || st.Offset != st.Size {
		t.Errorf("after the failed import: %+v %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(s.packages(), u.ID+".riwaq-offline.tar")); err != nil {
		t.Error(err)
	}
	for _, id := range []string{"../../etc/passwd", strings.Repeat("a", 31)} {
		if _, err := s.UploadState(ctx, a, id); !errors.Is(err, httpx.ErrNotFound) {
			t.Errorf("%q: %v", id, err)
		}
	}
}
