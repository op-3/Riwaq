package notify

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"riwaq/admin/internal/agent"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/testdb"
)

func TestSystemNotifications(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	post := &fakeMail{}
	s := New(pool, post, "https://riwaq.example/admin")
	if _, err := pool.Exec(ctx, `INSERT INTO organization (name_en, name_ar, default_lang, time_zone) VALUES ('X', 'س', 'en', 'UTC') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	actor := func(email, role string) *authz.Actor {
		return testdb.Actor(t, pool, authz.Actor{ID: testdb.Admin(t, pool, email, role, nil), Name: email, AuthTime: time.Now()})
	}
	root, guard := actor("root@x.example", "super_admin"), actor("guard@x.example", "security_admin")
	if _, err := pool.Exec(ctx, `UPDATE users SET lang = 'ar' WHERE id = $1`, root.ID); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	at := func(d time.Duration) *time.Time { t := now.Add(-d); return &t }
	failed := func(id, kind, code string, params map[string]string, ended *time.Time) agent.Operation {
		op := agent.Operation{ID: id, Kind: kind, State: "failed", Params: params, EndedAt: ended}
		op.Failure = &struct {
			Code   string `json:"code"`
			Detail string `json:"detail"`
		}{Code: code}
		return op
	}
	ops := map[string][]agent.Operation{
		"update": {
			failed("op-1", "update.apply", "rolled_back", map[string]string{"version": "1.4.0"}, at(time.Hour)),
			{ID: "op-2", Kind: "update.apply", State: "done", EndedAt: at(time.Hour)},
			failed("op-3", "release.import", "bad_signature", nil, at(time.Hour)), // a refused package is shown where it was uploaded
		},
		"backup": {
			failed("op-4", "backup.create", "destination_unreachable", map[string]string{"scope": "full"}, at(2*time.Hour)),
			failed("op-5", "backup.create", "disk_full", nil, at(48*time.Hour)), // old news
			failed("op-6", "backup.delete", "not_found", nil, at(time.Hour)),
		},
	}
	w := Watched{
		Newer:      func(context.Context) (string, error) { return "1.4.1", nil },
		Operations: func(_ context.Context, f string) ([]agent.Operation, error) { return ops[f], nil },
	}
	s.watchOnce(ctx, w, now)
	s.watchOnce(ctx, w, now) // told once

	p, err := s.Panel(ctx, root, "")
	if err != nil {
		t.Fatal(err)
	}
	kinds := []string{}
	for _, n := range p.Items {
		kinds = append(kinds, n.Topic+"/"+n.Kind)
	}
	got := strings.Join(kinds, " ")
	for _, want := range []string{"updates/update_available", "updates/update_rolled_back", "backup/backup_failed"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	if len(p.Items) != 3 || p.Unread != 3 {
		t.Fatalf("panel: %s, unread %d", got, p.Unread)
	}
	// Security administrators may not view Updates or Backup: they are not told.
	if p, err := s.Panel(ctx, guard, ""); err != nil || len(p.Items) != 0 {
		t.Fatalf("security admin sees %+v %v", p.Items, err)
	}
	if _, err := s.Deliver(ctx); err != nil {
		t.Fatal(err)
	}
	if len(post.sent) != 3 {
		t.Fatalf("emails: %q", post.sent)
	}
	for _, m := range post.sent {
		if !strings.HasPrefix(m, "root@x.example | رِواق") || strings.Contains(m, "guard@") {
			t.Errorf("email: %q", m)
		}
	}
	if !strings.Contains(strings.Join(post.sent, "\n"), "https://riwaq.example/admin/backup") {
		t.Error("no link to Backup")
	}

	// Backup set to "In Riwaq" only and Updates to nothing: no email, and the update not in the panel.
	if _, err := s.SaveSettings(ctx, root, Settings{Security: Channels{true, true}, Updates: Channels{false, false}, Backup: Channels{true, false}}); err != nil {
		t.Fatal(err)
	}
	ops["backup"] = append(ops["backup"], failed("op-7", "backup.restore", "checksum_mismatch", nil, at(time.Minute)))
	w.Newer = func(context.Context) (string, error) { return "1.5.0", nil }
	s.watchOnce(ctx, w, now)
	if _, err := s.Deliver(ctx); err != nil || len(post.sent) != 3 {
		t.Fatalf("emails after turning them off: %d %v", len(post.sent), err)
	}
	p, _ = s.Panel(ctx, root, "")
	if len(p.Items) != 4 || p.Items[0].Kind != "restore_failed" {
		t.Fatalf("after: %+v", p.Items)
	}
	// Without an Agent, or with nothing newer, nothing is raised.
	s.watchOnce(ctx, Watched{Newer: func(context.Context) (string, error) { return "", nil }, Operations: func(context.Context, string) ([]agent.Operation, error) { return nil, errors.New("absent") }}, now)
	if p, _ := s.Panel(ctx, root, ""); len(p.Items) != 4 {
		t.Fatalf("raised without anything new: %d", len(p.Items))
	}
}
