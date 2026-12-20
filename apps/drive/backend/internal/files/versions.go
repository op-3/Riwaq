package files

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"riwaq/common/httpx"
	"riwaq/drive/internal/db"
	"riwaq/drive/internal/storage"
)

// Restoring and removing versions, and keeping versions only as long as the retention says.

var (
	errCurrent = httpx.E(http.StatusConflict, "current_version", "This is the current version.")
)

// version finds a version of a file the person may work on with the role needed.
func (s *Service) version(ctx context.Context, q *db.Queries, actor, id, versionID uuid.UUID, need Role) (db.Item, db.Version, error) {
	it, _, err := s.item(ctx, q, actor, id, need)
	if err != nil {
		return it, db.Version{}, err
	}
	if it.Kind != "file" {
		return it, db.Version{}, errNotFile
	}
	if it.TrashedAt != nil {
		return it, db.Version{}, errInTrash
	}
	v, err := q.GetVersion(ctx, versionID)
	if err != nil || v.ItemID != it.ID {
		return it, v, ErrNotFound
	}
	if it.VersionID != nil && *it.VersionID == v.ID {
		return it, v, errCurrent
	}
	return it, v, nil
}

// RestoreVersion makes a copy of an earlier version the file's newest and current one. The earlier versions stay.
// It is a change of the file, so it needs an editor, and the copy counts against the quota like any upload.
func (s *Service) RestoreVersion(ctx context.Context, actor, id, versionID uuid.UUID) ([]VersionView, error) {
	it, v, err := s.version(ctx, s.q(), actor, id, versionID, Editor)
	if err != nil {
		return nil, err
	}
	if err := s.tx(ctx, func(q *db.Queries) error { return s.reserve(ctx, q, it.SpaceID, v.Size) }); err != nil {
		return nil, err
	}
	key := storage.NewKey()
	undo := func(copied bool) {
		ctx := context.WithoutCancel(ctx)
		_ = s.tx(ctx, func(q *db.Queries) error {
			if copied {
				if err := release(ctx, q, key, ""); err != nil {
					return err
				}
			}
			return q.Release(ctx, db.ReleaseParams{ID: it.SpaceID, Bytes: v.Size})
		})
	}
	if err := s.Store.Copy(ctx, v.ObjectKey, key, v.Size); err != nil {
		undo(false)
		return nil, err
	}
	err = s.tx(ctx, func(q *db.Queries) error {
		// Checked again under the lock: the file may have moved, been trashed or lost the person meanwhile.
		if _, err := q.LockItem(ctx, it.ID); err != nil {
			return notFound(err)
		}
		it, v, err := s.version(ctx, q, actor, id, versionID, Editor)
		if err != nil {
			return err
		}
		nv, err := q.CreateVersion(ctx, db.CreateVersionParams{ID: newID(), ItemID: it.ID, ObjectKey: key, Size: v.Size, Sha256: v.Sha256,
			Parts: v.Parts, Mime: v.Mime, By: actor, Scan: v.Scan, ScanResult: v.ScanResult, ScannedAt: v.ScannedAt})
		if err != nil {
			return err
		}
		if it, err = q.SetCurrentVersion(ctx, db.SetCurrentVersionParams{ID: it.ID, VersionID: &nv.ID, Size: nv.Size, Mime: nv.Mime, By: actor}); err != nil {
			return err
		}
		if err := q.UseStorage(ctx, db.UseStorageParams{ID: it.SpaceID, Reserved: v.Size, Used: v.Size}); err != nil {
			return err
		}
		return record(ctx, q, actor, "version_restored", it, jsonOf(map[string]any{"version": nv.N, "from": v.N}))
	})
	if err != nil {
		undo(true)
		return nil, err
	}
	return s.Versions(ctx, actor, id)
}

// RemoveVersion deletes an earlier version for good. History is removed, so it needs a manager of the file.
func (s *Service) RemoveVersion(ctx context.Context, actor, id, versionID uuid.UUID) ([]VersionView, error) {
	err := s.tx(ctx, func(q *db.Queries) error {
		locked, err := q.LockItem(ctx, id)
		if err != nil {
			return notFound(err)
		}
		if _, err := q.LockSpace(ctx, locked.SpaceID); err != nil {
			return err
		}
		it, v, err := s.version(ctx, q, actor, id, versionID, Manager)
		if err != nil {
			return err
		}
		if err := s.dropVersion(ctx, q, it, v.ID); err != nil {
			return err
		}
		return record(ctx, q, actor, "version_removed", it, jsonOf(map[string]any{"version": v.N, "size": v.Size}))
	})
	if err != nil {
		return nil, err
	}
	return s.Versions(ctx, actor, id)
}

// dropVersion deletes a version that is not current, queues its contents for removal and gives its storage back.
// The item and its space are locked by the caller.
func (s *Service) dropVersion(ctx context.Context, q *db.Queries, it db.Item, versionID uuid.UUID) error {
	v, err := q.DeleteVersion(ctx, db.DeleteVersionParams{ID: versionID, ItemID: it.ID})
	if err != nil {
		return notFound(err)
	}
	if err := release(ctx, q, v.ObjectKey, ""); err != nil {
		return err
	}
	return q.FreeStorage(ctx, db.FreeStorageParams{ID: it.SpaceID, Bytes: v.Size})
}

// pruneVersions removes earlier versions past the retention: older than VersionsFor, or beyond the newest
// VersionsKept of a file. The current version always stays.
func (s *Service) pruneVersions(ctx context.Context) error {
	rules := s.Rules()
	if rules.VersionsFor <= 0 || rules.VersionsKept <= 0 {
		return nil
	}
	q := s.q()
	old, err := q.OldVersions(ctx, db.OldVersionsParams{Before: s.now().Add(-rules.VersionsFor), Keep: int32(rules.VersionsKept), N: 200})
	if err != nil {
		return err
	}
	for _, o := range old {
		if err := s.tx(ctx, func(q *db.Queries) error {
			it, err := q.LockItem(ctx, o.ItemID)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil // deleted meanwhile
			} else if err != nil {
				return err
			}
			if it.VersionID != nil && *it.VersionID == o.ID {
				return nil // restored meanwhile
			}
			if _, err := q.LockSpace(ctx, it.SpaceID); err != nil {
				return err
			}
			v, err := q.GetVersion(ctx, o.ID)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			} else if err != nil {
				return err
			}
			if err := s.dropVersion(ctx, q, it, v.ID); err != nil {
				return err
			}
			return record(ctx, q, System, "version_expired", it, jsonOf(map[string]any{"version": v.N, "size": v.Size}))
		}); err != nil {
			return err
		}
	}
	return nil
}
