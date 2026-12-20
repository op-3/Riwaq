package updates

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/agent"
	"riwaq/admin/internal/authz"
	"riwaq/common/httpx"
)

// An offline package is uploaded in parts, so that a broken connection only costs the part in flight: the browser
// asks how much arrived and continues from there. Nothing in it is read by Admin; the Agent checks the signature
// and the images when it imports it.

const (
	MaxPackage = 64 << 30
	MaxPart    = 64 << 20
)

var uploadID = regexp.MustCompile(`^[0-9a-f]{32}$`)

type Upload struct {
	ID      string    `json:"id"`
	Size    int64     `json:"size"`
	Offset  int64     `json:"offset"`
	Created time.Time `json:"created"`
}

func (s *Service) packages() string { return filepath.Join(s.cfg.Upload, "packages") }

func (s *Service) part(id string) string { return filepath.Join(s.packages(), id+".part") }

// NewUpload starts an upload of a package of the given size.
func (s *Service) NewUpload(ctx context.Context, a *authz.Actor, size int64) (Upload, error) {
	if err := whole(a, authz.Change); err != nil {
		return Upload{}, err
	}
	if size < 1024 || size > MaxPackage {
		return Upload{}, httpx.Invalid(map[string]string{"size": "range"})
	}
	if err := os.MkdirAll(s.packages(), 0o770); err != nil {
		return Upload{}, err
	}
	s.sweep()
	b := make([]byte, 16)
	rand.Read(b)
	u := Upload{ID: hex.EncodeToString(b), Size: size, Created: s.now().UTC()}
	f, err := os.OpenFile(s.part(u.ID), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return Upload{}, err
	}
	f.Close()
	raw, _ := json.Marshal(u)
	return u, os.WriteFile(filepath.Join(s.packages(), u.ID+".json"), raw, 0o640)
}

// sweep removes uploads nobody continued for a day.
func (s *Service) sweep() {
	names, _ := filepath.Glob(filepath.Join(s.packages(), "*.json"))
	for _, n := range names {
		if info, err := os.Stat(n); err == nil && s.now().Sub(info.ModTime()) > 24*time.Hour {
			id := filepath.Base(n[:len(n)-5])
			os.Remove(s.part(id))
			os.Remove(n)
		}
	}
}

func (s *Service) upload(id string) (Upload, error) {
	if !uploadID.MatchString(id) {
		return Upload{}, httpx.ErrNotFound
	}
	raw, err := os.ReadFile(filepath.Join(s.packages(), id+".json"))
	if err != nil {
		return Upload{}, httpx.ErrNotFound
	}
	var u Upload
	if err := json.Unmarshal(raw, &u); err != nil {
		return Upload{}, err
	}
	info, err := os.Stat(s.part(id))
	if errors.Is(err, os.ErrNotExist) {
		// Complete and handed to the Agent once already; a repeated import finds it here.
		if _, err := os.Stat(filepath.Join(s.packages(), id+".riwaq-offline.tar")); err == nil {
			u.Offset = u.Size
			return u, nil
		}
	}
	if err != nil {
		return Upload{}, httpx.ErrNotFound
	}
	u.Offset = info.Size()
	return u, nil
}

// UploadState tells how much of an upload has arrived.
func (s *Service) UploadState(ctx context.Context, a *authz.Actor, id string) (Upload, error) {
	if err := whole(a, authz.Change); err != nil {
		return Upload{}, err
	}
	return s.upload(id)
}

// Append adds the next part. offset must be what has arrived so far, so that a part sent twice is not added twice.
func (s *Service) Append(ctx context.Context, a *authz.Actor, id string, offset int64, body io.Reader) (Upload, error) {
	if err := whole(a, authz.Change); err != nil {
		return Upload{}, err
	}
	s.parts.Lock()
	defer s.parts.Unlock()
	u, err := s.upload(id)
	if err != nil {
		return Upload{}, err
	}
	if offset != u.Offset {
		return u, httpx.E(http.StatusConflict, "offset", "The upload continues from another point.")
	}
	f, err := os.OpenFile(s.part(id), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return u, err
	}
	n, err := io.Copy(f, io.LimitReader(body, min(MaxPart, u.Size-u.Offset)+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	u.Offset += n
	if u.Offset > u.Size {
		os.Truncate(s.part(id), u.Size)
		return u, httpx.E(http.StatusRequestEntityTooLarge, "too_large", "More arrived than the package's size.")
	}
	now := s.now()
	os.Chtimes(filepath.Join(s.packages(), id+".json"), now, now)
	return u, err
}

// Import hands a complete upload to the Agent, which checks and loads it.
func (s *Service) Import(ctx context.Context, a *authz.Actor, id string, key uuid.UUID) (agent.Operation, error) {
	if err := whole(a, authz.Change); err != nil {
		return agent.Operation{}, err
	}
	if key == uuid.Nil {
		return agent.Operation{}, httpx.Invalid(map[string]string{"key": "required"})
	}
	u, err := s.upload(id)
	if err != nil {
		return agent.Operation{}, err
	}
	if u.Offset != u.Size {
		return agent.Operation{}, httpx.E(http.StatusConflict, "incomplete", "The package has not arrived completely.")
	}
	name := id + ".riwaq-offline.tar"
	if err := os.Rename(s.part(id), filepath.Join(s.packages(), name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return agent.Operation{}, err
	}
	op, err := s.agent.Start(ctx, "release.import", map[string]string{"package": name}, key, agent.Actor{ID: a.ID.String(), Name: a.Name})
	if err == nil {
		os.Remove(filepath.Join(s.packages(), id+".json"))
	}
	return op, s.record(ctx, a, "update.import", id, op, err, map[string]any{"size": u.Size})
}
