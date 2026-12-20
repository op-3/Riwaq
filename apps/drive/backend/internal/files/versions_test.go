package files

import (
	"strconv"
	"testing"
	"time"
)

func TestRestoreAndRemoveVersions(t *testing.T) {
	w := start(t)
	w.sharing()
	one, two := []byte("first"), []byte("second one")
	f := w.must(w.send(noura, BeginParams{Name: "plan.txt"}, one))
	w.must(w.send(noura, BeginParams{Name: "plan.txt", Conflict: "version"}, two))
	vs, err := w.Versions(w.ctx, noura, f.ID)
	if err != nil || len(vs) != 2 {
		t.Fatalf("versions: %+v %v", vs, err)
	}
	first, second := vs[1], vs[0]

	// A viewer may not restore; nobody may restore the current version or another file's version.
	if err := w.Share(w.ctx, noura, f.ID, []Principal{{"person", omar}}, Viewer, nil); err != nil {
		t.Fatal(err)
	}
	_, err = w.RestoreVersion(w.ctx, omar, f.ID, first.ID)
	w.expect("forbidden", err)
	_, err = w.RestoreVersion(w.ctx, huda, f.ID, first.ID)
	w.expect("not_found", err)
	_, err = w.RestoreVersion(w.ctx, noura, f.ID, second.ID)
	w.expect("current_version", err)
	other := w.must(w.send(noura, BeginParams{Name: "other.txt"}, []byte("x")))
	_, err = w.RestoreVersion(w.ctx, noura, other.ID, first.ID)
	w.expect("not_found", err)
	usedBefore, _ := w.space(noura)

	// Restored by an editor: a third version with the first's contents, the file keeps its identity, and the copy
	// counts against storage.
	if err := w.Share(w.ctx, noura, f.ID, []Principal{{"person", omar}}, Editor, nil); err != nil {
		t.Fatal(err)
	}
	vs, err = w.RestoreVersion(w.ctx, omar, f.ID, first.ID)
	if err != nil || len(vs) != 3 || vs[0].N != 3 || !vs[0].Current || vs[0].Author.ID != omar || vs[0].SHA256 != first.SHA256 {
		t.Fatalf("restored: %+v %v", vs, err)
	}
	if got := string(w.read(noura, f.ID, nil, "")); got != "first" {
		t.Errorf("current contents %q", got)
	}
	if got := string(w.read(noura, f.ID, &second.ID, "")); got != "second one" {
		t.Errorf("the second version is kept: %q", got)
	}
	if used, reserved := w.space(noura); used != usedBefore+int64(len(one)) || reserved != 0 {
		t.Errorf("storage after the restore: %d used (was %d), %d reserved", used, usedBefore, reserved)
	}

	// The quota holds for a restore like for an upload, and nothing stays reserved.
	w.organization(`{"nameEn":"Wahat","quotaBytes":` + strconv.FormatInt(usedBefore+int64(len(one))+3, 10) + `}`)
	_, err = w.RestoreVersion(w.ctx, noura, f.ID, second.ID)
	w.expect("organization_quota_exceeded", err)
	if _, reserved := w.space(noura); reserved != 0 {
		t.Errorf("reserved after a refused restore: %d", reserved)
	}
	w.organization(`{"nameEn":"Wahat"}`)

	// Removing a version needs a manager; the current one can't be removed; removing gives the storage back.
	_, err = w.RemoveVersion(w.ctx, omar, f.ID, second.ID)
	w.expect("forbidden", err)
	_, err = w.RemoveVersion(w.ctx, noura, f.ID, vs[0].ID)
	w.expect("current_version", err)
	used, _ := w.space(noura)
	vs, err = w.RemoveVersion(w.ctx, noura, f.ID, second.ID)
	if err != nil || len(vs) != 2 || vs[0].N != 3 || vs[1].N != 1 {
		t.Fatalf("after removing: %+v %v", vs, err)
	}
	if now, _ := w.space(noura); now != used-int64(len(two)) {
		t.Errorf("storage after removing: %d, was %d", now, used)
	}
	_, err = w.Open(w.ctx, noura, f.ID, &second.ID, "")
	w.expect("not_found", err)

	// A file in the trash keeps its versions as they are.
	if err := w.Trash(w.ctx, noura, f.ID); err != nil {
		t.Fatal(err)
	}
	_, err = w.RestoreVersion(w.ctx, noura, f.ID, first.ID)
	w.expect("in_trash", err)
}

func TestVersionRetention(t *testing.T) {
	w := start(t)
	w.Limits.VersionsKept = 3
	f := w.must(w.send(noura, BeginParams{Name: "log.txt"}, []byte("v1")))
	for _, s := range []string{"v2", "v3", "v4", "v5"} {
		w.must(w.send(noura, BeginParams{Name: "log.txt", Conflict: "version"}, []byte(s)))
	}
	if err := w.Sweep(w.ctx); err != nil {
		t.Fatal(err)
	}
	vs, _ := w.Versions(w.ctx, noura, f.ID)
	if len(vs) != 3 || vs[0].N != 5 || vs[2].N != 3 {
		t.Fatalf("kept by count: %+v", vs)
	}
	if used, _ := w.space(noura); used != 6 {
		t.Errorf("storage after pruning: %d", used)
	}
	// Past the days only the current version stays: here the restored copy of version 3.
	w.must(w.send(noura, BeginParams{Name: "log.txt", Conflict: "version"}, []byte("v6")))
	vs, _ = w.Versions(w.ctx, noura, f.ID)
	if _, err := w.RestoreVersion(w.ctx, noura, f.ID, vs[len(vs)-1].ID); err != nil {
		t.Fatal(err)
	}
	w.now = w.now.Add(181 * 24 * time.Hour)
	if err := w.Sweep(w.ctx); err != nil {
		t.Fatal(err)
	}
	vs, _ = w.Versions(w.ctx, noura, f.ID)
	if len(vs) != 1 || !vs[0].Current || string(w.read(noura, f.ID, nil, "")) != "v3" {
		t.Fatalf("kept by days: %+v", vs)
	}
}
