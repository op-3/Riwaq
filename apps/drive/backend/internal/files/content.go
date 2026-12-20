package files

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"riwaq/common/httpx"
	"riwaq/drive/internal/db"
	"riwaq/drive/internal/storage"
)

// Content is a file's contents being read.
type Content struct {
	Item    db.Item
	Version db.Version
	*storage.Object
}

// ErrRange is a range outside the file; Size lets the answer say how long the file is.
type ErrRange struct{ Size int64 }

func (e ErrRange) Error() string { return "range not satisfiable" }

// Open reads a file's current version, or the version asked for, whole or the byte range given ("bytes=a-b").
func (s *Service) Open(ctx context.Context, actor, id uuid.UUID, version *uuid.UUID, byteRange string) (Content, error) {
	q := s.q()
	it, _, err := s.item(ctx, q, actor, id, Viewer)
	if err != nil {
		return Content{}, err
	}
	return s.open(ctx, q, it, version, byteRange)
}

// open reads a file that the caller has authorized.
func (s *Service) open(ctx context.Context, q *db.Queries, it db.Item, version *uuid.UUID, byteRange string) (Content, error) {
	if it.Kind != "file" {
		return Content{}, errNotFile
	}
	if it.TrashedAt != nil {
		return Content{}, errInTrash
	}
	if version == nil {
		version = it.VersionID
	}
	v, err := q.GetVersion(ctx, *version)
	if err != nil || v.ItemID != it.ID {
		return Content{}, ErrNotFound
	}
	if err := s.usable(v.Scan); err != nil {
		return Content{}, err
	}
	obj, err := s.Store.Get(ctx, v.ObjectKey, byteRange)
	if storage.Unsatisfiable(err) {
		return Content{}, ErrRange{Size: v.Size}
	}
	if errors.Is(err, storage.ErrNotFound) {
		// The database refers to contents the store does not have: the reconciliation reports it.
		return Content{}, httpx.E(http.StatusBadGateway, "contents_missing", "The contents of this file can't be found in storage.")
	}
	if err != nil {
		return Content{}, err
	}
	return Content{Item: it, Version: v, Object: obj}, nil
}

const maxArchive = 50000

type entry struct {
	path     string
	folder   bool
	key      string
	size     int64
	modified time.Time
}

// Archive writes the items, folders with everything in them, as one zip file. Every item is authorized before the
// first byte is written; a failure after that ends the response, so that a cut-off archive is never taken for a whole one.
// The returned function writes it.
func (s *Service) Archive(ctx context.Context, actor uuid.UUID, ids []uuid.UUID) (func(io.Writer) error, error) {
	entries, err := s.entries(ctx, actor, ids)
	if err != nil {
		return nil, err
	}
	return func(w io.Writer) error { return writeZip(ctx, s.Store, entries, w) }, nil
}

func (s *Service) entries(ctx context.Context, actor uuid.UUID, ids []uuid.UUID) ([]entry, error) {
	if len(ids) == 0 || len(ids) > 1000 {
		return nil, errTooMany
	}
	q := s.q()
	var out []entry
	top := map[string]bool{}
	for _, id := range ids {
		it, _, err := s.item(ctx, q, actor, id, Viewer)
		if err != nil {
			return nil, err
		}
		if it.TrashedAt != nil {
			return nil, errInTrash
		}
		tree := []db.Item{it}
		if it.Kind == "folder" {
			if tree, err = q.Descendants(ctx, db.DescendantsParams{Root: it.ID, TrashRoot: uuid.Nil}); err != nil {
				return nil, err
			}
		}
		// Two items with the same name chosen from different places are both kept.
		name := safe(it.Name)
		for n := 2; top[strings.ToLower(name)]; n++ {
			name = numbered(safe(it.Name), it.Kind == "folder", n)
		}
		top[strings.ToLower(name)] = true
		byID := make(map[uuid.UUID]db.Item, len(tree))
		for _, t := range tree {
			byID[t.ID] = t
		}
		var pathOf func(t db.Item) string
		pathOf = func(t db.Item) string {
			if t.ID == it.ID {
				return name
			}
			return pathOf(byID[*t.ParentID]) + "/" + safe(t.Name)
		}
		for _, t := range tree {
			if len(out) >= maxArchive {
				return nil, errTooMany
			}
			e := entry{path: pathOf(t), folder: t.Kind == "folder", size: t.Size, modified: t.ModifiedAt}
			if !e.folder {
				v, err := q.GetVersion(ctx, *t.VersionID)
				if err != nil {
					return nil, err
				}
				if s.usable(v.Scan) != nil {
					return nil, errLockedInDir
				}
				e.key, e.size = v.ObjectKey, v.Size
			}
			out = append(out, e)
		}
	}
	return out, nil
}

// safe makes a name usable as one step of a path in an archive on any system: no separators, nothing a file
// system would read as a drive or a device, no step that leads up.
func safe(name string) string {
	name = strings.Map(func(r rune) rune {
		switch {
		case r < 0x20, r == 0x7f, strings.ContainsRune(`/\:*?"<>|`, r):
			return '_'
		}
		return r
	}, name)
	name = strings.TrimRight(name, ". ")
	if name == "" || name == "." || name == ".." {
		return "_"
	}
	return name
}

func writeZip(ctx context.Context, store *storage.Store, entries []entry, w io.Writer) error {
	z := zip.NewWriter(w)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.path, Method: zip.Store, Modified: e.modified}
		h.Flags |= 0x800 // names are UTF-8
		if e.folder {
			h.Name += "/"
			if _, err := z.CreateHeader(h); err != nil {
				return err
			}
			continue
		}
		f, err := z.CreateHeader(h)
		if err != nil {
			return err
		}
		obj, err := store.Get(ctx, e.key, "")
		if err != nil {
			return err
		}
		n, err := io.Copy(f, obj.Body)
		obj.Body.Close()
		if err != nil {
			return err
		}
		if n != e.size {
			return errors.New("files: the store returned a different length")
		}
	}
	return z.Close()
}

// Copy makes a copy of an item, with everything in it, in a folder (or at the top of the person's My Drive when to
// is nil). Duplicating is copying into the same folder; the copy gets a free name.
func (s *Service) Copy(ctx context.Context, actor, id uuid.UUID, to, space *uuid.UUID) (View, error) {
	q := s.q()
	it, _, err := s.item(ctx, q, actor, id, Viewer)
	if err != nil {
		return View{}, err
	}
	if it.TrashedAt != nil {
		return View{}, errInTrash
	}
	at, err := s.placeFor(ctx, q, actor, to, space)
	if err != nil {
		return View{}, err
	}
	tree := []db.Item{it}
	if it.Kind == "folder" {
		if at.parent != nil {
			inside, err := q.IsInside(ctx, db.IsInsideParams{Item: it.ID, Place: *at.parent})
			if err != nil {
				return View{}, err
			}
			if inside {
				return View{}, errIntoItself
			}
		}
		if tree, err = q.Descendants(ctx, db.DescendantsParams{Root: it.ID, TrashRoot: uuid.Nil}); err != nil {
			return View{}, err
		}
	}
	if len(tree) > 10000 {
		return View{}, errTooMany
	}
	versions := map[uuid.UUID]db.Version{}
	var total int64
	for _, t := range tree {
		if t.Kind == "file" {
			v, err := q.GetVersion(ctx, *t.VersionID)
			if err != nil {
				return View{}, err
			}
			versions[t.ID] = v
			total += v.Size
		}
	}
	if err := s.tx(ctx, func(q *db.Queries) error { return s.reserve(ctx, q, at.space, total) }); err != nil {
		return View{}, err
	}
	keys := map[uuid.UUID]string{}
	undo := func() {
		ctx := context.WithoutCancel(ctx)
		_ = s.tx(ctx, func(q *db.Queries) error {
			for _, k := range keys {
				if err := release(ctx, q, k, ""); err != nil {
					return err
				}
			}
			return q.Release(ctx, db.ReleaseParams{ID: at.space, Bytes: total})
		})
	}
	for id, v := range versions {
		k := storage.NewKey()
		keys[id] = k
		if err := s.Store.Copy(ctx, v.ObjectKey, k, v.Size); err != nil {
			undo()
			return View{}, err
		}
	}
	children := map[uuid.UUID][]db.Item{}
	for _, t := range tree {
		if t.ID != it.ID {
			children[*t.ParentID] = append(children[*t.ParentID], t)
		}
	}
	var out View
	err = s.tx(ctx, func(q *db.Queries) error {
		name, err := freeName(ctx, q, at.space, at.parent, it.Name, it.Kind == "folder")
		if err != nil {
			return err
		}
		var build func(t db.Item, parent *uuid.UUID, name string) (db.Item, error)
		build = func(t db.Item, parent *uuid.UUID, name string) (db.Item, error) {
			c, err := q.CreateItem(ctx, db.CreateItemParams{ID: newID(), SpaceID: at.space, ParentID: parent, Kind: t.Kind, Name: name,
				OwnerID: actor, Mime: t.Mime, By: actor})
			if err != nil {
				return c, err
			}
			if v, ok := versions[t.ID]; ok {
				nv, err := q.CreateVersion(ctx, db.CreateVersionParams{ID: newID(), ItemID: c.ID, ObjectKey: keys[t.ID], Size: v.Size,
					Sha256: v.Sha256, Parts: v.Parts, Mime: v.Mime, By: actor, Scan: v.Scan, ScanResult: v.ScanResult, ScannedAt: v.ScannedAt})
				if err != nil {
					return c, err
				}
				if c, err = q.SetCurrentVersion(ctx, db.SetCurrentVersionParams{ID: c.ID, VersionID: &nv.ID, Size: nv.Size, Mime: nv.Mime, By: actor}); err != nil {
					return c, err
				}
			}
			for _, child := range children[t.ID] {
				if _, err := build(child, &c.ID, child.Name); err != nil {
					return c, err
				}
			}
			return c, nil
		}
		c, err := build(it, at.parent, name)
		if err != nil {
			return err
		}
		if err := q.UseStorage(ctx, db.UseStorageParams{ID: at.space, Reserved: total, Used: total}); err != nil {
			return err
		}
		r, err := s.role(ctx, q, actor, c)
		if err != nil {
			return err
		}
		out = s.view(c, r, false)
		if v, ok := versions[it.ID]; ok && c.Kind == "file" {
			out.Locked = s.lockOf(v.Scan)
		}
		return record(ctx, q, actor, "copy", c, jsonOf(map[string]any{"from": it.ID, "items": len(tree)}))
	})
	if err != nil {
		undo()
		return View{}, taken(err, it.Name, it.Kind == "folder")
	}
	return out, nil
}
