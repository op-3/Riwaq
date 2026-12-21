package files

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/common/directory"
	"riwaq/common/httpx"
	"riwaq/common/pg"
	"riwaq/common/seal"
	"riwaq/common/testkit"
	"riwaq/drive/internal/storage"
	"riwaq/drive/migrations"
)

var (
	noura = uuid.MustParse("01900000-0000-7000-8000-000000000001")
	omar  = uuid.MustParse("01900000-0000-7000-8000-000000000002")
)

type world struct {
	*Service
	t   *testing.T
	ctx context.Context
	now time.Time
	dir *directory.Copy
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
	// The service connects as the application role, so that its grants are tested too.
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
	// The service's clock starts at the real time: the database stamps rows with its own now(), and tests that move
	// this clock forward (retention, reconciliation) compare the two. A fixed date broke them the day after it.
	w := &world{t: t, ctx: ctx, now: time.Now().UTC().Truncate(time.Second), dir: directory.NewCopy()}
	box, err := seal.New("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	if err != nil {
		t.Fatal(err)
	}
	w.Service = &Service{Pool: pool, Store: store, Directory: w.dir, Box: box, Limits: DefaultLimits, Now: func() time.Time { return w.now }}
	w.directory(`{"id":"` + noura.String() + `","firstName":"Noura","status":"active"}`)
	w.directory(`{"id":"` + omar.String() + `","firstName":"Omar","status":"active"}`)
	return w
}

func (w *world) directory(person string) {
	w.t.Helper()
	var p struct{ ID string }
	_ = json.Unmarshal([]byte(person), &p)
	if err := w.dir.Apply([]directory.Change{{Entity: "user", ID: p.ID, Data: json.RawMessage(person)}}); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) organization(data string) {
	w.t.Helper()
	if err := w.dir.Apply([]directory.Change{{Entity: "organization", ID: "true", Data: json.RawMessage(data)}}); err != nil {
		w.t.Fatal(err)
	}
}

func code(err error) string {
	var e *httpx.Error
	if errors.As(err, &e) {
		return e.Code
	}
	if err != nil {
		return "other: " + err.Error()
	}
	return ""
}

func sum(b []byte) []byte {
	s := sha256.Sum256(b)
	return s[:]
}

// send uploads the contents through the API's steps: begin, every part, complete.
func (w *world) send(actor uuid.UUID, p BeginParams, data []byte) (View, error) {
	p.Size = int64(len(data))
	u, err := w.Begin(w.ctx, actor, p)
	if err != nil {
		return View{}, err
	}
	for n := 1; n <= u.Parts; n++ {
		part := data[(n-1)*int(u.PartSize) : min(n*int(u.PartSize), len(data))]
		if err := w.Part(w.ctx, actor, u.ID, n, bytes.NewReader(part), int64(len(part)), sum(part)); err != nil {
			return View{}, err
		}
	}
	return w.Complete(w.ctx, actor, u.ID)
}

func (w *world) must(v View, err error) View {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
	return v
}

func (w *world) read(actor, id uuid.UUID, version *uuid.UUID, byteRange string) []byte {
	w.t.Helper()
	c, err := w.Open(w.ctx, actor, id, version, byteRange)
	if err != nil {
		w.t.Fatal(err)
	}
	defer c.Body.Close()
	b, _ := io.ReadAll(c.Body)
	return b
}

func (w *world) names(actor uuid.UUID, folder *uuid.UUID) string {
	w.t.Helper()
	p, err := w.List(w.ctx, actor, ListParams{Folder: folder})
	if err != nil {
		w.t.Fatal(err)
	}
	var out []string
	for _, v := range p.Items {
		out = append(out, v.Name)
	}
	return strings.Join(out, ",")
}

func (w *world) space(id uuid.UUID) (used, reserved int64) {
	w.t.Helper()
	if err := w.Pool.QueryRow(w.ctx, `SELECT used_bytes, reserved_bytes FROM spaces WHERE id = $1`, id).Scan(&used, &reserved); err != nil {
		w.t.Fatal(err)
	}
	return
}

func TestFoldersAndNames(t *testing.T) {
	w := start(t)
	budget := w.must(w.CreateFolder(w.ctx, noura, nil, nil, "  Budget ", ""))
	if budget.Name != "Budget" || budget.Role != "owner" || budget.Owner.Name != "Noura" {
		t.Errorf("folder: %+v", budget)
	}
	// Names are compared as people read them: case and Unicode forms do not make a second name.
	for _, name := range []string{"BUDGET", "budget"} {
		_, err := w.CreateFolder(w.ctx, noura, nil, nil, name, "")
		var e *httpx.Error
		if !errors.As(err, &e) || e.Code != "name_taken" || e.Fields["suggestion"] != name+" (2)" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if v := w.must(w.CreateFolder(w.ctx, noura, nil, nil, "budget", "rename")); v.Name != "budget (2)" {
		t.Errorf("renamed: %s", v.Name)
	}
	for name, want := range map[string]string{"": "invalid", "a/b": "invalid", ".": "invalid", "a\x01": "invalid", strings.Repeat("x", 256): "invalid"} {
		if _, err := w.CreateFolder(w.ctx, noura, nil, nil, name, ""); code(err) != want {
			t.Errorf("%q: %v", name, err)
		}
	}
	reports := w.must(w.CreateFolder(w.ctx, noura, &budget.ID, nil, "تقارير", ""))
	inner := w.must(w.CreateFolder(w.ctx, noura, &reports.ID, nil, "2026", ""))
	d, err := w.Get(w.ctx, noura, inner.ID)
	if err != nil || len(d.Path) != 2 || d.Path[0].Name != "Budget" || d.Path[1].Name != "تقارير" || d.Space.Kind != "personal" {
		t.Errorf("details: %+v %v", d, err)
	}
	// Someone else is told nothing: not the name, not that it exists.
	if _, err := w.Get(w.ctx, omar, budget.ID); code(err) != "not_found" {
		t.Errorf("another person: %v", err)
	}
	if _, err := w.CreateFolder(w.ctx, omar, &budget.ID, nil, "x", ""); code(err) != "not_found" {
		t.Errorf("another person adds: %v", err)
	}
	if _, err := w.List(w.ctx, omar, ListParams{Folder: &budget.ID}); code(err) != "not_found" {
		t.Errorf("another person lists: %v", err)
	}
	if got := w.names(omar, nil); got != "" {
		t.Errorf("another person's My Drive: %q", got)
	}
	// A folder can't go into itself or anything inside it.
	for _, to := range []uuid.UUID{budget.ID, reports.ID, inner.ID} {
		if _, err := w.Move(w.ctx, noura, budget.ID, &to, ""); code(err) != "into_itself" {
			t.Errorf("into %s: %v", to, err)
		}
	}
	if v := w.must(w.Move(w.ctx, noura, inner.ID, nil, "")); v.ParentID != nil {
		t.Errorf("moved to the top: %+v", v)
	}
	if v := w.must(w.Rename(w.ctx, noura, inner.ID, "Plan 2026")); v.Name != "Plan 2026" {
		t.Errorf("rename: %+v", v)
	}
	if _, err := w.Rename(w.ctx, noura, inner.ID, "BUDGET"); code(err) != "name_taken" {
		t.Errorf("rename onto a used name: %v", err)
	}
	if _, err := w.Rename(w.ctx, omar, inner.ID, "mine"); code(err) != "not_found" {
		t.Errorf("another person renames: %v", err)
	}
	// Paging: folders first, sorted, in pages.
	for _, n := range []string{"c", "a", "b"} {
		w.must(w.CreateFolder(w.ctx, noura, &reports.ID, nil, n, ""))
	}
	p1, err := w.List(w.ctx, noura, ListParams{Folder: &reports.ID, Size: 2})
	if err != nil || len(p1.Items) != 2 || p1.Items[0].Name != "a" || p1.Next == "" {
		t.Fatalf("page 1: %+v %v", p1, err)
	}
	p2, err := w.List(w.ctx, noura, ListParams{Folder: &reports.ID, Size: 2, Cursor: p1.Next})
	if err != nil || len(p2.Items) != 1 || p2.Items[0].Name != "c" || p2.Next != "" {
		t.Errorf("page 2: %+v %v", p2, err)
	}
}

func TestMovesAtTheSameTimeNeverMakeALoop(t *testing.T) {
	w := start(t)
	for range 10 {
		a := w.must(w.CreateFolder(w.ctx, noura, nil, nil, "a-"+uuid.NewString(), ""))
		b := w.must(w.CreateFolder(w.ctx, noura, nil, nil, "b-"+uuid.NewString(), ""))
		var wg sync.WaitGroup
		errs := make([]error, 2)
		wg.Go(func() { _, errs[0] = w.Move(w.ctx, noura, a.ID, &b.ID, "") })
		wg.Go(func() { _, errs[1] = w.Move(w.ctx, noura, b.ID, &a.ID, "") })
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("both moves: %v, %v", errs[0], errs[1])
		}
		for _, err := range errs {
			if err != nil && code(err) != "into_itself" {
				t.Fatalf("refused move: %v", err)
			}
		}
	}
}

func TestUploadsDownloadsAndVersions(t *testing.T) {
	w := start(t)
	small := []byte("السلام عليكم, hello")
	f := w.must(w.send(noura, BeginParams{Name: "notes.txt"}, small))
	if f.Size != int64(len(small)) || f.Mime != "text/plain" || f.Kind != "file" {
		t.Errorf("small file: %+v", f)
	}
	if got := w.read(noura, f.ID, nil, ""); !bytes.Equal(got, small) {
		t.Errorf("read back: %q", got)
	}
	if got := w.read(noura, f.ID, nil, "bytes=0-5"); !bytes.Equal(got, small[:6]) {
		t.Errorf("range: %q", got)
	}
	if _, err := w.Open(w.ctx, noura, f.ID, nil, "bytes=1000-"); !errors.As(err, new(ErrRange)) {
		t.Errorf("range past the end: %v", err)
	}
	if _, err := w.Open(w.ctx, omar, f.ID, nil, ""); code(err) != "not_found" {
		t.Errorf("another person downloads: %v", err)
	}
	// The client says what type a file is not: it is decided from the name.
	if u, err := w.Begin(w.ctx, noura, BeginParams{Name: "page.HTML", Size: 3}); err != nil {
		t.Fatal(err)
	} else if err := w.Cancel(w.ctx, noura, u.ID); err != nil {
		t.Fatal(err)
	}

	// A large file in parts: a part sent twice (a lost answer), a part with changed contents refused, carrying on
	// after a reload from what the server says it has.
	big := make([]byte, 2*storage.PartSize+777)
	rand.Read(big)
	u, err := w.Begin(w.ctx, noura, BeginParams{Name: "video.mp4", Size: int64(len(big))})
	if err != nil || u.Parts != 3 {
		t.Fatalf("begin: %+v %v", u, err)
	}
	part := func(n int) []byte { return big[(n-1)*storage.PartSize : min(n*storage.PartSize, len(big))] }
	for _, n := range []int{1, 1} {
		if err := w.Part(w.ctx, noura, u.ID, n, bytes.NewReader(part(n)), int64(len(part(n))), sum(part(n))); err != nil {
			t.Fatal(err)
		}
	}
	changed := append([]byte{}, part(2)...)
	changed[10] ^= 1
	if err := w.Part(w.ctx, noura, u.ID, 2, bytes.NewReader(changed), int64(len(changed)), sum(part(2))); code(err) != "checksum_mismatch" {
		t.Errorf("changed part: %v", err)
	}
	if err := w.Part(w.ctx, noura, u.ID, 2, bytes.NewReader(part(2)[:100]), 100, sum(part(2)[:100])); code(err) != "wrong_size" {
		t.Errorf("short part: %v", err)
	}
	if err := w.Part(w.ctx, noura, u.ID, 4, bytes.NewReader(nil), 0, sum(nil)); code(err) != "wrong_part" {
		t.Errorf("part 4 of 3: %v", err)
	}
	if err := w.Part(w.ctx, omar, u.ID, 2, bytes.NewReader(part(2)), int64(len(part(2))), sum(part(2))); code(err) != "not_found" {
		t.Errorf("someone else's upload: %v", err)
	}
	if _, err := w.Complete(w.ctx, noura, u.ID); code(err) != "parts_missing" {
		t.Errorf("complete too early: %v", err)
	}
	again, err := w.Upload(w.ctx, noura, u.ID)
	if err != nil || len(again.Received) != 1 || again.Received[0] != 1 {
		t.Fatalf("after a reload: %+v %v", again, err)
	}
	for _, n := range []int{3, 2} {
		if err := w.Part(w.ctx, noura, u.ID, n, bytes.NewReader(part(n)), int64(len(part(n))), sum(part(n))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.Complete(w.ctx, omar, u.ID); code(err) != "not_found" {
		t.Errorf("someone else completes: %v", err)
	}
	v := w.must(w.Complete(w.ctx, noura, u.ID))
	if got := w.read(noura, v.ID, nil, ""); !bytes.Equal(got, big) {
		t.Error("the large file read back differs")
	}
	if got := w.read(noura, v.ID, nil, "bytes=8388600-8388615"); !bytes.Equal(got, big[8388600:8388616]) {
		t.Error("range across parts")
	}
	vs, err := w.Versions(w.ctx, noura, v.ID)
	h := sha256.New()
	for n := 1; n <= 3; n++ {
		h.Write(sum(part(n)))
	}
	if err != nil || len(vs) != 1 || vs[0].Parts != 3 || vs[0].SHA256 != hex.EncodeToString(h.Sum(nil)) {
		t.Errorf("composite checksum: %+v %v", vs, err)
	}
	if used, reserved := w.space(noura); used != int64(len(small)+len(big)) || reserved != 0 {
		t.Errorf("storage after uploads: %d used, %d reserved", used, reserved)
	}

	// A file with the same name: refused with a free name, renamed, or a new version of the same file.
	if _, err := w.send(noura, BeginParams{Name: "NOTES.txt"}, []byte("x")); code(err) != "name_taken" {
		t.Errorf("same name: %v", err)
	}
	if r := w.must(w.send(noura, BeginParams{Name: "notes.txt", Conflict: "rename"}, []byte("x"))); r.Name != "notes (2).txt" {
		t.Errorf("renamed: %s", r.Name)
	}
	second := []byte("second version")
	nv := w.must(w.send(noura, BeginParams{Name: "notes.txt", Conflict: "version"}, second))
	if nv.ID != f.ID || nv.Size != int64(len(second)) {
		t.Errorf("new version: %+v", nv)
	}
	vs, _ = w.Versions(w.ctx, noura, f.ID)
	if len(vs) != 2 || !vs[0].Current || vs[0].N != 2 || vs[1].N != 1 {
		t.Fatalf("versions: %+v", vs)
	}
	if got := w.read(noura, f.ID, &vs[1].ID, ""); !bytes.Equal(got, small) {
		t.Errorf("the first version: %q", got)
	}
	if _, err := w.Open(w.ctx, noura, v.ID, &vs[1].ID, ""); code(err) != "not_found" {
		t.Errorf("another file's version: %v", err)
	}
	// The organization's limits.
	w.Limits.MaxFileBytes, w.Limits.Blocked = 10, []string{"exe"}
	if _, err := w.Begin(w.ctx, noura, BeginParams{Name: "a.bin", Size: 11}); code(err) != "file_too_large" {
		t.Errorf("too large: %v", err)
	}
	if _, err := w.Begin(w.ctx, noura, BeginParams{Name: "setup.EXE", Size: 1}); code(err) != "blocked_type" {
		t.Errorf("blocked: %v", err)
	}
}

func TestQuotasHoldUnderConcurrentUploads(t *testing.T) {
	w := start(t)
	w.directory(`{"id":"` + noura.String() + `","firstName":"Noura","status":"active","quotaBytes":1000}`)
	var wg sync.WaitGroup
	results := make([]error, 10)
	for i := range results {
		wg.Go(func() {
			_, results[i] = w.Begin(w.ctx, noura, BeginParams{Name: uuid.NewString(), Size: 200})
		})
	}
	wg.Wait()
	ok := 0
	for _, err := range results {
		switch code(err) {
		case "":
			ok++
		case "quota_exceeded":
		default:
			t.Errorf("begin: %v", err)
		}
	}
	if used, reserved := w.space(noura); ok != 5 || reserved != 1000 || used != 0 {
		t.Errorf("%d uploads began, %d reserved", ok, reserved)
	}
	// The reservations of uploads that never finish are given back when they expire.
	w.now = w.now.Add(25 * time.Hour)
	if err := w.Sweep(w.ctx); err != nil {
		t.Fatal(err)
	}
	if _, reserved := w.space(noura); reserved != 0 {
		t.Errorf("after expiry: %d reserved", reserved)
	}
	w.must(w.send(noura, BeginParams{Name: "a"}, make([]byte, 900)))
	if _, err := w.send(noura, BeginParams{Name: "b"}, make([]byte, 101)); code(err) != "quota_exceeded" {
		t.Errorf("past the quota: %v", err)
	}
	// The organization's quota counts every drive together.
	w.organization(`{"nameEn":"Wahat","quotaBytes":1000}`)
	if _, err := w.send(omar, BeginParams{Name: "c"}, make([]byte, 101)); code(err) != "organization_quota_exceeded" {
		t.Errorf("past the organization's quota: %v", err)
	}
	st, err := w.StorageOf(w.ctx, omar)
	if err != nil || !st.OrgIsFull && st.Used != 0 {
		t.Errorf("storage: %+v %v", st, err)
	}
}

func TestTrashRestoreAndDeleteForGood(t *testing.T) {
	w := start(t)
	docs := w.must(w.CreateFolder(w.ctx, noura, nil, nil, "Docs", ""))
	sub := w.must(w.CreateFolder(w.ctx, noura, &docs.ID, nil, "Sub", ""))
	a := w.must(w.send(noura, BeginParams{Folder: &docs.ID, Name: "a.txt"}, []byte("aaaa")))
	b := w.must(w.send(noura, BeginParams{Folder: &sub.ID, Name: "b.txt"}, []byte("bb")))
	alone := w.must(w.send(noura, BeginParams{Folder: &sub.ID, Name: "alone.txt"}, []byte("c")))
	// alone.txt goes to the trash on its own first, then the folder with the rest.
	if err := w.Trash(w.ctx, noura, alone.ID); err != nil {
		t.Fatal(err)
	}
	if err := w.Trash(w.ctx, omar, docs.ID); code(err) != "not_found" {
		t.Errorf("another person trashes: %v", err)
	}
	if err := w.Trash(w.ctx, noura, docs.ID); err != nil {
		t.Fatal(err)
	}
	if got := w.names(noura, nil); got != "" {
		t.Errorf("My Drive after trashing: %q", got)
	}
	if _, err := w.Rename(w.ctx, noura, a.ID, "x"); code(err) != "in_trash" {
		t.Errorf("rename in the trash: %v", err)
	}
	tr, err := w.TrashList(w.ctx, noura, nil, "", 0)
	if err != nil || len(tr.Items) != 2 {
		t.Fatalf("trash: %+v %v", tr, err)
	}
	// Restored with what went with it; what was trashed on its own stays.
	w.must(w.CreateFolder(w.ctx, noura, nil, nil, "docs", "")) // the name is taken meanwhile
	r, err := w.Restore(w.ctx, noura, docs.ID)
	if err != nil || r.Name != "Docs (2)" || !r.Renamed || r.Moved {
		t.Errorf("restore: %+v %v", r, err)
	}
	if got := w.names(noura, &sub.ID); got != "b.txt" {
		t.Errorf("restored folder: %q", got)
	}
	if _, err := w.Restore(w.ctx, noura, a.ID); code(err) != "not_in_trash" {
		t.Errorf("restore what is not in the trash: %v", err)
	}
	// Restored when its folder is in the trash: it goes to the top of the drive.
	if err := w.Trash(w.ctx, noura, sub.ID); err != nil {
		t.Fatal(err)
	}
	r, err = w.Restore(w.ctx, noura, alone.ID)
	if err != nil || !r.Moved || r.ParentID != nil {
		t.Errorf("restore out of a trashed folder: %+v %v", r, err)
	}
	// Deleted for good: only from the trash; contents leave the store at the next sweep; storage is given back.
	if err := w.Delete(w.ctx, noura, a.ID); code(err) != "not_in_trash" {
		t.Errorf("delete what is not in the trash: %v", err)
	}
	var key string
	if err := w.Pool.QueryRow(w.ctx, `SELECT object_key FROM versions WHERE item_id = $1`, b.ID).Scan(&key); err != nil {
		t.Fatal(err)
	}
	if err := w.Delete(w.ctx, noura, sub.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Get(w.ctx, noura, b.ID); code(err) != "not_found" {
		t.Errorf("deleted: %v", err)
	}
	if used, _ := w.space(noura); used != 5 {
		t.Errorf("storage after deleting: %d", used)
	}
	if err := w.Sweep(w.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Store.Size(w.ctx, key); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("the store still has the deleted contents: %v", err)
	}
	// The trash is emptied after its retention.
	if err := w.Trash(w.ctx, noura, a.ID); err != nil {
		t.Fatal(err)
	}
	w.now = w.now.Add(31 * 24 * time.Hour)
	if err := w.Sweep(w.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Get(w.ctx, noura, a.ID); code(err) != "not_found" {
		t.Errorf("after the retention: %v", err)
	}
	ev, err := w.Activity(w.ctx, noura, alone.ID, nil)
	if err != nil || len(ev) != 3 || ev[0].Action != "restore" || ev[1].Action != "trash" || ev[2].Action != "upload" {
		t.Errorf("activity: %+v %v", ev, err)
	}
}

func TestCopyArchiveAndSearch(t *testing.T) {
	w := start(t)
	proj := w.must(w.CreateFolder(w.ctx, noura, nil, nil, "Project", ""))
	inner := w.must(w.CreateFolder(w.ctx, noura, &proj.ID, nil, `a:b*c`, ""))
	w.must(w.CreateFolder(w.ctx, noura, &proj.ID, nil, "empty", ""))
	w.must(w.send(noura, BeginParams{Folder: &inner.ID, Name: "Report.PDF"}, []byte("%PDF-1.7 report")))
	w.must(w.send(noura, BeginParams{Folder: &proj.ID, Name: "صورة.png"}, []byte("png")))
	cp := w.must(w.Copy(w.ctx, noura, proj.ID, nil, nil))
	if cp.Name != "Project (2)" {
		t.Errorf("copy name: %s", cp.Name)
	}
	if got := w.names(noura, &cp.ID); got != "a:b*c,empty,صورة.png" {
		t.Errorf("copied folder: %q", got)
	}
	if used, _ := w.space(noura); used != 2*(15+3) {
		t.Errorf("storage after the copy: %d", used)
	}
	if _, err := w.Copy(w.ctx, noura, proj.ID, &inner.ID, nil); code(err) != "into_itself" {
		t.Errorf("copy into itself: %v", err)
	}
	if _, err := w.Copy(w.ctx, omar, proj.ID, nil, nil); code(err) != "not_found" {
		t.Errorf("another person copies: %v", err)
	}
	// One archive with both, under names no system misreads.
	write, err := w.Archive(w.ctx, noura, []uuid.UUID{proj.ID, cp.ID})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := write(&buf); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range z.File {
		got[f.Name] = ""
		if !strings.HasSuffix(f.Name, "/") {
			r, _ := f.Open()
			b, _ := io.ReadAll(r)
			got[f.Name] = string(b)
		}
	}
	for name, want := range map[string]string{"Project/": "", "Project/a_b_c/": "", "Project/empty/": "", "Project/a_b_c/Report.PDF": "%PDF-1.7 report",
		"Project/صورة.png": "png", "Project (2)/a_b_c/Report.PDF": "%PDF-1.7 report"} {
		if g, ok := got[name]; !ok || g != want {
			t.Errorf("archive %s: %q %v (%v)", name, g, ok, got)
		}
	}
	if _, err := w.Archive(w.ctx, omar, []uuid.UUID{proj.ID}); code(err) != "not_found" {
		t.Errorf("another person's archive: %v", err)
	}
	// Search by name, case and Arabic alike, narrowed by type, never someone else's.
	find := func(actor uuid.UUID, p SearchParams) string {
		t.Helper()
		page, err := w.Search(w.ctx, actor, p)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, v := range page.Items {
			out = append(out, v.Name)
		}
		return strings.Join(out, ",")
	}
	if got := find(noura, SearchParams{Q: "report"}); got != "Report.PDF,Report.PDF" {
		t.Errorf("by name: %q", got)
	}
	if got := find(noura, SearchParams{Q: "صورة"}); got != "صورة.png,صورة.png" {
		t.Errorf("Arabic: %q", got)
	}
	if got := find(noura, SearchParams{Types: []string{"image"}}); got != "صورة.png,صورة.png" {
		t.Errorf("by type: %q", got)
	}
	if got := find(noura, SearchParams{Q: "%"}); got != "" {
		t.Errorf("a wildcard is a character: %q", got)
	}
	if got := find(omar, SearchParams{Q: "report"}); got != "" {
		t.Errorf("another person's search: %q", got)
	}
}

func TestReconciliation(t *testing.T) {
	w := start(t)
	f := w.must(w.send(noura, BeginParams{Name: "kept.txt"}, []byte("kept")))
	gone := w.must(w.send(noura, BeginParams{Name: "gone.txt"}, []byte("gone")))
	var goneKey string
	if err := w.Pool.QueryRow(w.ctx, `SELECT object_key FROM versions WHERE item_id = $1`, gone.ID).Scan(&goneKey); err != nil {
		t.Fatal(err)
	}
	if err := w.Store.Delete(w.ctx, goneKey); err != nil { // lost outside Drive
		t.Fatal(err)
	}
	orphan := storage.NewKey() // written by a copy that crashed before its transaction
	if err := w.Store.Put(w.ctx, orphan, bytes.NewReader([]byte("o")), 1, sum([]byte("o"))); err != nil {
		t.Fatal(err)
	}
	owner, err := pgxpool.New(w.ctx, strings.Replace(w.Pool.Config().ConnString(), "riwaq_drive_app:app@", "postgres:test@", 1))
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	if _, err := owner.Exec(w.ctx, `UPDATE spaces SET used_bytes = 999, reserved_bytes = 5 WHERE id = $1`, noura); err != nil {
		t.Fatal(err)
	}
	// Young contents are left alone: they may belong to a copy still on its way.
	r, err := w.Reconcile(w.ctx)
	if err != nil || r.Orphans != 0 || len(r.Missing) != 1 || r.Missing[0] != goneKey || r.Corrected != 1 {
		t.Fatalf("reconciliation: %+v %v", r, err)
	}
	if used, reserved := w.space(noura); used != 8 || reserved != 0 {
		t.Errorf("counts: %d %d", used, reserved)
	}
	w.now = w.now.Add(48 * time.Hour)
	if r, err = w.Reconcile(w.ctx); err != nil || r.Orphans != 1 || r.Corrected != 0 {
		t.Fatalf("later: %+v %v", r, err)
	}
	if _, err := w.Store.Size(w.ctx, orphan); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("the orphan is still there: %v", err)
	}
	if got := w.read(noura, f.ID, nil, ""); string(got) != "kept" {
		t.Errorf("a kept file: %q", got)
	}
	if _, err := w.Open(w.ctx, noura, gone.ID, nil, ""); code(err) != "contents_missing" {
		t.Errorf("a file whose contents are gone: %v", err)
	}
}
