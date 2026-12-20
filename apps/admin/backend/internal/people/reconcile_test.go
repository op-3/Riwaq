package people

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/keycloak"
	"riwaq/admin/internal/testdb"
)

// fakeAccounts is Keycloak's side of the comparison.
type fakeAccounts struct {
	list  []keycloak.Account
	calls []string
}

func (f *fakeAccounts) Accounts(context.Context) ([]keycloak.Account, error) {
	return append([]keycloak.Account{}, f.list...), nil
}
func (f *fakeAccounts) Account(_ context.Context, id string) (*keycloak.Account, error) {
	for i := range f.list {
		if f.list[i].ID == id {
			a := f.list[i]
			return &a, nil
		}
	}
	return nil, nil
}
func (f *fakeAccounts) SetEnabled(_ context.Context, id string, on bool) error {
	f.calls = append(f.calls, fmt.Sprint("enabled ", id, " ", on))
	for i := range f.list {
		if f.list[i].ID == id {
			f.list[i].Enabled = on
		}
	}
	return nil
}
func (f *fakeAccounts) EndSessions(_ context.Context, id string) error {
	f.calls = append(f.calls, "end "+id)
	return nil
}
func (f *fakeAccounts) DeleteUser(_ context.Context, id string) error {
	f.calls = append(f.calls, "delete "+id)
	for i := range f.list {
		if f.list[i].ID == id {
			f.list = append(f.list[:i], f.list[i+1:]...)
			break
		}
	}
	return nil
}

func TestReconcile(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	s := New(pool)
	rootID := testdb.Admin(t, pool, "root@x.example", "super_admin", nil)
	root := testdb.Actor(t, pool, authz.Actor{ID: rootID, Name: "Root", AuthTime: time.Now()})
	helper := testdb.Actor(t, pool, authz.Actor{ID: testdb.Admin(t, pool, "users@x.example", "user_admin", nil), Name: "U", AuthTime: time.Now()})
	// A role that may look at sign-in and change nothing there.
	if _, err := pool.Exec(ctx, `WITH r AS (INSERT INTO roles (key, name) VALUES ('signin_reader', 'Sign-in reader') RETURNING id)
		INSERT INTO role_permissions (role_id, area, action, scope) SELECT id, 'signin', 'view', 'all' FROM r`); err != nil {
		t.Fatal(err)
	}
	auditor := testdb.Actor(t, pool, authz.Actor{ID: testdb.Admin(t, pool, "auditor@x.example", "signin_reader", nil), Name: "A", AuthTime: time.Now()})

	kc := &fakeAccounts{}
	person := func(email, status string, account bool) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO users (email, first_name, last_name, status) VALUES ($1, 'P', 'Q', $2) RETURNING id`, email, status).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if account {
			kid := "kc-" + email
			if _, err := pool.Exec(ctx, `UPDATE users SET keycloak_id = $2 WHERE id = $1`, id, kid); err != nil {
				t.Fatal(err)
			}
			kc.list = append(kc.list, keycloak.Account{ID: kid, Username: email, Email: email, FirstName: "P", LastName: "Q", Enabled: status == "active" || status == "invited", RiwaqID: id.String()})
		}
		return id
	}
	account := func(email string) *keycloak.Account {
		for i := range kc.list {
			if kc.list[i].Email == email {
				return &kc.list[i]
			}
		}
		t.Fatalf("no account %s", email)
		return nil
	}
	// The administrators made above have no account yet: give them one, so that only the cases below differ.
	for _, email := range []string{"root@x.example", "users@x.example", "auditor@x.example"} {
		var id uuid.UUID
		var first, last string
		if err := pool.QueryRow(ctx, `UPDATE users SET keycloak_id = 'kc-' || email WHERE email = $1 RETURNING id, first_name, last_name`, email).Scan(&id, &first, &last); err != nil {
			t.Fatal(err)
		}
		kc.list = append(kc.list, keycloak.Account{ID: "kc-" + email, Username: email, Email: email, FirstName: first, LastName: last, Enabled: true, RiwaqID: id.String()})
	}
	if _, err := pool.Exec(ctx, `UPDATE identity_jobs SET done_at = now() WHERE done_at IS NULL`); err != nil {
		t.Fatal(err)
	}

	person("fine@x.example", "active", true)
	person("off@x.example", "suspended", true)
	lost := person("lost@x.example", "active", false)        // never reached Keycloak, or was removed there
	open := person("open@x.example", "suspended", true)      // suspended here, still able to sign in there
	account("open@x.example").Enabled = true                 //
	shut := person("shut@x.example", "active", true)         // the reverse
	account("shut@x.example").Enabled = false                //
	moved := person("moved@x.example", "active", true)       // the address was changed in Keycloak's console
	account("moved@x.example").Email = "elsewhere@x.example" //
	busy := person("busy@x.example", "suspended", true)      // differs, but the change is on its way
	account("busy@x.example").Enabled = true                 //
	if _, err := pool.Exec(ctx, `INSERT INTO identity_jobs (kind, user_id) VALUES ('sync_user', $1)`, busy); err != nil {
		t.Fatal(err)
	}
	kc.list = append(kc.list,
		keycloak.Account{ID: "kc-stray", Username: "stray@y.example", Email: "stray@y.example", Enabled: true},                          // made in Keycloak by hand
		keycloak.Account{ID: "kc-left", Username: "left@x.example", Email: "left@x.example", Enabled: false, RiwaqID: uuid.NewString()}, // its person was removed for good
		keycloak.Account{ID: "kc-twin", Username: "twin@x.example", Email: "twin@x.example", Enabled: true, RiwaqID: moved.String()},    // a second account with a mark that is taken
		keycloak.Account{ID: "kc-ldap", Username: "ldap@x.example", Email: "ldap@x.example", Enabled: true, Directory: true},            // not imported yet
		keycloak.Account{ID: "kc-svc", Username: "service-account-riwaq-service", Enabled: true, Service: true},                         // an application
	)

	queued := func() map[uuid.UUID]int {
		t.Helper()
		rows, err := pool.Query(ctx, `SELECT user_id, count(*) FROM identity_jobs WHERE done_at IS NULL AND kind = 'sync_user' GROUP BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		out := map[uuid.UUID]int{}
		for rows.Next() {
			var id uuid.UUID
			var n int
			if err := rows.Scan(&id, &n); err != nil {
				t.Fatal(err)
			}
			out[id] = n
		}
		return out
	}

	if last, err := s.LastReconciliation(ctx, root); err != nil || last != nil {
		t.Fatalf("before the first comparison: %+v %v", last, err)
	}
	r, err := s.Reconcile(ctx, kc)
	if err != nil {
		t.Fatal(err)
	}
	if r.People != 10 || r.Accounts != 14 || r.Missing != 1 || r.WrongState != 2 || r.WrongDetails != 1 || r.Waiting != 1 || r.UnknownTotal != 4 {
		t.Errorf("first comparison: %+v", r)
	}
	jobs := queued()
	if len(jobs) != 5 || jobs[lost] != 1 || jobs[open] != 1 || jobs[shut] != 1 || jobs[moved] != 1 || jobs[busy] != 1 {
		t.Errorf("repairs queued: %v", jobs)
	}
	names := ""
	for _, u := range r.Unknown {
		names += u.ID + " "
	}
	if names != "kc-ldap kc-left kc-stray kc-twin " || !r.Unknown[0].Directory || r.Unknown[2].Directory || !r.Unknown[2].Enabled {
		t.Errorf("accounts of nobody: %q %+v", names, r.Unknown)
	}
	var recorded int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'identity.reconcile' AND actor_id IS NULL AND context->>'wrongState' = '2'`).Scan(&recorded); err != nil || recorded != 1 {
		t.Errorf("%d records of the repair, want 1 (%v)", recorded, err)
	}

	// A second comparison before the repairs ran queues nothing twice: everyone it would repair is waiting.
	r, err = s.Reconcile(ctx, kc)
	if err != nil || r.Missing+r.WrongState+r.WrongDetails != 0 || r.Waiting != 5 {
		t.Errorf("second comparison: %+v %v", r, err)
	}
	if jobs := queued(); len(jobs) != 5 || jobs[open] != 1 {
		t.Errorf("after the second comparison: %v", jobs)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'identity.reconcile'`).Scan(&recorded); err != nil || recorded != 1 {
		t.Errorf("%d records after a comparison that repaired nothing, want 1 (%v)", recorded, err)
	}

	// Reading and asking need the right over sign-in, for the whole organization.
	if _, err := s.LastReconciliation(ctx, helper); code(err) != "forbidden" {
		t.Errorf("someone without the right reads the outcome: %v", err)
	}
	if last, err := s.LastReconciliation(ctx, auditor); err != nil || last == nil || last.UnknownTotal != 4 {
		t.Errorf("an auditor reads the outcome: %+v %v", last, err)
	}
	if _, err := s.ReconcileNow(ctx, auditor, kc); code(err) != "forbidden" {
		t.Errorf("an auditor starts a comparison: %v", err)
	}
	if _, err := s.CloseUnknown(ctx, auditor, kc, "kc-stray", "disable"); code(err) != "forbidden" {
		t.Errorf("an auditor switches an account off: %v", err)
	}

	// Accounts that belong to somebody, to a directory or to an application cannot be closed this way, whatever ID is sent.
	// "lost" has no stored account; one that carries their mark is theirs, not a stray.
	kc.list = append(kc.list, keycloak.Account{ID: "kc-found", Username: "lost@x.example", Email: "lost@x.example", Enabled: true, RiwaqID: lost.String()})
	for id, want := range map[string]string{"kc-fine@x.example": "known_account", "kc-found": "known_account", "kc-ldap": "directory_account", "kc-svc": "not_found", "kc-nothing": "not_found"} {
		for _, verb := range []string{"disable", "remove"} {
			if _, err := s.CloseUnknown(ctx, root, kc, id, verb); code(err) != want {
				t.Errorf("%s %s: got %v, want %s", verb, id, err, want)
			}
		}
	}
	if _, err := s.CloseUnknown(ctx, root, kc, "kc-stray", "promote"); code(err) != "not_found" {
		t.Errorf("an action that does not exist: %v", err)
	}
	if len(kc.calls) != 0 {
		t.Fatalf("a refusal reached Keycloak: %v", kc.calls)
	}

	r, err = s.CloseUnknown(ctx, root, kc, "kc-stray", "disable")
	if err != nil || fmt.Sprint(kc.calls) != "[enabled kc-stray false end kc-stray]" || r.UnknownTotal != 4 || account("stray@y.example").Enabled {
		t.Errorf("switching off: %v %v %+v", err, kc.calls, r)
	}
	kc.calls = nil
	r, err = s.CloseUnknown(ctx, root, kc, "kc-twin", "remove")
	if err != nil || fmt.Sprint(kc.calls) != "[delete kc-twin]" || r.UnknownTotal != 3 {
		t.Errorf("removing: %v %v %+v", err, kc.calls, r)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action IN ('identity.account_disable','identity.account_remove') AND actor_id = $1 AND outcome = 'ok'`, rootID).Scan(&recorded); err != nil || recorded != 2 {
		t.Errorf("%d records of closing accounts, want 2 (%v)", recorded, err)
	}
}
