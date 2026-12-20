package files

import (
	"context"
	"encoding/base64"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"riwaq/drive/internal/db"
)

// Person is how someone is shown next to an item. Nothing more about them is told here.
type Person struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// View is an item as the person asking may see it.
type View struct {
	ID         uuid.UUID  `json:"id"`
	Kind       string     `json:"kind"`
	Name       string     `json:"name"`
	SpaceID    uuid.UUID  `json:"spaceId"`
	ParentID   *uuid.UUID `json:"parentId"`
	Size       int64      `json:"size"`
	Mime       string     `json:"mime"`
	Owner      Person     `json:"owner"`
	CreatedAt  time.Time  `json:"createdAt"`
	ModifiedAt time.Time  `json:"modifiedAt"`
	ModifiedBy Person     `json:"modifiedBy"`
	TrashedAt  *time.Time `json:"trashedAt,omitempty"`
	VersionID  *uuid.UUID `json:"versionId,omitempty"`
	ParentName *string    `json:"parentName"` // the folder it is in; none at the top of its drive
	Favorite   bool       `json:"favorite"`
	Role       string     `json:"role"`
	// Locked says why its contents can't be opened: quarantined, scan_pending or scan_failed (see scan.go).
	Locked string `json:"locked,omitempty"`
}

func (s *Service) person(id uuid.UUID) Person {
	if p, ok := s.Directory.Person(id.String()); ok {
		return Person{ID: id, Name: p.Name()}
	}
	return Person{ID: id} // someone the directory no longer lists: the client says so
}

func (s *Service) view(it db.Item, r Role, favorite bool) View {
	return View{ID: it.ID, Kind: it.Kind, Name: it.Name, SpaceID: it.SpaceID, ParentID: it.ParentID, Size: it.Size, Mime: it.Mime,
		Owner: s.person(it.OwnerID), CreatedAt: it.CreatedAt, ModifiedAt: it.ModifiedAt, ModifiedBy: s.person(it.ModifiedBy),
		TrashedAt: it.TrashedAt, VersionID: it.VersionID, Favorite: favorite, Role: r.String()}
}

// views shows items that the person may see, with their favorites marked. Items they may not see are left out.
func (s *Service) views(ctx context.Context, q *db.Queries, actor uuid.UUID, items []db.Item) ([]View, error) {
	ids := make([]uuid.UUID, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	favs, err := q.FavoriteOf(ctx, db.FavoriteOfParams{UserID: actor, Ids: ids})
	if err != nil {
		return nil, err
	}
	var parents, versions []uuid.UUID
	for _, it := range items {
		if it.ParentID != nil {
			parents = append(parents, *it.ParentID)
		}
		if it.VersionID != nil {
			versions = append(versions, *it.VersionID)
		}
	}
	scans := map[uuid.UUID]string{}
	if len(versions) > 0 {
		rows, err := q.VersionScans(ctx, versions)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			scans[r.ID] = r.Scan
		}
	}
	names := map[uuid.UUID]string{}
	if len(parents) > 0 {
		rows, err := q.ItemNames(ctx, parents)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			names[r.ID] = r.Name
		}
	}
	out := make([]View, 0, len(items))
	for _, it := range items {
		r, err := s.role(ctx, q, actor, it)
		if err != nil {
			return nil, err
		}
		if r != None {
			v := s.view(it, r, slices.Contains(favs, it.ID))
			if it.VersionID != nil {
				v.Locked = s.lockOf(scans[*it.VersionID])
			}
			if it.ParentID != nil {
				// A folder the person may not see is not named.
				if p, err := q.GetItem(ctx, *it.ParentID); err == nil {
					if pr, err := s.role(ctx, q, actor, p); err == nil && pr != None {
						n := names[*it.ParentID]
						v.ParentName = &n
					}
				}
			}
			out = append(out, v)
		}
	}
	return out, nil
}

// Page is one page of a list. Next is the cursor of the following page, empty at the end.
type Page struct {
	Items []View `json:"items"`
	Next  string `json:"next"`
}

const maxPage = 200

// cursor is opaque to the client: the position of the next page.
func cursor(at int) string { return base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(at))) }

func fromCursor(c string) int {
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(string(b))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func pageSize(n int) int {
	if n <= 0 || n > maxPage {
		return 100
	}
	return n
}

// ListParams ask for one page of a folder.
type ListParams struct {
	Folder     *uuid.UUID // nil: the top of the Shared Drive Space, or of the person's My Drive
	Space      *uuid.UUID
	Sort       string // name, modified, size
	Descending bool
	Cursor     string
	Size       int
}

// List shows one page of a folder: folders first, then in the order asked for.
func (s *Service) List(ctx context.Context, actor uuid.UUID, p ListParams) (Page, error) {
	q := s.q()
	at := place{space: actor}
	if p.Folder == nil && p.Space != nil && *p.Space != actor {
		if _, _, err := s.sharedDrive(ctx, q, actor, *p.Space, Viewer); err != nil {
			return Page{}, err
		}
		at = place{space: *p.Space}
	} else if p.Folder == nil {
		if err := q.EnsurePersonalSpace(ctx, actor); err != nil {
			return Page{}, err
		}
	} else {
		f, _, err := s.item(ctx, q, actor, *p.Folder, Viewer)
		if err != nil {
			return Page{}, err
		}
		if f.Kind != "folder" {
			return Page{}, errNotFolder
		}
		at = place{space: f.SpaceID, parent: &f.ID}
	}
	if !slices.Contains([]string{"name", "modified", "size"}, p.Sort) {
		p.Sort = "name"
	}
	n, skip := pageSize(p.Size), fromCursor(p.Cursor)
	items, err := q.Children(ctx, db.ChildrenParams{SpaceID: at.space, ParentID: at.parent, Sort: p.Sort, Descending: p.Descending,
		Skip: int32(skip), N: int32(n + 1)})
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

// Crumb is one step of the way from the top of a drive to an item.
type Crumb struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// Details is everything shown about one item.
type Details struct {
	View
	Path     []Crumb `json:"path"`     // from the top of the drive, or of what was shared, to the folder the item is in
	Whole    bool    `json:"whole"`    // the path starts at the top of the drive
	Children *int64  `json:"children"` // a folder's items, not counting those in the trash
	// The drive it is in: the person's My Drive, someone else's (personal, then reached by sharing), or a Shared
	// Drive, named only to its members.
	Space struct {
		ID   uuid.UUID `json:"id"`
		Kind string    `json:"kind"`
		Name string    `json:"name"`
	} `json:"space"`
}

// Get tells everything about an item that the person may see.
func (s *Service) Get(ctx context.Context, actor, id uuid.UUID) (Details, error) {
	q := s.q()
	it, r, err := s.item(ctx, q, actor, id, Viewer)
	if err != nil {
		return Details{}, err
	}
	favs, err := q.FavoriteOf(ctx, db.FavoriteOfParams{UserID: actor, Ids: []uuid.UUID{id}})
	if err != nil {
		return Details{}, err
	}
	d := Details{View: s.view(it, r, len(favs) > 0), Path: []Crumb{}} // an empty path for the top of the drive, not none
	up, err := q.Ancestors(ctx, id)
	if err != nil {
		return Details{}, err
	}
	// The folders above, from the top down, as far up as the person may see: a folder shared with them is the top
	// of their path, and nothing above it is named.
	top := 1
	for ; top < len(up); top++ {
		a, err := q.GetItem(ctx, up[top].ID)
		if err != nil {
			return Details{}, err
		}
		ar, err := s.role(ctx, q, actor, a)
		if err != nil {
			return Details{}, err
		}
		if ar == None {
			break
		}
	}
	for i := top - 1; i >= 1; i-- { // the item itself is first and is left out
		d.Path = append(d.Path, Crumb{ID: up[i].ID, Name: up[i].Name})
	}
	if it.Kind == "folder" {
		n, err := q.CountChildren(ctx, &it.ID)
		if err != nil {
			return Details{}, err
		}
		d.Children = &n
	}
	sp, err := q.GetSpace(ctx, it.SpaceID)
	if err != nil {
		return Details{}, err
	}
	d.Space.ID, d.Space.Kind = sp.ID, sp.Kind
	if sr, err := s.spaceRole(ctx, q, actor, sp); err != nil {
		return Details{}, err
	} else if sr != None {
		d.Space.Name = sp.Name
		d.Whole = len(d.Path) == len(up)-1
	}
	return d, nil
}
