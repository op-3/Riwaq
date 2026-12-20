package files

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"riwaq/common/httpx"
	"riwaq/drive/internal/db"
)

// Conflict says what to do when a name is already used where an item goes: "fail" (the default) tells the client
// and suggests a free name, "rename" takes the free name at once.
func resolveName(ctx context.Context, q *db.Queries, at place, name string, folder bool, except *uuid.UUID, conflict string) (string, error) {
	taken, err := q.NameTaken(ctx, db.NameTakenParams{SpaceID: at.space, ParentID: at.parent, Name: name, ExceptID: except})
	if err != nil || !taken {
		return name, err
	}
	free, err := freeName(ctx, q, at.space, at.parent, name, folder)
	if err != nil {
		return "", err
	}
	if conflict == "rename" {
		return free, nil
	}
	return "", nameTaken(free)
}

// CreateFolder makes a folder in a folder, or at the top of the person's My Drive when parent is nil.
func (s *Service) CreateFolder(ctx context.Context, actor uuid.UUID, parent, space *uuid.UUID, name, conflict string) (View, error) {
	name, err := cleanName(name)
	if err != nil {
		return View{}, err
	}
	var v View
	err = s.tx(ctx, func(q *db.Queries) error {
		at, err := s.placeFor(ctx, q, actor, parent, space)
		if err != nil {
			return err
		}
		if name, err = resolveName(ctx, q, at, name, true, nil, conflict); err != nil {
			return err
		}
		// The person who makes an item owns it. In a Shared Drive the drive holds it; the owner is who made it.
		it, err := q.CreateItem(ctx, db.CreateItemParams{ID: newID(), SpaceID: at.space, ParentID: at.parent, Kind: "folder", Name: name,
			OwnerID: actor, By: actor})
		if err != nil {
			return err
		}
		r, err := s.role(ctx, q, actor, it)
		if err != nil {
			return err
		}
		v = s.view(it, r, false)
		return record(ctx, q, actor, "create", it, "")
	})
	return v, taken(err, name, true)
}

// taken turns a name that someone else took at the same moment into the usual answer, with a name to try.
func taken(err error, name string, folder bool) error {
	if !isNameTaken(err) {
		return err
	}
	return nameTaken(numbered(name, folder, 2))
}

// Rename gives an item a new name.
func (s *Service) Rename(ctx context.Context, actor, id uuid.UUID, name string) (View, error) {
	name, err := cleanName(name)
	if err != nil {
		return View{}, err
	}
	var v View
	err = s.tx(ctx, func(q *db.Queries) error {
		it, r, err := s.item(ctx, q, actor, id, Editor)
		if err != nil {
			return err
		}
		if it.TrashedAt != nil {
			return errInTrash
		}
		if it.Name == name {
			v = s.view(it, r, false)
			return nil
		}
		if _, err := resolveName(ctx, q, place{it.SpaceID, it.ParentID}, name, it.Kind == "folder", &it.ID, "fail"); err != nil {
			return err
		}
		old := it.Name
		if it, err = q.Rename(ctx, db.RenameParams{ID: id, Name: name, By: actor}); err != nil {
			return err
		}
		v = s.view(it, r, false)
		return record(ctx, q, actor, "rename", it, jsonOf(map[string]string{"from": old}))
	})
	return v, taken(err, name, v.Kind == "folder")
}

// Move puts an item in another folder of the same drive, or at the top of the person's My Drive when to is nil.
func (s *Service) Move(ctx context.Context, actor, id uuid.UUID, to *uuid.UUID, conflict string) (View, error) {
	var v View
	var moving db.Item
	err := s.tx(ctx, func(q *db.Queries) error {
		it, r, err := s.item(ctx, q, actor, id, Editor)
		if err != nil {
			return err
		}
		moving = it
		if it.TrashedAt != nil {
			return errInTrash
		}
		// No folder: the top of the drive the item is in.
		at, err := s.placeFor(ctx, q, actor, to, &it.SpaceID)
		if err != nil {
			return err
		}
		if at.space != it.SpaceID {
			return errOtherSpace
		}
		if it.Kind == "folder" {
			// One folder move at a time in a drive: two moves that each look fine alone could otherwise together make
			// a folder its own ancestor.
			if _, err := q.LockSpace(ctx, it.SpaceID); err != nil {
				return err
			}
			if at.parent != nil {
				inside, err := q.IsInside(ctx, db.IsInsideParams{Item: it.ID, Place: *at.parent})
				if err != nil {
					return err
				}
				if inside {
					return errIntoItself
				}
			}
		}
		if same(it.ParentID, at.parent) {
			v = s.view(it, r, false)
			return nil
		}
		name, err := resolveName(ctx, q, at, it.Name, it.Kind == "folder", &it.ID, conflict)
		if err != nil {
			return err
		}
		from := it.ParentID
		if it, err = q.Move(ctx, db.MoveParams{ID: id, ParentID: at.parent, By: actor}); err != nil {
			return err
		}
		if name != it.Name {
			if it, err = q.Rename(ctx, db.RenameParams{ID: id, Name: name, By: actor}); err != nil {
				return err
			}
		}
		v = s.view(it, r, false)
		return record(ctx, q, actor, "move", it, jsonOf(map[string]any{"from": from, "to": at.parent}))
	})
	return v, taken(err, moving.Name, moving.Kind == "folder")
}

func same(a, b *uuid.UUID) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// Trash moves an item, and everything in it, to the trash.
func (s *Service) Trash(ctx context.Context, actor, id uuid.UUID) error {
	return s.tx(ctx, func(q *db.Queries) error {
		it, _, err := s.item(ctx, q, actor, id, Editor)
		if err != nil {
			return err
		}
		if it.TrashedAt != nil {
			return nil // already there
		}
		ids := []uuid.UUID{it.ID}
		if it.Kind == "folder" {
			inside, err := q.Descendants(ctx, db.DescendantsParams{Root: it.ID, TrashRoot: uuid.Nil})
			if err != nil {
				return err
			}
			ids = ids[:0]
			for _, d := range inside {
				ids = append(ids, d.ID)
			}
		}
		at := s.now()
		if err := q.TrashItems(ctx, db.TrashItemsParams{Ids: ids, At: &at, By: &actor, Root: &it.ID}); err != nil {
			return err
		}
		return record(ctx, q, actor, "trash", it, "")
	})
}

// Restored says where an item went back to: its own place, or the top of its drive when that is gone or in the
// trash, and under which name.
type Restored struct {
	View
	Moved   bool `json:"moved"`
	Renamed bool `json:"renamed"`
}

// Restore takes an item, with what was in it, out of the trash.
func (s *Service) Restore(ctx context.Context, actor, id uuid.UUID) (Restored, error) {
	var out Restored
	err := s.tx(ctx, func(q *db.Queries) error {
		it, r, err := s.item(ctx, q, actor, id, Editor)
		if err != nil {
			return err
		}
		if it.TrashedAt == nil || it.TrashRoot == nil || *it.TrashRoot != it.ID {
			return errNotInTrash
		}
		at := place{space: it.SpaceID, parent: it.ParentID}
		if it.ParentID != nil {
			p, err := q.GetItem(ctx, *it.ParentID)
			if err != nil {
				return err
			}
			if p.TrashedAt != nil {
				at.parent, out.Moved = nil, true
			}
		}
		name, err := freeName(ctx, q, at.space, at.parent, it.Name, it.Kind == "folder")
		if err != nil {
			return err
		}
		out.Renamed = name != it.Name
		// The new place and name first: the item counts in its place again only once it leaves the trash.
		if _, err = q.RestoreTo(ctx, db.RestoreToParams{ID: id, ParentID: at.parent, Name: name}); err != nil {
			return err
		}
		if err := q.RestoreItems(ctx, &it.ID); err != nil {
			return err
		}
		if it, err = q.GetItem(ctx, id); err != nil {
			return err
		}
		out.View = s.view(it, r, false)
		return record(ctx, q, actor, "restore", it, jsonOf(map[string]bool{"moved": out.Moved, "renamed": out.Renamed}))
	})
	return out, err
}

// Delete removes an item in the trash, and everything that went there with it, for good. Their contents are
// removed from the store after the transaction, by the cleanup.
func (s *Service) Delete(ctx context.Context, actor, id uuid.UUID) error {
	return s.tx(ctx, func(q *db.Queries) error {
		it, _, err := s.item(ctx, q, actor, id, Manager)
		if err != nil {
			return err
		}
		if it.TrashedAt == nil || it.TrashRoot == nil || *it.TrashRoot != it.ID {
			return errNotInTrash
		}
		if err := s.deleteTrashed(ctx, q, it); err != nil {
			return err
		}
		return record(ctx, q, actor, "delete", it, "")
	})
}

func (s *Service) deleteTrashed(ctx context.Context, q *db.Queries, root db.Item) error {
	with, err := q.TrashedWith(ctx, &root.ID)
	if err != nil {
		return err
	}
	ids := make([]uuid.UUID, len(with))
	for i, w := range with {
		ids[i] = w.ID
	}
	versions, err := q.ObjectsOf(ctx, ids)
	if err != nil {
		return err
	}
	var freed int64
	for _, v := range versions {
		freed += v.Size
		if err := release(ctx, q, v.ObjectKey, ""); err != nil {
			return err
		}
	}
	if _, err := q.LockSpace(ctx, root.SpaceID); err != nil {
		return err
	}
	if err := q.FreeStorage(ctx, db.FreeStorageParams{ID: root.SpaceID, Bytes: freed}); err != nil {
		return err
	}
	ups, err := q.UploadsInto(ctx, ids)
	if err != nil {
		return err
	}
	for _, u := range ups {
		if err := s.dropUpload(ctx, q, u); err != nil {
			return err
		}
	}
	if err := q.ReparentOrphans(ctx, ids); err != nil {
		return err
	}
	if err := q.UnlinkItems(ctx, ids); err != nil {
		return err
	}
	return q.DeleteItems(ctx, ids)
}

// dropUpload ends an upload that will not finish: its reservation is given back and its contents let go of.
func (s *Service) dropUpload(ctx context.Context, q *db.Queries, u db.Upload) error {
	if err := q.DeleteUpload(ctx, u.ID); err != nil {
		return err
	}
	if err := q.Release(ctx, db.ReleaseParams{ID: u.SpaceID, Bytes: u.Size}); err != nil {
		return err
	}
	return release(ctx, q, u.ObjectKey, u.StorageUpload)
}

// Result is the outcome for one item of an operation on several. One failure does not stop the others.
type Result struct {
	ID    uuid.UUID `json:"id"`
	OK    bool      `json:"ok"`
	Code  string    `json:"code,omitempty"`
	Error error     `json:"-"`
}

// Each runs an operation on every item and reports each outcome. Failures that are not the person's to fix are
// returned as the error after all items were tried.
func Each(ids []uuid.UUID, do func(uuid.UUID) error) ([]Result, error) {
	if len(ids) > 1000 {
		return nil, errTooMany
	}
	out := make([]Result, len(ids))
	var fault error
	for i, id := range ids {
		out[i] = Result{ID: id, OK: true}
		if err := do(id); err != nil {
			var e *httpx.Error
			if !errors.As(err, &e) {
				fault = err
				out[i] = Result{ID: id, Code: "internal", Error: err}
				continue
			}
			out[i] = Result{ID: id, Code: e.Code, Error: err}
		}
	}
	return out, fault
}

// TrashPage is one page of the trash, newest first.
type TrashPage struct {
	Items []View `json:"items"`
	Next  string `json:"next"`
}

// trashOf is the drive whose trash is asked for: the person's My Drive, or a Shared Drive they manage.
func (s *Service) trashOf(ctx context.Context, q *db.Queries, actor uuid.UUID, space *uuid.UUID) (uuid.UUID, error) {
	if space == nil || *space == actor {
		return actor, nil
	}
	_, _, err := s.sharedDrive(ctx, q, actor, *space, Manager)
	return *space, err
}

// TrashList shows what is in the trash of the person's My Drive, or of a Shared Drive they manage.
func (s *Service) TrashList(ctx context.Context, actor uuid.UUID, space *uuid.UUID, after string, size int) (TrashPage, error) {
	q := s.q()
	sp, err := s.trashOf(ctx, q, actor, space)
	if err != nil {
		return TrashPage{}, err
	}
	n := pageSize(size)
	p := db.TrashParams{SpaceID: sp, N: int32(n + 1)}
	if at, id, ok := fromTrashCursor(after); ok {
		p.Before, p.BeforeID = &at, id
	}
	items, err := q.Trash(ctx, p)
	if err != nil {
		return TrashPage{}, err
	}
	out := TrashPage{}
	if len(items) > n {
		items = items[:n]
		last := items[n-1]
		out.Next = base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(last.TrashedAt.UnixMicro(), 10) + "|" + last.ID.String()))
	}
	out.Items, err = s.views(ctx, q, actor, items)
	return out, err
}

func fromTrashCursor(c string) (time.Time, uuid.UUID, bool) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, uuid.Nil, false
	}
	at, id, ok := strings.Cut(string(b), "|")
	us, err1 := strconv.ParseInt(at, 10, 64)
	u, err2 := uuid.Parse(id)
	if !ok || err1 != nil || err2 != nil {
		return time.Time{}, uuid.Nil, false
	}
	return time.UnixMicro(us), u, true
}

// EmptyTrash deletes for good everything in the trash of the person's My Drive, or of a Shared Drive they manage.
func (s *Service) EmptyTrash(ctx context.Context, actor uuid.UUID, space *uuid.UUID) (int, error) {
	sp, err := s.trashOf(ctx, s.q(), actor, space)
	if err != nil {
		return 0, err
	}
	n := 0
	for {
		items, err := s.q().Trash(ctx, db.TrashParams{SpaceID: sp, N: 100})
		if err != nil || len(items) == 0 {
			return n, err
		}
		for _, it := range items {
			if err := s.Delete(ctx, actor, it.ID); err != nil {
				return n, err
			}
			n++
		}
	}
}

// Favorite marks an item, or unmarks it.
func (s *Service) Favorite(ctx context.Context, actor, id uuid.UUID, on bool) error {
	q := s.q()
	if _, _, err := s.item(ctx, q, actor, id, Viewer); err != nil {
		return err
	}
	if on {
		return q.SetFavorite(ctx, db.SetFavoriteParams{UserID: actor, ItemID: id})
	}
	return q.UnsetFavorite(ctx, db.UnsetFavoriteParams{UserID: actor, ItemID: id})
}

// Favorites lists what the person marked and may still see.
func (s *Service) Favorites(ctx context.Context, actor uuid.UUID) ([]View, error) {
	q := s.q()
	items, err := q.Favorites(ctx, db.FavoritesParams{UserID: actor, N: maxPage})
	if err != nil {
		return nil, err
	}
	return s.views(ctx, q, actor, items)
}

// mySpaces are the person's My Drive and the Shared Drives they are a member of.
func (s *Service) mySpaces(ctx context.Context, q *db.Queries, actor uuid.UUID) ([]uuid.UUID, error) {
	drives, err := q.SharedDrivesOf(ctx, db.SharedDrivesOfParams{PersonID: actor, GroupIds: s.groups(actor)})
	if err != nil {
		return nil, err
	}
	out := []uuid.UUID{actor}
	for _, d := range drives {
		out = append(out, d.ID)
	}
	return out, nil
}

// Recent lists the files changed most recently in the person's My Drive and their Shared Drives.
func (s *Service) Recent(ctx context.Context, actor uuid.UUID) ([]View, error) {
	q := s.q()
	spaces, err := s.mySpaces(ctx, q, actor)
	if err != nil {
		return nil, err
	}
	items, err := q.RecentIn(ctx, db.RecentInParams{SpaceIds: spaces, N: 50})
	if err != nil {
		return nil, err
	}
	return s.views(ctx, q, actor, items)
}

// Types are the kinds of file a search can be narrowed to, by the start of their media type.
var Types = map[string][]string{
	"image":        {"image/"},
	"video":        {"video/"},
	"audio":        {"audio/"},
	"pdf":          {"application/pdf"},
	"text":         {"text/"},
	"document":     {"application/msword", "application/vnd.openxmlformats-officedocument.wordprocessingml", "application/vnd.oasis.opendocument.text", "application/rtf"},
	"spreadsheet":  {"application/vnd.ms-excel", "application/vnd.openxmlformats-officedocument.spreadsheetml", "application/vnd.oasis.opendocument.spreadsheet", "text/csv"},
	"presentation": {"application/vnd.ms-powerpoint", "application/vnd.openxmlformats-officedocument.presentationml", "application/vnd.oasis.opendocument.presentation"},
	"archive":      {"application/zip", "application/x-7z-compressed", "application/x-tar", "application/gzip", "application/vnd.rar"},
}

// SearchParams narrow a search. An empty Q with a filter lists everything the filter matches.
type SearchParams struct {
	Q              string
	Types          []string // folder, or any of Types; none: everything
	ModifiedAfter  *time.Time
	ModifiedBefore *time.Time
	CreatedAfter   *time.Time
	CreatedBefore  *time.Time
	Owner          *uuid.UUID
	Place          *uuid.UUID // a folder: what is anywhere inside it
	Drive          *uuid.UUID // a drive: the person's own (their ID) or a Shared Drive they belong to
	Sharing        string     // with_me, by_me, not_shared; none: any
	Trash          bool       // also what is in the trash the person may open: their own, and drives they manage
	Cursor         string
	Size           int
}

// Search finds items by name among what the person may see.
func (s *Service) Search(ctx context.Context, actor uuid.UUID, p SearchParams) (Page, error) {
	if len([]rune(p.Q)) > 200 {
		return Page{}, httpx.Invalid(map[string]string{"q": "too_long"})
	}
	if len(p.Types) > len(Types)+1 {
		return Page{}, httpx.Invalid(map[string]string{"type": "invalid"})
	}
	folders, prefixes := false, []string{}
	for _, t := range p.Types {
		if t == "folder" {
			folders = true
			continue
		}
		m, ok := Types[t]
		if !ok {
			return Page{}, httpx.Invalid(map[string]string{"type": "invalid"})
		}
		prefixes = append(prefixes, m...)
	}
	switch p.Sharing {
	case "", "with_me", "by_me", "not_shared":
	default:
		return Page{}, httpx.Invalid(map[string]string{"sharing": "invalid"})
	}
	q := s.q()
	if err := q.EnsurePersonalSpace(ctx, actor); err != nil {
		return Page{}, err
	}
	// My Drive, the Shared Drives, and the drives holding what was given to the person; what they may not see in
	// those is left out of the page.
	drives, err := q.SharedDrivesOf(ctx, db.SharedDrivesOfParams{PersonID: actor, GroupIds: s.groups(actor)})
	if err != nil {
		return Page{}, err
	}
	spaces, trash := []uuid.UUID{actor}, []uuid.UUID{actor}
	for _, d := range drives {
		spaces = append(spaces, d.ID)
		if Role(d.Role) >= Manager {
			trash = append(trash, d.ID)
		}
	}
	if p.Drive != nil && !slices.Contains(spaces, *p.Drive) {
		return Page{}, ErrNotFound
	}
	given, err := q.SharedSpaces(ctx, db.SharedSpacesParams{PersonID: actor, GroupIds: s.groups(actor), Now: s.now()})
	if err != nil {
		return Page{}, err
	}
	for _, g := range given {
		if !slices.Contains(spaces, g) {
			spaces = append(spaces, g)
		}
	}
	if p.Place != nil {
		// A folder the person may not see is not found, whether or not it exists.
		it, err := q.GetItem(ctx, *p.Place)
		if err != nil || it.Kind != "folder" || it.TrashedAt != nil {
			return Page{}, ErrNotFound
		}
		if _, err := s.may(ctx, q, actor, it, Viewer); err != nil {
			return Page{}, err
		}
	}
	n, skip := pageSize(p.Size), fromCursor(p.Cursor)
	items, err := q.Search(ctx, db.SearchParams{SpaceIds: spaces, IncludeTrash: p.Trash, TrashSpaces: trash, Q: strings.TrimSpace(p.Q),
		Typed: len(p.Types) > 0, WithFolders: folders, MimePrefixes: prefixes,
		ModifiedAfter: p.ModifiedAfter, ModifiedBefore: p.ModifiedBefore, CreatedAfter: p.CreatedAfter, CreatedBefore: p.CreatedBefore,
		OwnerID: p.Owner, InSpace: p.Drive, Under: p.Place, Sharing: p.Sharing,
		PersonID: actor, Now: s.now(), GroupIds: s.groups(actor), N: int32(n + 1), Skip: int32(skip)})
	if err != nil {
		return Page{}, err
	}
	out := Page{}
	if len(items) > n {
		items, out.Next = items[:n], cursor(skip+n)
	}
	out.Items, err = s.views(ctx, q, actor, items)
	return out, err
}

// Storage is how a drive's storage is used.
type Storage struct {
	Quota     *int64 `json:"quota"` // none: no limit of its own
	Used      int64  `json:"used"`
	Reserved  int64  `json:"reserved"` // set aside for uploads on their way
	Current   int64  `json:"current"`  // the current versions of files not in the trash
	Versions  int64  `json:"versions"` // older versions
	Trash     int64  `json:"trash"`
	Largest   []View `json:"largest"`
	OrgIsFull bool   `json:"organizationFull"` // the organization's own quota is reached, whatever this drive has left
}

// StorageOf shows the person's My Drive storage.
func (s *Service) StorageOf(ctx context.Context, actor uuid.UUID) (Storage, error) {
	q := s.q()
	if err := q.EnsurePersonalSpace(ctx, actor); err != nil {
		return Storage{}, err
	}
	sp, err := q.GetSpace(ctx, actor)
	if err != nil {
		return Storage{}, err
	}
	b, err := q.StorageBreakdown(ctx, actor)
	if err != nil {
		return Storage{}, err
	}
	largest, err := q.LargestFiles(ctx, db.LargestFilesParams{SpaceID: actor, N: 10})
	if err != nil {
		return Storage{}, err
	}
	out := Storage{Quota: s.quota(sp), Used: sp.UsedBytes, Reserved: sp.ReservedBytes, Current: b.CurrentBytes, Versions: b.VersionBytes, Trash: b.TrashBytes}
	if out.Largest, err = s.views(ctx, q, actor, largest); err != nil {
		return Storage{}, err
	}
	if limit := s.Directory.Organization().QuotaBytes; limit != nil {
		total, err := q.TotalStorage(ctx)
		if err != nil {
			return Storage{}, err
		}
		out.OrgIsFull = total >= *limit
	}
	return out, nil
}

// Event is one entry of an item's activity.
type Event struct {
	ID     int64           `json:"id"`
	At     time.Time       `json:"at"`
	Actor  Person          `json:"actor"`
	Action string          `json:"action"`
	Name   string          `json:"name"`
	Data   json.RawMessage `json:"data"`
	ItemID *uuid.UUID      `json:"itemId,omitempty"`
}

// Activity lists what happened to an item, newest first.
func (s *Service) Activity(ctx context.Context, actor, id uuid.UUID, before *int64) ([]Event, error) {
	q := s.q()
	if _, _, err := s.item(ctx, q, actor, id, Viewer); err != nil {
		return nil, err
	}
	rows, err := q.Activity(ctx, db.ActivityParams{ItemID: id, Before: before, N: 50})
	if err != nil {
		return nil, err
	}
	out := make([]Event, len(rows))
	for i, a := range rows {
		out[i] = Event{ID: a.ID, At: a.At, Actor: s.person(a.ActorID), Action: a.Action, Name: a.Name, Data: a.Data}
	}
	return out, nil
}

// VersionView is one version of a file.
type VersionView struct {
	ID        uuid.UUID `json:"id"`
	N         int32     `json:"n"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"` // hex; with Parts > 1, the composite checksum of the parts
	Parts     int32     `json:"parts"`
	CreatedAt time.Time `json:"createdAt"`
	Author    Person    `json:"author"`
	Current   bool      `json:"current"`
}

// Versions lists a file's versions, newest first.
func (s *Service) Versions(ctx context.Context, actor, id uuid.UUID) ([]VersionView, error) {
	q := s.q()
	it, _, err := s.item(ctx, q, actor, id, Viewer)
	if err != nil {
		return nil, err
	}
	if it.Kind != "file" {
		return nil, errNotFile
	}
	vs, err := q.Versions(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]VersionView, len(vs))
	for i, v := range vs {
		out[i] = VersionView{ID: v.ID, N: v.N, Size: v.Size, SHA256: hex.EncodeToString(v.Sha256), Parts: v.Parts, CreatedAt: v.CreatedAt,
			Author: s.person(v.CreatedBy), Current: it.VersionID != nil && *it.VersionID == v.ID}
	}
	return out, nil
}

// Lately lists what happened lately in the person's My Drive and their Shared Drives, newest first, for the home page.
func (s *Service) Lately(ctx context.Context, actor uuid.UUID, before *int64) ([]Event, error) {
	q := s.q()
	spaces, err := s.mySpaces(ctx, q, actor)
	if err != nil {
		return nil, err
	}
	rows, err := q.ActivityIn(ctx, db.ActivityInParams{SpaceIds: spaces, Before: before, N: 30})
	if err != nil {
		return nil, err
	}
	out := make([]Event, len(rows))
	for i, a := range rows {
		out[i] = Event{ID: a.ID, At: a.At, Actor: s.person(a.ActorID), Action: a.Action, Name: a.Name, Data: a.Data, ItemID: &a.ItemID}
	}
	return out, nil
}
