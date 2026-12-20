// Package setup creates the organization and the first super administrator, once.
package setup

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/db"
	"riwaq/admin/internal/keycloak"
	"riwaq/admin/internal/people"
)

// Input arrives on standard input, so the password never shows up in a process list or a log.
type Input struct {
	OrganizationEn string `json:"organizationEn"`
	OrganizationAr string `json:"organizationAr"`
	Domain         string `json:"domain"`
	Lang           string `json:"lang"`
	TimeZone       string `json:"timeZone"`
	FirstName      string `json:"firstName"`
	LastName       string `json:"lastName"`
	Email          string `json:"email"`
	Password       string `json:"password"`
}

var ErrDone = errors.New("setup: this installation already has a super administrator")

func (in *Input) clean() error {
	email, ok := people.CleanEmail(in.Email)
	if !ok {
		return errors.New("setup: the email address is not complete")
	}
	in.Email = email
	if in.OrganizationEn == "" || in.OrganizationAr == "" || in.FirstName == "" || in.LastName == "" || in.Password == "" {
		return errors.New("setup: organization names, first name, last name and password are required")
	}
	if in.Lang != "en" && in.Lang != "ar" {
		return errors.New("setup: the language must be en or ar")
	}
	if _, err := time.LoadLocation(in.TimeZone); err != nil || in.TimeZone == "" || in.TimeZone == "Local" {
		return errors.New("setup: unknown time zone")
	}
	return nil
}

// OwnerID is the same on every try, so a crash between Keycloak and the database is repaired by
// running setup again.
func OwnerID(email string) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte("riwaq:owner:"+email))
}

// Run can be repeated after a failure. The database commits last, so an error leaves at most an
// unused Keycloak account that the next run finds again.
func Run(ctx context.Context, pool *pgxpool.Pool, kc *keycloak.Client, in Input) error {
	if err := in.clean(); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if err := q.LockSuperAdmins(ctx); err != nil {
			return err
		}
		if n, err := q.CountSuperAdmins(ctx); err != nil {
			return err
		} else if n > 0 {
			return ErrDone
		}
		if _, err := q.SaveOrganization(ctx, db.SaveOrganizationParams{NameEn: in.OrganizationEn, NameAr: in.OrganizationAr, Domain: in.Domain, DefaultLang: in.Lang, TimeZone: in.TimeZone}); err != nil {
			return err
		}
		u, err := q.InsertOwner(ctx, db.InsertOwnerParams{ID: OwnerID(in.Email), Email: in.Email, FirstName: in.FirstName, LastName: in.LastName, Lang: &in.Lang})
		if err != nil {
			return err
		}
		if err := q.AssignSuperAdmin(ctx, &u.ID); err != nil {
			return err
		}
		if err := q.InsertAudit(ctx, db.InsertAuditParams{App: "admin", ActorID: &u.ID, ActorName: in.FirstName + " " + in.LastName, Action: "organization.setup", ResourceType: "organization",
			ResourceName: in.OrganizationEn, Outcome: "ok", Context: []byte("{}")}); err != nil {
			return err
		}
		id, err := kc.SyncUser(ctx, keycloak.Person{RiwaqID: u.ID.String(), Email: u.Email, FirstName: u.FirstName, LastName: u.LastName, Lang: in.Lang, Enabled: true})
		if err != nil {
			return err
		}
		if err := kc.SetPassword(ctx, id, in.Password); err != nil {
			// Otherwise a second try with another address would leave this account behind.
			return errors.Join(err, kc.DeleteUser(context.WithoutCancel(ctx), id))
		}
		return q.SetKeycloakID(ctx, db.SetKeycloakIDParams{ID: u.ID, KeycloakID: &id})
	})
}
