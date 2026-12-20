package files

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"riwaq/drive/internal/db"
)

// Upkeep does the background work until ctx ends: every minute it sweeps, and every six hours it reconciles the
// database with the store and notes how much is stored.
func (s *Service) Upkeep(ctx context.Context) {
	sweep, reconcile := time.NewTicker(time.Minute), time.NewTimer(10*time.Minute)
	defer sweep.Stop()
	defer reconcile.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-sweep.C:
			if err := s.Sweep(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "drive: sweep", "error", err)
			}
		case <-reconcile.C:
			if r, err := s.Reconcile(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "drive: reconciliation", "error", err)
			} else if err == nil {
				slog.InfoContext(ctx, "drive: reconciliation", "orphans_removed", r.Orphans, "missing", len(r.Missing), "counts_corrected", r.Corrected)
			}
			// The day's totals, for the growth Admin shows; the last reading of a day stays.
			if err := s.RecordUsage(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "drive: usage", "error", err)
			}
			reconcile.Reset(6 * time.Hour)
		}
	}
}

// System is who did what Drive does by itself, such as emptying the trash after its retention.
var System = uuid.Nil

// Sweep ends expired uploads, deletes what stayed in the trash past its retention, removes let-go contents from
// the store and throws away uploads in parts that nothing in the database owns.
func (s *Service) Sweep(ctx context.Context) error {
	q, now := s.q(), s.now()
	ups, err := q.ExpiredUploads(ctx, db.ExpiredUploadsParams{ExpiresAt: now, Limit: 100})
	if err != nil {
		return err
	}
	for _, u := range ups {
		if err := s.tx(ctx, func(q *db.Queries) error {
			u, err := q.LockUpload(ctx, u.ID)
			if err != nil {
				return nil // finished or cancelled meanwhile
			}
			if !u.ExpiresAt.Before(now) {
				return nil // a part arrived meanwhile
			}
			if _, err := q.LockSpace(ctx, u.SpaceID); err != nil {
				return err
			}
			return s.dropUpload(ctx, q, u)
		}); err != nil {
			return err
		}
	}
	before := now.Add(-s.Rules().TrashFor)
	old, err := q.ExpiredTrash(ctx, db.ExpiredTrashParams{Before: &before, N: 100})
	if err != nil {
		return err
	}
	for _, it := range old {
		if err := s.tx(ctx, func(q *db.Queries) error {
			it, err := q.LockItem(ctx, it.ID)
			if err != nil || it.TrashedAt == nil || !it.TrashedAt.Before(before) || it.TrashRoot == nil || *it.TrashRoot != it.ID {
				return nil // restored or deleted meanwhile
			}
			if err := s.deleteTrashed(ctx, q, it); err != nil {
				return err
			}
			return record(ctx, q, System, "expire", it, "")
		}); err != nil {
			return err
		}
	}
	if err := s.pruneVersions(ctx); err != nil {
		return err
	}
	queued, err := q.QueuedObjects(ctx, 500)
	if err != nil {
		return err
	}
	for _, o := range queued {
		if o.StorageUpload != "" {
			if err := s.Store.Abort(ctx, o.ObjectKey, o.StorageUpload); err != nil {
				return err
			}
		}
		if err := s.Store.Delete(ctx, o.ObjectKey); err != nil {
			return err
		}
		if err := q.ObjectRemoved(ctx, o.ObjectKey); err != nil {
			return err
		}
	}
	// An upload in parts is started in the store before its row is written; one whose row never came is thrown away
	// once no upload could still be using it.
	pending, err := s.Store.Unfinished(ctx, now.Add(-s.Limits.UploadTTL-time.Hour))
	if err != nil || len(pending) == 0 {
		return err
	}
	ids := make([]string, len(pending))
	for i, p := range pending {
		ids[i] = p.Upload
	}
	known, err := q.KnownUploads(ctx, ids)
	if err != nil {
		return err
	}
	owned := make(map[string]bool, len(known))
	for _, k := range known {
		owned[k] = true
	}
	for _, p := range pending {
		if !owned[p.Upload] {
			if err := s.Store.Abort(ctx, p.Key, p.Upload); err != nil {
				return err
			}
		}
	}
	return nil
}

// Reconciliation is what a reconciliation found and did.
type Reconciliation struct {
	Orphans   int      // contents in the store that nothing referred to, removed
	Missing   []string // keys of versions whose contents the store does not have
	Corrected int      // spaces whose storage counts had drifted and were set right
}

// orphanAge is how old contents nothing refers to must be before they are removed: a copy writes contents before
// the transaction that refers to them, so younger ones may still be on their way.
const orphanAge = 24 * time.Hour

// Reconcile compares the database with the store: it removes contents nothing refers to, reports versions whose
// contents are missing, and recounts each space's storage from its versions and uploads.
func (s *Service) Reconcile(ctx context.Context) (Reconciliation, error) {
	var out Reconciliation
	q, cut := s.q(), s.now().Add(-orphanAge)
	// The store lists keys in byte order, and versions are read in the same order, so the two are compared as they go.
	var known []string
	after := ""
	nextVersion := func() (string, bool, error) {
		if len(known) == 0 {
			page, err := q.VersionsByKey(ctx, db.VersionsByKeyParams{After: after, N: 1000})
			if err != nil || len(page) == 0 {
				return "", false, err
			}
			known, after = page, page[len(page)-1]
		}
		return known[0], true, nil
	}
	var batch []string
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		unknown, err := q.UnknownKeys(ctx, batch)
		if err != nil {
			return err
		}
		for _, k := range unknown {
			if err := s.Store.Delete(ctx, k); err != nil {
				return err
			}
			out.Orphans++
		}
		batch = batch[:0]
		return nil
	}
	err := s.Store.Keys(ctx, func(key string, _ int64, changed time.Time) error {
		for {
			v, ok, err := nextVersion()
			if err != nil {
				return err
			}
			if !ok || v >= key {
				if ok && v == key {
					known = known[1:]
					return nil
				}
				break
			}
			out.Missing = append(out.Missing, v)
			known = known[1:]
		}
		if changed.Before(cut) {
			batch = append(batch, key)
			if len(batch) == 1000 {
				return flush()
			}
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	if err := flush(); err != nil {
		return out, err
	}
	for {
		v, ok, err := nextVersion()
		if err != nil {
			return out, err
		}
		if !ok {
			break
		}
		out.Missing = append(out.Missing, v)
		known = known[1:]
	}
	for _, k := range out.Missing {
		slog.ErrorContext(ctx, "drive: the store does not have the contents of a version", "key", k)
	}
	return out, s.recount(ctx, &out)
}

// recount sets each space's counts to what its versions and uploads add up to.
func (s *Service) recount(ctx context.Context, out *Reconciliation) error {
	q := s.q()
	spaces, err := q.AllSpaces(ctx)
	if err != nil {
		return err
	}
	for _, sp := range spaces {
		if err := s.tx(ctx, func(q *db.Queries) error {
			sp, err := q.LockSpace(ctx, sp.ID)
			if err != nil {
				return err
			}
			used, err := q.SpaceUsed(ctx, sp.ID)
			if err != nil {
				return err
			}
			reserved, err := q.SpaceReserved(ctx, sp.ID)
			if err != nil {
				return err
			}
			if used == sp.UsedBytes && reserved == sp.ReservedBytes {
				return nil
			}
			slog.WarnContext(ctx, "drive: storage counts corrected", "space", sp.ID, "used", sp.UsedBytes, "counted", used,
				"reserved", sp.ReservedBytes, "uploads", reserved)
			out.Corrected++
			if err := q.SetUsed(ctx, db.SetUsedParams{ID: sp.ID, Bytes: used}); err != nil {
				return err
			}
			return q.SetReserved(ctx, db.SetReservedParams{ID: sp.ID, Bytes: reserved})
		}); err != nil {
			return err
		}
	}
	return nil
}
