package meetings

import (
	"testing"

	"riwaq/meet/internal/policy"
)

// "Start a meeting now" sends a title and a time zone and nothing else. Whatever the organization's rules are, that
// has to give a meeting, with everything the rules allow. It was refused once, for the access setting it didn't send.
func TestAMeetingStartedNow(t *testing.T) {
	for name, x := range map[string]struct {
		change          func(*policy.Policy)
		access, waiting string
	}{
		"as installed":              {func(*policy.Policy) {}, "invited_and_guests", "guests"},
		"no guests":                 {func(p *policy.Policy) { p.Guests = false }, "organization", "guests"},
		"only the organization":     {func(p *policy.Policy) { p.LinkJoin = "org" }, "organization", "guests"},
		"only people invited":       {func(p *policy.Policy) { p.LinkJoin = "invited" }, "invited", "guests"},
		"everyone waits, always":    {func(p *policy.Policy) { p.OrgWaitingRoom = "always" }, "invited_and_guests", "everyone"},
		"the organization: no wait": {func(p *policy.Policy) { p.OrgWaitingRoom = "never" }, "invited_and_guests", "guests"},
	} {
		t.Run(name, func(t *testing.T) {
			pol := policy.Default()
			x.change(&pol)
			in := Input{Kind: "instant", Title: "Noura's meeting", TimeZone: "Asia/Muscat"}
			if err := (&Service{}).check(&in, pol, policy.DefaultMedia(), "0190a1b2-0000-7000-8000-000000000001", true); err != nil {
				t.Fatal(err)
			}
			want := Settings{Share: "everyone", Chat: "everyone", Reactions: true, Record: true, Captions: true, Breakout: true}
			if in.Access != x.access || in.WaitingRoom != x.waiting || in.Settings != want {
				t.Errorf("access %q, waiting room %q, settings %+v", in.Access, in.WaitingRoom, in.Settings)
			}
		})
	}
	// What the rules turn off stays off, and a change of a meeting is not filled in.
	pol := policy.Default()
	pol.Recording, pol.Reactions = false, false
	in := Input{Kind: "instant", Title: "x"}
	if err := (&Service{}).check(&in, pol, policy.DefaultMedia(), "0190a1b2-0000-7000-8000-000000000001", true); err != nil || in.Settings.Record || in.Settings.Reactions {
		t.Errorf("%v %+v", err, in.Settings)
	}
	in = Input{Title: "x"}
	if err := (&Service{}).check(&in, pol, policy.DefaultMedia(), "0190a1b2-0000-7000-8000-000000000001", false); err == nil {
		t.Error("a change without an access setting was accepted")
	}
}
