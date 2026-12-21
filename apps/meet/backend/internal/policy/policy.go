// Package policy holds the organization's rules for Meet, which administrators set in Admin: who may create
// meetings, guests and waiting rooms, recording, sharing and limits, encryption and captions, and the media modes.
// Every rule is applied on the server.
package policy

import (
	"slices"
	"strings"
)

type Policy struct {
	// Creating and joining.
	Creators         string   `json:"creators"` // everyone, groups
	CreatorGroups    []string `json:"creatorGroups"`
	LinkJoin         string   `json:"linkJoin"` // org_and_guests, org, invited: the widest access a meeting may have
	StartWithoutHost bool     `json:"startWithoutHost"`
	RepeatMonths     int      `json:"repeatMonths"` // how long a series may run; 0: no limit
	// Guests and the waiting room.
	Guests          bool   `json:"guests"`
	GuestsWait      bool   `json:"guestsWait"`
	OrgWaitingRoom  string `json:"orgWaitingRoom"` // organizer, always, never
	GuestChat       bool   `json:"guestChat"`
	GuestShare      bool   `json:"guestShare"`
	GuestRecordings bool   `json:"guestRecordings"`
	// Recording.
	Recording       bool     `json:"recording"`
	Recorders       string   `json:"recorders"` // hosts, hosts_and_groups, groups
	RecorderGroups  []string `json:"recorderGroups"`
	RecordingAccess string   `json:"recordingAccess"` // meeting, organizer, organization
	RecordingMonths int      `json:"recordingMonths"` // kept this long, 0: until deleted
	RecordingLinks  bool     `json:"recordingLinks"`
	// Sharing, chat and limits.
	Share      string `json:"share"` // everyone, hosts
	Chat       string `json:"chat"`  // everyone, hosts, off
	Reactions  bool   `json:"reactions"`
	MaxMinutes int    `json:"maxMinutes"`
	MaxPeople  int    `json:"maxPeople"`
	// Encryption.
	E2EE       string   `json:"e2ee"` // off, available, required
	E2EEGroups []string `json:"e2eeGroups"`
	// Captions.
	Captions      bool     `json:"captions"`
	CaptionLangs  []string `json:"captionLangs"`
	CaptionPeople string   `json:"captionPeople"` // everyone, members
}

// Default is what a new installation starts with: open enough to use at once, guests waiting to be let in.
func Default() Policy {
	return Policy{
		Creators: "everyone", LinkJoin: "org_and_guests", RepeatMonths: 12,
		Guests: true, GuestsWait: true, OrgWaitingRoom: "organizer", GuestChat: true,
		Recording: true, Recorders: "hosts", RecordingAccess: "meeting", RecordingMonths: 12,
		Share: "everyone", Chat: "everyone", Reactions: true, MaxMinutes: 8 * 60, MaxPeople: 100,
		E2EE: "available", Captions: true, CaptionLangs: []string{"ar", "en"}, CaptionPeople: "everyone",
		CreatorGroups: []string{}, RecorderGroups: []string{}, E2EEGroups: []string{},
	}
}

// Limits that hold whatever an administrator chooses.
const (
	MaxPeopleCeiling = 1000
	MaxMinutesLimit  = 24 * 60
)

func oneOf(v string, allowed ...string) bool { return slices.Contains(allowed, v) }

// Problems says what is wrong, field by field.
func (p *Policy) Problems() map[string]string {
	bad := map[string]string{}
	check := func(field string, ok bool, why string) {
		if !ok {
			bad[field] = why
		}
	}
	check("creators", oneOf(p.Creators, "everyone", "groups"), "Choose everyone or groups.")
	check("creatorGroups", p.Creators != "groups" || len(p.CreatorGroups) > 0, "Choose at least one group.")
	check("linkJoin", oneOf(p.LinkJoin, "org_and_guests", "org", "invited"), "Choose who can join with a link.")
	check("repeatMonths", p.RepeatMonths >= 0 && p.RepeatMonths <= 60, "Between 0 and 60 months.")
	check("orgWaitingRoom", oneOf(p.OrgWaitingRoom, "organizer", "always", "never"), "Choose an option.")
	check("recorders", oneOf(p.Recorders, "hosts", "hosts_and_groups", "groups"), "Choose who can record.")
	check("recorderGroups", p.Recorders == "hosts" || len(p.RecorderGroups) > 0, "Choose at least one group.")
	check("recordingAccess", oneOf(p.RecordingAccess, "meeting", "organizer", "organization"), "Choose who can open recordings.")
	check("recordingMonths", p.RecordingMonths >= 0 && p.RecordingMonths <= 120, "Between 0 and 120 months.")
	check("share", oneOf(p.Share, "everyone", "hosts"), "Choose everyone or hosts.")
	check("chat", oneOf(p.Chat, "everyone", "hosts", "off"), "Choose an option.")
	check("maxMinutes", p.MaxMinutes >= 15 && p.MaxMinutes <= MaxMinutesLimit, "Between 15 minutes and 24 hours.")
	check("maxPeople", p.MaxPeople >= 2 && p.MaxPeople <= MaxPeopleCeiling, "Between 2 and 1000.")
	check("e2ee", oneOf(p.E2EE, "off", "available", "required"), "Choose an option.")
	check("captionPeople", oneOf(p.CaptionPeople, "everyone", "members"), "Choose an option.")
	for _, l := range p.CaptionLangs {
		check("captionLangs", oneOf(l, "ar", "en"), "Arabic and English only.")
	}
	check("captionLangs", !p.Captions || len(p.CaptionLangs) > 0, "Choose at least one language.")
	for _, gs := range [][]string{p.CreatorGroups, p.RecorderGroups, p.E2EEGroups} {
		if len(gs) > 200 {
			bad["groups"] = "Too many groups."
		}
	}
	return bad
}

// Normalize fills what an older or partial copy lacks.
func (p *Policy) Normalize() {
	for _, s := range []*[]string{&p.CreatorGroups, &p.RecorderGroups, &p.E2EEGroups, &p.CaptionLangs} {
		if *s == nil {
			*s = []string{}
		}
	}
}

// Groups is how a person's groups are found: the directory's GroupsOf.
type Groups func(userID string) []string

func inAny(groups Groups, userID string, wanted []string) bool {
	for _, g := range groups(userID) {
		if slices.Contains(wanted, g) {
			return true
		}
	}
	return false
}

// MayCreate is whether a person may create meetings. Others can still join meetings they are invited to.
func (p *Policy) MayCreate(groups Groups, userID string) bool {
	return p.Creators == "everyone" || inAny(groups, userID, p.CreatorGroups)
}

// E2EERequired is whether a person's meetings must be encrypted end to end.
func (p *Policy) E2EERequired(groups Groups, userID string) bool {
	return p.E2EE == "required" || p.E2EE != "off" && len(p.E2EEGroups) > 0 && inAny(groups, userID, p.E2EEGroups)
}

// E2EEAllowed is whether a meeting may be encrypted at all.
func (p *Policy) E2EEAllowed() bool { return p.E2EE != "off" || len(p.E2EEGroups) > 0 }

// MayRecord is whether a person in a meeting, with their role there, may start a recording.
func (p *Policy) MayRecord(groups Groups, userID string, host bool) bool {
	if !p.Recording || userID == "" {
		return false
	}
	switch p.Recorders {
	case "hosts":
		return host
	case "hosts_and_groups":
		return host || inAny(groups, userID, p.RecorderGroups)
	default:
		return inAny(groups, userID, p.RecorderGroups)
	}
}

// accessRank orders a meeting's access settings from the narrowest.
var accessRank = map[string]int{"invited": 0, "organization": 1, "invited_and_guests": 2}

// AccessAllowed is whether a meeting's access setting is within the policy.
func (p *Policy) AccessAllowed(access string) bool {
	r, ok := accessRank[access]
	if !ok {
		return false
	}
	switch p.LinkJoin {
	case "invited":
		return r == 0
	case "org":
		return r <= 1
	default:
		return r <= 2 && (r < 2 || p.Guests)
	}
}

// WaitingRoomAllowed is whether a meeting's waiting room setting is within the policy, for its access setting.
func (p *Policy) WaitingRoomAllowed(w, access string) bool {
	switch {
	case !oneOf(w, "off", "guests", "everyone"):
		return false
	case p.OrgWaitingRoom == "always":
		return w == "everyone"
	case p.OrgWaitingRoom == "never" && w == "everyone":
		return false
	case access == "invited_and_guests" && p.GuestsWait && w == "off":
		return false
	}
	return true
}

// CleanLangs keeps the known caption languages, in a fixed order.
func CleanLangs(ls []string) []string {
	out := []string{}
	for _, l := range []string{"ar", "en"} {
		if slices.Contains(ls, strings.ToLower(l)) {
			out = append(out, l)
		}
	}
	return out
}
