package live

import "testing"

func TestDecide(t *testing.T) {
	all := MediaPolicy{Allowed: []Mode{Direct, Hosted, Server}, Default: "auto", DirectMax: 2, HostMax: 5}
	noHost := MediaPolicy{Allowed: []Mode{Direct, Server}, Default: "auto", DirectMax: 2, HostMax: 5}
	onlyDirect := MediaPolicy{Allowed: []Mode{Direct}, Default: "auto", DirectMax: 4}
	cases := []struct {
		name   string
		p      MediaPolicy
		chosen string
		s      Situation
		n      Needs
		mode   Mode
		reason string
	}{
		{"two people talk directly", all, "", Situation{People: 2, ServerReady: true}, Needs{}, Direct, "small"},
		{"a third person moves the meeting to the server", all, "", Situation{People: 3, Current: Direct, ServerReady: true, HostReady: true}, Needs{}, Server, "server"},
		{"back to two stays on the server", all, "", Situation{People: 2, Current: Server, ServerReady: true}, Needs{}, Server, "server"},
		{"recording needs the server", all, "", Situation{People: 2, Current: Direct, ServerReady: true}, Needs{Recording: true}, Server, "needs_server"},
		{"supervision without a server is refused, not faked", all, "", Situation{People: 2, Current: Direct}, Needs{Supervision: true}, "", "server_needed_unavailable"},
		{"a guest prefers the server", all, "", Situation{People: 2, Guests: true, ServerReady: true}, Needs{}, Server, "server"},
		{"a guest stays direct when there is no server", noHost, "", Situation{People: 2, Guests: true}, Needs{}, Direct, "small"},
		{"no server: a capable device hosts", all, "", Situation{People: 4, Current: Direct, HostReady: true}, Needs{}, Hosted, "server_unavailable"},
		// A meeting with slower media rather than none: everyone connects to everyone, within the host size limit.
		{"no server, host mode off: everyone directly", noHost, "", Situation{People: 4, Current: Direct, HostReady: true}, Needs{}, Direct, "direct_fallback"},
		{"no server, no capable device: everyone directly", all, "", Situation{People: 4, Current: Direct}, Needs{}, Direct, "direct_fallback"},
		{"no server, no device, direct broken: nothing", all, "", Situation{People: 4, Current: Direct, DirectBroke: true}, Needs{}, "", "no_mode_possible"},
		{"too many for a host", all, "", Situation{People: 6, Current: Direct, HostReady: true}, Needs{}, "", "no_mode_possible"},
		{"direct that broke moves up", all, "", Situation{People: 2, Current: Direct, ServerReady: true, DirectBroke: true}, Needs{}, Server, "server"},
		{"host mode is kept when the server is still away", all, "", Situation{People: 4, Current: Hosted, HostReady: true}, Needs{}, Hosted, "server_unavailable"},
		{"host mode never falls back to direct", all, "", Situation{People: 2, Current: Hosted, HostReady: true}, Needs{}, Hosted, "server_unavailable"},
		{"the server lost and none other: host keeps the meeting", all, "", Situation{People: 3, Current: Server, HostReady: true}, Needs{}, Hosted, "server_unavailable"},
		{"the host left, two remain: they talk directly", all, "", Situation{People: 2, Current: Hosted}, Needs{}, Direct, "small"},
		{"only direct allowed, too many", onlyDirect, "", Situation{People: 5}, Needs{}, "", "no_mode_possible"},
		{"fixed direct within the limit", all, "direct", Situation{People: 2}, Needs{}, Direct, "fixed"},
		{"fixed direct over the limit is refused, not moved", all, "direct", Situation{People: 3, ServerReady: true}, Needs{}, "", "too_many_for_direct"},
		{"fixed server without a server", all, "sfu", Situation{People: 2}, Needs{}, "", "server_unavailable"},
		{"fixed mode the organization does not allow", noHost, "host", Situation{People: 2}, Needs{}, "", "mode_not_allowed"},
		{"fixed host with recording", all, "host", Situation{People: 3, HostReady: true}, Needs{Recording: true}, "", "needs_server"},
		{"one person alone with fixed host waits for others", all, "host", Situation{People: 1}, Needs{}, Hosted, "fixed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := Decide(c.p, c.chosen, c.s, c.n)
			if d.Mode != c.mode || d.Reason != c.reason {
				t.Fatalf("got %q %q, want %q %q", d.Mode, d.Reason, c.mode, c.reason)
			}
		})
	}
}

func TestHostScore(t *testing.T) {
	p := HostPolicy{MinCores: 4, MinUplinkKbps: 2000, StreamKbps: 500}
	good := Caps{Browser: "chrome", Cores: 8, UplinkKbps: 20000, Reach: "public", Battery: "charging", Forward: true}
	if hostScore(p, good, 5) == 0 {
		t.Fatal("a capable desktop must be able to host five")
	}
	if HostNeedKbps(p, 5) != 8000 {
		t.Fatalf("need for five: %d", HostNeedKbps(p, 5))
	}
	for name, c := range map[string]Caps{
		"symmetric NAT":  {Cores: 8, UplinkKbps: 20000, Reach: "symmetric", Forward: true},
		"only relay":     {Cores: 8, UplinkKbps: 20000, Reach: "relay", Forward: true},
		"slow upload":    {Cores: 8, UplinkKbps: 5000, Reach: "public", Forward: true},
		"on battery":     {Cores: 8, UplinkKbps: 20000, Reach: "public", Battery: "battery", Forward: true},
		"phone":          {Cores: 8, UplinkKbps: 20000, Reach: "public", Mobile: true, Forward: true},
		"two cores":      {Cores: 2, UplinkKbps: 20000, Reach: "public", Forward: true},
		"can't forward":  {Cores: 8, UplinkKbps: 20000, Reach: "public"},
		"upload unknown": {Cores: 8, Reach: "public", Forward: true},
	} {
		if s := hostScore(p, c, 5); s != 0 {
			t.Errorf("%s: score %v, want 0", name, s)
		}
	}
}
