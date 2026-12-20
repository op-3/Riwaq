package people

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/keycloak"
	"riwaq/admin/internal/testdb"
	"riwaq/common/httpx"
)

type fakeKC struct {
	events      []keycloak.Event
	credentials []keycloak.Credential
	fail        bool
	mailFails   bool
	calls       []string
	last        keycloak.Person
}

func (f *fakeKC) SyncUser(_ context.Context, p keycloak.Person) (string, error) {
	if f.fail {
		return "", errors.New("keycloak is down")
	}
	f.calls, f.last = append(f.calls, "sync"), p
	return "kc-" + p.RiwaqID, nil
}
func (f *fakeKC) SetDirectoryUser(_ context.Context, id string, p keycloak.Person) error {
	f.calls, f.last = append(f.calls, "directory "+id), p
	return nil
}
func (f *fakeKC) DeleteUser(context.Context, string) error {
	f.calls = append(f.calls, "delete")
	return nil
}
func (f *fakeKC) EndSessions(_ context.Context, id string) error {
	f.calls = append(f.calls, "end "+id)
	return nil
}

func (f *fakeKC) SendInvitation(_ context.Context, id string, _ time.Duration, askName bool) error {
	if f.mailFails {
		return errors.New("mail server is down")
	}
	f.calls = append(f.calls, fmt.Sprintf("invite %s %v", id, askName))
	return nil
}
func (f *fakeKC) Events(_ context.Context, since time.Time) (out []keycloak.Event, _ error) {
	for _, e := range f.events {
		if e.Time >= since.UnixMilli() {
			out = append(out, e)
		}
	}
	return out, nil
}
func (f *fakeKC) Credentials(context.Context, string) ([]keycloak.Credential, error) {
	return f.credentials, nil
}
func (f *fakeKC) Ask(_ context.Context, id, add string, _ ...string) error {
	f.calls = append(f.calls, "ask "+id+" "+add)
	return nil
}
func (f *fakeKC) SetOrganization(context.Context, keycloak.Organization) error { return nil }
func (f *fakeKC) NameOf(context.Context, string) (string, string, error)       { return "Huda", "Saleh", nil }
func (f *fakeKC) PutGroup(context.Context, string, string) (string, error)     { return "g", nil }
func (f *fakeKC) DeleteGroup(context.Context, string) error                    { return nil }
func (f *fakeKC) SetMember(context.Context, string, string, bool) error        { return nil }
func (f *fakeKC) EndAppSessions(context.Context, string, string) error         { return nil }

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

func count(t *testing.T, pool *pgxpool.Pool, q string, args ...any) (n int) {
	t.Helper()
	if err := pool.QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPeople(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	s := New(pool)
	var planning, finance uuid.UUID
	for name, id := range map[string]*uuid.UUID{"Planning": &planning, "Finance": &finance} {
		if err := pool.QueryRow(ctx, "INSERT INTO departments (name_en, name_ar) VALUES ($1, $1) RETURNING id", name).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	actor := func(id uuid.UUID) *authz.Actor {
		return testdb.Actor(t, pool, authz.Actor{ID: id, Name: "Tester", AuthTime: time.Now()})
	}
	noura := testdb.Admin(t, pool, "noura@x.example", "super_admin", nil)
	salem := testdb.Admin(t, pool, "salem@x.example", "super_admin", nil)
	omar := testdb.Admin(t, pool, "omar@x.example", "user_admin", &planning) // limited to Planning
	dana := Input{Email: " Dana@X.example ", FirstName: "Dana", LastName: "Khoury", DepartmentID: &planning}

	t.Run("create and scope", func(t *testing.T) {
		for want, in := range map[string]Input{
			"ok":                             dana,
			"email:taken":                    {Email: "omar@x.example", FirstName: "A", LastName: "B", DepartmentID: &planning},
			"email:incomplete":               {Email: "reem@wahat", FirstName: "A", LastName: "B", DepartmentID: &planning},
			"departmentId:outside_your_area": {Email: "a@x.example", FirstName: "A", LastName: "B", DepartmentID: &finance},
			"lastName:required":              {Email: "a@x.example", FirstName: "A", LastName: "  ", DepartmentID: &planning},
		} {
			if want == "email:taken" {
				continue // Needs Dana to exist first or not: independent of map order, checked below.
			}
			if _, err := s.Create(ctx, actor(omar), in); code(err) != want {
				t.Errorf("got %s, want %s", code(err), want)
			}
		}
		if _, err := s.Create(ctx, actor(omar), dana); code(err) != "email:taken" {
			t.Errorf("duplicate: %s", code(err))
		}
		rows, total, err := s.List(ctx, actor(omar), Filter{Page: 1, PageSize: 10})
		if err != nil || total != 2 || len(rows) != 2 { // Omar and Dana, not the two super administrators.
			t.Errorf("Omar sees %d: %v", total, err)
		}
		for q, want := range map[string]int64{"dana": 1, "%": 0, "_": 0, `\`: 0, "' OR 1=1 --": 0} {
			if _, n, err := s.List(ctx, actor(noura), Filter{Search: q, Page: 1, PageSize: 10}); err != nil || n != want {
				t.Errorf("search %q: %d %v", q, n, err)
			}
		}
		if _, err := s.Get(ctx, actor(omar), noura); code(err) != "not_found" {
			t.Errorf("a record outside the area must not be confirmed: %s", code(err))
		}
	})

	t.Run("a lesser administrator cannot act on a stronger one", func(t *testing.T) {
		boss := testdb.Admin(t, pool, "boss@x.example", "security_admin", &planning)
		if err := s.Move(ctx, actor(omar), boss, "suspend", "x"); code(err) != "stronger_admin" {
			t.Errorf("suspend: %s", code(err))
		}
		// Changing the email would let Omar receive the password reset.
		if _, err := s.Update(ctx, actor(omar), boss, Input{Email: "omar2@x.example", FirstName: "B", LastName: "B", DepartmentID: &planning}); code(err) != "stronger_admin" {
			t.Errorf("update: %s", code(err))
		}
	})

	var danaID uuid.UUID
	if err := pool.QueryRow(ctx, "SELECT id FROM users WHERE email = 'dana@x.example'").Scan(&danaID); err != nil {
		t.Fatal(err)
	}
	t.Run("keycloak outage is retried and order is kept", func(t *testing.T) {
		kc := &fakeKC{fail: true}
		if _, err := s.work(ctx, kc); err != nil {
			t.Fatal(err)
		}
		if err := s.Move(ctx, actor(omar), danaID, "suspend", "Extended leave"); err != nil {
			t.Fatal(err)
		}
		// The failed job waits. Set the time, because a slow machine can pass the first one-second delay.
		if _, err := pool.Exec(ctx, "UPDATE identity_jobs SET run_after = now() + interval '1 hour' WHERE attempts > 0"); err != nil {
			t.Fatal(err)
		}
		if n := count(t, pool, "SELECT count(*) FROM identity_jobs WHERE attempts = 1 AND last_error <> ''"); n != 1 {
			t.Fatalf("%d failed jobs recorded", n)
		}
		kc.fail = false
		if _, err := s.work(ctx, kc); err != nil || len(kc.calls) != 0 {
			t.Fatalf("later jobs overtook the failed one: %v %v", kc.calls, err)
		}
		if _, err := pool.Exec(ctx, "UPDATE identity_jobs SET run_after = now()"); err != nil {
			t.Fatal(err)
		}
		for range 5 {
			if _, err := s.work(ctx, kc); err != nil {
				t.Fatal(err)
			}
		}
		if n := count(t, pool, "SELECT count(*) FROM identity_jobs WHERE done_at IS NULL"); n != 0 || kc.last.Enabled || kc.calls[len(kc.calls)-1] != "end kc-"+danaID.String() {
			t.Errorf("open jobs %d, calls %v, enabled %v", n, kc.calls, kc.last.Enabled)
		}
		if n := count(t, pool, "SELECT count(*) FROM audit_events WHERE action = 'user.suspend' AND actor_id = $1 AND after->>'reason' = 'Extended leave'", omar); n != 1 {
			t.Errorf("%d audit records", n)
		}
	})

	t.Run("states", func(t *testing.T) {
		for _, c := range []struct{ verb, reason, want string }{
			{"suspend", "x", "wrong_state"}, {"reactivate", "", "ok"}, {"suspend", "", "reason:required"}, {"delete", "", "ok"}, {"reactivate", "", "wrong_state"}, {"restore", "", "ok"}, {"explode", "", "not_found"},
		} {
			if err := s.Move(ctx, actor(omar), danaID, c.verb, c.reason); code(err) != c.want {
				t.Errorf("%s: got %s, want %s", c.verb, code(err), c.want)
			}
		}
		if err := s.Move(ctx, actor(noura), noura, "delete", ""); code(err) != "yourself" {
			t.Errorf("self: %s", code(err))
		}
	})

	t.Run("two super administrators suspending each other leave one", func(t *testing.T) {
		a, b := actor(noura), actor(salem)
		var wg sync.WaitGroup
		res := make([]string, 2)
		wg.Go(func() { res[0] = code(s.Move(ctx, a, salem, "suspend", "x")) })
		wg.Go(func() { res[1] = code(s.Move(ctx, b, noura, "suspend", "x")) })
		wg.Wait()
		if n := count(t, pool, "SELECT count(*) FROM users WHERE id = ANY($1) AND status = 'active'", []uuid.UUID{noura, salem}); n != 1 {
			t.Errorf("%d active super administrators, results %v", n, res)
		}
	})

	t.Run("invitations", func(t *testing.T) {
		kc := &fakeKC{mailFails: true}
		root := actor(testdb.Admin(t, pool, "root@x.example", "super_admin", nil))
		drain := func() {
			t.Helper()
			if _, err := pool.Exec(ctx, "UPDATE identity_jobs SET run_after = now()"); err != nil {
				t.Fatal(err)
			}
			for range 6 {
				if _, err := s.work(ctx, kc); err != nil {
					t.Fatal(err)
				}
			}
		}
		in := Invitations{Emails: []string{" Huda@X.example", "huda@x.example", "dana@x.example"}, DepartmentID: &planning, Days: 7}
		if _, err := s.InviteNew(ctx, root, in); code(err) != "mail_not_set_up" {
			t.Errorf("no mail server: %s", code(err))
		}
		if _, err := pool.Exec(ctx, "INSERT INTO settings (key, value) VALUES ('mail', '{}')"); err != nil {
			t.Fatal(err)
		}
		// The group gives a role that Omar does not hold, so Omar must not be able to invite into it.
		var strong uuid.UUID
		if err := pool.QueryRow(ctx, `WITH g AS (INSERT INTO groups (name, kind) VALUES ('Strong', 'manual') RETURNING id), a AS (INSERT INTO role_assignments (role_id, group_id, reason) SELECT r.id, g.id, 'x' FROM roles r, g WHERE r.key = 'security_admin') SELECT id FROM g`).Scan(&strong); err != nil {
			t.Fatal(err)
		}
		for want, change := range map[string]func(*Invitations){
			"emails:incomplete": func(i *Invitations) { i.Emails = []string{"reem@wahat"} }, "emails:count": func(i *Invitations) { i.Emails = nil }, "days:unknown": func(i *Invitations) { i.Days = 31 },
			"departmentId:outside_your_area": func(i *Invitations) { i.DepartmentID = &finance }, "not_found": func(i *Invitations) { i.GroupID = &strong },
		} {
			bad := in
			change(&bad)
			if _, err := s.InviteNew(ctx, actor(omar), bad); code(err) != want {
				t.Errorf("got %s, want %s", code(err), want)
			}
		}
		if n := count(t, pool, "SELECT count(*) FROM users WHERE email = 'huda@x.example'"); n != 0 {
			t.Fatal("a refused invitation left an account")
		}
		out, err := s.InviteNew(ctx, actor(omar), in)
		if err != nil || out.Invited != 1 || len(out.Skipped) != 1 || out.Skipped[0] != "dana@x.example" {
			t.Fatalf("%+v %v", out, err)
		}
		var huda db.User
		load := func() {
			t.Helper()
			row, err := s.q.GetUser(ctx, huda.ID)
			if err != nil {
				t.Fatal(err)
			}
			huda = row.User
		}
		if err := pool.QueryRow(ctx, "SELECT id FROM users WHERE email = 'huda@x.example'").Scan(&huda.ID); err != nil {
			t.Fatal(err)
		}
		drain()
		load()
		if st, err := s.Invitation(ctx, huda); err != nil || st.State != "failing" {
			t.Errorf("mail is down: %+v %v", st, err)
		}

		// An email that can't be sent must not hold up a suspension.
		if err := s.Move(ctx, root, huda.ID, "suspend", "Mistake"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.work(ctx, kc); err != nil || kc.last.Enabled {
			t.Errorf("the suspension waited for the email: %v", err)
		}
		if err := s.Move(ctx, root, huda.ID, "reactivate", ""); err != nil {
			t.Fatal(err)
		}
		kc.mailFails = false
		drain()
		load()
		if st, _ := s.Invitation(ctx, huda); st == nil || st.State != "sent" || !slices.Contains(kc.calls, "invite kc-"+huda.ID.String()+" true") {
			t.Errorf("after the mail server is back: %+v %v", st, kc.calls)
		}

		// A corrected address ends the link that went to the wrong one.
		kc.calls = nil
		if _, err := s.Update(ctx, actor(omar), huda.ID, Input{Email: "huda.s@x.example", DepartmentID: &planning}); err != nil {
			t.Fatal(err)
		}
		drain()
		load()
		if st, _ := s.Invitation(ctx, huda); st != nil || len(kc.calls) != 2 || kc.calls[0] != "delete" || kc.calls[1] != "sync" {
			t.Errorf("after a new address: %+v %v", st, kc.calls)
		}

		// Signing in to any app activates the account and brings the name.
		at := time.Now().Truncate(time.Millisecond)
		kc.events = []keycloak.Event{{ID: "1", Type: "LOGIN", UserID: *huda.KeycloakID, Time: at.UnixMilli()}, {ID: "2", Type: "LOGIN", UserID: "someone else", Time: at.UnixMilli()},
			{ID: "3", Type: "LOGIN_ERROR", Error: "user_not_found", Time: at.UnixMilli()}, {ID: "4", Type: "LOGIN_ERROR", Error: "expired_code", Time: at.UnixMilli()}}
		for range 2 {
			if err := s.readEvents(ctx, kc); err != nil {
				t.Fatal(err)
			}
		}
		load()
		if huda.Status != "active" || huda.Name() != "Huda Saleh" || !huda.LastSignInAt.Equal(at) {
			t.Errorf("after the first sign-in: %+v", huda)
		}
		if n := count(t, pool, "SELECT count(*) FROM signin_events"); n != 4 {
			t.Errorf("events read twice are stored once: %d", n)
		}
		if n := count(t, pool, "SELECT count(*) FROM signin_events WHERE user_id IS NULL AND result IN ('ok','wrong')"); n != 2 {
			t.Errorf("unknown accounts: %d", n)
		}

		// Two-step policy: only people who are covered and have no working method are asked, once.
		policy := func(who, methods string) {
			t.Helper()
			if _, err := pool.Exec(ctx, `INSERT INTO settings (key, value) VALUES ('signin', jsonb_build_object('twoStepFor', $1::text, 'methods', $2::jsonb, 'ask', 'CONFIGURE_TOTP'))
				ON CONFLICT (key) DO UPDATE SET value = excluded.value`, who, methods); err != nil {
				t.Fatal(err)
			}
			kc.calls = nil
			for range 2 {
				if err := s.askForTwoStep(ctx); err != nil {
					t.Fatal(err)
				}
				drain()
			}
		}
		me := "ask " + *huda.KeycloakID
		asks := func() (n int, last string) {
			for _, c := range kc.calls {
				if strings.HasPrefix(c, me) {
					n, last = n+1, strings.TrimPrefix(c, me+" ")
				}
			}
			return n, last
		}
		policy("administrators", `["otp","webauthn"]`)
		if n, _ := asks(); n != 0 {
			t.Errorf("not an administrator, but asked: %v", kc.calls)
		}
		policy("everyone", `["otp","webauthn"]`)
		if n, last := asks(); n != 1 || last != "CONFIGURE_TOTP" {
			t.Errorf("covered by the policy: %v", kc.calls)
		}
		kc.credentials = []keycloak.Credential{{Type: "password"}, {Type: "webauthn"}}
		kc.events = []keycloak.Event{{ID: "5", Type: "UPDATE_CREDENTIAL", UserID: *huda.KeycloakID, Time: at.UnixMilli() + 1}}
		if err := s.readEvents(ctx, kc); err != nil {
			t.Fatal(err)
		}
		policy("everyone", `["otp","webauthn"]`)
		if n, last := asks(); n != 1 || last != "" {
			t.Errorf("after the setup: %v", kc.calls)
		}
		policy("everyone", `["otp"]`) // Their only method is switched off, so the password alone would be enough.
		if n, last := asks(); n != 1 || last != "CONFIGURE_TOTP" {
			t.Errorf("after the method is off: %v", kc.calls)
		}
		policy("no_one", `["otp"]`)
		if n, last := asks(); n != 1 || last != "" {
			t.Errorf("after the policy is off: %v", kc.calls)
		}
		if err := s.Invite(ctx, root, huda.ID, 7); code(err) != "wrong_state" {
			t.Errorf("inviting an active person: %s", code(err))
		}
	})
}

func TestWholeUnits(t *testing.T) {
	const day = 24 * time.Hour
	for in, want := range map[time.Duration]time.Duration{
		7*day - time.Second: 7 * day, 3*day + 2*time.Hour: 3 * day, 23*time.Hour + time.Minute: day, 5*time.Hour + 40*time.Minute: 6 * time.Hour, time.Minute: time.Hour,
	} {
		if got := wholeUnits(in); got != want {
			t.Errorf("%v became %v, want %v", in, got, want)
		}
	}
}
