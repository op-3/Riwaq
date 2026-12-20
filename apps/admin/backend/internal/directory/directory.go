// Package directory manages the organization, its departments, groups and roles.
package directory

import (
	"context"
	"errors"
	"net/http"
	"slices"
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

type Service struct {
	pool *pgxpool.Pool
	q    *db.Queries
}

func New(pool *pgxpool.Pool) *Service { return &Service{pool, db.New(pool)} }

var constraints = map[string]*httpx.Error{
	"groups_name":                         httpx.Invalid(map[string]string{"name": "taken"}),
	"groups_department_id_fkey":           httpx.Invalid(map[string]string{"departmentId": "unknown"}),
	"departments_parent_id_fkey":          httpx.Invalid(map[string]string{"parentId": "unknown"}),
	"role_assignments_once":               httpx.E(http.StatusConflict, "already_assigned", "This role is already assigned here."),
	"role_assignments_department_id_fkey": httpx.Invalid(map[string]string{"departmentId": "unknown"}),
}

// tx serializes changes to the structure. They are rare, and the checks for loops, privilege
// escalation and the last super administrator all need a stable picture.
func (s *Service) tx(ctx context.Context, f func(*db.Queries) error) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := q.LockSuperAdmins(ctx); err != nil {
			return err
		}
		return f(q)
	})
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		if e, ok := constraints[pe.ConstraintName]; ok {
			return e
		}
	}
	return err
}

func missing(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.ErrNotFound
	}
	return err
}

// asField reports a record outside the actor's reach next to the field that named it.
func asField(err error, field string) error {
	if err == httpx.ErrNotFound {
		return httpx.Invalid(map[string]string{field: "outside_your_area"})
	}
	return err
}

func tidy(s string) string { return strings.Join(strings.Fields(s), " ") }

func text(bad map[string]string, field, v string, required bool, limit int) {
	if v == "" && required {
		bad[field] = "required"
	} else if len([]rune(v)) > limit {
		bad[field] = "too_long"
	}
}

func quota(bad map[string]string, v *int64) {
	if v != nil && *v <= 0 {
		bad["quotaBytes"] = "too_small"
	}
}

func problems(bad map[string]string) error {
	if len(bad) > 0 {
		return httpx.Invalid(bad)
	}
	return nil
}

func same(a, b *uuid.UUID) bool { return a == b || (a != nil && b != nil && *a == *b) }

type OrganizationInput struct {
	NameEn       string `json:"nameEn"`
	NameAr       string `json:"nameAr"`
	LegalName    string `json:"legalName"`
	Domain       string `json:"domain"`
	SupportEmail string `json:"supportEmail"`
	DefaultLang  string `json:"defaultLang"`
	TimeZone     string `json:"timeZone"`
	QuotaBytes   *int64 `json:"quotaBytes"`
}

func (s *Service) Organization(ctx context.Context, a *authz.Actor) (db.Organization, error) {
	if _, err := a.Can("organization", authz.View); err != nil {
		return db.Organization{}, err
	}
	o, err := s.q.GetOrganization(ctx)
	return o, missing(err)
}

func (s *Service) SaveOrganization(ctx context.Context, a *authz.Actor, in OrganizationInput) (db.Organization, error) {
	var out db.Organization
	if r, err := a.Can("organization", authz.Change); err != nil {
		return out, err
	} else if !r.All {
		return out, httpx.ErrForbidden
	}
	in.NameEn, in.NameAr, in.LegalName = tidy(in.NameEn), tidy(in.NameAr), tidy(in.LegalName)
	bad := map[string]string{}
	text(bad, "nameEn", in.NameEn, true, 100)
	text(bad, "nameAr", in.NameAr, true, 100)
	text(bad, "legalName", in.LegalName, false, 200)
	text(bad, "domain", in.Domain, false, 253)
	text(bad, "supportEmail", in.SupportEmail, false, 254)
	quota(bad, in.QuotaBytes)
	if in.DefaultLang != "en" && in.DefaultLang != "ar" {
		bad["defaultLang"] = "unknown"
	}
	if _, err := time.LoadLocation(in.TimeZone); err != nil || in.TimeZone == "" || in.TimeZone == "Local" {
		bad["timeZone"] = "unknown"
	}
	if err := problems(bad); err != nil {
		return out, err
	}
	err := s.tx(ctx, func(q *db.Queries) error {
		var before any
		old, err := q.GetOrganization(ctx)
		if err == nil {
			before = old
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if out, err = q.SaveOrganization(ctx, db.SaveOrganizationParams(in)); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "organization.update", Type: "organization", Resource: out.NameEn, Before: before, After: out})
	})
	return out, err
}

type DepartmentInput struct {
	NameEn     string     `json:"nameEn"`
	NameAr     string     `json:"nameAr"`
	ParentID   *uuid.UUID `json:"parentId"`
	ManagerID  *uuid.UUID `json:"managerId"`
	QuotaBytes *int64     `json:"quotaBytes"`
}

func (in *DepartmentInput) clean() error {
	in.NameEn, in.NameAr = tidy(in.NameEn), tidy(in.NameAr)
	bad := map[string]string{}
	text(bad, "nameEn", in.NameEn, true, 100)
	text(bad, "nameAr", in.NameAr, true, 100)
	quota(bad, in.QuotaBytes)
	return problems(bad)
}

func (s *Service) Departments(ctx context.Context, a *authz.Actor) ([]db.ListDepartmentsRow, error) {
	r, err := a.Can("organization", authz.View)
	if err != nil { // Choosing a department is part of managing people.
		if r, err = a.Can("people", authz.View); err != nil {
			return nil, err
		}
	}
	return s.q.ListDepartments(ctx, db.ListDepartmentsParams{AllDepartments: r.All, Departments: r.Departments})
}

// visible loads people and fails when one of them is missing or outside the actor's view.
func visible(ctx context.Context, q *db.Queries, a *authz.Actor, ids []uuid.UUID) ([]db.User, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	people, err := q.UsersByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	found := map[uuid.UUID]bool{}
	for _, p := range people {
		if err := a.CanIn("people", authz.View, p.DepartmentID); err != nil {
			return nil, err
		}
		found[p.ID] = true
	}
	for _, id := range ids {
		if !found[id] {
			return nil, httpx.ErrNotFound
		}
	}
	return people, nil
}

func checkManager(ctx context.Context, q *db.Queries, a *authz.Actor, id *uuid.UUID) error {
	if id == nil {
		return nil
	}
	_, err := visible(ctx, q, a, []uuid.UUID{*id})
	return asField(err, "managerId")
}

func (s *Service) CreateDepartment(ctx context.Context, a *authz.Actor, in DepartmentInput) (db.Department, error) {
	var out db.Department
	if err := a.CanIn("organization", authz.Create, in.ParentID); err != nil {
		return out, asField(err, "parentId")
	}
	if err := in.clean(); err != nil {
		return out, err
	}
	err := s.tx(ctx, func(q *db.Queries) (err error) {
		if err := checkManager(ctx, q, a, in.ManagerID); err != nil {
			return err
		}
		if out, err = q.InsertDepartment(ctx, db.InsertDepartmentParams(in)); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "department.create", Type: "department", ResourceID: out.ID.String(), Resource: out.NameEn, After: in})
	})
	return out, err
}

func (s *Service) UpdateDepartment(ctx context.Context, a *authz.Actor, id uuid.UUID, in DepartmentInput) (db.Department, error) {
	var out db.Department
	if err := a.CanIn("organization", authz.Change, &id); err != nil {
		return out, err
	}
	if err := in.clean(); err != nil {
		return out, err
	}
	err := s.tx(ctx, func(q *db.Queries) error {
		old, err := q.GetDepartment(ctx, id)
		if err != nil {
			return missing(err)
		}
		if !same(old.ManagerID, in.ManagerID) {
			if err := checkManager(ctx, q, a, in.ManagerID); err != nil {
				return err
			}
		}
		if !same(old.ParentID, in.ParentID) {
			for _, p := range []*uuid.UUID{old.ParentID, in.ParentID} {
				if err := a.CanIn("organization", authz.Change, p); err != nil {
					return asField(err, "parentId")
				}
			}
			if in.ParentID != nil {
				below, err := q.DepartmentTree(ctx, []uuid.UUID{id})
				if err != nil {
					return err
				}
				if slices.Contains(below, *in.ParentID) {
					return httpx.Invalid(map[string]string{"parentId": "loop"})
				}
				if err := a.CanPlaceUnder(ctx, q, id, *in.ParentID); err != nil {
					return err
				}
			}
		}
		out, err = q.UpdateDepartment(ctx, db.UpdateDepartmentParams{ID: id, NameEn: in.NameEn, NameAr: in.NameAr, ParentID: in.ParentID, ManagerID: in.ManagerID, QuotaBytes: in.QuotaBytes})
		if err != nil {
			return err
		}
		if old.NameEn != out.NameEn { // Keycloak holds a copy of the name for each person, for connected apps.
			if err := q.SyncDepartmentPeople(ctx, &id); err != nil {
				return err
			}
		}
		before := DepartmentInput{old.NameEn, old.NameAr, old.ParentID, old.ManagerID, old.QuotaBytes}
		return audit.Write(ctx, q, a, audit.Event{Action: "department.update", Type: "department", ResourceID: id.String(), Resource: out.NameEn, Before: before, After: in})
	})
	return out, err
}

func (s *Service) DeleteDepartment(ctx context.Context, a *authz.Actor, id uuid.UUID) error {
	if err := a.CanIn("organization", authz.Delete, &id); err != nil {
		return err
	}
	return s.tx(ctx, func(q *db.Queries) error {
		old, err := q.GetDepartment(ctx, id)
		if err != nil {
			return missing(err)
		}
		if n, err := q.CountDepartmentPeople(ctx, &id); err != nil {
			return err
		} else if n > 0 {
			return httpx.E(http.StatusConflict, "department_has_people", "Move the people in this department first.")
		}
		err = q.DeleteDepartment(ctx, id)
		var pe *pgconn.PgError
		if errors.As(err, &pe) && (pe.Code == "23503" || pe.Code == "23001") {
			return httpx.E(http.StatusConflict, "department_in_use", "Sub-departments, groups or roles still use this department.")
		} else if err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "department.delete", Type: "department", ResourceID: id.String(), Resource: old.NameEn, Before: old})
	})
}
