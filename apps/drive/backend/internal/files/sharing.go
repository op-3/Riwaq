package files

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/argon2"

	"riwaq/common/directory"
	"riwaq/common/httpx"
	"riwaq/drive/internal/db"
)

// Sharing: roles given on items to people and groups, Shared Drives and their members, requests for access, and
// links.

// Principal is a person or a group that a role is given to.
type Principal struct {
	Kind string    `json:"kind"` // person or group
	ID   uuid.UUID `json:"id"`
}

var (
	errBadRole     = httpx.Invalid(map[string]string{"role": "unknown"})
	errBadUntil    = httpx.Invalid(map[string]string{"until": "past"})
	errUnknown     = httpx.Invalid(map[string]string{"principal": "unknown"})
	errLastManager = httpx.E(http.StatusConflict, "last_manager", "A Shared Drive keeps at least one person who manages it.")
	errNotEmpty    = httpx.E(http.StatusConflict, "not_empty", "Only an empty Shared Drive can be deleted. Delete its files, its trash included, first.")
	errBusy        = httpx.E(http.StatusConflict, "uploads_running", "Files are being uploaded into it. Try again when they are done.")
	errHasAccess   = httpx.E(http.StatusConflict, "has_access", "You can already open this.")
	errLinkEnded   = httpx.E(http.StatusGone, "link_ended", "This link has ended.")
	errInsideOnly  = httpx.E(http.StatusForbidden, "inside_only", "The organization keeps this file inside: it can't have a link for people outside.")
	errLinkOff     = httpx.E(http.StatusForbidden, "outside_links_off", "The organization does not allow links for people outside it.")
	errLocked      = httpx.E(http.StatusTooManyRequests, "link_locked", "Too many wrong passwords. Try again in a quarter of an hour.")
	errPassword    = httpx.E(http.StatusForbidden, "wrong_password", "The password is not right.")
	errNeedsPass   = httpx.E(http.StatusUnauthorized, "password_needed", "This link has a password.")
	errNoDownload  = httpx.E(http.StatusForbidden, "download_off", "Downloading is turned off for this link.")
	errSignIn      = httpx.E(http.StatusUnauthorized, "sign_in", "Sign in to open this link.")
	errLinkFiles   = httpx.E(http.StatusConflict, "files_only", "Links can be made for files only. Share a folder with people or groups.")
)

// ParseRole reads a role name, up to the most that may be given.
func ParseRole(name string, most Role) (Role, error) {
	r := Role(slices.Index(roleNames[:], name))
	if r <= None || r > most {
		return None, errBadRole
	}
	return r, nil
}

// known checks that the directory lists the person or group, and that a person is not deleted.
func (s *Service) known(p Principal) bool {
	switch p.Kind {
	case "person":
		x, ok := s.Directory.Person(p.ID.String())
		return ok && x.Status != "deleted"
	case "group":
		_, ok := s.Directory.Group(p.ID.String())
		return ok
	}
	return false
}

// Grant is one line of "who has access".
type Grant struct {
	Principal
	Name      string     `json:"name"`
	Email     string     `json:"email,omitempty"`
	Detail    string     `json:"detail,omitempty"`  // a person's job title
	Members   *int       `json:"members,omitempty"` // a group's people
	Known     bool       `json:"known"`             // false: the directory no longer lists them
	Role      string     `json:"role"`
	Until     *time.Time `json:"until"`
	Inherited bool       `json:"inherited"`      // given on a folder above
	From      *Crumb     `json:"from,omitempty"` // that folder, when the person asking may see it
}

func (s *Service) grant(p Principal, r Role, until *time.Time) Grant {
	g := Grant{Principal: p, Role: r.String(), Until: until}
	switch p.Kind {
	case "person":
		if x, ok := s.Directory.Person(p.ID.String()); ok && x.Status != "deleted" {
			g.Name, g.Email, g.Detail, g.Known = x.Name(), x.Email, x.JobTitle, true
			if g.Name == "" {
				g.Name = x.Email // an invited person has no name until they finish signing up
			}
		}
	case "group":
		if x, ok := s.Directory.Group(p.ID.String()); ok {
			n := s.Directory.GroupSize(x.ID)
			g.Name, g.Members, g.Known = x.Name, &n, true
		}
	}
	return g
}

// DriveRef names the Shared Drive whose members have access.
type DriveRef struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Members int64     `json:"members"`
}

// Access is who may open an item, as one of the people who may open it sees it.
type Access struct {
	Role     string        `json:"role"`  // the asker's own
	Owner    *Grant        `json:"owner"` // the My Drive's owner; none in a Shared Drive
	Drive    *DriveRef     `json:"drive"`
	Grants   []Grant       `json:"grants"`
	Link     *LinkView     `json:"link"`     // the token only for those who may share
	Requests []RequestView `json:"requests"` // waiting, for those who may share
}

// Access tells who may open an item: its owner or its Shared Drive, the roles given on it and above it, its link.
func (s *Service) Access(ctx context.Context, actor, id uuid.UUID) (Access, error) {
	q := s.q()
	it, r, err := s.item(ctx, q, actor, id, Viewer)
	if err != nil {
		return Access{}, err
	}
	out := Access{Role: r.String(), Grants: []Grant{}, Requests: []RequestView{}}
	sp, err := q.GetSpace(ctx, it.SpaceID)
	if err != nil {
		return Access{}, err
	}
	if sp.Kind == "personal" {
		g := s.grant(Principal{"person", sp.ID}, Owner, nil)
		out.Owner = &g
	} else {
		n, err := q.CountMembers(ctx, sp.ID)
		if err != nil {
			return Access{}, err
		}
		out.Drive = &DriveRef{ID: sp.ID, Name: sp.Name, Members: n}
	}
	up, err := q.Ancestors(ctx, id)
	if err != nil {
		return Access{}, err
	}
	ids := make([]uuid.UUID, len(up))
	names := map[uuid.UUID]string{}
	for i, a := range up {
		ids[i], names[a.ID] = a.ID, a.Name
	}
	shares, err := q.SharesOn(ctx, ids)
	if err != nil {
		return Access{}, err
	}
	now := s.now()
	visible := map[uuid.UUID]bool{}
	for _, sh := range shares {
		if sh.Until != nil && !sh.Until.After(now) {
			continue
		}
		g := s.grant(Principal{sh.Kind, sh.PrincipalID}, Role(sh.Role), sh.Until)
		if sh.ItemID != id {
			g.Inherited = true
			seen, ok := visible[sh.ItemID]
			if !ok {
				if a, err := q.GetItem(ctx, sh.ItemID); err == nil {
					ar, err := s.role(ctx, q, actor, a)
					if err != nil {
						return Access{}, err
					}
					seen = ar != None
				}
				visible[sh.ItemID] = seen
			}
			if seen {
				g.From = &Crumb{ID: sh.ItemID, Name: names[sh.ItemID]}
			}
		}
		out.Grants = append(out.Grants, g)
	}
	// Given here first, then from above; the strongest first within each.
	slices.SortStableFunc(out.Grants, func(a, b Grant) int {
		if a.Inherited != b.Inherited {
			if a.Inherited {
				return 1
			}
			return -1
		}
		return slices.Index(roleNames[:], b.Role) - slices.Index(roleNames[:], a.Role)
	})
	l, err := q.GetLink(ctx, it.ID)
	if err == nil {
		v := s.linkView(l, r >= Manager)
		out.Link = &v
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return Access{}, err
	}
	if r >= Manager {
		reqs, err := q.PendingRequests(ctx, db.PendingRequestsParams{Ids: []uuid.UUID{it.ID}, N: 50})
		if err != nil {
			return Access{}, err
		}
		for _, x := range reqs {
			out.Requests = append(out.Requests, s.requestView(x, it))
		}
	}
	return out, nil
}

// Share gives each of the people and groups a role on the item, until a time or until it is taken back. Someone
// who may share gives at most the role of manager.
func (s *Service) Share(ctx context.Context, actor, id uuid.UUID, to []Principal, role Role, until *time.Time) error {
	if role <= None || role > Manager {
		return errBadRole
	}
	if until != nil && !until.After(s.now()) {
		return errBadUntil
	}
	if len(to) == 0 || len(to) > 50 {
		return errTooMany
	}
	for _, p := range to {
		if !s.known(p) {
			return errUnknown
		}
	}
	return s.tx(ctx, func(q *db.Queries) error {
		it, _, err := s.item(ctx, q, actor, id, Manager)
		if err != nil {
			return err
		}
		if it.TrashedAt != nil {
			return errInTrash
		}
		for _, p := range to {
			if err := q.PutShare(ctx, db.PutShareParams{ItemID: it.ID, Kind: p.Kind, PrincipalID: p.ID, Role: int16(role), Until: until, By: actor}); err != nil {
				return err
			}
			if err := record(ctx, q, actor, "shared", it, jsonOf(map[string]any{"kind": p.Kind, "id": p.ID, "role": role.String(), "until": until})); err != nil {
				return err
			}
		}
		return nil
	})
}

// Unshare takes back the role given to a person or group on the item. What is given on a folder above is taken
// back there.
func (s *Service) Unshare(ctx context.Context, actor, id uuid.UUID, p Principal) error {
	return s.tx(ctx, func(q *db.Queries) error {
		it, _, err := s.item(ctx, q, actor, id, Manager)
		if err != nil {
			return err
		}
		n, err := q.DeleteShare(ctx, db.DeleteShareParams{ItemID: it.ID, Kind: p.Kind, PrincipalID: p.ID})
		if err != nil || n == 0 {
			return err
		}
		return record(ctx, q, actor, "unshared", it, jsonOf(map[string]any{"kind": p.Kind, "id": p.ID}))
	})
}

// SharedView is an item given to the person, with who gave it and when.
type SharedView struct {
	View
	SharedBy Person    `json:"sharedBy"`
	SharedAt time.Time `json:"sharedAt"`
}

// SharedWithMe lists what was given to the person or their groups, newest first.
func (s *Service) SharedWithMe(ctx context.Context, actor uuid.UUID) ([]SharedView, error) {
	q := s.q()
	rows, err := q.SharedWith(ctx, db.SharedWithParams{PersonID: actor, GroupIds: s.groups(actor), Now: s.now()})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(rows, func(a, b db.SharedWithRow) int { return b.SharedAt.Compare(a.SharedAt) })
	if len(rows) > maxPage {
		rows = rows[:maxPage]
	}
	items := make([]db.Item, len(rows))
	by := map[uuid.UUID]db.SharedWithRow{}
	for i, r := range rows {
		items[i] = db.Item{ID: r.ID, SpaceID: r.SpaceID, ParentID: r.ParentID, Kind: r.Kind, Name: r.Name, NameKey: r.NameKey, OwnerID: r.OwnerID,
			VersionID: r.VersionID, Size: r.Size, Mime: r.Mime, CreatedAt: r.CreatedAt, CreatedBy: r.CreatedBy, ModifiedAt: r.ModifiedAt,
			ModifiedBy: r.ModifiedBy, TrashedAt: r.TrashedAt, TrashedBy: r.TrashedBy, TrashRoot: r.TrashRoot}
		by[r.ID] = r
	}
	views, err := s.views(ctx, q, actor, items)
	if err != nil {
		return nil, err
	}
	out := make([]SharedView, len(views))
	for i, v := range views {
		out[i] = SharedView{View: v, SharedBy: s.person(by[v.ID].SharedBy), SharedAt: by[v.ID].SharedAt}
	}
	return out, nil
}

// RequestView is a request for access as the people who may decide it see it.
type RequestView struct {
	ID        uuid.UUID `json:"id"`
	Item      Crumb     `json:"item"`
	Kind      string    `json:"kind"`
	Requester Grant     `json:"requester"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"createdAt"`
}

func (s *Service) requestView(r db.AccessRequest, it db.Item) RequestView {
	return RequestView{ID: r.ID, Item: Crumb{ID: it.ID, Name: it.Name}, Kind: it.Kind, Requester: s.grant(Principal{"person", r.RequesterID}, None, nil),
		Message: r.Message, CreatedAt: r.CreatedAt}
}

// RequestAccess asks the people who may share an item for access to it. Whether the item exists is not told: a
// request for one that does not, or that is in the trash, is accepted and goes nowhere.
func (s *Service) RequestAccess(ctx context.Context, actor, id uuid.UUID, message string) error {
	message = strings.TrimSpace(message)
	if len([]rune(message)) > 500 {
		return httpx.Invalid(map[string]string{"message": "too_long"})
	}
	return s.tx(ctx, func(q *db.Queries) error {
		it, err := q.GetItem(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if it.TrashedAt != nil {
			return nil
		}
		r, err := s.role(ctx, q, actor, it)
		if err != nil {
			return err
		}
		if r != None {
			return errHasAccess
		}
		if _, err := q.CreateRequest(ctx, db.CreateRequestParams{ID: newID(), ItemID: it.ID, RequesterID: actor, Message: message}); err != nil {
			return err
		}
		return record(ctx, q, actor, "access_requested", it, "")
	})
}

// Requests lists the requests waiting for the person, on items they may share.
func (s *Service) Requests(ctx context.Context, actor uuid.UUID) ([]RequestView, error) {
	q := s.q()
	all, err := q.OpenRequests(ctx, 500)
	if err != nil {
		return nil, err
	}
	out := []RequestView{}
	for _, x := range all {
		it, err := q.GetItem(ctx, x.ItemID)
		if err != nil {
			continue
		}
		if r, err := s.role(ctx, q, actor, it); err == nil && r >= Manager {
			out = append(out, s.requestView(x, it))
		}
	}
	return out, nil
}

// Decide gives the requester the role asked for by the decision, or denies the request.
func (s *Service) Decide(ctx context.Context, actor, id uuid.UUID, approve bool, role Role, until *time.Time) error {
	if approve {
		if role <= None || role > Manager {
			return errBadRole
		}
		if until != nil && !until.After(s.now()) {
			return errBadUntil
		}
	}
	return s.tx(ctx, func(q *db.Queries) error {
		req, err := q.LockRequest(ctx, id)
		if err != nil {
			return notFound(err)
		}
		it, _, err := s.item(ctx, q, actor, req.ItemID, Manager)
		if err != nil {
			return err
		}
		if req.State != "pending" {
			return httpx.E(http.StatusConflict, "decided", "This request was already answered.")
		}
		p := db.DecideRequestParams{ID: id, State: "denied", By: &actor}
		if approve {
			if !s.known(Principal{"person", req.RequesterID}) {
				return errUnknown
			}
			r := int16(role)
			p.State, p.Role, p.Until = "approved", &r, until
			if err := q.PutShare(ctx, db.PutShareParams{ItemID: it.ID, Kind: "person", PrincipalID: req.RequesterID, Role: r, Until: until, By: actor}); err != nil {
				return err
			}
		}
		if _, err := q.DecideRequest(ctx, p); err != nil {
			return err
		}
		return record(ctx, q, actor, "access_"+p.State, it, jsonOf(map[string]any{"id": req.RequesterID, "role": role.String()}))
	})
}

// LinkView is a link as the item's viewers see it. Token is given only to those who may share.
type LinkView struct {
	Audience    string     `json:"audience"` // organization or outside
	Download    bool       `json:"download"`
	ExpiresAt   *time.Time `json:"expiresAt"`
	HasPassword bool       `json:"hasPassword"`
	Token       string     `json:"token,omitempty"`
	CreatedBy   Person     `json:"createdBy"`
}

const linkContext = "drive-link"

func (s *Service) linkView(l db.Link, withToken bool) LinkView {
	v := LinkView{Audience: l.Audience, Download: l.Download, ExpiresAt: l.ExpiresAt, HasPassword: l.PasswordHash != nil, CreatedBy: s.person(l.CreatedBy)}
	if withToken {
		if t, err := s.Box.Open(l.TokenSealed, linkContext); err == nil {
			v.Token = string(t)
		}
	}
	return v
}

// LinkParams are a link's settings. Password nil keeps the one set, "" removes it.
type LinkParams struct {
	Audience  string     `json:"audience"`
	Download  bool       `json:"download"`
	ExpiresAt *time.Time `json:"expiresAt"`
	Password  *string    `json:"password"`
}

// linkDownloads tells whether the organization lets links download files; until Admin says, they may.
func linkDownloads(org directory.Organization) bool {
	return org.DriveLinkDownload == nil || *org.DriveLinkDownload
}

// SetLink makes the file's link, or changes its settings and keeps its address. The organization's policy decides
// whether people outside may be given one and for how long a link may run.
func (s *Service) SetLink(ctx context.Context, actor, id uuid.UUID, p LinkParams) (LinkView, error) {
	org := s.Directory.Organization()
	switch p.Audience {
	case "organization":
	case "outside":
		if !org.DriveOutsideLinks {
			return LinkView{}, errLinkOff
		}
	default:
		return LinkView{}, httpx.Invalid(map[string]string{"audience": "unknown"})
	}
	now := s.now()
	if p.ExpiresAt != nil && !p.ExpiresAt.After(now) {
		return LinkView{}, httpx.Invalid(map[string]string{"expiresAt": "past"})
	}
	if days := org.DriveLinkDays; days > 0 {
		if most := now.Add(time.Duration(days) * 24 * time.Hour); p.ExpiresAt == nil || p.ExpiresAt.After(most) {
			return LinkView{}, httpx.Invalid(map[string]string{"expiresAt": "too_late"})
		}
	}
	if p.Password != nil && *p.Password != "" && (len([]rune(*p.Password)) < 8 || len(*p.Password) > 200) {
		return LinkView{}, httpx.Invalid(map[string]string{"password": "too_short"})
	}
	if p.Download && !linkDownloads(org) {
		return LinkView{}, httpx.Invalid(map[string]string{"download": "off"})
	}
	var out LinkView
	err := s.tx(ctx, func(q *db.Queries) error {
		it, _, err := s.item(ctx, q, actor, id, Manager)
		if err != nil {
			return err
		}
		if it.Kind != "file" {
			return errLinkFiles
		}
		if it.TrashedAt != nil {
			return errInTrash
		}
		if p.Audience == "outside" {
			if kept, err := q.InsideOnly(ctx, it.ID); err != nil {
				return err
			} else if kept {
				return errInsideOnly
			}
		}
		// A file with malware gets no link; one waiting for its scan may, and opens once found clean.
		if v, err := q.GetVersion(ctx, *it.VersionID); err != nil {
			return err
		} else if v.Scan == "infected" {
			return errQuarantined
		}
		prev, err := q.GetLink(ctx, it.ID)
		exists := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		params := db.PutLinkParams{ItemID: it.ID, Audience: p.Audience, Download: p.Download, ExpiresAt: p.ExpiresAt, By: actor}
		if exists {
			params.TokenHash, params.TokenSealed, params.PasswordHash = prev.TokenHash, prev.TokenSealed, prev.PasswordHash
		} else {
			token := randomToken()
			sum := sha256.Sum256([]byte(token))
			params.TokenHash, params.TokenSealed = sum[:], s.Box.Seal([]byte(token), linkContext)
		}
		if p.Password != nil {
			params.PasswordHash = nil
			if *p.Password != "" {
				h := hashPassword(*p.Password)
				params.PasswordHash = &h
			}
		}
		if p.Audience == "outside" && org.DriveLinkPassword && params.PasswordHash == nil {
			return httpx.Invalid(map[string]string{"password": "required"})
		}
		l, err := q.PutLink(ctx, params)
		if err != nil {
			return err
		}
		out = s.linkView(l, true)
		return record(ctx, q, actor, "link_set", it, jsonOf(map[string]any{"audience": p.Audience, "download": p.Download, "expiresAt": p.ExpiresAt,
			"password": l.PasswordHash != nil}))
	})
	return out, err
}

// RemoveLink ends the file's link at once.
func (s *Service) RemoveLink(ctx context.Context, actor, id uuid.UUID) error {
	return s.tx(ctx, func(q *db.Queries) error {
		it, _, err := s.item(ctx, q, actor, id, Manager)
		if err != nil {
			return err
		}
		n, err := q.DeleteLink(ctx, it.ID)
		if err != nil || n == 0 {
			return err
		}
		return record(ctx, q, actor, "link_removed", it, "")
	})
}

// randomToken is 32 random bytes, which nobody can guess.
func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// Passwords of links: argon2id with a random salt, as "salt$hash" in base64.
func hashPassword(pw string) string {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		panic(err)
	}
	h := argon2.IDKey([]byte(pw), salt, 2, 64*1024, 2, 32)
	return base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(h)
}

func passwordMatches(stored, pw string) bool {
	salt64, hash64, ok := strings.Cut(stored, "$")
	salt, err1 := base64.RawStdEncoding.DecodeString(salt64)
	want, err2 := base64.RawStdEncoding.DecodeString(hash64)
	if !ok || err1 != nil || err2 != nil {
		return false
	}
	return subtle.ConstantTimeCompare(argon2.IDKey([]byte(pw), salt, 2, 64*1024, 2, 32), want) == 1
}

// Linked is a file opened by its link.
type Linked struct {
	Name      string     `json:"name"`
	Size      int64      `json:"size"`
	Mime      string     `json:"mime"`
	SharedBy  string     `json:"sharedBy"`
	ExpiresAt *time.Time `json:"expiresAt"`
	Password  bool       `json:"password"` // a password is asked for
	Download  bool       `json:"download"`
	Audience  string     `json:"audience"`
	item      db.Item
	link      db.Link
}

// linked finds a link that still works: not ended, its file not in the trash, its maker still allowed to share
// the file and to use Drive, and, for people outside, still allowed by the organization. visitor is nil for
// someone who has not signed in. A link that does not work is told apart from one that does not exist only when it
// has ended by its date.
func (s *Service) linked(ctx context.Context, q *db.Queries, token string, visitor *uuid.UUID) (Linked, error) {
	sum := sha256.Sum256([]byte(token))
	l, err := q.LinkByToken(ctx, sum[:])
	if err != nil {
		return Linked{}, notFound(err)
	}
	if l.ExpiresAt != nil && !l.ExpiresAt.After(s.now()) {
		return Linked{}, errLinkEnded
	}
	org := s.Directory.Organization()
	switch {
	case l.Audience == "organization" && visitor == nil:
		return Linked{}, errSignIn
	case l.Audience == "outside" && !org.DriveOutsideLinks,
		// Made before the organization asked for passwords: it stops working until a manager gives it one.
		l.Audience == "outside" && org.DriveLinkPassword && l.PasswordHash == nil:
		return Linked{}, ErrNotFound
	}
	it, err := q.GetItem(ctx, l.ItemID)
	if err != nil {
		return Linked{}, notFound(err)
	}
	if it.TrashedAt != nil {
		return Linked{}, ErrNotFound
	}
	if !s.Directory.MayOpen("drive", l.CreatedBy.String(), s.now()).Allowed {
		return Linked{}, ErrNotFound
	}
	if r, err := s.role(ctx, q, l.CreatedBy, it); err != nil {
		return Linked{}, err
	} else if r < Manager {
		return Linked{}, ErrNotFound
	}
	return Linked{Name: it.Name, Size: it.Size, Mime: it.Mime, SharedBy: s.person(l.CreatedBy).Name, ExpiresAt: l.ExpiresAt,
		Password: l.PasswordHash != nil, Download: l.Download && linkDownloads(org), Audience: l.Audience, item: it, link: l}, nil
}

// LinkInfo tells what a link leads to, before any password.
func (s *Service) LinkInfo(ctx context.Context, token string, visitor *uuid.UUID) (Linked, error) {
	return s.linked(ctx, s.q(), token, visitor)
}

const passFor = time.Hour

// Unlock checks a link's password and gives a pass for an hour of downloads by that link. Ten wrong passwords lock
// the link for a quarter of an hour.
func (s *Service) Unlock(ctx context.Context, token string, visitor *uuid.UUID, password string) (string, error) {
	var pass string
	wrong := false
	err := s.tx(ctx, func(q *db.Queries) error {
		l, err := s.linked(ctx, q, token, visitor)
		if err != nil {
			return err
		}
		if l.link.PasswordHash == nil {
			pass = s.pass(l.link)
			return nil
		}
		now := s.now()
		if l.link.LockedUntil != nil && l.link.LockedUntil.After(now) {
			return errLocked
		}
		if !passwordMatches(*l.link.PasswordHash, password) {
			// Counted in this transaction, which commits; the refusal is given after it.
			_, err := q.LinkFailed(ctx, db.LinkFailedParams{ItemID: l.link.ItemID, Now: now})
			wrong = true
			return err
		}
		pass = s.pass(l.link)
		return q.LinkOpened(ctx, l.link.ItemID)
	})
	if err == nil && wrong {
		return "", errPassword
	}
	return pass, err
}

// pass is the link's hash and an expiry, sealed with Drive's key: proof that the password was given.
func (s *Service) pass(l db.Link) string {
	b := binary.BigEndian.AppendUint64(append([]byte{}, l.TokenHash...), uint64(s.now().Add(passFor).Unix()))
	return base64.RawURLEncoding.EncodeToString(s.Box.Seal(b, linkContext+"-pass"))
}

func (s *Service) passValid(l db.Link, pass string) bool {
	raw, err := base64.RawURLEncoding.DecodeString(pass)
	if err != nil {
		return false
	}
	b, err := s.Box.Open(raw, linkContext+"-pass")
	if err != nil || len(b) != len(l.TokenHash)+8 || subtle.ConstantTimeCompare(b[:len(l.TokenHash)], l.TokenHash) != 1 {
		return false
	}
	return time.Unix(int64(binary.BigEndian.Uint64(b[len(l.TokenHash):])), 0).After(s.now())
}

// OpenLinked reads a file by its link, with the pass its password gave when it has one.
func (s *Service) OpenLinked(ctx context.Context, token string, visitor *uuid.UUID, pass, byteRange string) (Content, error) {
	q := s.q()
	l, err := s.linked(ctx, q, token, visitor)
	if err != nil {
		return Content{}, err
	}
	if !l.Download {
		return Content{}, errNoDownload
	}
	if l.link.PasswordHash != nil && !s.passValid(l.link, pass) {
		return Content{}, errNeedsPass
	}
	c, err := s.open(ctx, q, l.item, nil, byteRange)
	if err != nil {
		return c, err
	}
	who := uuid.Nil // someone outside, without a name
	if visitor != nil {
		who = *visitor
	}
	if byteRange == "" {
		_ = record(ctx, q, who, "opened_by_link", l.item, jsonOf(map[string]any{"audience": l.Audience}))
	}
	return c, nil
}

// Drive is a Shared Drive as one of its members sees it.
type Drive struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	QuotaBytes  *int64    `json:"quotaBytes"`
	UsedBytes   int64     `json:"usedBytes"`
	Members     int64     `json:"members"`
	Role        string    `json:"role"`
	CreatedAt   time.Time `json:"createdAt"`
	CreatedBy   Person    `json:"createdBy"`
}

func (s *Service) drive(ctx context.Context, q *db.Queries, sp db.Space, r Role) (Drive, error) {
	n, err := q.CountMembers(ctx, sp.ID)
	return Drive{ID: sp.ID, Name: sp.Name, Description: sp.Description, QuotaBytes: sp.QuotaBytes, UsedBytes: sp.UsedBytes, Members: n, Role: r.String(),
		CreatedAt: sp.CreatedAt, CreatedBy: s.person(sp.CreatedBy)}, err
}

// Drives lists the Shared Drives the person is a member of.
func (s *Service) Drives(ctx context.Context, actor uuid.UUID) ([]Drive, error) {
	q := s.q()
	rows, err := q.SharedDrivesOf(ctx, db.SharedDrivesOfParams{PersonID: actor, GroupIds: s.groups(actor)})
	if err != nil {
		return nil, err
	}
	out := make([]Drive, 0, len(rows))
	for _, r := range rows {
		d, err := s.drive(ctx, q, db.Space{ID: r.ID, Kind: r.Kind, Name: r.Name, QuotaBytes: r.QuotaBytes, UsedBytes: r.UsedBytes,
			CreatedAt: r.CreatedAt, CreatedBy: r.CreatedBy, Description: r.Description}, Role(r.Role))
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

// sharedDrive reads a Shared Drive and checks the person's role in it.
func (s *Service) sharedDrive(ctx context.Context, q *db.Queries, actor, id uuid.UUID, need Role) (db.Space, Role, error) {
	sp, err := q.GetSpace(ctx, id)
	if err != nil || sp.Kind != "shared" {
		return sp, None, ErrNotFound
	}
	r, err := s.spaceRole(ctx, q, actor, sp)
	switch {
	case err != nil:
		return sp, r, err
	case r == None:
		return sp, r, ErrNotFound
	case r < need:
		return sp, r, ErrForbidden
	}
	return sp, r, nil
}

// GetDrive tells one Shared Drive to a member.
func (s *Service) GetDrive(ctx context.Context, actor, id uuid.UUID) (Drive, error) {
	q := s.q()
	sp, r, err := s.sharedDrive(ctx, q, actor, id, Viewer)
	if err != nil {
		return Drive{}, err
	}
	return s.drive(ctx, q, sp, r)
}

// DriveParams are what a Shared Drive is called, and its quota (nil: none of its own).
type DriveParams struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	QuotaBytes  *int64 `json:"quotaBytes"`
}

func (p *DriveParams) check() error {
	p.Name, p.Description = strings.TrimSpace(p.Name), strings.TrimSpace(p.Description)
	bad := map[string]string{}
	if p.Name == "" || len([]rune(p.Name)) > 120 {
		bad["name"] = "required"
	}
	if len([]rune(p.Description)) > 500 {
		bad["description"] = "too_long"
	}
	if p.QuotaBytes != nil && *p.QuotaBytes <= 0 {
		bad["quotaBytes"] = "invalid"
	}
	if len(bad) > 0 {
		return httpx.Invalid(bad)
	}
	return nil
}

// CreateDrive makes a Shared Drive, which its maker manages.
func (s *Service) CreateDrive(ctx context.Context, actor uuid.UUID, p DriveParams) (Drive, error) {
	if err := p.check(); err != nil {
		return Drive{}, err
	}
	var out Drive
	err := s.tx(ctx, func(q *db.Queries) error {
		sp, err := q.CreateSharedDrive(ctx, db.CreateSharedDriveParams{ID: newID(), Name: p.Name, Description: p.Description, QuotaBytes: p.QuotaBytes, By: actor})
		if err != nil {
			return err
		}
		if err := q.PutMember(ctx, db.PutMemberParams{SpaceID: sp.ID, Kind: "person", PrincipalID: actor, Role: int16(Manager), By: actor}); err != nil {
			return err
		}
		if out, err = s.drive(ctx, q, sp, Manager); err != nil {
			return err
		}
		return audit(ctx, q, actor, "drive.shared_drive_created", sp.ID, sp.Name, map[string]any{"quotaBytes": p.QuotaBytes})
	})
	return out, err
}

// UpdateDrive changes a Shared Drive's name, description and quota. A quota below what it holds is accepted:
// nothing is removed, but nothing can be added until it is under again.
func (s *Service) UpdateDrive(ctx context.Context, actor, id uuid.UUID, p DriveParams) (Drive, error) {
	if err := p.check(); err != nil {
		return Drive{}, err
	}
	var out Drive
	err := s.tx(ctx, func(q *db.Queries) error {
		if _, _, err := s.sharedDrive(ctx, q, actor, id, Manager); err != nil {
			return err
		}
		sp, err := q.UpdateSharedDrive(ctx, db.UpdateSharedDriveParams{ID: id, Name: p.Name, Description: p.Description, QuotaBytes: p.QuotaBytes})
		if err != nil {
			return err
		}
		out, err = s.drive(ctx, q, sp, Manager)
		return err
	})
	return out, err
}

// DeleteDrive deletes an empty Shared Drive. Files are never deleted with a drive: they are deleted first, one
// by one, through the trash.
func (s *Service) DeleteDrive(ctx context.Context, actor, id uuid.UUID) error {
	return s.tx(ctx, func(q *db.Queries) error {
		if _, _, err := s.sharedDrive(ctx, q, actor, id, Manager); err != nil {
			return err
		}
		sp, err := q.LockSpace(ctx, id)
		if err != nil {
			return err
		}
		n, err := q.SpaceItems(ctx, id)
		if err != nil {
			return err
		}
		if n > 0 || sp.ReservedBytes > 0 {
			return errNotEmpty
		}
		if err := audit(ctx, q, actor, "drive.shared_drive_deleted", sp.ID, sp.Name, nil); err != nil {
			return err
		}
		return q.DeleteSpace(ctx, id)
	})
}

// Member is one line of a Shared Drive's members.
type Member struct {
	Grant
	AddedAt time.Time `json:"addedAt"`
	AddedBy Person    `json:"addedBy"`
}

// Members lists a Shared Drive's members to its members.
func (s *Service) Members(ctx context.Context, actor, id uuid.UUID) ([]Member, error) {
	q := s.q()
	if _, _, err := s.sharedDrive(ctx, q, actor, id, Viewer); err != nil {
		return nil, err
	}
	rows, err := q.Members(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]Member, len(rows))
	for i, m := range rows {
		out[i] = Member{Grant: s.grant(Principal{m.Kind, m.PrincipalID}, Role(m.Role), nil), AddedAt: m.AddedAt, AddedBy: s.person(m.AddedBy)}
	}
	return out, nil
}

// audit notes an event for the organization's audit log, sent to Admin after the transaction commits.
func audit(ctx context.Context, q *db.Queries, actor uuid.UUID, action string, space uuid.UUID, name string, data map[string]any) error {
	b := []byte("{}")
	if data != nil {
		b = []byte(jsonOf(data))
	}
	return q.Audit(ctx, db.AuditParams{ActorID: &actor, Action: action, SpaceID: &space, Name: name, Data: b})
}

// SetMembers adds people and groups to a Shared Drive or changes their role; role None removes them. A drive
// always keeps at least one person, active in the directory, who manages it.
func (s *Service) SetMembers(ctx context.Context, actor, id uuid.UUID, who []Principal, role Role) error {
	if role < None || role > Manager {
		return errBadRole
	}
	if len(who) == 0 || len(who) > 50 {
		return errTooMany
	}
	for _, p := range who {
		if role != None && !s.known(p) {
			return errUnknown
		}
	}
	return s.tx(ctx, func(q *db.Queries) error {
		d, _, err := s.sharedDrive(ctx, q, actor, id, Manager)
		if err != nil {
			return err
		}
		if _, err := q.LockMembers(ctx, id); err != nil {
			return err
		}
		if err := audit(ctx, q, actor, "drive.members_changed", id, d.Name, map[string]any{"who": who, "role": role.String()}); err != nil {
			return err
		}
		for _, p := range who {
			if role == None {
				if _, err := q.DeleteMember(ctx, db.DeleteMemberParams{SpaceID: id, Kind: p.Kind, PrincipalID: p.ID}); err != nil {
					return err
				}
			} else if err := q.PutMember(ctx, db.PutMemberParams{SpaceID: id, Kind: p.Kind, PrincipalID: p.ID, Role: int16(role), By: actor}); err != nil {
				return err
			}
		}
		left, err := q.Members(ctx, id)
		if err != nil {
			return err
		}
		for _, m := range left {
			if p, ok := s.Directory.Person(m.PrincipalID.String()); ok && m.Kind == "person" && Role(m.Role) == Manager && p.Status == "active" {
				return nil
			}
		}
		return errLastManager
	})
}

// GiveAway hands an item of the person's My Drive, with everything inside it, to someone else: it goes to the
// top of their My Drive and counts against their storage, and the giver keeps the role of editor on it.
func (s *Service) GiveAway(ctx context.Context, actor, id, to uuid.UUID) (View, error) {
	if to == actor || !s.known(Principal{"person", to}) || !s.Directory.MayOpen("drive", to.String(), s.now()).Allowed {
		return View{}, errUnknown
	}
	var v View
	err := s.tx(ctx, func(q *db.Queries) error {
		it, _, err := s.item(ctx, q, actor, id, Owner)
		if err != nil {
			return err
		}
		if it.TrashedAt != nil {
			return errInTrash
		}
		if n, err := q.UploadsUnder(ctx, it.ID); err != nil {
			return err
		} else if n > 0 {
			return errBusy
		}
		if err := q.EnsurePersonalSpace(ctx, to); err != nil {
			return err
		}
		// Both spaces locked, always in the same order; the receiver's quota checked like an upload's.
		first, second := it.SpaceID, to
		if strings.Compare(first.String(), second.String()) > 0 {
			first, second = second, first
		}
		if err := q.OrganizationLock(ctx); err != nil {
			return err
		}
		for _, sp := range []uuid.UUID{first, second} {
			if _, err := q.LockSpace(ctx, sp); err != nil {
				return err
			}
		}
		bytes, err := q.SubtreeBytes(ctx, it.ID)
		if err != nil {
			return err
		}
		recv, err := q.GetSpace(ctx, to)
		if err != nil {
			return err
		}
		if limit := s.quota(recv); limit != nil && recv.UsedBytes+recv.ReservedBytes+bytes > *limit {
			return httpx.E(http.StatusInsufficientStorage, "receiver_quota", "There is not enough storage left in their drive.")
		}
		name, err := freeName(ctx, q, to, nil, it.Name, it.Kind == "folder")
		if err != nil {
			return err
		}
		if err := q.MoveSubtree(ctx, db.MoveSubtreeParams{Root: it.ID, SpaceID: to, OwnerID: to, Name: name}); err != nil {
			return err
		}
		if err := q.FreeStorage(ctx, db.FreeStorageParams{ID: it.SpaceID, Bytes: bytes}); err != nil {
			return err
		}
		if err := q.UseStorage(ctx, db.UseStorageParams{ID: to, Reserved: 0, Used: bytes}); err != nil {
			return err
		}
		if err := q.PutShare(ctx, db.PutShareParams{ItemID: it.ID, Kind: "person", PrincipalID: actor, Role: int16(Editor), By: actor}); err != nil {
			return err
		}
		moved, err := q.GetItem(ctx, it.ID)
		if err != nil {
			return err
		}
		if err := record(ctx, q, actor, "given_away", moved, jsonOf(map[string]any{"from": actor, "to": to})); err != nil {
			return err
		}
		v = s.view(moved, Editor, false)
		return nil
	})
	return v, err
}

// DriveActivity lists what happened lately in a Shared Drive, newest first, to its members.
func (s *Service) DriveActivity(ctx context.Context, actor, id uuid.UUID, before *int64) ([]Event, error) {
	q := s.q()
	if _, _, err := s.sharedDrive(ctx, q, actor, id, Viewer); err != nil {
		return nil, err
	}
	rows, err := q.ActivityIn(ctx, db.ActivityInParams{SpaceIds: []uuid.UUID{id}, Before: before, N: 50})
	if err != nil {
		return nil, err
	}
	out := make([]Event, len(rows))
	for i, a := range rows {
		out[i] = Event{ID: a.ID, At: a.At, Actor: s.person(a.ActorID), Action: a.Action, Name: a.Name, Data: a.Data, ItemID: &a.ItemID}
	}
	return out, nil
}
