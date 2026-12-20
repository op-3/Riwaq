// Package files is Drive's file service: folders, files, uploads, downloads, the trash and storage, with every
// operation authorized against the requesting person's current role on the item. Contents live in the object
// store (internal/storage) under keys the server makes; this package keeps the database and the store in step.
package files

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/common/directory"
	"riwaq/common/httpx"
	"riwaq/common/seal"
	"riwaq/drive/internal/db"
	"riwaq/drive/internal/storage"
)

// Limits are the organization's rules for uploads and the trash.
type Limits struct {
	MaxFileBytes int64         // the largest file that may be uploaded; at most storage.PartSize × storage.MaxParts
	Blocked      []string      // extensions that may not be uploaded, lower case without the dot
	UploadTTL    time.Duration // how long an upload waits for its next part before it is cleaned up
	TrashFor     time.Duration // how long items stay in the trash before they are deleted for good
	VersionsFor  time.Duration // how long an earlier version is kept
	VersionsKept int           // the most versions of a file kept, the current one included
	// PreviewMaxBytes is the largest office document converted for a preview.
	PreviewMaxBytes int64
	// ScanMaxBytes is the most the malware scanner checks; larger files can't be checked (0: no limit of Drive's).
	ScanMaxBytes int64
}

// DefaultLimits apply until the organization changes them.
var DefaultLimits = Limits{MaxFileBytes: 10 << 30, UploadTTL: 24 * time.Hour, TrashFor: 30 * 24 * time.Hour,
	VersionsFor: 180 * 24 * time.Hour, VersionsKept: 50, PreviewMaxBytes: 100 << 20, ScanMaxBytes: 2000 << 20}

// Rules are the limits in force: the server's own, made stricter by the organization's rules from Admin. A file may
// not be larger than either allows and every blocked type of both is refused; the organization sets how long the
// trash and earlier versions are kept.
func (s *Service) Rules() Limits {
	l := s.Limits
	l.Blocked = slices.Clone(l.Blocked)
	org := s.Directory.Organization()
	if org.DriveMaxFileBytes != nil && *org.DriveMaxFileBytes < l.MaxFileBytes {
		l.MaxFileBytes = *org.DriveMaxFileBytes
	}
	for _, e := range org.DriveBlockedExtensions {
		if !slices.Contains(l.Blocked, e) {
			l.Blocked = append(l.Blocked, e)
		}
	}
	if org.DriveTrashDays > 0 {
		l.TrashFor = time.Duration(org.DriveTrashDays) * 24 * time.Hour
	}
	if org.DriveVersionDays > 0 {
		l.VersionsFor = time.Duration(org.DriveVersionDays) * 24 * time.Hour
	}
	if org.DriveVersionsKept > 0 {
		l.VersionsKept = org.DriveVersionsKept
	}
	return l
}

type Service struct {
	Pool      *pgxpool.Pool
	Store     *storage.Store
	Directory *directory.Copy
	Box       *seal.Box // seals link tokens and the passes their passwords give
	Limits    Limits
	Now       func() time.Time
	Converter Converter // makes the PDFs of office documents' previews; nil when this server has none
	Scanner   Scanner   // checks files for malware; nil when this server has none

	wake     chan struct{}
	wakeOnce sync.Once
}

// Role is what a person may do with an item. Each role includes the ones before it.
type Role int

const (
	None        Role = iota
	Viewer           // see, download
	Contributor      // also add files and folders, and change what they added themselves
	Editor           // also rename, move, replace and trash anything
	Manager          // also share, restore and delete for good
	Owner            // also give the item away
)

var roleNames = [...]string{"", "viewer", "contributor", "editor", "manager", "owner"}

func (r Role) String() string { return roleNames[r] }

var (
	ErrNotFound    = httpx.ErrNotFound // also what someone gets for an item they may not see: its existence is not told
	ErrForbidden   = httpx.ErrForbidden
	errNotFolder   = httpx.E(http.StatusConflict, "not_folder", "Files can only be put in a folder.")
	errNotFile     = httpx.E(http.StatusConflict, "not_file", "This is a folder, not a file.")
	errInTrash     = httpx.E(http.StatusConflict, "in_trash", "This is in the trash. Restore it first.")
	errNotInTrash  = httpx.E(http.StatusConflict, "not_in_trash", "Only what is in the trash can be deleted for good.")
	errIntoItself  = httpx.E(http.StatusConflict, "into_itself", "A folder can't be moved into itself or a folder inside it.")
	errOtherSpace  = httpx.E(http.StatusConflict, "other_space", "Items can only be moved within the same drive.")
	errQuota       = httpx.E(http.StatusInsufficientStorage, "quota_exceeded", "There is not enough storage left in this drive.")
	errOrgQuota    = httpx.E(http.StatusInsufficientStorage, "organization_quota_exceeded", "The organization has used all of its storage.")
	errTooLarge    = httpx.E(http.StatusRequestEntityTooLarge, "file_too_large", "This file is larger than the organization allows.")
	errBlockedType = httpx.E(http.StatusUnprocessableEntity, "blocked_type", "The organization does not allow this type of file.")
	errTooMany     = httpx.E(http.StatusUnprocessableEntity, "too_many", "That is more items than can be handled at once.")
)

// nameTaken tells the client which name is free, so it can offer it.
func nameTaken(free string) error {
	e := httpx.E(http.StatusConflict, "name_taken", "Something with this name is already here.")
	e.Fields = map[string]string{"suggestion": free}
	return e
}

func invalidName(code string) error { return httpx.Invalid(map[string]string{"name": code}) }

// cleanName checks a name the way the database does, so that the client gets a reason instead of a failure.
// Spaces at either end are dropped, as file systems do.
func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", invalidName("required")
	case !utf8.ValidString(name):
		return "", invalidName("invalid")
	case utf8.RuneCountInString(name) > 255:
		return "", invalidName("too_long")
	case name == "." || name == "..":
		return "", invalidName("invalid")
	case strings.ContainsRune(name, '/'):
		return "", invalidName("slash")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "", invalidName("invalid")
		}
	}
	return name, nil
}

// numbered is the n-th alternative of a name: "report (2).pdf". Folders have no extension.
func numbered(name string, folder bool, n int) string {
	stem, ext := name, ""
	if !folder {
		if e := path.Ext(name); e != "" && e != name {
			stem, ext = strings.TrimSuffix(name, e), e
		}
	}
	return fmt.Sprintf("%s (%d)%s", stem, n, ext)
}

// freeName is the first of name, "name (2)", "name (3)"... that nothing in the place uses.
func freeName(ctx context.Context, q *db.Queries, space uuid.UUID, parent *uuid.UUID, name string, folder bool) (string, error) {
	taken, err := q.NameTaken(ctx, db.NameTakenParams{SpaceID: space, ParentID: parent, Name: name})
	if err != nil || !taken {
		return name, err
	}
	stem := strings.TrimSuffix(name, path.Ext(name))
	if folder {
		stem = name
	}
	used, err := q.NamesLike(ctx, db.NamesLikeParams{SpaceID: space, ParentID: parent, Stem: stem})
	if err != nil {
		return "", err
	}
	set := make(map[string]bool, len(used))
	for _, u := range used {
		set[key(u)] = true
	}
	for n := 2; ; n++ {
		if c := numbered(name, folder, n); !set[key(c)] {
			return c, nil
		}
	}
}

// key is close to the database's name_key: names that differ only in case are the same name.
func key(name string) string { return strings.ToLower(name) }

// isNameTaken tells a unique violation on names from other failures.
func isNameTaken(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == "items_name"
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) tx(ctx context.Context, f func(q *db.Queries) error) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error { return f(db.New(tx)) })
}

func (s *Service) q() *db.Queries { return db.New(s.Pool) }

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// MySpace makes sure the person has a My Drive and returns its ID, which is the person's own.
func (s *Service) MySpace(ctx context.Context, actor uuid.UUID) (uuid.UUID, error) {
	return actor, s.q().EnsurePersonalSpace(ctx, actor)
}

// groups are the groups the person is in now, at any depth, as Admin's directory says.
func (s *Service) groups(actor uuid.UUID) []uuid.UUID {
	out := []uuid.UUID{}
	for _, g := range s.Directory.GroupsOf(actor.String()) {
		if id, err := uuid.Parse(g); err == nil {
			out = append(out, id)
		}
	}
	return out
}

// spaceRole is what the person may do in a whole space: everything in their own My Drive, and in a Shared Drive
// the best role they hold as a member, themselves or through a group.
func (s *Service) spaceRole(ctx context.Context, q *db.Queries, actor uuid.UUID, sp db.Space) (Role, error) {
	switch {
	case sp.Kind == "personal" && sp.ID == actor:
		return Owner, nil
	case sp.Kind == "shared":
		r, err := q.MemberRole(ctx, db.MemberRoleParams{SpaceID: sp.ID, PersonID: actor, GroupIds: s.groups(actor)})
		return Role(r), err
	}
	return None, nil
}

// role is what the person may do with an item now: the best of their role in its space and the roles given on it
// or on a folder above it, to them or to one of their groups, that have not run out.
func (s *Service) role(ctx context.Context, q *db.Queries, actor uuid.UUID, it db.Item) (Role, error) {
	sp, err := q.GetSpace(ctx, it.SpaceID)
	if err != nil {
		return None, err
	}
	r, err := s.spaceRole(ctx, q, actor, sp)
	if err != nil || r >= Manager {
		return r, err
	}
	shared, err := q.ShareRole(ctx, db.ShareRoleParams{ItemID: it.ID, PersonID: actor, GroupIds: s.groups(actor), Now: s.now()})
	if err != nil {
		return None, err
	}
	return max(r, Role(shared)), nil
}

// may checks that the person holds at least the role. Someone who may not even see the item is told it does not
// exist. A contributor may change what they made themselves as an editor could.
func (s *Service) may(ctx context.Context, q *db.Queries, actor uuid.UUID, it db.Item, need Role) (Role, error) {
	r, err := s.role(ctx, q, actor, it)
	if err != nil {
		return None, err
	}
	switch {
	case r == None:
		return r, ErrNotFound
	case r >= need, need == Editor && r == Contributor && it.CreatedBy == actor:
		return r, nil
	}
	return r, ErrForbidden
}

// item reads an item and checks the person's role on it.
func (s *Service) item(ctx context.Context, q *db.Queries, actor, id uuid.UUID, need Role) (db.Item, Role, error) {
	it, err := q.GetItem(ctx, id)
	if err != nil {
		return it, None, notFound(err)
	}
	r, err := s.may(ctx, q, actor, it, need)
	return it, r, err
}

// place is where new items go: a folder, or the top of a space when folder is nil.
type place struct {
	space  uuid.UUID
	parent *uuid.UUID
}

// placeFor checks that the person may add to a folder, or, when folder is nil, to the top of a Shared Drive they
// may add to (space), or of their My Drive (space nil too).
func (s *Service) placeFor(ctx context.Context, q *db.Queries, actor uuid.UUID, folder, space *uuid.UUID) (place, error) {
	if folder == nil && space != nil && *space != actor {
		sp, err := q.GetSpace(ctx, *space)
		if err != nil {
			return place{}, notFound(err)
		}
		r, err := s.spaceRole(ctx, q, actor, sp)
		if err != nil {
			return place{}, err
		}
		if r == None {
			return place{}, ErrNotFound
		}
		if r < Contributor {
			return place{}, ErrForbidden
		}
		return place{space: sp.ID}, nil
	}
	if folder == nil {
		if err := q.EnsurePersonalSpace(ctx, actor); err != nil {
			return place{}, err
		}
		return place{space: actor}, nil
	}
	f, _, err := s.item(ctx, q, actor, *folder, Contributor)
	if err != nil {
		return place{}, err
	}
	if f.Kind != "folder" {
		return place{}, errNotFolder
	}
	if f.TrashedAt != nil {
		return place{}, errInTrash
	}
	return place{space: f.SpaceID, parent: &f.ID}, nil
}

// quota is the most a space may hold, nil for no limit of its own.
func (s *Service) quota(sp db.Space) *int64 {
	if sp.Kind == "personal" {
		return s.Directory.QuotaFor(sp.ID.String())
	}
	return sp.QuotaBytes
}

// reserve sets storage aside in a space for contents on their way, inside the caller's transaction. The
// organization lock is taken first and the space's row next, always in that order, so reservations made at the same
// time are counted one after the other and can't together pass a quota.
func (s *Service) reserve(ctx context.Context, q *db.Queries, space uuid.UUID, bytes int64) error {
	if err := q.OrganizationLock(ctx); err != nil {
		return err
	}
	sp, err := q.LockSpace(ctx, space)
	if err != nil {
		return err
	}
	if limit := s.quota(sp); limit != nil && sp.UsedBytes+sp.ReservedBytes+bytes > *limit {
		return errQuota
	}
	if limit := s.Directory.Organization().QuotaBytes; limit != nil {
		total, err := q.TotalStorage(ctx)
		if err != nil {
			return err
		}
		if total+bytes > *limit {
			return errOrgQuota
		}
	}
	return q.Reserve(ctx, db.ReserveParams{ID: space, Bytes: bytes})
}

// record adds to an item's activity.
func record(ctx context.Context, q *db.Queries, actor uuid.UUID, action string, it db.Item, data string) error {
	if data == "" {
		data = "{}"
	}
	return q.Record(ctx, db.RecordParams{ActorID: actor, Action: action, SpaceID: it.SpaceID, ItemID: it.ID, Name: it.Name, Data: []byte(data)})
}

// let go of contents: the object is removed from the store by the cleanup, after this transaction commits.
func release(ctx context.Context, q *db.Queries, key, upload string) error {
	return q.QueueObject(ctx, db.QueueObjectParams{ObjectKey: key, StorageUpload: upload})
}

func newID() uuid.UUID { return uuid.Must(uuid.NewV7()) }
