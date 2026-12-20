package files

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"riwaq/common/httpx"
	"riwaq/drive/internal/db"
	"riwaq/drive/internal/storage"
)

// Uploads go through Drive's server: the object store is on the private network and is never given to browsers, so
// presigned addresses can't be used. Each part is streamed to the store as it arrives, with the SHA-256 the
// browser computed, which the store checks. The quota is reserved before the first byte, so uploads running at the
// same time can't together pass it.

// BeginParams describe a file about to be uploaded.
type BeginParams struct {
	Folder   *uuid.UUID `json:"folderId"` // nil: the top of the Shared Drive Space, or of the person's My Drive
	Space    *uuid.UUID `json:"spaceId"`
	Replace  *uuid.UUID `json:"replaceId"` // a new version of this file, which keeps its name and ID
	Name     string     `json:"name"`
	Size     int64      `json:"size"`
	Conflict string     `json:"conflict"` // fail (default), rename, or version: a new version of the file with this name
}

// UploadView is an upload as its owner sees it, enough to carry on after a reload.
type UploadView struct {
	ID        uuid.UUID  `json:"id"`
	Name      string     `json:"name"`
	Size      int64      `json:"size"`
	PartSize  int64      `json:"partSize"`
	Parts     int        `json:"parts"`
	Received  []int32    `json:"received"` // the parts the store has, which need not be sent again
	Sums      []string   `json:"sums"`     // their SHA-256s (base64): a file chosen again after a reload is checked against them
	FolderID  *uuid.UUID `json:"folderId"`
	ReplaceID *uuid.UUID `json:"replaceId"`
	ExpiresAt time.Time  `json:"expiresAt"`
}

func partsOf(size int64) int {
	if size == 0 {
		return 1
	}
	return int((size + storage.PartSize - 1) / storage.PartSize)
}

// partLen is the length part n must have: all but the last are exactly a part long.
func partLen(size int64, n int) int64 {
	if n < partsOf(size) {
		return storage.PartSize
	}
	return size - int64(n-1)*storage.PartSize
}

func (s *Service) uploadView(u db.Upload, parts []db.UploadPart) UploadView {
	got, sums := make([]int32, len(parts)), make([]string, len(parts))
	for i, p := range parts {
		got[i], sums[i] = p.N, storage.Checksum(p.Sha256)
	}
	return UploadView{ID: u.ID, Name: u.Name, Size: u.Size, PartSize: storage.PartSize, Parts: partsOf(u.Size), Received: got, Sums: sums,
		FolderID: u.ParentID, ReplaceID: u.ItemID, ExpiresAt: u.ExpiresAt}
}

// allowed checks a file against the organization's limits.
func (s *Service) allowed(name string, size int64) error {
	if size < 0 {
		return httpx.Invalid(map[string]string{"size": "invalid"})
	}
	rules := s.Rules()
	if size > rules.MaxFileBytes || size > storage.PartSize*storage.MaxParts {
		return errTooLarge
	}
	if slices.Contains(rules.Blocked, extension(name)) {
		return errBlockedType
	}
	return nil
}

// Begin reserves storage for a file and opens its upload.
func (s *Service) Begin(ctx context.Context, actor uuid.UUID, p BeginParams) (UploadView, error) {
	name, err := cleanName(p.Name)
	if err != nil {
		return UploadView{}, err
	}
	if err := s.allowed(name, p.Size); err != nil {
		return UploadView{}, err
	}
	key, multi := storage.NewKey(), partsOf(p.Size) > 1
	var inStore string
	if multi {
		if inStore, err = s.Store.Begin(ctx, key); err != nil {
			return UploadView{}, err
		}
	}
	var u db.Upload
	err = s.tx(ctx, func(q *db.Queries) error {
		var at place
		replace := p.Replace
		if replace != nil {
			it, _, err := s.item(ctx, q, actor, *replace, Editor)
			if err != nil {
				return err
			}
			if it.Kind != "file" {
				return errNotFile
			}
			if it.TrashedAt != nil {
				return errInTrash
			}
			at, name = place{it.SpaceID, it.ParentID}, it.Name
		} else {
			if at, err = s.placeFor(ctx, q, actor, p.Folder, p.Space); err != nil {
				return err
			}
			if replace, name, err = s.target(ctx, q, actor, at, name, p.Conflict); err != nil {
				return err
			}
		}
		if err := s.reserve(ctx, q, at.space, p.Size); err != nil {
			return err
		}
		u, err = q.CreateUpload(ctx, db.CreateUploadParams{ID: newID(), OwnerID: actor, SpaceID: at.space, ParentID: at.parent, ItemID: replace,
			Name: name, Size: p.Size, Mime: mediaType(name), ObjectKey: key, StorageUpload: inStore, ExpiresAt: s.now().Add(s.Limits.UploadTTL)})
		return err
	})
	if err != nil {
		if multi {
			_ = s.Store.Abort(context.WithoutCancel(ctx), key, inStore)
		}
		return UploadView{}, err
	}
	return s.uploadView(u, nil), nil
}

// target decides what a new file's name does where it goes: nothing there yet, a new version of the file already
// there, a free name, or a refusal with a name to suggest.
func (s *Service) target(ctx context.Context, q *db.Queries, actor uuid.UUID, at place, name, conflict string) (*uuid.UUID, string, error) {
	there, err := q.ItemNamed(ctx, db.ItemNamedParams{SpaceID: at.space, ParentID: at.parent, Name: name})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, name, nil
	}
	if err != nil {
		return nil, "", err
	}
	if conflict == "version" && there.Kind == "file" {
		if _, err := s.may(ctx, q, actor, there, Editor); err != nil {
			return nil, "", err
		}
		return &there.ID, there.Name, nil
	}
	free, err := freeName(ctx, q, at.space, at.parent, name, false)
	if err != nil {
		return nil, "", err
	}
	if conflict == "rename" {
		return nil, free, nil
	}
	return nil, "", nameTaken(free)
}

// upload reads an upload that belongs to the person. Anyone else's is not found.
func (s *Service) upload(ctx context.Context, q *db.Queries, actor, id uuid.UUID) (db.Upload, error) {
	u, err := q.GetUpload(ctx, id)
	if err != nil {
		return u, notFound(err)
	}
	if u.OwnerID != actor || u.ExpiresAt.Before(s.now()) {
		return u, ErrNotFound
	}
	return u, nil
}

// Upload tells what the store already has of an upload, so that it can carry on.
func (s *Service) Upload(ctx context.Context, actor, id uuid.UUID) (UploadView, error) {
	q := s.q()
	u, err := s.upload(ctx, q, actor, id)
	if err != nil {
		return UploadView{}, err
	}
	parts, err := q.Parts(ctx, id)
	return s.uploadView(u, parts), err
}

// Uploads lists the person's unfinished uploads.
func (s *Service) Uploads(ctx context.Context, actor uuid.UUID) ([]UploadView, error) {
	q := s.q()
	us, err := q.UploadsOf(ctx, actor)
	if err != nil {
		return nil, err
	}
	out := []UploadView{}
	for _, u := range us {
		if u.ExpiresAt.Before(s.now()) {
			continue
		}
		parts, err := q.Parts(ctx, u.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, s.uploadView(u, parts))
	}
	return out, nil
}

var (
	errPart     = httpx.E(http.StatusUnprocessableEntity, "wrong_part", "This part is not one of the upload's.")
	errPartSize = httpx.E(http.StatusUnprocessableEntity, "wrong_size", "This part does not have the expected length.")
	errChecksum = httpx.E(http.StatusUnprocessableEntity, "checksum_mismatch", "The contents changed on the way. Send this part again.")
	errMissing  = httpx.E(http.StatusConflict, "parts_missing", "Some parts have not arrived yet.")
)

// Part streams one part of an upload to the store. Sending a part again replaces it.
func (s *Service) Part(ctx context.Context, actor, id uuid.UUID, n int, body io.Reader, size int64, sum []byte) error {
	q := s.q()
	u, err := s.upload(ctx, q, actor, id)
	if err != nil {
		return err
	}
	if n < 1 || n > partsOf(u.Size) {
		return errPart
	}
	if size != partLen(u.Size, n) {
		return errPartSize
	}
	if len(sum) != sha256.Size {
		return httpx.Invalid(map[string]string{"checksum": "invalid"})
	}
	var tag string
	if u.StorageUpload == "" {
		err = s.Store.Put(ctx, u.ObjectKey, body, size, sum)
	} else {
		tag, err = s.Store.Part(ctx, u.ObjectKey, u.StorageUpload, int32(n), body, size, sum)
	}
	if storage.Refused(err) {
		return errChecksum
	}
	if err != nil {
		return err
	}
	if err := q.SavePart(ctx, db.SavePartParams{UploadID: id, N: int32(n), Size: size, Sha256: sum, Etag: tag}); err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23503" {
			return ErrNotFound // cancelled while the part was on its way
		}
		return err
	}
	return q.TouchUpload(ctx, db.TouchUploadParams{ID: id, ExpiresAt: s.now().Add(s.Limits.UploadTTL)})
}

// Complete joins the parts into the file, checks that the store holds exactly what was announced, and adds the file,
// or its new version, where the upload was meant to go. If its name was taken in the meantime, it gets a free one.
func (s *Service) Complete(ctx context.Context, actor, id uuid.UUID) (View, error) {
	q := s.q()
	u, err := s.upload(ctx, q, actor, id)
	if err != nil {
		return View{}, err
	}
	parts, err := q.Parts(ctx, id)
	if err != nil {
		return View{}, err
	}
	if len(parts) != partsOf(u.Size) {
		return View{}, errMissing
	}
	for i, p := range parts {
		if int(p.N) != i+1 || p.Size != partLen(u.Size, i+1) {
			return View{}, errMissing
		}
	}
	sum := parts[0].Sha256
	if u.StorageUpload != "" {
		done := make([]storage.Part, len(parts))
		h := sha256.New()
		for i, p := range parts {
			done[i] = storage.Part{N: p.N, ETag: p.Etag, Sum: p.Sha256}
			h.Write(p.Sha256)
		}
		sum = h.Sum(nil)
		if err := s.Store.Complete(ctx, u.ObjectKey, u.StorageUpload, done, u.Size); err != nil {
			// Completed already, by a request whose answer was lost: the store holds the object.
			if got, serr := s.Store.Size(ctx, u.ObjectKey); serr != nil || got != u.Size {
				return View{}, err
			}
		}
	} else if got, err := s.Store.Size(ctx, u.ObjectKey); err != nil || got != u.Size {
		if err == nil || errors.Is(err, storage.ErrNotFound) {
			return View{}, errMissing
		}
		return View{}, err
	}
	var v View
	err = s.tx(ctx, func(q *db.Queries) error {
		u, err := q.LockUpload(ctx, id)
		if err != nil {
			return notFound(err) // finished at the same moment by another request
		}
		it, err := s.land(ctx, q, actor, u, sum, int32(len(parts)))
		if err != nil {
			return err
		}
		r, err := s.role(ctx, q, actor, it)
		if err != nil {
			return err
		}
		v = s.view(it, r, false)
		v.Locked = s.lockOf(s.arrivingScan())
		if err := q.DeleteUpload(ctx, u.ID); err != nil {
			return err
		}
		return q.UseStorage(ctx, db.UseStorageParams{ID: u.SpaceID, Reserved: u.Size, Used: u.Size})
	})
	if err != nil && !isNameTaken(err) {
		var e *httpx.Error
		if errors.As(err, &e) && e.Status != http.StatusNotFound {
			// The person may no longer add the file there: the upload ends and its storage is given back.
			_ = s.Cancel(context.WithoutCancel(ctx), actor, id)
		}
	}
	return v, taken(err, u.Name, false)
}

// land adds the stored contents as a new file or as a new version, after checking again that the person may.
func (s *Service) land(ctx context.Context, q *db.Queries, actor uuid.UUID, u db.Upload, sum []byte, parts int32) (db.Item, error) {
	var it db.Item
	var err error
	if u.ItemID != nil {
		if it, _, err = s.item(ctx, q, actor, *u.ItemID, Editor); err != nil {
			return it, err
		}
		if it.TrashedAt != nil {
			return it, errInTrash
		}
	} else {
		// Still allowed to add there: access may have changed since the upload began.
		at, err := s.placeFor(ctx, q, actor, u.ParentID, &u.SpaceID)
		if err != nil {
			return it, err
		}
		name, err := freeName(ctx, q, at.space, at.parent, u.Name, false)
		if err != nil {
			return it, err
		}
		if it, err = q.CreateItem(ctx, db.CreateItemParams{ID: newID(), SpaceID: at.space, ParentID: at.parent, Kind: "file", Name: name,
			OwnerID: actor, By: actor, Mime: u.Mime}); err != nil {
			return it, err
		}
	}
	ver, err := q.CreateVersion(ctx, db.CreateVersionParams{ID: newID(), ItemID: it.ID, ObjectKey: u.ObjectKey, Size: u.Size, Sha256: sum,
		Parts: parts, Mime: u.Mime, By: actor, Scan: s.arrivingScan()})
	if err != nil {
		return it, err
	}
	if it, err = q.SetCurrentVersion(ctx, db.SetCurrentVersionParams{ID: it.ID, VersionID: &ver.ID, Size: ver.Size, Mime: ver.Mime, By: actor}); err != nil {
		return it, err
	}
	action := "upload"
	if ver.N > 1 {
		action = "version"
	}
	return it, record(ctx, q, actor, action, it, jsonOf(map[string]any{"version": ver.N, "size": ver.Size}))
}

// Cancel ends an upload: what the store has of it is removed and its storage given back.
func (s *Service) Cancel(ctx context.Context, actor, id uuid.UUID) error {
	return s.tx(ctx, func(q *db.Queries) error {
		u, err := q.LockUpload(ctx, id)
		if err != nil {
			return notFound(err)
		}
		if u.OwnerID != actor {
			return ErrNotFound
		}
		if _, err := q.LockSpace(ctx, u.SpaceID); err != nil {
			return err
		}
		return s.dropUpload(ctx, q, u)
	})
}
