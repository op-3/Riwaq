package drivepolicy_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	. "riwaq/admin/internal/drivepolicy"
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

func TestDrivePolicy(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	s := &Service{Pool: pool}
	actor := func(id uuid.UUID) *authz.Actor {
		return testdb.Actor(t, pool, authz.Actor{ID: id, Name: "Tester", AuthTime: time.Now()})
	}
	root := actor(testdb.Admin(t, pool, "root@x.example", "super_admin", nil))
	people := actor(testdb.Admin(t, pool, "people@x.example", "user_admin", nil))

	// The defaults: no links outside, links end within 30 days, no scanning, the approved retention.
	p, err := s.Get(ctx, root)
	if err != nil || p.OutsideLinks || p.LinkDays != 30 || p.Scan != "off" || p.TrashDays != 30 || p.VersionsKept != 50 || p.VersionDays != 180 {
		t.Fatalf("defaults: %+v %v", p, err)
	}
	// Someone without the Drive area may neither read nor change it.
	if _, err := s.Get(ctx, people); code(err) != "forbidden" {
		t.Fatalf("read by a people administrator: %v", err)
	}
	good := Input{OutsideLinks: true, LinkDays: 14, LinkPassword: true, LinkDownload: false, BlockedExtensions: []string{".EXE", "bat", "exe"},
		TrashDays: 60, VersionsKept: 20, VersionDays: 90, Scan: "required"}
	if _, err := s.Save(ctx, people, good); code(err) != "forbidden" {
		t.Fatalf("change by a people administrator: %v", err)
	}
	for name, c := range map[string]struct {
		change func(*Input)
		want   string
	}{
		"link days":    {func(i *Input) { i.LinkDays = 400 }, "linkDays:range"},
		"no limit":     {func(i *Input) { z := int64(0); i.MaxFileBytes = &z }, "maxFileBytes:range"},
		"too large":    {func(i *Input) { z := int64(1) << 50; i.MaxFileBytes = &z }, "maxFileBytes:range"},
		"extension":    {func(i *Input) { i.BlockedExtensions = []string{"e x e"} }, "blockedExtensions:invalid"},
		"trash":        {func(i *Input) { i.TrashDays = 0 }, "trashDays:range"},
		"versions":     {func(i *Input) { i.VersionsKept = 0 }, "versionsKept:range"},
		"version days": {func(i *Input) { i.VersionDays = 0 }, "versionDays:range"},
		"scan":         {func(i *Input) { i.Scan = "sometimes" }, "scan:unknown"},
	} {
		in := good
		c.change(&in)
		if _, err := s.Save(ctx, root, in); code(err) != c.want {
			t.Errorf("%s: %v, want %s", name, err, c.want)
		}
	}
	max := int64(2 << 30)
	good.MaxFileBytes = &max
	p, err = s.Save(ctx, root, good)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.BlockedExtensions) != 2 || p.BlockedExtensions[0] != "exe" || p.BlockedExtensions[1] != "bat" || p.UpdatedBy == nil || *p.UpdatedBy != root.ID {
		t.Fatalf("saved: %+v", p)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'drive.policy' AND actor_id = $1`, root.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("audit entries %d: %v", n, err)
	}
	// Drive learns the rules from the feed, with the organization.
	if _, err := pool.Exec(ctx, `INSERT INTO organization (name_en, name_ar) VALUES ('Wahat', 'واحات') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	var changed int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM directory_changes WHERE entity = 'organization'`).Scan(&changed); err != nil || changed == 0 {
		t.Fatalf("no change noted: %v", err)
	}
	rows, err := db.New(pool).FeedOrganization(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatalf("feed: %v", err)
	}
	var got map[string]any
	_ = json.Unmarshal(rows[0].Data, &got)
	if got["driveOutsideLinks"] != true || got["driveLinkDays"] != float64(14) || got["driveLinkPassword"] != true || got["driveLinkDownload"] != false ||
		got["driveScan"] != "required" || got["driveTrashDays"] != float64(60) || got["driveMaxFileBytes"] != float64(max) {
		t.Fatalf("feed data: %v", got)
	}
}
