package directory_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/authz"
	. "riwaq/admin/internal/directory"
	"riwaq/admin/internal/people"
	"riwaq/admin/internal/testdb"
	"riwaq/common/httpx"
)

func code(err error) string {
	var e *httpx.Error
	if errors.As(err, &e) {
		for k, v := range e.Fields {
			return k + ":" + v
		}
		return e.Code
	}
	if err != nil {
		return err.Error()
	}
	return "ok"
}

type world struct {
	t              *testing.T
	pool           *pgxpool.Pool
	s              *Service
	root           uuid.UUID
	dep            map[string]uuid.UUID
	rootFresh      *authz.Actor
	roleID, people map[string]uuid.UUID
}

func (w *world) actor(id uuid.UUID) *authz.Actor {
	return testdb.Actor(w.t, w.pool, authz.Actor{ID: id, Name: "Tester", AuthTime: time.Now()})
}

func (w *world) expect(what, want string, err error) {
	w.t.Helper()
	if got := code(err); got != want {
		w.t.Errorf("%s: got %s, want %s", what, got, want)
	}
}

func ptr[T any](v T) *T { return &v }

func setup(t *testing.T) *world {
	w := &world{t: t, pool: testdb.New(t), dep: map[string]uuid.UUID{}, roleID: map[string]uuid.UUID{}, people: map[string]uuid.UUID{}}
	w.s = New(w.pool)
	ctx := context.Background()
	w.root = testdb.Admin(t, w.pool, "root@x.example", "super_admin", nil)
	w.rootFresh = w.actor(w.root)
	for _, n := range []string{"Planning", "Finance"} {
		d, err := w.s.CreateDepartment(ctx, w.rootFresh, DepartmentInput{NameEn: n, NameAr: n})
		if err != nil {
			t.Fatal(err)
		}
		w.dep[n] = d.ID
	}
	rows, err := w.s.Roles(ctx, w.rootFresh)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		w.roleID[*r.Key] = r.ID
	}
	return w
}

// Every indirect way to a role must be as hard as being given the role.
func TestNoIndirectEscalation(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	s, planning, finance := w.s, w.dep["Planning"], w.dep["Finance"]
	// Omar manages people and groups everywhere, but no roles and no security.
	omar := testdb.Admin(t, w.pool, "omar@x.example", "user_admin", nil)

	bosses, err := s.CreateGroup(ctx, w.rootFresh, GroupInput{Name: "Bosses", Kind: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Assign(ctx, w.rootFresh, AssignmentInput{RoleID: w.roleID["super_admin"], GroupID: &bosses.ID}); err != nil {
		t.Fatal(err)
	}
	own, err := s.CreateGroup(ctx, w.actor(omar), GroupInput{Name: "Omar's group", Kind: "manual", Members: []uuid.UUID{omar}})
	if err != nil {
		t.Fatal(err)
	}

	w.expect("join directly", "escalation", s.AddMembers(ctx, w.actor(omar), bosses.ID, []uuid.UUID{omar}, "member"))
	_, err = s.UpdateGroup(ctx, w.actor(omar), own.ID, GroupInput{Name: own.Name, Kind: "manual", ParentID: &bosses.ID})
	w.expect("nest the group", "escalation", err)
	_, err = s.CreateGroup(ctx, w.actor(omar), GroupInput{Name: "New", Kind: "manual", ParentID: &bosses.ID, Members: []uuid.UUID{omar}})
	w.expect("create a nested group", "escalation", err)
	_, err = s.UpdateGroup(ctx, w.actor(omar), bosses.ID, GroupInput{Name: "Bosses", Kind: "department", DepartmentID: &planning})
	w.expect("change the rule", "escalation", err)
	w.expect("delete the group", "escalation", s.DeleteGroup(ctx, w.actor(omar), bosses.ID))
	_, err = s.Assign(ctx, w.actor(omar), AssignmentInput{RoleID: w.roleID["super_admin"], UserID: &omar})
	w.expect("assign", "forbidden", err)
	_, err = s.SaveRole(ctx, w.actor(omar), nil, RoleInput{Name: "Mine", Permissions: []authz.Permission{{Area: "backup", Action: "view", Scope: "all"}}})
	w.expect("define a role", "forbidden", err)

	// Finance carries a role through a rule, so entering the department is entering the role.
	rule, err := s.CreateGroup(ctx, w.rootFresh, GroupInput{Name: "Finance", Kind: "department", DepartmentID: &finance})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Assign(ctx, w.rootFresh, AssignmentInput{RoleID: w.roleID["security_admin"], GroupID: &rule.ID}); err != nil {
		t.Fatal(err)
	}
	ps := people.New(w.pool)
	_, err = ps.Update(ctx, w.actor(omar), omar, people.Input{Email: "omar@x.example", FirstName: "Omar", LastName: "T", DepartmentID: &finance})
	w.expect("move yourself", "escalation", err)
	_, err = ps.Create(ctx, w.actor(omar), people.Input{Email: "puppet@x.example", FirstName: "P", LastName: "T", DepartmentID: &finance})
	w.expect("create someone there", "escalation", err)
	_, err = ps.Create(ctx, w.actor(omar), people.Input{Email: "fine@x.example", FirstName: "F", LastName: "T", DepartmentID: &planning})
	w.expect("create someone elsewhere", "ok", err)

	// Nothing above may have left a trace.
	if omarNow := w.actor(omar); omarNow.Map()["backup"] != nil || omarNow.Map()["signin"] != nil {
		t.Errorf("Omar gained permissions: %v", omarNow.Map())
	}
}

// A limited administrator must not widen the area by moving departments.
func TestDepartmentMoves(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	s, planning, finance := w.s, w.dep["Planning"], w.dep["Finance"]
	structure, err := s.SaveRole(ctx, w.rootFresh, nil, RoleInput{Name: "Structure", Permissions: []authz.Permission{
		{Area: "organization", Action: "view", Scope: "all"}, {Area: "organization", Action: "change", Scope: "all"}}})
	if err != nil {
		t.Fatal(err)
	}
	// Lina manages the structure everywhere, but people only in Planning.
	lina := testdb.Admin(t, w.pool, "lina@x.example", "user_admin", &planning)
	if _, err = s.Assign(ctx, w.rootFresh, AssignmentInput{RoleID: structure.ID, UserID: &lina}); err != nil {
		t.Fatal(err)
	}
	_, err = s.UpdateDepartment(ctx, w.actor(lina), finance, DepartmentInput{NameEn: "Finance", NameAr: "Finance", ParentID: &planning})
	w.expect("pull Finance under Planning", "escalation", err)
	_, err = s.UpdateDepartment(ctx, w.actor(lina), finance, DepartmentInput{NameEn: "Money", NameAr: "المالية"})
	w.expect("rename", "ok", err)

	_, err = s.UpdateDepartment(ctx, w.rootFresh, finance, DepartmentInput{NameEn: "Finance", NameAr: "المالية", ParentID: &planning})
	w.expect("the super administrator may", "ok", err)
	_, err = s.UpdateDepartment(ctx, w.rootFresh, planning, DepartmentInput{NameEn: "Planning", NameAr: "التخطيط", ParentID: &finance})
	w.expect("loop", "parentId:loop", err)
	w.expect("delete a parent", "department_has_people", s.DeleteDepartment(ctx, w.rootFresh, planning))
	list, err := s.Departments(ctx, w.rootFresh)
	if err != nil || len(list) != 2 {
		t.Fatalf("%v %v", list, err)
	}
	for _, d := range list {
		if d.ID == planning && (d.People != 1 || d.Children != 1) {
			t.Errorf("Planning: %+v", d)
		}
	}
}

func TestRolesAndGroups(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	s := w.s
	view := []authz.Permission{{Area: "people", Action: "view", Scope: "department"}}

	_, err := s.SaveRole(ctx, w.rootFresh, ptr(w.roleID["auditor"]), RoleInput{Name: "X", Permissions: view})
	w.expect("change a built-in role", "built_in_role", err)
	_, err = s.SaveRole(ctx, w.rootFresh, nil, RoleInput{Name: "X", Permissions: append(view, view...)})
	w.expect("same cell twice", "permissions:unknown", err)
	_, err = s.SaveRole(ctx, w.rootFresh, nil, RoleInput{Name: "X", Permissions: view, TrustedNetworkOnly: true})
	w.expect("network rule without networks", "trustedNetworkOnly:no_networks", err)
	stale := testdb.Actor(t, w.pool, authz.Actor{ID: w.root, AuthTime: time.Now().Add(-time.Hour)})
	_, err = s.SaveRole(ctx, stale, nil, RoleInput{Name: "X", Permissions: view})
	w.expect("old sign-in", "fresh_signin_required", err)

	role, err := s.SaveRole(ctx, w.rootFresh, nil, RoleInput{Name: "Viewer", Permissions: view})
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Minute)
	_, err = s.Assign(ctx, w.rootFresh, AssignmentInput{RoleID: role.ID, UserID: &w.root, EndsAt: &past})
	w.expect("ends in the past", "endsAt:past", err)
	given, err := s.Assign(ctx, w.rootFresh, AssignmentInput{RoleID: role.ID, UserID: &w.root})
	w.expect("assign", "ok", err)
	_, err = s.Assign(ctx, w.rootFresh, AssignmentInput{RoleID: role.ID, UserID: &w.root})
	w.expect("assign twice", "already_assigned", err)
	w.expect("delete a role in use", "role_in_use", s.DeleteRole(ctx, w.rootFresh, role.ID))
	w.expect("unassign", "ok", s.Unassign(ctx, w.rootFresh, given.ID))
	w.expect("delete", "ok", s.DeleteRole(ctx, w.rootFresh, role.ID))

	all, err := s.Assignments(ctx, w.rootFresh, struct {
		RoleID  *uuid.UUID `json:"roleId"`
		UserID  *uuid.UUID `json:"userId"`
		GroupID *uuid.UUID `json:"groupId"`
	}{})
	if err != nil || len(all) != 1 {
		t.Fatalf("assignments: %v %v", all, err)
	}
	w.expect("remove the last super administrator", "last_super_admin", s.Unassign(ctx, w.rootFresh, all[0].ID))

	groups, _, err := s.Groups(ctx, w.rootFresh, GroupFilter{Page: 1, PageSize: 10})
	if err != nil || len(groups) != 1 || groups[0].People != 1 {
		t.Fatalf("groups: %+v %v", groups, err)
	}
	w.expect("delete everyone", "everyone_group", s.DeleteGroup(ctx, w.rootFresh, groups[0].ID))
	_, err = s.Assign(ctx, w.rootFresh, AssignmentInput{RoleID: w.roleID["auditor"], GroupID: &groups[0].ID})
	w.expect("a role for everyone", "holder:everyone", err)
	a, err := s.CreateGroup(ctx, w.rootFresh, GroupInput{Name: "A", Kind: "manual", Managers: []uuid.UUID{w.root}})
	w.expect("create", "ok", err)
	_, err = s.CreateGroup(ctx, w.rootFresh, GroupInput{Name: "a", Kind: "manual"})
	w.expect("same name in other letters", "name:taken", err)
	b, err := s.CreateGroup(ctx, w.rootFresh, GroupInput{Name: "B", Kind: "manual", ParentID: &a.ID})
	w.expect("nested", "ok", err)
	_, err = s.UpdateGroup(ctx, w.rootFresh, a.ID, GroupInput{Name: "A", Kind: "manual", ParentID: &b.ID})
	w.expect("loop", "parentId:loop", err)
	w.expect("unknown person", "users:outside_your_area", s.AddMembers(ctx, w.rootFresh, a.ID, []uuid.UUID{uuid.New()}, "member"))
	members, total, err := s.Members(ctx, w.rootFresh, a.ID, 1, 10)
	if err != nil || total != 1 || members[0].Role != "manager" {
		t.Errorf("members: %+v %v", members, err)
	}
	w.expect("remove", "ok", s.RemoveMember(ctx, w.rootFresh, a.ID, w.root))
	w.expect("remove again", "not_found", s.RemoveMember(ctx, w.rootFresh, a.ID, w.root))
}

// The access view names roles that come through a group, and hides what the viewer may not see.
func TestPersonAccess(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	s, planning := w.s, w.dep["Planning"]
	rule, err := s.CreateGroup(ctx, w.rootFresh, GroupInput{Name: "Planners", Kind: "department", DepartmentID: &planning})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Assign(ctx, w.rootFresh, AssignmentInput{RoleID: w.roleID["auditor"], GroupID: &rule.ID}); err != nil {
		t.Fatal(err)
	}
	u, err := people.New(w.pool).Create(ctx, w.rootFresh, people.Input{Email: "p@x.example", FirstName: "P", LastName: "T", DepartmentID: &planning})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.PersonAccess(ctx, w.rootFresh, u)
	if err != nil || len(got.Groups) != 2 || len(got.Roles) != 1 || len(got.Permissions) == 0 {
		t.Fatalf("%+v %v", got, err)
	}
	if r := got.Roles[0]; r.GroupName == nil || *r.GroupName != "Planners" || *r.RoleKey != "auditor" {
		t.Errorf("role: %+v", r)
	}
	// A user administrator of Planning sees its group, but not the group of everyone.
	limited := testdb.Admin(t, w.pool, "limited@x.example", "user_admin", &planning)
	got, err = s.PersonAccess(ctx, w.actor(limited), u)
	if err != nil || len(got.Groups) != 1 || len(got.Roles) != 1 {
		t.Errorf("limited: %+v %v", got, err)
	}
	// Outside the area there is nothing to see.
	elsewhere := u
	elsewhere.DepartmentID = ptr(w.dep["Finance"])
	if got, err = s.PersonAccess(ctx, w.actor(limited), elsewhere); err != nil || got.Roles != nil || got.Permissions != nil {
		t.Errorf("elsewhere: %+v %v", got, err)
	}
	// Seeing people does not include seeing their groups and roles.
	viewer, err := s.SaveRole(ctx, w.rootFresh, nil, RoleInput{Name: "Viewer", Permissions: []authz.Permission{{Area: "people", Action: "view", Scope: "all"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Assign(ctx, w.rootFresh, AssignmentInput{RoleID: viewer.ID, UserID: &u.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err = w.pool.Exec(ctx, "UPDATE users SET status = 'active' WHERE id = $1", u.ID); err != nil {
		t.Fatal(err)
	}
	if got, err = s.PersonAccess(ctx, w.actor(u.ID), u); err != nil || got.Groups != nil || got.Roles != nil || got.Permissions != nil {
		t.Errorf("viewer: %+v %v", got, err)
	}
}
