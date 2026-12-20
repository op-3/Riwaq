package overview_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/installed"
	. "riwaq/admin/internal/overview"
	"riwaq/admin/internal/testdb"
)

func TestOverview(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	apps := installed.New(pool)
	if err := apps.Register(ctx, "drive", "1.0.0", installed.Manifest{URL: "/drive/"}, false); err != nil {
		t.Fatal(err)
	}
	s := New(pool, apps,
		Check{ID: "database", Run: pool.Ping},
		Check{ID: "sso", Run: func(context.Context) error { return errors.New("down") }},
		Check{ID: "slow", Run: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }})
	actor := func(id uuid.UUID) *authz.Actor {
		return testdb.Actor(t, pool, authz.Actor{ID: id, Name: "Tester", AuthTime: time.Now()})
	}
	var dept uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO departments (name_en, name_ar) VALUES ('Planning', 'التخطيط') RETURNING id`).Scan(&dept); err != nil {
		t.Fatal(err)
	}
	root := testdb.Admin(t, pool, "root@x.example", "super_admin", nil)
	auditor := testdb.Admin(t, pool, "auditor@x.example", "auditor", nil)
	local := testdb.Admin(t, pool, "local@x.example", "user_admin", &dept)
	if _, err := pool.Exec(ctx, `
		INSERT INTO organization (name_en, name_ar, time_zone) VALUES ('Wahat', 'واحات', 'Asia/Riyadh');
		INSERT INTO users (email, first_name, last_name, status) VALUES ('invited@x.example', 'I', 'N', 'invited'), ('gone@x.example', 'G', 'O', 'suspended');
		INSERT INTO signin_events (id, at, user_id, app, session_id, ip, result) VALUES
			('e1', now(), '`+root.String()+`', 'admin', 's1', '10.0.0.1', 'ok'),
			('e2', now(), '`+root.String()+`', 'admin', 's2', '10.0.0.1', 'ok'),
			('e3', now(), '`+auditor.String()+`', 'admin', 's3', '10.0.0.2', 'ok'),
			('e4', now() - interval '3 days', '`+auditor.String()+`', 'admin', 's4', '10.0.0.2', 'ok'),
			('e5', now() - interval '1 hour', '`+auditor.String()+`', 'admin', '', '10.0.0.9', 'wrong'),
			('e6', now() - interval '2 hours', '`+auditor.String()+`', 'admin', '', '10.0.0.9', 'locked'),
			('e7', now() - interval '2 days', '`+local.String()+`', 'admin', '', '10.0.0.9', 'wrong'),
			('e8', now() - interval '9 days', '`+local.String()+`', 'admin', 's8', '10.0.0.3', 'ok');
		INSERT INTO audit_events (app, actor_name, action, outcome) SELECT 'admin', 'Root', 'user.update', 'ok' FROM generate_series(1, 7);
		INSERT INTO audit_events (app, actor_name, action, outcome) VALUES ('admin', 'Someone', 'access.denied', 'denied');`); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	o, err := s.Get(ctx, actor(root))
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("a service that does not answer held the page for %s", took)
	}
	if len(o.Health) != 3 || !o.Health[0].OK || o.Health[1].OK || o.Health[2].OK || o.Health[0].ID != "database" {
		t.Errorf("health: %+v", o.Health)
	}
	if o.People == nil || o.People.Active != 3 || o.People.Invited != 1 || o.People.Suspended != 1 {
		t.Errorf("people: %+v", o.People)
	}
	// Seven days, oldest first; someone who signed in twice counts once; a sign-in nine days ago is outside.
	if len(o.SignedIn) != 7 || o.SignedIn[6].People != 2 || o.SignedIn[3].People != 1 || o.SignedIn[0].People+o.SignedIn[1].People+o.SignedIn[2].People+o.SignedIn[4].People+o.SignedIn[5].People != 0 {
		t.Errorf("signed in by day: %+v", o.SignedIn)
	}
	if o.Failed == nil || o.Failed.Failed != 2 || o.Failed.Accounts != 1 {
		t.Errorf("failed sign-ins in 24 hours: %+v", o.Failed)
	}
	if len(o.Apps) != 1 || o.Apps[0].ID != "drive" {
		t.Errorf("apps: %+v", o.Apps)
	}
	if len(o.Activity) != 5 || o.Activity[0].Action != "user.update" {
		t.Errorf("activity: %+v", o.Activity)
	}

	// Each part needs the right to see that part of Admin, for the whole organization.
	o, err = s.Get(ctx, actor(auditor))
	if err != nil || o.Health != nil || o.People != nil || o.SignedIn != nil || o.Failed != nil || o.Apps != nil || len(o.Activity) != 5 {
		t.Errorf("an auditor sees more than the log: %+v, %v", o, err)
	}
	o, err = s.Get(ctx, actor(local))
	if err != nil || o.People != nil || o.Activity != nil || o.Failed != nil || o.Health != nil {
		t.Errorf("an administrator of one department sees figures of the whole organization: %+v, %v", o, err)
	}
	o, err = s.Get(ctx, actor(uuid.New()))
	if err != nil || o.People != nil || o.Activity != nil || o.Apps != nil || o.Health != nil {
		t.Errorf("someone with no role: %+v, %v", o, err)
	}
}
