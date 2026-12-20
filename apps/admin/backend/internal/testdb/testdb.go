// Package testdb gives tests a migrated Admin database, connected as the restricted app role.
package testdb

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/migrations"
	"riwaq/common/pg"
	"riwaq/common/testkit"
)

func New(t testing.TB) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	root := testkit.Postgres(t)
	su, err := pgx.Connect(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer su.Close(ctx)
	for _, q := range []string{"CREATE ROLE riwaq_admin_owner LOGIN PASSWORD 'o'", "CREATE ROLE riwaq_admin_app LOGIN PASSWORD 'a'", "CREATE DATABASE riwaq_admin OWNER riwaq_admin_owner"} {
		if _, err := su.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	as := func(cred string) string {
		return strings.Replace(strings.Replace(root, "postgres:test@", cred+"@", 1), "/postgres?", "/riwaq_admin?", 1)
	}
	if err := pg.Migrate(ctx, as("riwaq_admin_owner:o"), migrations.FS); err != nil {
		t.Fatal(err)
	}
	pool, err := pg.Open(ctx, as("riwaq_admin_app:a"), 10)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// Admin inserts an active person with a built-in role, optionally limited to a department.
func Admin(t testing.TB, pool *pgxpool.Pool, email, role string, department *uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := pool.QueryRow(context.Background(), `WITH u AS (INSERT INTO users (email, first_name, last_name, status, department_id, last_sign_in_at) VALUES ($1, $1, 'Test', 'active', $3, now()) RETURNING id),
		a AS (INSERT INTO role_assignments (role_id, user_id, department_id) SELECT r.id, u.id, $3 FROM roles r, u WHERE r.key = $2) SELECT id FROM u`, email, role, department).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func Actor(t testing.TB, pool *pgxpool.Pool, a authz.Actor) *authz.Actor {
	t.Helper()
	got, err := authz.Load(context.Background(), db.New(pool), a)
	if err != nil {
		t.Fatal(err)
	}
	return got
}
