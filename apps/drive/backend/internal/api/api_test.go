package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/common/directory"
	"riwaq/common/pg"
	"riwaq/common/seal"
	"riwaq/common/session"
	"riwaq/common/testkit"
	"riwaq/drive/internal/files"
	"riwaq/drive/internal/storage"
	"riwaq/drive/migrations"
)

const (
	noura  = "01900000-0000-7000-8000-000000000001"
	omar   = "01900000-0000-7000-8000-000000000002"
	team   = "01900000-0000-7000-8000-0000000000a2"
	secret = "a-secret-of-at-least-thirty-two-characters"
	origin = "http://drive.test"
)

// feed is Admin's directory feed as Drive reads it.
type feed struct {
	mu      sync.Mutex
	changes []directory.Change
}

func (f *feed) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+secret {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	out := map[string]any{"changes": []directory.Change{}, "next": after, "more": false}
	var list []directory.Change
	for _, c := range f.changes {
		if c.Seq > after {
			list = append(list, c)
			out["next"] = c.Seq
		}
	}
	if list != nil {
		out["changes"] = list
	}
	json.NewEncoder(w).Encode(out)
}

func (f *feed) add(entity, id, data string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.changes = append(f.changes, directory.Change{Seq: int64(len(f.changes) + 1), Entity: entity, ID: id, Data: json.RawMessage(data)})
}

type world struct {
	t      *testing.T
	ctx    context.Context
	feed   *feed
	reader *directory.Reader
	url    string
	admin  *httptest.Server
	now    atomic.Int64 // Drive's clock, in Unix nanoseconds
	files  *files.Service
}

func (w *world) read() {
	w.t.Helper()
	for more := true; more; {
		var err error
		if more, err = w.reader.Step(w.ctx); err != nil {
			w.t.Fatal(err)
		}
	}
}

func start(t *testing.T) *world {
	ctx := context.Background()
	url := testkit.Postgres(t)
	owner, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.Close)
	if _, err := owner.Exec(ctx, `CREATE ROLE riwaq_drive_app LOGIN PASSWORD 'app'`); err != nil {
		t.Fatal(err)
	}
	if err := pg.Migrate(ctx, url, migrations.FS); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, strings.Replace(url, "postgres:test@", "riwaq_drive_app:app@", 1))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	endpoint, ak, sk := testkit.RustFS(t)
	store := storage.New(storage.Config{Endpoint: endpoint, AccessKey: ak, SecretKey: sk, Bucket: "riwaq-drive"})
	ready, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := store.Ready(ready); err != nil {
		t.Fatal(err)
	}
	f := &feed{}
	admin := httptest.NewServer(f)
	t.Cleanup(admin.Close)
	w := &world{t: t, ctx: ctx, feed: f, admin: admin}
	w.now.Store(time.Now().UnixNano())
	w.reader = &directory.Reader{Copy: directory.NewCopy(), Pool: pool, Feed: admin.URL, Secret: secret}
	box, err := seal.New("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Directory: w.reader, PublicURL: origin, Ready: func(context.Context) error { return nil },
		Now:     func() time.Time { return time.Unix(0, w.now.Load()) },
		Files:   &files.Service{Pool: pool, Store: store, Directory: w.reader.Copy, Box: box, Limits: files.DefaultLimits},
		Visitor: func(r *http.Request) string { return r.Header.Get("X-Test-User") },
		// The sign-in is tested with Keycloak in the browser tests. Here the person is named by a header.
		Auth: func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
				user := r.Header.Get("X-Test-User")
				if user == "" {
					http.Error(rw, "signed out", http.StatusUnauthorized)
					return
				}
				next.ServeHTTP(rw, r.WithContext(session.NewContext(r.Context(), &session.Session{UserID: user})))
			})
		}}
	drive := httptest.NewServer(srv.Handler())
	t.Cleanup(drive.Close)
	w.url, w.files = drive.URL, srv.Files
	return w
}

type answer struct {
	status int
	header http.Header
	body   []byte
}

func (a answer) json() map[string]any {
	var m map[string]any
	_ = json.Unmarshal(a.body, &m)
	return m
}

func (w *world) do(user, method, path string, body io.Reader, headers ...string) answer {
	w.t.Helper()
	req, _ := http.NewRequest(method, w.url+path, body)
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	if method != http.MethodGet {
		req.Header.Set("Origin", origin)
		req.Header.Set("X-Riwaq-Request", "1")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i] == "Content-Length" {
			req.ContentLength, _ = strconv.ParseInt(headers[i+1], 10, 64)
			continue
		}
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return answer{res.StatusCode, res.Header, b}
}

func (w *world) send(user, method, path string, v any) answer {
	w.t.Helper()
	b, _ := json.Marshal(v)
	return w.do(user, method, path, bytes.NewReader(b), "Content-Type", "application/json")
}

func (w *world) upload(user string, folder string, name string, data []byte) map[string]any {
	w.t.Helper()
	a := w.send(user, "POST", "/api/v1/uploads", map[string]any{"folderId": folder, "name": name, "size": len(data)})
	if a.status != 201 {
		w.t.Fatalf("begin: %d %s", a.status, a.body)
	}
	id := a.json()["id"].(string)
	sum := sha256.Sum256(data)
	if a := w.do(user, "PUT", "/api/v1/uploads/"+id+"/parts/1", bytes.NewReader(data), "X-Riwaq-Checksum", base64.StdEncoding.EncodeToString(sum[:])); a.status != 204 {
		w.t.Fatalf("part: %d %s", a.status, a.body)
	}
	a = w.do(user, "POST", "/api/v1/uploads/"+id+"/complete", nil)
	if a.status != 200 {
		w.t.Fatalf("complete: %d %s", a.status, a.body)
	}
	return a.json()
}

func TestDriveAPI(t *testing.T) {
	w := start(t)
	if a := w.do(noura, "GET", "/api/v1/items", nil); a.status != 503 || a.json()["code"] != "directory_unavailable" {
		t.Fatalf("before the directory was read: %d %s", a.status, a.body)
	}
	f := w.feed
	for id, first := range map[string]string{noura: "Noura", omar: "Omar"} {
		f.add("user", id, `{"id":"`+id+`","firstName":"`+first+`","status":"active","lang":"ar"}`)
	}
	f.add("group", team, `{"id":"`+team+`","name":"Team","kind":"manual"}`)
	f.add("membership", team, `{"groupId":"`+team+`","members":[{"userId":"`+noura+`"},{"userId":"`+omar+`"}]}`)
	f.add("app", "drive", `{"id":"drive","state":"on","core":false,"url":"/drive/"}`)
	f.add("access", "drive", `{"appId":"drive","groups":[{"groupId":"`+team+`","allow":true}],"people":[]}`)
	w.read()

	// The other apps in the navigation: only the ones this person may open.
	f.add("app", "meet", `{"id":"meet","state":"on","core":false,"url":"/meet/"}`)
	f.add("access", "meet", `{"appId":"meet","groups":[],"people":[{"userId":"`+noura+`","allow":true,"until":null}]}`)
	w.read()
	for who, apps := range map[string]string{noura: `"apps":[{"id":"meet","url":"/meet/"}]`, omar: `"apps":[]`} {
		if a := w.do(who, "GET", "/api/v1/me", nil); a.status != 200 || !bytes.Contains(a.body, []byte(apps)) {
			t.Errorf("other apps: want %s, got %d %s", apps, a.status, a.body)
		}
	}

	// Signed out, from another site, without access: refused.
	if a := w.do("", "GET", "/api/v1/items", nil); a.status != 401 {
		t.Errorf("signed out: %d", a.status)
	}
	req, _ := http.NewRequest("POST", w.url+"/api/v1/folders", strings.NewReader(`{"name":"x"}`))
	req.Header.Set("X-Test-User", noura)
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("X-Riwaq-Request", "1")
	req.Header.Set("Content-Type", "application/json")
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 403 {
		t.Errorf("another site: %v %v", res.StatusCode, err)
	}

	folder := w.send(noura, "POST", "/api/v1/folders", map[string]any{"name": "تقارير"})
	if folder.status != 201 {
		t.Fatalf("folder: %d %s", folder.status, folder.body)
	}
	fid := folder.json()["id"].(string)
	if a := w.send(noura, "POST", "/api/v1/folders", map[string]any{"name": "تقارير"}); a.status != 409 || a.json()["code"] != "name_taken" ||
		a.json()["fields"].(map[string]any)["suggestion"] != "تقارير (2)" {
		t.Errorf("same name: %d %s", a.status, a.body)
	}
	// A folder at the top of the drive has an empty path, never none: the client walks it.
	if a := w.do(noura, "GET", "/api/v1/items/"+fid, nil); a.status != 200 || !bytes.Contains(a.body, []byte(`"path":[]`)) {
		t.Errorf("top folder: %d %s", a.status, a.body)
	}
	data := []byte("<html><script>alert(1)</script></html>")
	file := w.upload(noura, fid, "page.html", data)
	id := file["id"].(string)

	// Downloads: always as a download, never shown by the browser in Drive's origin; ranges; If-Range.
	a := w.do(noura, "GET", "/api/v1/items/"+id+"/content", nil)
	if a.status != 200 || !bytes.Equal(a.body, data) || a.header.Get("Content-Type") != "application/octet-stream" ||
		!strings.HasPrefix(a.header.Get("Content-Disposition"), `attachment; filename="page.html"`) || a.header.Get("X-Content-Type-Options") != "nosniff" ||
		a.header.Get("Accept-Ranges") != "bytes" {
		t.Errorf("download: %d %v", a.status, a.header)
	}
	tag := a.header.Get("ETag")
	if a := w.do(noura, "GET", "/api/v1/items/"+id+"/content", nil, "Range", "bytes=6-13"); a.status != 206 || string(a.body) != "<script>" ||
		a.header.Get("Content-Range") != "bytes 6-13/"+strconv.Itoa(len(data)) {
		t.Errorf("range: %d %q %v", a.status, a.body, a.header)
	}
	if a := w.do(noura, "GET", "/api/v1/items/"+id+"/content", nil, "Range", "bytes=6-13", "If-Range", tag); a.status != 206 {
		t.Errorf("If-Range that matches: %d", a.status)
	}
	if a := w.do(noura, "GET", "/api/v1/items/"+id+"/content", nil, "Range", "bytes=6-13", "If-Range", `"old"`); a.status != 200 || len(a.body) != len(data) {
		t.Errorf("If-Range of another version: %d", a.status)
	}
	if a := w.do(noura, "GET", "/api/v1/items/"+id+"/content", nil, "Range", "bytes=0-1,4-5"); a.status != 200 {
		t.Errorf("several ranges: %d", a.status)
	}
	if a := w.do(noura, "GET", "/api/v1/items/"+id+"/content", nil, "Range", "bytes=999-"); a.status != 416 ||
		a.header.Get("Content-Range") != "bytes */"+strconv.Itoa(len(data)) {
		t.Errorf("past the end: %d %v", a.status, a.header)
	}
	for _, user := range []string{omar} {
		if a := w.do(user, "GET", "/api/v1/items/"+id+"/content", nil); a.status != 404 {
			t.Errorf("another person downloads: %d", a.status)
		}
		if a := w.do(user, "GET", "/api/v1/items/"+id, nil); a.status != 404 || strings.Contains(string(a.body), "page.html") {
			t.Errorf("another person reads: %d %s", a.status, a.body)
		}
	}
	// A part must say how long it is and what its checksum is.
	up := w.send(noura, "POST", "/api/v1/uploads", map[string]any{"name": "b.txt", "size": 3}).json()
	part := "/api/v1/uploads/" + up["id"].(string) + "/parts/1"
	if a := w.do(noura, "PUT", part, strings.NewReader("abc")); a.status != 422 {
		t.Errorf("without a checksum: %d %s", a.status, a.body)
	}
	if a := w.do(noura, "PUT", part, io.NopCloser(strings.NewReader("abc")), "Content-Length", "-1", "X-Riwaq-Checksum", "AAAA"); a.status != 411 {
		t.Errorf("without a length: %d %s", a.status, a.body)
	}
	wrong := sha256.Sum256([]byte("abd"))
	if a := w.do(noura, "PUT", part, strings.NewReader("abc"), "X-Riwaq-Checksum", base64.StdEncoding.EncodeToString(wrong[:])); a.status != 422 ||
		a.json()["code"] != "checksum_mismatch" {
		t.Errorf("wrong checksum: %d %s", a.status, a.body)
	}
	if a := w.do(omar, "GET", "/api/v1/uploads/"+up["id"].(string), nil); a.status != 404 {
		t.Errorf("another person's upload: %d", a.status)
	}
	if a := w.do(noura, "GET", "/api/v1/uploads", nil); a.status != 200 || len(a.json()["items"].([]any)) != 1 {
		t.Errorf("unfinished uploads: %d %s", a.status, a.body)
	}
	// Several items at once: each has its own outcome.
	a = w.send(noura, "POST", "/api/v1/items/trash", map[string]any{"ids": []string{id, "01900000-0000-7000-8000-00000000dead"}})
	var res struct {
		Results []files.Result `json:"results"`
	}
	_ = json.Unmarshal(a.body, &res)
	if a.status != 200 || len(res.Results) != 2 || !res.Results[0].OK || res.Results[1].OK || res.Results[1].Code != "not_found" {
		t.Errorf("trash two: %d %s", a.status, a.body)
	}
	if a := w.send(noura, "POST", "/api/v1/items/restore", map[string]any{"ids": []string{id}}); a.status != 200 || !strings.Contains(string(a.body), `"ok":true`) {
		t.Errorf("restore: %d %s", a.status, a.body)
	}
	// A folder as one archive, named after it.
	a = w.do(noura, "GET", "/api/v1/archive?ids="+fid, nil)
	if a.status != 200 || a.header.Get("Content-Type") != "application/zip" || !strings.Contains(a.header.Get("Content-Disposition"), "filename*=UTF-8''%D8%AA") {
		t.Fatalf("archive: %d %v", a.status, a.header)
	}
	z, err := zip.NewReader(bytes.NewReader(a.body), int64(len(a.body)))
	if err != nil || len(z.File) != 2 || z.File[1].Name != "تقارير/page.html" {
		t.Errorf("archive contents: %v", err)
	}
	// Access taken away in Admin applies to the next request, downloads included.
	f.add("membership", team, `{"groupId":"`+team+`","members":[{"userId":"`+omar+`"}]}`)
	w.read()
	if a := w.do(noura, "GET", "/api/v1/items/"+id+"/content", nil); a.status != 403 || a.json()["code"] != "no_access" {
		t.Errorf("after losing access: %d %s", a.status, a.body)
	}
	f.add("app", "drive", `{"id":"drive","state":"off","core":false,"url":"/drive/"}`)
	w.read()
	if a := w.do(omar, "GET", "/api/v1/items", nil); a.status != 403 || a.json()["code"] != "app_off" {
		t.Errorf("Drive switched off: %d %s", a.status, a.body)
	}
}

// TestEveryRefusalFromAdmin: each way Admin can take Drive away from someone refuses their next request, to the
// list of files, to a file's contents by its direct address, and to an upload; and Drive keeps deciding from its
// own copy of the directory while Admin does not answer.
func TestEveryRefusalFromAdmin(t *testing.T) {
	w := start(t)
	f := w.feed
	for id, first := range map[string]string{noura: "Noura", omar: "Omar"} {
		f.add("user", id, `{"id":"`+id+`","firstName":"`+first+`","status":"active","lang":"en"}`)
	}
	f.add("group", team, `{"id":"`+team+`","name":"Team","kind":"manual"}`)
	f.add("membership", team, `{"groupId":"`+team+`","members":[{"userId":"`+noura+`"},{"userId":"`+omar+`"}]}`)
	f.add("app", "drive", `{"id":"drive","state":"on","core":false,"url":"/drive/"}`)
	access := func(people string) {
		f.add("access", "drive", `{"appId":"drive","groups":[{"groupId":"`+team+`","allow":true}],"people":[`+people+`]}`)
	}
	access("")
	w.read()
	folder := w.send(noura, "POST", "/api/v1/folders", map[string]any{"name": "Plans"})
	if folder.status != 201 {
		t.Fatalf("folder: %d %s", folder.status, folder.body)
	}
	fid := folder.json()["id"].(string)
	file := w.upload(noura, fid, "plan.txt", []byte("the plan"))["id"].(string)

	refused := func(why, user, code string) {
		t.Helper()
		for _, a := range []answer{
			w.do(user, "GET", "/api/v1/items", nil),
			w.do(user, "GET", "/api/v1/items/"+file+"/content", nil),
			w.send(user, "POST", "/api/v1/uploads", map[string]any{"folderId": fid, "name": "more.txt", "size": 4}),
		} {
			if a.status != 403 || a.json()["code"] != code {
				t.Errorf("%s: %d %s, want 403 %s", why, a.status, a.body, code)
			}
		}
	}
	allowed := func(why, user string) {
		t.Helper()
		if a := w.do(user, "GET", "/api/v1/items", nil); a.status != 200 {
			t.Errorf("%s: %d %s", why, a.status, a.body)
		}
		// Only Noura's own file is hers to read; to anyone else it does not exist.
		if a := w.do(user, "GET", "/api/v1/items/"+file+"/content", nil); user == noura && (a.status != 200 || string(a.body) != "the plan") {
			t.Errorf("%s, her file: %d %s", why, a.status, a.body)
		}
	}
	allowed("at first", noura)

	f.add("app", "drive", `{"id":"drive","state":"maintenance","core":false,"url":"/drive/"}`)
	w.read()
	refused("maintenance", noura, "maintenance")
	f.add("app", "drive", `{"id":"drive","state":"on","core":false,"url":"/drive/"}`)
	w.read()
	allowed("after maintenance", noura)

	// Blocked by her own row, which outranks the group that gives access.
	access(`{"userId":"` + noura + `","allow":false}`)
	w.read()
	refused("blocked", noura, "no_access")
	allowed("Omar beside a blocked Noura", omar)
	access("")
	w.read()
	allowed("unblocked", noura)

	// Leaving the last group that gives access, with access of her own until a time that then passes.
	until := time.Unix(0, w.now.Load()).Add(time.Hour).UTC()
	f.add("membership", team, `{"groupId":"`+team+`","members":[{"userId":"`+omar+`"}]}`)
	access(`{"userId":"` + noura + `","allow":true,"until":"` + until.Format(time.RFC3339) + `"}`)
	w.read()
	allowed("until a later time", noura)
	w.now.Store(until.Add(time.Minute).UnixNano())
	refused("after her access ended", noura, "no_access")
	access("")
	w.read()
	refused("out of the last group", noura, "no_access")
	f.add("membership", team, `{"groupId":"`+team+`","members":[{"userId":"`+noura+`"},{"userId":"`+omar+`"}]}`)
	w.read()
	allowed("back in the group", noura)

	f.add("user", omar, `{"id":"`+omar+`","firstName":"Omar","status":"suspended","lang":"en"}`)
	w.read()
	refused("suspended", omar, "suspended")

	// Admin stops answering: the copy Drive keeps goes on deciding, both ways.
	w.admin.Close()
	if _, err := w.reader.Step(w.ctx); err == nil {
		t.Fatal("Admin is down, yet the feed was read")
	}
	allowed("with Admin down", noura)
	refused("suspended, with Admin down", omar, "suspended")
}

func TestSharingAPI(t *testing.T) {
	w := start(t)
	f := w.feed
	for id, first := range map[string]string{noura: "Noura", omar: "Omar"} {
		f.add("user", id, `{"id":"`+id+`","firstName":"`+first+`","status":"active","lang":"en"}`)
	}
	f.add("group", team, `{"id":"`+team+`","name":"Team","kind":"manual"}`)
	f.add("membership", team, `{"groupId":"`+team+`","members":[{"userId":"`+noura+`"},{"userId":"`+omar+`"}]}`)
	f.add("app", "drive", `{"id":"drive","state":"on","core":false,"url":"/drive/"}`)
	f.add("access", "drive", `{"appId":"drive","groups":[{"groupId":"`+team+`","allow":true}],"people":[]}`)
	f.add("organization", "true", `{"nameEn":"Wahat","driveOutsideLinks":true}`)
	w.read()
	folder := w.send(noura, "POST", "/api/v1/folders", map[string]any{"name": "Plans"})
	fid := folder.json()["id"].(string)
	file := w.upload(noura, fid, "plan.txt", []byte("the whole plan"))
	id := file["id"].(string)

	// The people picker finds Omar and the team, never the person asking.
	a := w.do(noura, "GET", "/api/v1/directory?q=o", nil)
	if a.status != 200 || !strings.Contains(string(a.body), `"name":"Omar"`) || strings.Contains(string(a.body), noura) {
		t.Fatalf("directory: %d %s", a.status, a.body)
	}
	a = w.send(noura, "POST", "/api/v1/items/"+fid+"/shares", map[string]any{"to": []map[string]string{{"kind": "person", "id": omar}}, "role": "owner"})
	if a.status != 422 {
		t.Fatalf("owner given: %d %s", a.status, a.body)
	}
	a = w.send(noura, "POST", "/api/v1/items/"+fid+"/shares", map[string]any{"to": []map[string]string{{"kind": "person", "id": omar}}, "role": "viewer"})
	if a.status != 200 || len(a.json()["grants"].([]any)) != 1 {
		t.Fatalf("shared: %d %s", a.status, a.body)
	}
	if a := w.do(omar, "GET", "/api/v1/shared", nil); a.status != 200 || !strings.Contains(string(a.body), `"name":"Plans"`) {
		t.Fatalf("shared with Omar: %d %s", a.status, a.body)
	}
	if a := w.do(omar, "GET", "/api/v1/items/"+id+"/content", nil); a.status != 200 {
		t.Fatalf("Omar reads: %d", a.status)
	}
	if a := w.do(noura, "DELETE", "/api/v1/items/"+fid+"/shares/person/"+omar, nil); a.status != 200 {
		t.Fatalf("unshared: %d %s", a.status, a.body)
	}
	if a := w.do(omar, "GET", "/api/v1/items/"+id+"/content", nil); a.status != 404 {
		t.Fatalf("Omar still reads: %d", a.status)
	}

	// A link for people outside: no session needed, the address kept out of referrers, ranges served.
	a = w.send(noura, "PUT", "/api/v1/items/"+id+"/link", map[string]any{"audience": "outside", "download": true})
	if a.status != 200 {
		t.Fatalf("link: %d %s", a.status, a.body)
	}
	token := a.json()["token"].(string)
	a = w.do("", "GET", "/api/v1/links/"+token, nil)
	if a.status != 200 || a.header.Get("Referrer-Policy") != "no-referrer" || !strings.Contains(string(a.body), `"name":"plan.txt"`) || strings.Contains(string(a.body), id) {
		t.Fatalf("link info: %d %s", a.status, a.body)
	}
	a = w.do("", "GET", "/api/v1/links/"+token+"/content", nil, "Range", "bytes=4-8")
	if a.status != 206 || string(a.body) != "whole" {
		t.Fatalf("link content: %d %q", a.status, a.body)
	}
	if a := w.do("", "GET", "/api/v1/items/"+id+"/content", nil); a.status != 401 {
		t.Fatalf("the file itself without signing in: %d", a.status)
	}

	// For the organization only: signing in is needed.
	w.send(noura, "PUT", "/api/v1/items/"+id+"/link", map[string]any{"audience": "organization", "download": true})
	if a := w.do("", "GET", "/api/v1/links/"+token, nil); a.status != 401 {
		t.Fatalf("organization link signed out: %d %s", a.status, a.body)
	}
	if a := w.do(omar, "GET", "/api/v1/links/"+token+"/content", nil); a.status != 200 || string(a.body) != "the whole plan" {
		t.Fatalf("organization link: %d %s", a.status, a.body)
	}

	// With Drive off, no link works.
	f.add("app", "drive", `{"id":"drive","state":"off","core":false,"url":"/drive/"}`)
	w.read()
	if a := w.do(omar, "GET", "/api/v1/links/"+token, nil); a.status != 503 || a.json()["code"] != "app_off" {
		t.Fatalf("Drive off: %d %s", a.status, a.body)
	}
	f.add("app", "drive", `{"id":"drive","state":"on","core":false,"url":"/drive/"}`)
	w.read()

	// Shared drives over the API.
	a = w.send(noura, "POST", "/api/v1/drives", map[string]any{"name": "Finance"})
	if a.status != 201 {
		t.Fatalf("drive: %d %s", a.status, a.body)
	}
	did := a.json()["id"].(string)
	if a := w.do(omar, "GET", "/api/v1/drives/"+did, nil); a.status != 404 {
		t.Fatalf("not a member: %d", a.status)
	}
	if a := w.send(noura, "PUT", "/api/v1/drives/"+did+"/members", map[string]any{"who": []map[string]string{{"kind": "group", "id": team}}, "role": "contributor"}); a.status != 200 {
		t.Fatalf("members: %d %s", a.status, a.body)
	}
	if a := w.send(omar, "POST", "/api/v1/folders", map[string]any{"name": "Q1", "spaceId": did}); a.status != 201 {
		t.Fatalf("folder in the drive: %d %s", a.status, a.body)
	}
	if a := w.do(omar, "GET", "/api/v1/items?space="+did, nil); a.status != 200 || !strings.Contains(string(a.body), `"name":"Q1"`) {
		t.Fatalf("the drive's top: %d %s", a.status, a.body)
	}
	if a := w.do(omar, "GET", "/api/v1/drives/"+did+"/activity", nil); a.status != 200 || !strings.Contains(string(a.body), `"name":"Q1"`) {
		t.Fatalf("the drive's activity: %d %s", a.status, a.body)
	}
	if a := w.do(noura, "DELETE", "/api/v1/drives/"+did, nil); a.status != 409 {
		t.Fatalf("deleting a drive with files: %d %s", a.status, a.body)
	}
}

func TestPreviewAndVersionAPI(t *testing.T) {
	w := start(t)
	f := w.feed
	for id, first := range map[string]string{noura: "Noura", omar: "Omar"} {
		f.add("user", id, `{"id":"`+id+`","firstName":"`+first+`","status":"active","lang":"en"}`)
	}
	f.add("group", team, `{"id":"`+team+`","name":"Team","kind":"manual"}`)
	f.add("membership", team, `{"groupId":"`+team+`","members":[{"userId":"`+noura+`"},{"userId":"`+omar+`"}]}`)
	f.add("app", "drive", `{"id":"drive","state":"on","core":false,"url":"/drive/"}`)
	f.add("access", "drive", `{"appId":"drive","groups":[{"groupId":"`+team+`","allow":true}],"people":[]}`)
	w.read()
	page := []byte("<html><script>alert(1)</script></html>")
	fid := w.send(noura, "POST", "/api/v1/folders", map[string]any{"name": "Notes"}).json()["id"].(string)
	html := w.upload(noura, fid, "page.html", page)["id"].(string)
	text := w.upload(noura, fid, "notes.txt", []byte("first\n"))["id"].(string)

	// A web page is never shown: no preview, and what /show would send is refused.
	if a := w.do(noura, "GET", "/api/v1/items/"+html+"/preview", nil); a.status != 200 || a.json()["kind"] != "none" || a.json()["state"] != "none" {
		t.Fatalf("html preview: %d %s", a.status, a.body)
	}
	if a := w.do(noura, "GET", "/api/v1/items/"+html+"/show", nil); a.status != 409 || a.json()["code"] != "no_preview" {
		t.Fatalf("html shown: %d %s", a.status, a.body)
	}
	// Text is shown as plain text, sandboxed, not kept, as an attachment if opened on its own; a range is honoured.
	a := w.do(noura, "GET", "/api/v1/items/"+text+"/show", nil, "Range", "bytes=0-2")
	if a.status != 206 || string(a.body) != "fir" {
		t.Fatalf("shown: %d %s", a.status, a.body)
	}
	for k, v := range map[string]string{
		"Content-Type": "text/plain; charset=utf-8", "Content-Security-Policy": "sandbox; default-src 'none'; style-src 'unsafe-inline'",
		"Cross-Origin-Resource-Policy": "same-origin", "Cache-Control": "private, no-store", "X-Content-Type-Options": "nosniff", "Content-Range": "bytes 0-2/6",
	} {
		if got := a.header.Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if !strings.HasPrefix(a.header.Get("Content-Disposition"), "attachment") {
		t.Errorf("disposition %q", a.header.Get("Content-Disposition"))
	}
	// Someone the file is not shared with learns nothing about it.
	for _, p := range []string{"/preview", "/show", "/versions"} {
		if a := w.do(omar, "GET", "/api/v1/items/"+text+p, nil); a.status != 404 {
			t.Fatalf("omar %s: %d", p, a.status)
		}
	}

	// A second version, then the first restored as the third.
	b := w.send(noura, "POST", "/api/v1/uploads", map[string]any{"replaceId": text, "name": "notes.txt", "size": 7})
	if b.status != 201 {
		t.Fatalf("replace: %d %s", b.status, b.body)
	}
	up := b.json()["id"].(string)
	sum := sha256.Sum256([]byte("second\n"))
	w.do(noura, "PUT", "/api/v1/uploads/"+up+"/parts/1", bytes.NewReader([]byte("second\n")), "X-Riwaq-Checksum", base64.StdEncoding.EncodeToString(sum[:]))
	if a := w.do(noura, "POST", "/api/v1/uploads/"+up+"/complete", nil); a.status != 200 {
		t.Fatalf("complete: %d %s", a.status, a.body)
	}
	versions := func() []map[string]any {
		var v struct{ Items []map[string]any }
		_ = json.Unmarshal(w.do(noura, "GET", "/api/v1/items/"+text+"/versions", nil).body, &v)
		return v.Items
	}
	vs := versions()
	if len(vs) != 2 {
		t.Fatalf("versions: %v", vs)
	}
	first, second := vs[1]["id"].(string), vs[0]["id"].(string)
	if a := w.do(noura, "DELETE", "/api/v1/items/"+text+"/versions/"+second, nil); a.status != 409 || a.json()["code"] != "current_version" {
		t.Fatalf("current removed: %d %s", a.status, a.body)
	}
	if a := w.do(omar, "POST", "/api/v1/items/"+text+"/versions/"+first+"/restore", nil); a.status != 404 {
		t.Fatalf("omar restored: %d %s", a.status, a.body)
	}
	if a := w.do(noura, "POST", "/api/v1/items/"+text+"/versions/"+first+"/restore", nil); a.status != 200 || len(a.json()["items"].([]any)) != 3 {
		t.Fatalf("restore: %d %s", a.status, a.body)
	}
	if a := w.do(noura, "GET", "/api/v1/items/"+text+"/content", nil); string(a.body) != "first\n" {
		t.Fatalf("restored content %q", a.body)
	}
	if a := w.do(noura, "DELETE", "/api/v1/items/"+text+"/versions/"+second, nil); a.status != 200 || len(a.json()["items"].([]any)) != 2 {
		t.Fatalf("remove: %d %s", a.status, a.body)
	}
	if a := w.do(noura, "GET", "/api/v1/items/"+text+"/content?version="+second, nil); a.status != 404 {
		t.Fatalf("removed version still served: %d", a.status)
	}
}
