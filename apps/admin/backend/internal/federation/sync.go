package federation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/keycloak"
	"riwaq/common/session"
)

const syncLimit = 30 * time.Minute

func (s *Service) wakeUp() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run synchronizes every directory when it is due, until ctx ends. Several instances may run at the same time.
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		d, err := s.q.NextDirectory(ctx)
		if err == nil {
			s.run(ctx, d)
			continue
		}
		if !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
			slog.ErrorContext(ctx, "directories", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.wake:
		}
	}
}

func (s *Service) run(ctx context.Context, d db.Directory) {
	c, cancel := context.WithTimeout(ctx, syncLimit)
	defer cancel()
	err := s.sync(c, d)
	if ctx.Err() != nil {
		return
	}
	reason := ""
	if err != nil {
		slog.WarnContext(ctx, "directory not synchronized", "directory", d.ID, "error", err)
		reason = "failed"
		var e *keycloak.ErrDirectory
		if errors.As(err, &e) {
			reason = e.Reason
		} else if errors.Is(err, authz.ErrLastSuperAdmin) {
			reason = "last_super_admin"
		}
	}
	if err := s.q.DirectoryEnded(ctx, db.DirectoryEndedParams{ID: d.ID, LastError: reason}); err != nil {
		slog.ErrorContext(ctx, "directories", "error", err)
	}
}

// tooMany tells an ordinary departure from a mistake, such as a wrong base DN or an empty copy of the directory.
func tooMany(missing, known int) bool {
	return missing > 0 && missing == known && known > 1 || missing > 5 && missing*5 > known
}

func (s *Service) sync(ctx context.Context, d db.Directory) error {
	// Keycloak reports an unreachable directory as an empty result, so ask for the reason first.
	if err := s.kc.TestDirectory(ctx, d.KeycloakID, keycloak.Directory{Host: d.Host, Port: int(d.Port), TLS: d.Tls, BindDN: d.BindDn}); err != nil {
		return err
	}
	result, err := s.kc.SyncDirectory(ctx, d.KeycloakID)
	if err != nil {
		return err
	}
	found, err := s.kc.DirectoryUsers(ctx, d.KeycloakID)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := q.LockSuperAdmins(ctx); err != nil {
			return err
		}
		if _, err := q.LockDirectory(ctx, d.ID); err != nil {
			return err
		}
		known, err := q.DirectoryPeople(ctx, &d.ID)
		if err != nil {
			return err
		}
		im := importer{q: q, d: d, rows: map[string]db.User{}, skipped: result.Failed}
		for _, u := range known {
			im.rows[*u.DirectoryEntry] = u
		}
		if d.UpdatedBy != nil {
			// Departments and groups can carry roles. The person who set this up can't hand out more than they have.
			if im.actor, err = authz.Load(ctx, q, authz.Actor{ID: *d.UpdatedBy, AuthTime: time.Now(), Trusted: true}); err != nil {
				return err
			}
		}
		people := map[uuid.UUID][]string{}
		for _, f := range found {
			u, err := im.person(ctx, f)
			if err != nil {
				return fmt.Errorf("directory entry: %w", err)
			}
			if u != nil && u.Status != "deleted" {
				people[u.ID] = f.Groups
			}
		}
		missing, err := im.leave(ctx, found)
		if err != nil {
			return err
		}
		seen, refused, err := im.groups(ctx, people)
		if err != nil {
			return err
		}
		if err := authz.KeepSuperAdmin(ctx, q); err != nil {
			return err
		}
		if im.added+im.changed+im.left+im.returned+im.joined+im.parted > 0 {
			if err := s.record(ctx, q, nil, "directory.synced", d.ID, d.Name, nil, nil, map[string]any{"added": im.added, "changed": im.changed, "suspended": im.left, "returned": im.returned, "joinedGroups": im.joined, "leftGroups": im.parted}); err != nil {
				return err
			}
		}
		return q.DirectorySynced(ctx, db.DirectorySyncedParams{ID: d.ID, Skipped: int32(im.skipped), Missing: int32(missing), SeenGroups: seen, GroupsRefused: int32(refused)})
	})
	if err != nil {
		return err
	}
	s.nudge()
	return nil
}

type importer struct {
	q                                       *db.Queries
	d                                       db.Directory
	rows                                    map[string]db.User // by directory entry
	actor                                   *authz.Actor
	departments                             map[string]*uuid.UUID
	added, changed, left, returned, skipped int
	joined, parted                          int // group memberships
}

// person creates or updates one person. It returns nil when the entry can't become one.
func (im *importer) person(ctx context.Context, f keycloak.DirectoryUser) (*db.User, error) {
	at, err := mail.ParseAddress(f.Email)
	if f.EntryID == "" || err != nil || at.Address != f.Email || len(f.Email) > 254 {
		im.skipped++
		return nil, nil
	}
	u, known := im.rows[f.EntryID]
	if !known || u.Email != f.Email {
		// An address in use stays with its owner. A directory never takes over an account that it did not create.
		if _, err := im.q.EmailOwner(ctx, f.Email); err == nil {
			im.skipped++
			if known {
				return &u, nil
			}
			return nil, nil
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}
	cut := func(v string) string { r := []rune(v); return strings.TrimSpace(string(r[:min(len(r), 100)])) }
	f.FirstName, f.LastName, f.Title, f.Phone = cut(f.FirstName), cut(f.LastName), cut(f.Title), cut(f.Phone)
	if !known {
		department, err := im.department(ctx, f.Department, nil, nil)
		if err != nil {
			return nil, err
		}
		id, err := uuid.Parse(session.DirectoryUserID(im.d.KeycloakID, f.EntryID))
		if err != nil {
			return nil, err
		}
		u, err := im.q.InsertDirectoryUser(ctx, db.InsertDirectoryUserParams{ID: id, Email: f.Email, FirstName: f.FirstName, LastName: f.LastName, JobTitle: f.Title, Phone: f.Phone, DepartmentID: department,
			DirectoryID: &im.d.ID, DirectoryEntry: &f.EntryID, KeycloakID: &f.ID})
		im.added++
		return &u, err
	}
	next := u
	next.Email, next.FirstName, next.LastName, next.KeycloakID = f.Email, f.FirstName, f.LastName, &f.ID
	if f.Title != "" {
		next.JobTitle = f.Title
	}
	if f.Phone != "" {
		next.Phone = f.Phone
	}
	if next.DepartmentID, err = im.department(ctx, f.Department, u.DepartmentID, &u.ID); err != nil {
		return nil, err
	}
	same := func(a, b *uuid.UUID) bool { return a == b || a != nil && b != nil && *a == *b }
	if next.Email != u.Email || next.FirstName != u.FirstName || next.LastName != u.LastName || next.JobTitle != u.JobTitle || next.Phone != u.Phone || !same(next.DepartmentID, u.DepartmentID) || u.KeycloakID == nil || *u.KeycloakID != f.ID {
		im.changed++
		if err := im.q.UpdateDirectoryUser(ctx, db.UpdateDirectoryUserParams{ID: u.ID, Email: next.Email, FirstName: next.FirstName, LastName: next.LastName, JobTitle: next.JobTitle, Phone: next.Phone,
			DepartmentID: next.DepartmentID, KeycloakID: next.KeycloakID}); err != nil {
			return nil, err
		}
	}
	if u.LeftDirectoryAt != nil && u.Status != "deleted" {
		im.returned++
		next.Status = "active"
		if err := im.q.ReturnToDirectory(ctx, u.ID); err != nil {
			return nil, err
		}
		if err := im.q.AddIdentityJob(ctx, db.AddIdentityJobParams{Kind: "sync_user", UserID: u.ID}); err != nil {
			return nil, err
		}
	}
	return &next, nil
}

// department finds the department with this name in either language. Anything unclear keeps the current one.
func (im *importer) department(ctx context.Context, name string, current, person *uuid.UUID) (*uuid.UUID, error) {
	if im.actor == nil || !im.d.UseDepartments || name == "" {
		return current, nil
	}
	want, seen := im.departments[name]
	if !seen {
		rows, err := im.q.DepartmentNames(ctx, name)
		if err != nil {
			return nil, err
		}
		n := 0
		for _, r := range rows {
			if r.Asked != "" && (r.En == r.Asked || r.Ar == r.Asked) {
				want = &r.ID
				n++
			}
		}
		if n != 1 {
			want = nil
		}
		if im.departments == nil {
			im.departments = map[string]*uuid.UUID{}
		}
		im.departments[name] = want
	}
	if want == nil || current != nil && *current == *want {
		return current, nil
	}
	if person != nil && im.actor.CanAffect(ctx, im.q, *person) != nil || im.actor.CanMoveBetween(ctx, im.q, current, want) != nil {
		return current, nil
	}
	return want, nil
}

// leave suspends people whose entry is gone and returns how many were left alone.
func (im *importer) leave(ctx context.Context, found []keycloak.DirectoryUser) (int, error) {
	here := map[string]bool{}
	for _, f := range found {
		here[f.EntryID] = true
	}
	var gone []db.User
	open := 0
	for entry, u := range im.rows {
		if u.Status != "active" && u.Status != "invited" {
			continue
		}
		open++
		if !here[entry] {
			gone = append(gone, u)
		}
	}
	if !im.d.SuspendMissing || tooMany(len(gone), open) && !im.d.ConfirmMissing {
		return len(gone), nil
	}
	for _, u := range gone {
		im.left++
		if err := im.q.LeaveDirectory(ctx, u.ID); err != nil {
			return 0, err
		}
		if err := im.q.AddIdentityJob(ctx, db.AddIdentityJobParams{Kind: "end_sessions", UserID: u.ID}); err != nil {
			return 0, err
		}
	}
	return 0, nil
}

// groups makes the mapped groups in Riwaq follow the groups of the directory. people holds, for everyone the directory
// still has, the groups that list them. It returns the groups that were seen and how many mappings could not be applied.
func (im *importer) groups(ctx context.Context, people map[uuid.UUID][]string) (seen []string, refused int, err error) {
	seen = []string{}
	names := map[string]string{} // by key
	keys := map[uuid.UUID]map[string]bool{}
	for user, dns := range people {
		keys[user] = map[string]bool{}
		for _, dn := range dns {
			k := dnKey(dn)
			keys[user][k], names[k] = true, dn
		}
	}
	for _, dn := range names {
		seen = append(seen, dn)
	}
	slices.Sort(seen)
	seen = seen[:min(len(seen), 500)]

	mappings, err := im.q.DirectoryGroups(ctx, im.d.ID)
	if err != nil {
		return nil, 0, err
	}
	type pair struct{ group, user uuid.UUID }
	wanted, mapped, skip := map[pair]bool{}, map[uuid.UUID]bool{}, map[uuid.UUID]bool{}
	for _, m := range mappings {
		if !mapped[m.GroupID] {
			mapped[m.GroupID] = true
			g, err := im.q.LockGroup(ctx, m.GroupID)
			if err != nil {
				return nil, 0, err
			}
			// Left as it is, in both directions, when the administrator who saved the mapping may no longer fill this group.
			skip[m.GroupID] = im.actor == nil || g.Kind != "manual" || im.actor.CanIn("groups", authz.Change, g.DepartmentID) != nil || im.actor.CanJoin(ctx, im.q, g.ID) != nil
		}
		if skip[m.GroupID] {
			refused++
			continue
		}
		for user, k := range keys {
			if k[m.DnKey] {
				wanted[pair{m.GroupID, user}] = true
			}
		}
	}
	current, err := im.q.DirectoryMembers(ctx, &im.d.ID)
	if err != nil {
		return nil, 0, err
	}
	for _, c := range current {
		p := pair{c.GroupID, c.UserID}
		if wanted[p] {
			delete(wanted, p)
		} else if !skip[c.GroupID] { // Also when the mapping itself is gone.
			im.parted++
			if err := im.q.RemoveDirectoryMember(ctx, db.RemoveDirectoryMemberParams{GroupID: c.GroupID, UserID: c.UserID, DirectoryID: &im.d.ID}); err != nil {
				return nil, 0, err
			}
		}
	}
	for p := range wanted {
		n, err := im.q.AddDirectoryMember(ctx, db.AddDirectoryMemberParams{GroupID: p.group, UserID: p.user, DirectoryID: &im.d.ID})
		if err != nil {
			return nil, 0, err
		}
		im.joined += int(n)
	}
	return seen, refused, nil
}
