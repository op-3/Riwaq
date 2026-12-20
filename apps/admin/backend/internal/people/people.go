// Package people manages accounts. Admin's database is the source; Keycloak follows through identity jobs.
package people

import (
	"context"
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
)

const area authz.Area = "people"

type Service struct {
	pool *pgxpool.Pool
	q    *db.Queries
	wake chan struct{} // tells the identity worker that there is work
}

func New(pool *pgxpool.Pool) *Service {
	return &Service{pool, db.New(pool), make(chan struct{}, 1)}
}

type Input struct {
	Email        string     `json:"email"`
	FirstName    string     `json:"firstName"`
	LastName     string     `json:"lastName"`
	JobTitle     string     `json:"jobTitle"`
	DepartmentID *uuid.UUID `json:"departmentId"`
	Lang         *string    `json:"lang"`
	QuotaBytes   *int64     `json:"quotaBytes"`
}

// CleanEmail returns the stored form, or false when the address is not complete.
func CleanEmail(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || len(s) > 254 {
		return "", false
	}
	host := s[strings.LastIndexByte(s, '@')+1:]
	return s, strings.Contains(strings.Trim(host, "."), ".") && !strings.HasSuffix(host, ".")
}

// clean also checks. Only someone who was invited by address alone may have no name yet.
func (in *Input) clean(named bool) error {
	bad := map[string]string{}
	var ok bool
	if in.Email, ok = CleanEmail(in.Email); !ok {
		bad["email"] = "incomplete"
	}
	for name, v := range map[string]*string{"firstName": &in.FirstName, "lastName": &in.LastName, "jobTitle": &in.JobTitle} {
		*v = strings.Join(strings.Fields(*v), " ")
		if *v == "" && name != "jobTitle" && named {
			bad[name] = "required"
		} else if len([]rune(*v)) > 100 {
			bad[name] = "too_long"
		}
	}
	if in.Lang != nil && *in.Lang != "en" && *in.Lang != "ar" {
		bad["lang"] = "unknown"
	}
	if in.QuotaBytes != nil && *in.QuotaBytes <= 0 {
		bad["quotaBytes"] = "too_small"
	}
	if len(bad) > 0 {
		return httpx.Invalid(bad)
	}
	return nil
}

// friendly turns constraint violations into field errors.
func friendly(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch pe.ConstraintName {
		case "users_email":
			return httpx.Invalid(map[string]string{"email": "taken"})
		case "users_department_id_fkey":
			return httpx.Invalid(map[string]string{"departmentId": "unknown"})
		}
	}
	return err
}

func (s *Service) tx(ctx context.Context, f func(*db.Queries) error) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return f(s.q.WithTx(tx)) })
	if err == nil {
		s.Nudge()
	}
	return friendly(err)
}

// Nudge makes the worker look for new jobs now instead of within seconds.
func (s *Service) Nudge() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

type Filter struct {
	Search, Status       string
	DepartmentID, RoleID *uuid.UUID
	Page, PageSize       int
}

func opt(s string) *string {
	if s = strings.TrimSpace(s); s == "" {
		return nil
	}
	return &s
}

func (s *Service) List(ctx context.Context, a *authz.Actor, f Filter) ([]db.ListUsersRow, int64, error) {
	reach, err := a.Can(area, authz.View)
	if err != nil {
		return nil, 0, err
	}
	rows, err := s.q.ListUsers(ctx, db.ListUsersParams{AllDepartments: reach.All, Departments: reach.Departments, Search: opt(f.Search), Status: opt(f.Status),
		DepartmentID: f.DepartmentID, RoleID: f.RoleID, PageSize: int32(f.PageSize), Skip: int32((f.Page - 1) * f.PageSize)})
	if err != nil || len(rows) == 0 {
		return rows, 0, err
	}
	return rows, rows[0].Total, nil
}

func (s *Service) Get(ctx context.Context, a *authz.Actor, id uuid.UUID) (db.GetUserRow, error) {
	u, err := s.q.GetUser(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, httpx.ErrNotFound
	} else if err != nil {
		return u, err
	}
	return u, a.CanIn(area, authz.View, u.User.DepartmentID)
}

func (s *Service) Create(ctx context.Context, a *authz.Actor, in Input) (db.User, error) {
	var u db.User
	if err := a.CanIn(area, authz.Create, in.DepartmentID); err != nil {
		return u, outside(err)
	}
	if err := in.clean(true); err != nil {
		return u, err
	}
	err := s.tx(ctx, func(q *db.Queries) (err error) {
		if err := q.LockSuperAdmins(ctx); err != nil {
			return err
		}
		if err := a.CanMoveBetween(ctx, q, in.DepartmentID); err != nil {
			return err
		}
		u, err = q.InsertUser(ctx, db.InsertUserParams{Email: in.Email, FirstName: in.FirstName, LastName: in.LastName, JobTitle: in.JobTitle,
			DepartmentID: in.DepartmentID, Status: "invited", Lang: in.Lang, QuotaBytes: in.QuotaBytes})
		if err != nil {
			return err
		}
		if err := q.AddIdentityJob(ctx, db.AddIdentityJobParams{Kind: "sync_user", UserID: u.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "user.create", Type: "user", ResourceID: u.ID.String(), Resource: u.Name(), After: in})
	})
	return u, err
}

// outside reports a department that the administrator cannot use as a field problem.
func outside(err error) error {
	if err == httpx.ErrNotFound {
		return httpx.Invalid(map[string]string{"departmentId": "outside_your_area"})
	}
	return err
}

func same(a, b *uuid.UUID) bool { return a == b || (a != nil && b != nil && *a == *b) }

// lock loads the person for a change and applies the rules that protect stronger administrators.
func (s *Service) lock(ctx context.Context, q *db.Queries, a *authz.Actor, id uuid.UUID, action authz.Action) (db.User, error) {
	u, err := q.LockUser(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, httpx.ErrNotFound
	} else if err != nil {
		return u, err
	}
	if err := a.CanIn(area, action, u.DepartmentID); err != nil {
		return u, err
	}
	if id == a.ID {
		return u, nil
	}
	return u, a.CanAffect(ctx, q, id)
}

func (s *Service) Update(ctx context.Context, a *authz.Actor, id uuid.UUID, in Input) (db.User, error) {
	var out db.User
	if err := in.clean(false); err != nil {
		return out, err
	}
	err := s.tx(ctx, func(q *db.Queries) error {
		if err := q.LockSuperAdmins(ctx); err != nil {
			return err
		}
		u, err := s.lock(ctx, q, a, id, authz.Change)
		if err != nil {
			return err
		}
		if u.Status == "deleted" {
			return httpx.ErrNotFound
		}
		if u.FirstName != "" || u.LastName != "" || in.FirstName != "" || in.LastName != "" {
			if err := in.clean(true); err != nil {
				return err
			}
		}
		if u.Source == "directory" && (in.Email != u.Email || in.FirstName != u.FirstName || in.LastName != u.LastName) {
			return httpx.E(http.StatusConflict, "managed_by_directory", "Name and email come from the connected directory.")
		}
		if err := a.CanIn(area, authz.Change, in.DepartmentID); err != nil { // Moving someone needs both ends.
			return outside(err)
		}
		moved := !same(u.DepartmentID, in.DepartmentID)
		if moved {
			// A department can carry roles, through "own department" permissions and through group rules.
			if err := a.CanAffect(ctx, q, id); err != nil {
				return err
			}
			if err := a.CanMoveBetween(ctx, q, u.DepartmentID, in.DepartmentID); err != nil {
				return err
			}
		}
		out, err = q.UpdateUser(ctx, db.UpdateUserParams{ID: id, Email: in.Email, FirstName: in.FirstName, LastName: in.LastName, JobTitle: in.JobTitle,
			DepartmentID: in.DepartmentID, Lang: in.Lang, QuotaBytes: in.QuotaBytes})
		if err != nil {
			return err
		}
		if in.Email != u.Email && u.LastSignInAt == nil && u.Status != "active" {
			// A link may already be in the wrong mailbox. Links belong to the Keycloak account, so a new account ends them.
			if err := q.DropInvitations(ctx, id); err != nil {
				return err
			}
			if err := q.AddIdentityJob(ctx, db.AddIdentityJobParams{Kind: "delete_user", UserID: id}); err != nil {
				return err
			}
		}
		if err := q.AddIdentityJob(ctx, db.AddIdentityJobParams{Kind: "sync_user", UserID: id}); err != nil {
			return err
		}
		if moved {
			if err := authz.KeepSuperAdmin(ctx, q); err != nil {
				return err
			}
		}
		before := Input{u.Email, u.FirstName, u.LastName, u.JobTitle, u.DepartmentID, u.Lang, u.QuotaBytes}
		return audit.Write(ctx, q, a, audit.Event{Action: "user.update", Type: "user", ResourceID: id.String(), Resource: out.Name(), Before: before, After: in})
	})
	return out, err
}

var transitions = map[string]struct {
	from   []string
	to     string
	perm   authz.Action
	needed bool // a reason is required
}{
	"suspend":    {[]string{"active", "invited"}, "suspended", authz.Change, true},
	"reactivate": {[]string{"suspended"}, "active", authz.Change, false},
	"delete":     {[]string{"active", "invited", "suspended"}, "deleted", authz.Delete, false},
	"restore":    {[]string{"deleted"}, "suspended", authz.Delete, false}, // Someone must then reactivate it on purpose.
}

// Move changes the account's state: suspend, reactivate, delete or restore.
func (s *Service) Move(ctx context.Context, a *authz.Actor, id uuid.UUID, verb, reason string) error {
	t, ok := transitions[verb]
	if !ok {
		return httpx.ErrNotFound
	}
	if _, err := a.Can(area, t.perm); err != nil { // Permission first, so a refusal is recorded as one.
		return err
	}
	reason = strings.TrimSpace(reason)
	if t.needed && reason == "" {
		return httpx.Invalid(map[string]string{"reason": "required"})
	}
	if id == a.ID {
		return httpx.E(http.StatusConflict, "yourself", "You can't do this to your own account.")
	}
	return s.tx(ctx, func(q *db.Queries) error {
		if err := q.LockSuperAdmins(ctx); err != nil {
			return err
		}
		u, err := s.lock(ctx, q, a, id, t.perm)
		if err != nil {
			return err
		}
		allowed := false
		for _, f := range t.from {
			allowed = allowed || f == u.Status
		}
		if !allowed {
			return httpx.E(http.StatusConflict, "wrong_state", "The account has changed. Reload the page.")
		}
		if verb == "reactivate" && u.LeftDirectoryAt != nil {
			return httpx.E(http.StatusConflict, "left_directory", "This person is no longer in the connected directory.")
		}
		if verb == "delete" {
			managed, err := q.ManagedGroups(ctx, id)
			if err != nil {
				return err
			}
			if len(managed) > 0 {
				return httpx.E(http.StatusConflict, "manages_groups", managed[0].Name)
			}
		}
		to := t.to
		if verb == "reactivate" && u.LastSignInAt == nil && u.Source == "local" {
			to = "invited" // Never signed in, so the invitation still has to be accepted.
		}
		if err := q.SetUserStatus(ctx, db.SetUserStatusParams{ID: id, Status: to, Reason: reason}); err != nil {
			return err
		}
		if err := authz.KeepSuperAdmin(ctx, q); err != nil {
			return err
		}
		for _, kind := range []string{"sync_user", "end_sessions"} {
			if err := q.AddIdentityJob(ctx, db.AddIdentityJobParams{Kind: kind, UserID: id}); err != nil {
				return err
			}
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "user." + verb, Type: "user", ResourceID: id.String(), Resource: u.Name(),
			Before: map[string]string{"status": u.Status}, After: map[string]string{"status": to, "reason": reason}})
	})
}

// MaxJobAge is when a waiting identity change is reported as a problem.
const MaxJobAge = 5 * time.Minute
