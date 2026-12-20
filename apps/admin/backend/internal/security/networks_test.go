package security_test

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	. "riwaq/admin/internal/security"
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

func TestNetworks(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	s := New(pool)
	office := netip.MustParseAddr("10.20.3.4")
	actor := func(id uuid.UUID, ip netip.Addr) *authz.Actor {
		return testdb.Actor(t, pool, authz.Actor{ID: id, Name: "Tester", AuthTime: time.Now(), IP: ip})
	}
	rootID := testdb.Admin(t, pool, "root@x.example", "super_admin", nil)
	root := actor(rootID, office)
	viewer := actor(testdb.Admin(t, pool, "sec-view@x.example", "auditor", nil), office)
	expect := func(what, want string, err error) {
		t.Helper()
		if got := code(err); got != want {
			t.Errorf("%s: got %s, want %s", what, got, want)
		}
	}
	list := func() Networks {
		t.Helper()
		n, err := s.List(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Who may read and change.
	if _, err := s.List(ctx, viewer); code(err) != "forbidden" {
		t.Errorf("someone without the right reads the networks: %s", code(err))
	}
	expect("someone without the right adds one", "forbidden", s.Add(ctx, viewer, NetworkInput{Kind: "trusted", Name: "x", CIDR: "10.0.0.0/8"}))

	// What is accepted.
	for want, in := range map[string]NetworkInput{
		"kind:unknown":     {Kind: "friendly", Name: "x", CIDR: "10.0.0.0/8"},
		"name:required":    {Kind: "trusted", Name: "  ", CIDR: "10.0.0.0/8"},
		"cidr:not_address": {Kind: "trusted", Name: "x", CIDR: "office"},
		"cidr:own_address": {Kind: "blocked", CIDR: "10.20.0.0/16"},
		"cidr:too_wide":    {Kind: "blocked", CIDR: "128.0.0.0/1"},
	} {
		expect(want, want, s.Add(ctx, root, in))
	}
	expect("an address with a zone", "cidr:not_address", s.Add(ctx, root, NetworkInput{Kind: "blocked", CIDR: "fe80::1%eth0"}))
	expect("the whole internet", "cidr:too_wide", s.Add(ctx, root, NetworkInput{Kind: "blocked", CIDR: "::/0"}))
	expect("their own single address", "cidr:own_address", s.Add(ctx, root, NetworkInput{Kind: "blocked", CIDR: "10.20.3.4"}))
	expect("head office", "ok", s.Add(ctx, root, NetworkInput{Kind: "trusted", Name: " Head   office ", CIDR: "10.20.9.9/16"}))
	expect("the same range again", "cidr:taken", s.Add(ctx, root, NetworkInput{Kind: "trusted", Name: "Again", CIDR: "10.20.0.0/16"}))
	expect("vpn", "ok", s.Add(ctx, root, NetworkInput{Kind: "trusted", Name: "VPN", CIDR: "2001:db8::/32"}))
	expect("one blocked address", "ok", s.Add(ctx, root, NetworkInput{Kind: "blocked", Name: "Repeated attacks", CIDR: "203.0.113.40"}))
	expect("a blocked range", "ok", s.Add(ctx, root, NetworkInput{Kind: "blocked", CIDR: "192.0.2.77/24"}))

	n := list()
	if len(n.Trusted) != 2 || len(n.Blocked) != 2 || n.Trusted[0].Name != "Head office" || n.Trusted[0].Cidr != "10.20.0.0/16" || n.Blocked[0].Cidr != "203.0.113.40/32" || n.Blocked[1].Cidr != "192.0.2.0/24" {
		t.Fatalf("list: %+v", n)
	}
	if n.YourAddress != "10.20.3.4" || n.YourNetwork == nil || *n.YourNetwork != n.Trusted[0].ID || n.Required {
		t.Errorf("where the reader is: %+v", n)
	}
	head, vpn := n.Trusted[0].ID, n.Trusted[1].ID

	// What is in force.
	trusted, err := s.Trusted(ctx)
	if err != nil || len(trusted) != 2 {
		t.Fatalf("trusted: %v %v", trusted, err)
	}
	for ip, want := range map[string]bool{"203.0.113.40": true, "203.0.113.41": false, "192.0.2.200": true, "10.20.3.4": false, "2001:db8::1": false} {
		if got, err := s.Blocked(ctx, netip.MustParseAddr(ip)); err != nil || got != want {
			t.Errorf("%s blocked: %v, want %v (%v)", ip, got, want, err)
		}
	}

	// While no role of theirs needs a trusted network, an administrator may switch off the one they are on.
	expect("switching off", "ok", s.SetEnabled(ctx, root, head, false))
	if tr, _ := s.Trusted(ctx); len(tr) != 1 {
		t.Errorf("a network that is switched off still counts: %v", tr)
	}
	if n := list(); n.YourNetwork != nil {
		t.Error("a network that is switched off is reported as the reader's")
	}
	expect("switching on", "ok", s.SetEnabled(ctx, root, head, true))
	expect("a blocked address can't be switched", "not_found", s.SetEnabled(ctx, root, n.Blocked[0].ID, false))
	expect("an unknown network", "not_found", s.SetEnabled(ctx, root, uuid.New(), false))

	// Once one of their roles works only on a trusted network, they can't take away the one they are on.
	if _, err := pool.Exec(ctx, `UPDATE roles SET trusted_network_only = true WHERE key = 'super_admin'`); err != nil {
		t.Fatal(err)
	}
	if !list().Required {
		t.Error("the list does not say that a role needs a trusted network")
	}
	expect("switching off their own network", "own_network", s.SetEnabled(ctx, root, head, false))
	expect("removing their own network", "own_network", s.Remove(ctx, root, head))
	expect("removing another network", "ok", s.Remove(ctx, root, vpn))
	expect("a second network over the same address", "ok", s.Add(ctx, root, NetworkInput{Kind: "trusted", Name: "Floor 3", CIDR: "10.20.3.0/24"}))
	expect("now the wide one may go: the narrow one still covers them", "ok", s.Remove(ctx, root, head))
	if tr, _ := s.Trusted(ctx); len(tr) != 1 || !tr[0].Contains(office) {
		t.Errorf("after the removal: %v", tr)
	}
	expect("removing a blocked address", "ok", s.Remove(ctx, root, n.Blocked[0].ID))
	if got, _ := s.Blocked(ctx, netip.MustParseAddr("203.0.113.40")); got {
		t.Error("a removed address is still blocked")
	}
	expect("removing twice", "not_found", s.Remove(ctx, root, n.Blocked[0].ID))

	// The overview reports what is so, and who may read it.
	if _, err := s.Overview(ctx, viewer); code(err) != "forbidden" {
		t.Errorf("someone without the right reads the overview: %s", code(err))
	}
	o, err := s.Overview(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	met := map[string]bool{}
	for _, c := range o.Checks {
		met[c.ID] = c.Met
	}
	// One super administrator, two-step asked of no one, never reviewed; records are kept for ever.
	if len(o.Checks) != 4 || met["two_step"] || met["super_admins"] || met["review"] || !met["records"] || o.SuperAdmins != 1 || o.BlockedAddresses != 1 || o.TwoStepFor != "no_one" || o.KeepDays != 0 {
		t.Errorf("overview: %+v", o)
	}
	testdb.Admin(t, pool, "second@x.example", "super_admin", nil)
	if _, err := pool.Exec(ctx, `INSERT INTO access_reviews (due, finished_at) VALUES (current_date, now() - interval '30 days')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO settings (key, value) VALUES ('audit.keep', '{"days":90}')`); err != nil {
		t.Fatal(err)
	}
	o, err = s.Overview(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range o.Checks {
		met[c.ID] = c.Met
	}
	if met["two_step"] || !met["super_admins"] || !met["review"] || met["records"] || o.KeepDays != 90 {
		t.Errorf("overview after the changes: %+v", o)
	}

	var events int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action LIKE 'network.%' AND outcome = 'ok'`).Scan(&events); err != nil || events != 10 {
		t.Errorf("%d changes recorded, want 10 (%v)", events, err)
	}
}
