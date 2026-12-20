package people

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"riwaq/admin/internal/testdb"
)

func TestPurgeDeleted(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	s := New(pool)
	testdb.Admin(t, pool, "root@x.example", "super_admin", nil)
	add := func(email, status string, deletedDaysAgo int) (id uuid.UUID) {
		t.Helper()
		err := pool.QueryRow(ctx, `INSERT INTO users (email, first_name, last_name, status, deleted_at)
			VALUES ($1, 'Sara', $1, $2, CASE WHEN $2 = 'deleted' THEN now() - make_interval(days => $3) END) RETURNING id`, email, status, deletedDaysAgo).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	old := add("old@x.example", "deleted", 31)
	recent := add("recent@x.example", "deleted", 29)
	waiting := add("waiting@x.example", "deleted", 40) // its account in the sign-in service is not removed yet
	suspended := add("suspended@x.example", "suspended", 0)
	var role, group uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM roles WHERE key = 'auditor'`).Scan(&role); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Readers') RETURNING id`).Scan(&group); err != nil {
		t.Fatal(err)
	}
	for q, args := range map[string][]any{
		`INSERT INTO role_assignments (role_id, user_id) VALUES ($1, $2)`:      {role, old},
		`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`:        {group, old},
		`INSERT INTO identity_jobs (kind, user_id) VALUES ('delete_user', $1)`: {waiting},
	} {
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	var seq int64
	if err := pool.QueryRow(ctx, `SELECT coalesce(max(seq), 0) FROM directory_changes`).Scan(&seq); err != nil {
		t.Fatal(err)
	}

	n, err := s.PurgeDeleted(ctx)
	if err != nil || n != 1 {
		t.Fatalf("removed %d, want 1 (%v)", n, err)
	}
	left := func(id uuid.UUID) (there bool) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1)`, id).Scan(&there); err != nil {
			t.Fatal(err)
		}
		return there
	}
	if left(old) || !left(recent) || !left(waiting) || !left(suspended) {
		t.Errorf("old %v, recent %v, waiting %v, suspended %v", left(old), left(recent), left(waiting), left(suspended))
	}
	var roles, members, told, recorded int
	var name string
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM role_assignments WHERE user_id = $1), (SELECT count(*) FROM group_members WHERE user_id = $1),
		(SELECT count(*) FROM directory_changes WHERE entity = 'user' AND id = $1::text AND seq > $2),
		(SELECT count(*) FROM audit_events WHERE action = 'user.purge'), (SELECT coalesce(max(resource_name), '') FROM audit_events WHERE action = 'user.purge' AND resource_id = $1::text)`,
		old, seq).Scan(&roles, &members, &told, &recorded, &name); err != nil {
		t.Fatal(err)
	}
	// The other products are told, and the record keeps only the name.
	if roles != 0 || members != 0 || told != 1 || recorded != 1 || name != "Sara old@x.example" {
		t.Errorf("roles %d, memberships %d, feed entries %d, records %d, name %q", roles, members, told, recorded, name)
	}
	// The address is free again.
	add("old@x.example", "suspended", 0)

	// Once the sign-in service is done, the one that waited goes too. Nothing is removed twice.
	if _, err := pool.Exec(ctx, `UPDATE identity_jobs SET done_at = now() WHERE user_id = $1`, waiting); err != nil {
		t.Fatal(err)
	}
	if n, err := s.PurgeDeleted(ctx); err != nil || n != 1 || left(waiting) {
		t.Errorf("second run removed %d (%v)", n, err)
	}
	if n, err := s.PurgeDeleted(ctx); err != nil || n != 0 {
		t.Errorf("third run removed %d (%v)", n, err)
	}
}
