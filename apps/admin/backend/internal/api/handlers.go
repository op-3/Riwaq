package api

import (
	"encoding/base64"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/directory"
	"riwaq/admin/internal/mail"
	"riwaq/admin/internal/people"
	"riwaq/admin/internal/security"
	"riwaq/common/httpx"
	"riwaq/common/session"
)

const ok, created = http.StatusOK, http.StatusCreated

func (s *Server) me(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	ses := session.From(r.Context())
	httpx.JSON(w, ok, map[string]any{"id": a.ID, "name": ses.Name, "email": ses.Email, "permissions": a.Map(), "trustedNetwork": a.Trusted,
		"freshUntil": a.AuthTime.Add(authz.FreshFor)})
	return nil
}

// Organization

func (s *Server) getOrganization(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Directory.Organization(r.Context(), a)
	return reply(w, ok, v, err)
}

func (s *Server) putOrganization(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in directory.OrganizationInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Directory.SaveOrganization(r.Context(), a, in)
	return reply(w, ok, v, err)
}

func (s *Server) listDepartments(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Directory.Departments(r.Context(), a)
	return reply(w, ok, list{v, int64(len(v))}, err)
}

func (s *Server) createDepartment(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in directory.DepartmentInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Directory.CreateDepartment(r.Context(), a, in)
	return reply(w, created, v, err)
}

func (s *Server) updateDepartment(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in directory.DepartmentInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Directory.UpdateDepartment(r.Context(), a, id, in)
	return reply(w, ok, v, err)
}

func (s *Server) deleteDepartment(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return done(w, s.Directory.DeleteDepartment(r.Context(), a, id))
}

// People

// person leaves out internal columns such as the Keycloak ID.
type person struct {
	ID           uuid.UUID  `json:"id"`
	Email        string     `json:"email"`
	FirstName    string     `json:"firstName"`
	LastName     string     `json:"lastName"`
	JobTitle     string     `json:"jobTitle"`
	DepartmentID *uuid.UUID `json:"departmentId"`
	Status       string     `json:"status"`
	StatusReason string     `json:"statusReason"`
	Source       string     `json:"source"`
	Lang         *string    `json:"lang"`
	QuotaBytes   *int64     `json:"quotaBytes"`
	PhotoVersion int32      `json:"photoVersion"`
	LastSignInAt *time.Time `json:"lastSignInAt"`
	CreatedAt    time.Time  `json:"createdAt"`
	DeletedAt    *time.Time `json:"deletedAt"`
}

func view(u db.User) person {
	return person{u.ID, u.Email, u.FirstName, u.LastName, u.JobTitle, u.DepartmentID, u.Status, u.StatusReason, u.Source, u.Lang, u.QuotaBytes, u.PhotoVersion, u.LastSignInAt, u.CreatedAt, u.DeletedAt}
}

func (s *Server) listPeople(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	q := params(r)
	page, size := q.page()
	f := people.Filter{Search: q.str("search"), Status: q.str("status"), DepartmentID: q.id("departmentId"), RoleID: q.id("roleId"), Page: page, PageSize: size}
	if err := q.err(); err != nil {
		return err
	}
	rows, total, err := s.People.List(r.Context(), a, f)
	return reply(w, ok, list{rows, total}, err)
}

func (s *Server) createPerson(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in people.Input
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	u, err := s.People.Create(r.Context(), a, in)
	return reply(w, created, view(u), err)
}

func (s *Server) getPerson(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	u, err := s.People.Get(r.Context(), a, id)
	if err != nil {
		return err
	}
	jobs, err := s.q.PendingIdentity(r.Context(), id)
	if err != nil {
		return err
	}
	// The error text can name internal addresses, so only the state is shown.
	state := "synced"
	for _, j := range jobs {
		state = "pending"
		if j.LastError != "" && time.Since(j.CreatedAt) > people.MaxJobAge {
			state = "failing"
			break
		}
	}
	inv, err := s.People.Invitation(r.Context(), u.User)
	if err != nil {
		return err
	}
	httpx.JSON(w, ok, struct {
		person
		DepartmentEn *string `json:"departmentEn"`
		DepartmentAr *string `json:"departmentAr"`
		SignInState  string  `json:"signInState"`
		Invitation   any     `json:"invitation"`
	}{view(u.User), u.DepartmentEn, u.DepartmentAr, state, inv})
	return nil
}

func (s *Server) invite(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Days int `json:"days"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	return done(w, s.People.Invite(r.Context(), a, id, in.Days))
}

func (s *Server) inviteNew(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in people.Invitations
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	out, err := s.People.InviteNew(r.Context(), a, in)
	return reply(w, ok, out, err)
}

func (s *Server) importPeople(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in people.ImportIn
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	out, err := s.People.Import(r.Context(), a, in)
	return reply(w, ok, out, err)
}

func (s *Server) getMail(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Mail.Get(r.Context(), a)
	return reply(w, ok, v, err)
}

func (s *Server) putMail(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in mail.Input
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Mail.Save(r.Context(), a, in)
	return reply(w, ok, v, err)
}

func (s *Server) listMailTemplates(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Mail.Templates(r.Context(), a)
	return reply(w, ok, map[string]any{"templates": v}, err)
}

func (s *Server) putMailTemplate(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in mail.Wording
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	return done(w, s.Mail.SaveTemplate(r.Context(), a, chi.URLParam(r, "id"), chi.URLParam(r, "lang"), in))
}

func (s *Server) restoreMailTemplate(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	return done(w, s.Mail.RestoreTemplate(r.Context(), a, chi.URLParam(r, "id"), chi.URLParam(r, "lang")))
}

func (s *Server) testMail(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	return done(w, s.Mail.Test(r.Context(), a))
}

func (s *Server) getAccess(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	u, err := s.People.Get(r.Context(), a, id)
	if err != nil {
		return err
	}
	access, err := s.Directory.PersonAccess(r.Context(), a, u.User)
	return reply(w, ok, access, err)
}

func (s *Server) updatePerson(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in people.Input
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	u, err := s.People.Update(r.Context(), a, id, in)
	return reply(w, ok, view(u), err)
}

func (s *Server) movePerson(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	return done(w, s.People.Move(r.Context(), a, id, chi.URLParam(r, "verb"), in.Reason))
}

func (s *Server) movePeople(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in struct {
		IDs    []uuid.UUID `json:"ids"`
		Reason string      `json:"reason"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.People.MoveMany(r.Context(), a, in.IDs, chi.URLParam(r, "verb"), in.Reason)
	return reply(w, ok, v, err)
}

// Groups

func (s *Server) listGroups(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	q := params(r)
	page, size := q.page()
	f := directory.GroupFilter{Search: q.str("search"), Kind: q.str("kind"), Page: page, PageSize: size}
	if err := q.err(); err != nil {
		return err
	}
	rows, total, err := s.Directory.Groups(r.Context(), a, f)
	return reply(w, ok, list{rows, total}, err)
}

func (s *Server) createGroup(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in directory.GroupInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Directory.CreateGroup(r.Context(), a, in)
	return reply(w, created, v, err)
}

func (s *Server) getGroup(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := s.Directory.Group(r.Context(), a, id)
	return reply(w, ok, v, err)
}

func (s *Server) updateGroup(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in directory.GroupInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Directory.UpdateGroup(r.Context(), a, id, in)
	return reply(w, ok, v, err)
}

func (s *Server) deleteGroup(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return done(w, s.Directory.DeleteGroup(r.Context(), a, id))
}

func (s *Server) listMembers(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	q := params(r)
	page, size := q.page()
	if err := q.err(); err != nil {
		return err
	}
	rows, total, err := s.Directory.Members(r.Context(), a, id, page, size)
	return reply(w, ok, list{rows, total}, err)
}

func (s *Server) addMembers(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Users []uuid.UUID `json:"users"`
		Role  string      `json:"role"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	return done(w, s.Directory.AddMembers(r.Context(), a, id, in.Users, in.Role))
}

func (s *Server) removeMember(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	user, err := pathID(r, "user")
	if err != nil {
		return err
	}
	return done(w, s.Directory.RemoveMember(r.Context(), a, id, user))
}

// Roles

func (s *Server) listRoles(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Directory.Roles(r.Context(), a)
	return reply(w, ok, list{v, int64(len(v))}, err)
}

func (s *Server) getRole(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := s.Directory.Role(r.Context(), a, id)
	return reply(w, ok, v, err)
}

func (s *Server) createRole(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in directory.RoleInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Directory.SaveRole(r.Context(), a, nil, in)
	return reply(w, created, v, err)
}

func (s *Server) updateRole(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in directory.RoleInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Directory.SaveRole(r.Context(), a, &id, in)
	return reply(w, ok, v, err)
}

func (s *Server) deleteRole(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return done(w, s.Directory.DeleteRole(r.Context(), a, id))
}

func (s *Server) listAssignments(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	q := params(r)
	f := db.ListAssignmentsParams{RoleID: q.id("roleId"), UserID: q.id("userId"), GroupID: q.id("groupId")}
	if err := q.err(); err != nil {
		return err
	}
	v, err := s.Directory.Assignments(r.Context(), a, f)
	return reply(w, ok, list{v, int64(len(v))}, err)
}

func (s *Server) assign(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in directory.AssignmentInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Directory.Assign(r.Context(), a, in)
	return reply(w, created, v, err)
}

func (s *Server) unassign(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return done(w, s.Directory.Unassign(r.Context(), a, id))
}

// Audit

type auditEvent struct {
	db.AuditEvent
	Before  rawJSON `json:"before"`
	After   rawJSON `json:"after"`
	Context rawJSON `json:"context"`
}

// rawJSON passes stored JSON through. A plain []byte would be sent as base64.
type rawJSON []byte

func (j rawJSON) MarshalJSON() ([]byte, error) {
	if len(j) == 0 {
		return []byte("null"), nil
	}
	return j, nil
}

// auditFilter reads what the list and the export are narrowed by.
func auditFilter(q *query, reach authz.Reach) db.ListAuditParams {
	var actions []string
	if q.str("group") == "security" { // the changes to how the installation is protected
		actions = security.Changes
	}
	return db.ListAuditParams{Actions: actions, AllDepartments: reach.All, Departments: reach.Departments, ActorID: q.id("actorId"), Action: q.text("action"), Outcome: q.text("outcome"), Search: q.text("search"),
		ResourceType: q.text("resourceType"), ResourceID: q.text("resourceId"), Since: q.time("since"), Until: q.time("until"), App: q.text("app")}
}

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	reach, err := a.Can("audit", authz.View)
	if err != nil {
		return err
	}
	q := params(r)
	size := q.int("pageSize", 50, 100)
	p := auditFilter(q, reach)
	p.PageSize = int32(size + 1)
	if c := q.text("cursor"); c != nil {
		raw, derr := base64.RawURLEncoding.DecodeString(*c)
		at, id, found := strings.Cut(string(raw), "|")
		t, terr := time.Parse(time.RFC3339Nano, at)
		u, uerr := uuid.Parse(id)
		if derr != nil || !found || terr != nil || uerr != nil {
			q.bad["cursor"] = "unknown"
		}
		p.BeforeAt, p.BeforeID = &t, &u
	}
	if err := q.err(); err != nil {
		return err
	}
	rows, err := s.q.ListAudit(r.Context(), p)
	if err != nil {
		return err
	}
	var next *string
	if len(rows) > size {
		rows = rows[:size]
		last := rows[size-1]
		c := base64.RawURLEncoding.EncodeToString([]byte(last.At.UTC().Format(time.RFC3339Nano) + "|" + last.ID.String()))
		next = &c
	}
	items := make([]auditEvent, len(rows))
	for i, e := range rows {
		items[i] = auditEvent{e, e.Before, e.After, e.Context}
	}
	httpx.JSON(w, ok, map[string]any{"items": items, "nextCursor": next})
	return nil
}
