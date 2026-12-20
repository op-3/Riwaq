package files

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

// fakeConverter answers as the converter would, and counts what it was asked.
type fakeConverter struct {
	calls int
	err   error
}

func (f *fakeConverter) Convert(_ context.Context, ext string, body io.Reader, _ int64) (io.ReadCloser, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	in, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(append([]byte("%PDF "+ext+" "), in...))), nil
}

func TestPreviews(t *testing.T) {
	w := start(t)
	w.sharing()
	photo := w.must(w.send(noura, BeginParams{Name: "Site.JPG"}, []byte("jpeg bytes")))
	zip := w.must(w.send(noura, BeginParams{Name: "invoices.zip"}, []byte("zip")))
	doc := w.must(w.send(noura, BeginParams{Name: "offer.docx"}, []byte("first draft")))

	// Kinds the page shows are ready at once, sent as their one type; others have no preview.
	p, err := w.Preview(w.ctx, noura, photo.ID, nil)
	if err != nil || p.Kind != "image" || p.State != "ready" {
		t.Fatalf("photo: %+v %v", p, err)
	}
	s, err := w.Show(w.ctx, noura, photo.ID, nil, "")
	if err != nil || s.Mime != "image/jpeg" {
		t.Fatalf("photo shown: %+v %v", s.Mime, err)
	}
	s.Body.Close()
	if p, _ := w.Preview(w.ctx, noura, zip.ID, nil); p.Kind != "none" || p.State != "none" {
		t.Errorf("zip: %+v", p)
	}
	_, err = w.Show(w.ctx, noura, zip.ID, nil, "")
	w.expect("no_preview", err)
	// Nobody else learns the file is there.
	_, err = w.Preview(w.ctx, omar, photo.ID, nil)
	w.expect("not_found", err)
	_, err = w.Show(w.ctx, omar, doc.ID, nil, "")
	w.expect("not_found", err)

	// Without a converter, an office document says so rather than waiting for ever.
	if p, _ := w.Preview(w.ctx, noura, doc.ID, nil); p.Kind != "office" || p.State != "unavailable" {
		t.Errorf("without a converter: %+v", p)
	}

	// With one: asked, made once in the background, then shown as PDF.
	conv := &fakeConverter{}
	w.Converter = conv
	if p, _ := w.Preview(w.ctx, noura, doc.ID, nil); p.State != "pending" {
		t.Fatalf("asked: %+v", p)
	}
	_, err = w.Show(w.ctx, noura, doc.ID, nil, "")
	w.expect("no_preview", err)
	if made, err := w.MakePreview(w.ctx); !made || err != nil {
		t.Fatalf("made: %v %v", made, err)
	}
	if made, _ := w.MakePreview(w.ctx); made {
		t.Error("nothing else waits")
	}
	if p, _ := w.Preview(w.ctx, noura, doc.ID, nil); p.State != "ready" {
		t.Fatalf("after: %+v", p)
	}
	s, err = w.Show(w.ctx, noura, doc.ID, nil, "")
	if err != nil || s.Mime != "application/pdf" {
		t.Fatalf("shown: %v", err)
	}
	got, _ := io.ReadAll(s.Body)
	s.Body.Close()
	if string(got) != "%PDF docx first draft" {
		t.Errorf("the PDF: %q", got)
	}
	// Asking again converts nothing again.
	w.Preview(w.ctx, noura, doc.ID, nil)
	w.MakePreview(w.ctx)
	if conv.calls != 1 {
		t.Errorf("converted %d times", conv.calls)
	}

	// A new version has its own preview; the earlier one stays for the earlier version.
	w.must(w.send(noura, BeginParams{Name: "offer.docx", Conflict: "version"}, []byte("second draft")))
	vs, _ := w.Versions(w.ctx, noura, doc.ID)
	if p, _ := w.Preview(w.ctx, noura, doc.ID, nil); p.State != "pending" || p.VersionID != vs[0].ID {
		t.Fatalf("new version: %+v", p)
	}
	w.MakePreview(w.ctx)
	if p, _ := w.Preview(w.ctx, noura, doc.ID, &vs[1].ID); p.State != "ready" {
		t.Errorf("the first version's preview: %+v", p)
	}

	// The reconciliation keeps previews, however old; removing the version removes its preview's contents.
	var key string
	if err := w.Pool.QueryRow(w.ctx, `SELECT object_key FROM previews WHERE version_id = $1`, vs[1].ID).Scan(&key); err != nil {
		t.Fatal(err)
	}
	w.now = w.now.Add(48 * time.Hour)
	if r, err := w.Reconcile(w.ctx); err != nil || r.Orphans != 0 || len(r.Missing) != 0 {
		t.Fatalf("reconciliation: %+v %v", r, err)
	}
	if _, err := w.RemoveVersion(w.ctx, noura, doc.ID, vs[1].ID); err != nil {
		t.Fatal(err)
	}
	var queued bool
	if err := w.Pool.QueryRow(w.ctx, `SELECT EXISTS (SELECT 1 FROM object_trash WHERE object_key = $1)`, key).Scan(&queued); err != nil || !queued {
		t.Errorf("the preview's contents are queued for removal: %v %v", queued, err)
	}

	// A document the converter can't read ends at once; a passing failure is tried again, three times in all.
	bad := w.must(w.send(noura, BeginParams{Name: "broken.xlsx"}, []byte("?")))
	conv.err = ErrConvertImpossible
	w.Preview(w.ctx, noura, bad.ID, nil)
	w.MakePreview(w.ctx)
	if p, _ := w.Preview(w.ctx, noura, bad.ID, nil); p.State != "failed" || p.Reason != "unsupported" {
		t.Errorf("unsupported: %+v", p)
	}
	flaky := w.must(w.send(noura, BeginParams{Name: "slides.pptx"}, []byte("?")))
	conv.err, conv.calls = errors.New("connection refused"), 0
	w.Preview(w.ctx, noura, flaky.ID, nil)
	for range 5 {
		w.MakePreview(w.ctx)
	}
	if p, _ := w.Preview(w.ctx, noura, flaky.ID, nil); p.State != "failed" || p.Reason != "failed" || conv.calls != 3 {
		t.Errorf("passing failures: %+v after %d tries", p, conv.calls)
	}
	// Too large for a preview: not sent to the converter at all.
	w.Limits.PreviewMaxBytes = 3
	big := w.must(w.send(noura, BeginParams{Name: "big.odt"}, []byte("four")))
	if p, _ := w.Preview(w.ctx, noura, big.ID, nil); p.State != "failed" || p.Reason != "too_large" {
		t.Errorf("too large: %+v", p)
	}
}
