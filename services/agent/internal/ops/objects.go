package ops

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"riwaq/agent/internal/backup"
	"riwaq/agent/internal/settings"
)

// Drive's stored files are in its object store, which only Drive's keys open. They go into a backup through a
// one-off Drive container beside the store, "drive objects export", whose stdout is a tar stream of the objects;
// a restore pipes them back into "drive objects import".

// Streamer runs a one-off command of a service with its stdin and stdout as data (compose.Project.Stream).
type Streamer interface {
	Stream(ctx context.Context, log func(string), stdin io.Reader, stdout io.Writer, service string, args ...string) error
}

// storagePrefix names a stored file in a backup: storage/objects/<uuid>.
const storagePrefix = "storage/"

// driveInstalled says whether Drive is among the installed products.
func (b Backups) driveInstalled() bool {
	apps, err := settings.Get(filepath.Join(b.Dir, "config", "riwaq.env"), "RIWAQ_APPS")
	return err == nil && slices.Contains(strings.Split(apps, ","), "drive")
}

func (b Backups) logTo(r *Run) func(string) {
	return func(s string) { logf(r, "info", "%s", s) }
}

// storageSize is how many bytes of stored files a backup of everything holds.
func (b Backups) storageSize(ctx context.Context, r *Run) (int64, error) {
	var out bytes.Buffer
	if err := b.Stream.Stream(ctx, b.logTo(r), nil, &out, "drive", "objects", "size"); err != nil {
		return 0, err
	}
	var total struct{ Bytes int64 }
	if err := json.Unmarshal(out.Bytes(), &total); err != nil {
		return 0, fmt.Errorf("drive objects size: %w", err)
	}
	return total.Bytes, nil
}

// addObjects writes every stored file into the backup.
func (b Backups) addObjects(ctx context.Context, r *Run, w *backup.Writer) (n int, size int64, err error) {
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := b.Stream.Stream(ctx, b.logTo(r), nil, pw, "drive", "objects", "export")
		pw.CloseWithError(err)
		done <- err
	}()
	tr := tar.NewReader(pr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err == nil && h.Typeflag != tar.TypeReg {
			err = fmt.Errorf("drive objects export gave %q", h.Name)
		}
		var e backup.Entry
		if err == nil {
			e, err = w.Add(storagePrefix+h.Name, 0o600, tr)
		}
		if err == nil && e.Size != h.Size {
			err = fmt.Errorf("%s: %d bytes of %d", h.Name, e.Size, h.Size)
		}
		if err != nil {
			pr.CloseWithError(err) // the export stops writing, so that it ends
			<-done
			return n, size, fmt.Errorf("Drive's stored files: %w", err)
		}
		n++
		size += e.Size
	}
	if err := <-done; err != nil {
		return n, size, fmt.Errorf("Drive's stored files: %w", err)
	}
	return n, size, nil
}

// objectsImport puts stored files back while a restore reads them from the backup: one tar stream into one
// "drive objects import".
type objectsImport struct {
	pw   *io.PipeWriter
	tw   *tar.Writer
	done chan error
	n    int // sent
	got  int // received, as the import reports it
}

func (b Backups) startImport(ctx context.Context, r *Run) (*objectsImport, error) {
	// The store alone: Drive itself, and what it depends on, start with the rest afterwards.
	if err := b.Compose.Up(ctx, b.logTo(r), "rustfs"); err != nil {
		return nil, fmt.Errorf("the store of Drive's files did not start: %w", err)
	}
	pr, pw := io.Pipe()
	imp := &objectsImport{pw: pw, tw: tar.NewWriter(pw), done: make(chan error, 1)}
	go func() {
		var out bytes.Buffer
		err := b.Stream.Stream(ctx, b.logTo(r), pr, &out, "drive", "objects", "import")
		// Anything still being sent fails from now on, instead of waiting for a reader that is gone.
		pr.CloseWithError(errors.New("drive objects import has ended"))
		if err == nil {
			var report struct{ Added, Kept int }
			if err = json.Unmarshal(out.Bytes(), &report); err == nil {
				imp.got = report.Added + report.Kept
			}
		}
		imp.done <- err
	}()
	return imp, nil
}

func (imp *objectsImport) add(key string, size int64, data io.Reader) error {
	if err := imp.tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: key, Size: size, Mode: 0o600}); err != nil {
		return imp.fail(err)
	}
	if _, err := io.Copy(imp.tw, data); err != nil {
		return imp.fail(err)
	}
	imp.n++
	return nil
}

func (imp *objectsImport) fail(err error) error {
	imp.pw.CloseWithError(err)
	if ended := <-imp.done; ended != nil {
		return fmt.Errorf("Drive's stored files: %w", ended)
	}
	return fmt.Errorf("Drive's stored files: %w", err)
}

func (imp *objectsImport) finish() (int, error) {
	err := imp.tw.Close()
	imp.pw.CloseWithError(err)
	if ended := <-imp.done; ended != nil {
		return imp.n, fmt.Errorf("Drive's stored files: %w", ended)
	}
	if err == nil && imp.got != imp.n {
		err = fmt.Errorf("Drive's stored files: %d sent, %d put back", imp.n, imp.got)
	}
	return imp.n, err
}
