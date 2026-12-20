package files

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"riwaq/common/httpx"
	"riwaq/drive/internal/db"
	"riwaq/drive/internal/storage"
)

// Previews. Images, PDF, video, audio and text are shown by the page itself from the file's contents, sent only as
// one of the types below. Office documents are converted to PDF once per version by the converter (cmd/preview),
// in the background, and the PDF is kept in the store beside the version. Every preview is authorized like a
// download.

// previewTypes are the kinds of files shown, by extension, with the only type each is ever sent as.
var previewTypes = map[string]struct{ kind, mime string }{
	"jpg": {"image", "image/jpeg"}, "jpeg": {"image", "image/jpeg"}, "png": {"image", "image/png"}, "gif": {"image", "image/gif"},
	"webp": {"image", "image/webp"}, "avif": {"image", "image/avif"}, "bmp": {"image", "image/bmp"}, "svg": {"image", "image/svg+xml"},
	"pdf": {"pdf", "application/pdf"},
	"mp4": {"video", "video/mp4"}, "m4v": {"video", "video/mp4"}, "webm": {"video", "video/webm"}, "ogv": {"video", "video/ogg"}, "mov": {"video", "video/quicktime"},
	"mp3": {"audio", "audio/mpeg"}, "m4a": {"audio", "audio/mp4"}, "aac": {"audio", "audio/aac"}, "wav": {"audio", "audio/wav"},
	"oga": {"audio", "audio/ogg"}, "ogg": {"audio", "audio/ogg"}, "opus": {"audio", "audio/ogg"}, "flac": {"audio", "audio/flac"},
	"txt": {"text", "text/plain; charset=utf-8"}, "md": {"text", "text/plain; charset=utf-8"}, "log": {"text", "text/plain; charset=utf-8"},
	"csv": {"text", "text/plain; charset=utf-8"}, "json": {"text", "text/plain; charset=utf-8"}, "xml": {"text", "text/plain; charset=utf-8"},
	"doc": {"office", "application/pdf"}, "docx": {"office", "application/pdf"}, "odt": {"office", "application/pdf"}, "rtf": {"office", "application/pdf"},
	"xls": {"office", "application/pdf"}, "xlsx": {"office", "application/pdf"}, "ods": {"office", "application/pdf"},
	"ppt": {"office", "application/pdf"}, "pptx": {"office", "application/pdf"}, "odp": {"office", "application/pdf"},
}

// PreviewKind is how a file is shown: image, pdf, video, audio, text, office, or none.
func PreviewKind(name string) string {
	if t, ok := previewTypes[extension(name)]; ok {
		return t.kind
	}
	return "none"
}

// Converter turns an office document into PDF.
type Converter interface {
	Convert(ctx context.Context, ext string, body io.Reader, size int64) (io.ReadCloser, error)
}

// Conversion errors: one the document causes ends its preview; any other is tried again.
var (
	ErrConvertTooLarge   = errors.New("too_large")
	ErrConvertImpossible = errors.New("unsupported")
	ErrConvertTimeout    = errors.New("timeout")
)

// PreviewView says how a version of a file can be shown.
type PreviewView struct {
	VersionID uuid.UUID `json:"versionId"`
	Kind      string    `json:"kind"`
	// ready; for office documents also pending while it is made, failed (Reason says why: too_large, unsupported,
	// timeout, failed), or unavailable when this server has no converter; none for a kind that is not shown.
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

var errNoPreview = httpx.E(http.StatusConflict, "no_preview", "This file has no preview. Download it to open it.")

// previewOf finds the version of a file to show, for a person who may view it.
func (s *Service) previewOf(ctx context.Context, q *db.Queries, actor, id uuid.UUID, version *uuid.UUID) (db.Item, db.Version, error) {
	it, _, err := s.item(ctx, q, actor, id, Viewer)
	if err != nil {
		return it, db.Version{}, err
	}
	if it.Kind != "file" {
		return it, db.Version{}, errNotFile
	}
	if it.TrashedAt != nil {
		return it, db.Version{}, errInTrash
	}
	if version == nil {
		version = it.VersionID
	}
	v, err := q.GetVersion(ctx, *version)
	if err != nil || v.ItemID != it.ID {
		return it, v, ErrNotFound
	}
	return it, v, nil
}

// Preview says how a file, its current version or the one asked for, can be shown, and asks for an office
// document's PDF to be made when there is none yet.
func (s *Service) Preview(ctx context.Context, actor, id uuid.UUID, version *uuid.UUID) (PreviewView, error) {
	q := s.q()
	it, v, err := s.previewOf(ctx, q, actor, id, version)
	if err != nil {
		return PreviewView{}, err
	}
	out := PreviewView{VersionID: v.ID, Kind: PreviewKind(it.Name), State: "ready"}
	var locked *httpx.Error
	if errors.As(s.usable(v.Scan), &locked) {
		// Nothing of a locked file is shown or converted: the page says why.
		out.State, out.Reason = "locked", locked.Code
		return out, nil
	}
	switch {
	case out.Kind == "none":
		out.State = "none"
	case out.Kind != "office":
	case s.Converter == nil:
		out.State = "unavailable"
	case v.Size > s.Limits.PreviewMaxBytes:
		out.State, out.Reason = "failed", "too_large"
	default:
		p, err := q.AskPreview(ctx, v.ID)
		if err != nil {
			return out, err
		}
		out.State, out.Reason = p.State, p.Reason
		if p.State == "working" {
			out.State = "pending"
		}
		if p.State == "pending" {
			s.nudge()
		}
	}
	return out, nil
}

// Shown is a preview's contents being read, with the only type it is sent as.
type Shown struct {
	Content
	Mime string
}

// Show reads what a preview shows: the file itself for the kinds the page shows, or an office document's PDF.
func (s *Service) Show(ctx context.Context, actor, id uuid.UUID, version *uuid.UUID, byteRange string) (Shown, error) {
	q := s.q()
	it, v, err := s.previewOf(ctx, q, actor, id, version)
	if err != nil {
		return Shown{}, err
	}
	t, ok := previewTypes[extension(it.Name)]
	if !ok {
		return Shown{}, errNoPreview
	}
	if err := s.usable(v.Scan); err != nil {
		return Shown{}, err
	}
	if t.kind != "office" {
		c, err := s.open(ctx, q, it, &v.ID, byteRange)
		return Shown{c, t.mime}, err
	}
	p, err := q.GetPreview(ctx, v.ID)
	if err != nil || p.State != "ready" || p.ObjectKey == nil {
		return Shown{}, errNoPreview
	}
	obj, err := s.Store.Get(ctx, *p.ObjectKey, byteRange)
	if storage.Unsatisfiable(err) {
		return Shown{}, ErrRange{Size: *p.Size}
	}
	if err != nil {
		return Shown{}, err
	}
	// The PDF answers to its own tag: it is not the version's contents.
	return Shown{Content{Item: it, Version: db.Version{ID: v.ID, Size: *p.Size}, Object: obj}, t.mime}, nil
}

// nudge wakes the preview maker at once rather than at its next round.
func (s *Service) nudge() {
	select {
	case s.wakeup() <- struct{}{}:
	default:
	}
}

func (s *Service) wakeup() chan struct{} {
	s.wakeOnce.Do(func() { s.wake = make(chan struct{}, 1) })
	return s.wake
}

// MakePreviews makes the PDFs of office documents asked for, one after the other, until ctx ends.
func (s *Service) MakePreviews(ctx context.Context) {
	if s.Converter == nil {
		return
	}
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		for {
			made, err := s.MakePreview(ctx)
			if err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "drive: preview", "error", err)
			}
			if !made {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.wakeup():
		}
	}
}

// MakePreview makes one waiting preview, if there is one.
func (s *Service) MakePreview(ctx context.Context) (bool, error) {
	q := s.q()
	// A preview still "working" after this long was left by a Drive that stopped; it is taken again.
	p, err := q.ClaimPreview(ctx, s.now().Add(-10*time.Minute))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	fail := func(reason string, again bool) error {
		_, err := q.PreviewFailed(context.WithoutCancel(ctx), db.PreviewFailedParams{VersionID: p.VersionID, Reason: reason, Again: again})
		return err
	}
	src, err := q.PreviewSource(ctx, p.VersionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil // the version went meanwhile, and its preview with it
	}
	if err != nil {
		return true, errors.Join(err, fail("failed", true))
	}
	if s.usable(src.Scan) != nil {
		return true, fail("failed", false) // never converted; Preview does not ask for one while it is locked
	}
	if src.Size > s.Limits.PreviewMaxBytes {
		return true, fail("too_large", false)
	}
	obj, err := s.Store.Get(ctx, src.ObjectKey, "")
	if err != nil {
		return true, errors.Join(err, fail("failed", true))
	}
	defer obj.Body.Close()
	start := time.Now()
	pdf, err := s.Converter.Convert(ctx, extension(src.Name), obj.Body, src.Size)
	switch {
	case errors.Is(err, ErrConvertTooLarge):
		return true, fail("too_large", false)
	case errors.Is(err, ErrConvertImpossible):
		return true, fail("unsupported", false)
	case errors.Is(err, ErrConvertTimeout), errors.Is(err, context.DeadlineExceeded):
		return true, fail("timeout", true)
	case err != nil:
		return true, errors.Join(err, fail("failed", true))
	}
	defer pdf.Close()
	// Kept on disk while its checksum is taken: the store checks the PDF arrived whole.
	tmp, err := os.CreateTemp("", "preview-*.pdf")
	if err != nil {
		return true, errors.Join(err, fail("failed", true))
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	h := sha256.New()
	size, err := io.Copy(io.MultiWriter(tmp, h), pdf)
	if err != nil {
		return true, errors.Join(err, fail("failed", true))
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return true, errors.Join(err, fail("failed", true))
	}
	key := storage.NewKey()
	if err := s.Store.Put(ctx, key, tmp, size, h.Sum(nil)); err != nil {
		return true, errors.Join(err, fail("failed", true))
	}
	n, err := q.PreviewReady(ctx, db.PreviewReadyParams{VersionID: p.VersionID, ObjectKey: &key, Size: &size})
	if err != nil || n == 0 {
		// Gone meanwhile: the PDF has nothing to belong to.
		_ = release(context.WithoutCancel(ctx), q, key, "")
		return true, err
	}
	slog.InfoContext(ctx, "drive: preview made", "version", p.VersionID, "ms", time.Since(start).Milliseconds(), "bytes", size)
	return true, nil
}

// HTTPConverter asks the converter service over Drive's private network.
type HTTPConverter struct {
	URL   string // http://drive-preview:8080
	Token string
	HTTP  *http.Client
}

func (c HTTPConverter) Convert(ctx context.Context, ext string, body io.Reader, size int64) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.URL, "/")+"/convert?type="+url.QueryEscape(ext), body)
	if err != nil {
		return nil, err
	}
	req.ContentLength = size
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return resp.Body, nil
	case http.StatusRequestEntityTooLarge:
		resp.Body.Close()
		return nil, ErrConvertTooLarge
	case http.StatusUnprocessableEntity:
		resp.Body.Close()
		return nil, ErrConvertImpossible
	case http.StatusGatewayTimeout:
		resp.Body.Close()
		return nil, ErrConvertTimeout
	default:
		resp.Body.Close()
		return nil, fmt.Errorf("converter answered %s", strconv.Itoa(resp.StatusCode))
	}
}
