package ops

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"riwaq/agent/internal/backup"
)

// fakeDrive answers "drive objects ..." as Drive does, from and into a map of objects.
type fakeDrive struct {
	objects  map[string][]byte
	order    []string
	failAt   int // export: fails after this many objects, when above zero
	received map[string][]byte
	report   int // import: added it reports, when not -1
}

func (f *fakeDrive) Stream(_ context.Context, _ func(string), stdin io.Reader, stdout io.Writer, service string, args ...string) error {
	if service != "drive" || len(args) != 2 || args[0] != "objects" {
		return fmt.Errorf("unexpected %s %v", service, args)
	}
	switch args[1] {
	case "size":
		total := 0
		for _, b := range f.objects {
			total += len(b)
		}
		return json.NewEncoder(stdout).Encode(map[string]int{"objects": len(f.objects), "bytes": total})
	case "export":
		tw := tar.NewWriter(stdout)
		for i, k := range f.order {
			if f.failAt > 0 && i == f.failAt {
				return errors.New("the store stopped answering")
			}
			tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: k, Size: int64(len(f.objects[k])), Mode: 0o600})
			if _, err := tw.Write(f.objects[k]); err != nil {
				return err
			}
		}
		return tw.Close()
	case "import":
		f.received = map[string][]byte{}
		tr := tar.NewReader(stdin)
		for {
			h, err := tr.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return err
			}
			f.received[h.Name], _ = io.ReadAll(tr)
		}
		added := len(f.received)
		if f.report != -1 {
			added = f.report
		}
		return json.NewEncoder(stdout).Encode(map[string]int{"added": added, "kept": 0})
	}
	return fmt.Errorf("unexpected %v", args)
}

type upCompose struct{ up []string }

func (c *upCompose) Up(_ context.Context, _ func(string), services ...string) error {
	c.up = append(c.up, services...)
	return nil
}
func (c *upCompose) Remove(context.Context, func(string), string, ...string) error { return nil }

func TestDriveObjectsInABackup(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "config"), 0o755)
	env := filepath.Join(dir, "config", "riwaq.env")
	os.WriteFile(env, []byte("RIWAQ_APPS=\n"), 0o600)
	drive := &fakeDrive{report: -1, objects: map[string][]byte{
		"objects/0190a0b2-0000-7000-8000-000000000001": []byte("first file"),
		"objects/0190a0b2-0000-7000-8000-000000000002": {},
		"objects/0190a0b2-0000-7000-8000-000000000003": bytes.Repeat([]byte("x"), 300_000),
	}}
	for k := range drive.objects {
		drive.order = append(drive.order, k)
	}
	compose := &upCompose{}
	b := Backups{Dir: dir, Stream: drive, Compose: compose}
	if b.driveInstalled() {
		t.Error("Drive is not installed")
	}
	os.WriteFile(env, []byte("RIWAQ_APPS=portal,drive\n"), 0o600)
	if !b.driveInstalled() {
		t.Error("Drive is installed")
	}
	if size, err := b.storageSize(ctx, nil); err != nil || size != 300_010 {
		t.Errorf("size: %d %v", size, err)
	}

	key := bytes.Repeat([]byte{7}, 32)
	var file bytes.Buffer
	w, _ := backup.NewWriter(&file, key)
	n, size, err := b.addObjects(ctx, nil, w)
	if err != nil || n != 3 || size != 300_010 {
		t.Fatalf("addObjects: %d %d %v", n, size, err)
	}
	if _, err := w.Close(); err != nil {
		t.Fatal(err)
	}

	// Back in, as a restore does: each entry read from the backup goes to one import, sizes from the index.
	entries, err := backup.Check(bytes.NewReader(file.Bytes()), key)
	if err != nil || len(entries) != 3 {
		t.Fatalf("check: %v %v", entries, err)
	}
	restore := func() (int, error) {
		r, _ := backup.NewReader(bytes.NewReader(file.Bytes()), key)
		imp, err := b.startImport(ctx, nil)
		if err != nil {
			return 0, err
		}
		for _, e := range entries {
			got, data, err := r.Next()
			if err != nil || got.Name != e.Name || !strings.HasPrefix(e.Name, storagePrefix) {
				t.Fatalf("entry %v %v", got, err)
			}
			if err := imp.add(strings.TrimPrefix(e.Name, storagePrefix), e.Size, data); err != nil {
				return 0, err
			}
		}
		return imp.finish()
	}
	if n, err := restore(); err != nil || n != 3 {
		t.Fatalf("restore: %d %v", n, err)
	}
	if len(compose.up) != 1 || compose.up[0] != "rustfs" {
		t.Errorf("started for the import: %v", compose.up)
	}
	for k, v := range drive.objects {
		if !bytes.Equal(drive.received[k], v) {
			t.Errorf("%s: %d bytes back of %d", k, len(drive.received[k]), len(v))
		}
	}
	// An import that put back fewer than it was sent is a failed restore.
	drive.report = 2
	if _, err := restore(); err == nil || !strings.Contains(err.Error(), "3 sent, 2 put back") {
		t.Errorf("a short import: %v", err)
	}

	// An export that stops halfway fails the backup instead of leaving files out.
	drive.failAt = 1
	w, _ = backup.NewWriter(io.Discard, key)
	if _, _, err := b.addObjects(ctx, nil, w); err == nil || !strings.Contains(err.Error(), "stopped answering") {
		t.Errorf("a failed export: %v", err)
	}
}
