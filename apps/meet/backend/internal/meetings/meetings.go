package meetings

import (
	"context"
	"encoding/json"
	"errors"
	"net/mail"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"riwaq/common/httpx"
	"riwaq/meet/internal/db"
	"riwaq/meet/internal/policy"
)

// Settings are what people may do in a meeting. Hosts can change them while it runs.
type Settings struct {
	Share       string `json:"share"` // everyone, hosts
	Chat        string `json:"chat"`  // everyone, hosts, off
	Reactions   bool   `json:"reactions"`
	MutedOnJoin bool   `json:"mutedOnJoin"`
	Record      bool   `json:"record"`
	Captions    bool   `json:"captions"`
	Breakout    bool   `json:"breakout"`
	Mode        string `json:"mode,omitempty"` // the organizer's choice of connection mode, when allowed: auto, direct, host, sfu
}

// InviteIn is someone to invite: a person in the directory, or a guest by email address.
type InviteIn struct {
	UserID string `json:"userId,omitempty"`
	Email  string `json:"email,omitempty"`
	Role   string `json:"role,omitempty"` // member, cohost
}

// Input creates or changes a meeting.
type Input struct {
	Kind        string     `json:"kind"` // instant, scheduled
	Title       string     `json:"title"`
	Description string     `json:"description"`
	StartsAt    *time.Time `json:"startsAt"`
	Minutes     int        `json:"minutes"`
	TimeZone    string     `json:"timeZone"`
	Repeat      *Repeat    `json:"repeat"`
	Access      string     `json:"access"`
	WaitingRoom string     `json:"waitingRoom"`
	E2EE        bool       `json:"e2ee"`
	Settings    Settings   `json:"settings"`
	Invite      []InviteIn `json:"invite"`
	// Remove takes people off the list, by their ID in it.
	Remove []string `json:"remove"`
	// Notify sends invitations, or tells invited people about a change.
	Notify bool `json:"notify"`
	// Version is the version the change was made from; a change from an older one is refused.
	Version int `json:"version"`
	// Occurrence, when changing or cancelling one occurrence of a series alone: its original start.
	Occurrence *time.Time `json:"occurrence"`
}

// Person is someone in a meeting's list, as people see it.
type Person struct {
	ID       string `json:"id"`
	UserID   string `json:"userId,omitempty"`
	Email    string `json:"email,omitempty"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	Response string `json:"response"`
	Guest    bool   `json:"guest"`
}

// Meeting is a meeting as one person sees it.
type Meeting struct {
	ID            string     `json:"id"`
	Code          string     `json:"code"`
	Link          string     `json:"link"`
	Kind          string     `json:"kind"`
	Title         string     `json:"title"`
	Description   string     `json:"description"`
	OrganizerID   string     `json:"organizerId"`
	OrganizerName string     `json:"organizerName"`
	StartsAt      *time.Time `json:"startsAt"`
	Minutes       int        `json:"minutes"`
	TimeZone      string     `json:"timeZone"`
	Repeat        *Repeat    `json:"repeat"`
	Access        string     `json:"access"`
	WaitingRoom   string     `json:"waitingRoom"`
	E2EE          bool       `json:"e2ee"`
	Settings      Settings   `json:"settings"`
	Cancelled     bool       `json:"cancelled"`
	Version       int        `json:"version"`
	// You is this person's part: organizer, cohost, member (invited), or none.
	You      string   `json:"you"`
	Response string   `json:"response,omitempty"`
	CanEdit  bool     `json:"canEdit"`
	People   []Person `json:"people"`
	// Live is the meeting running now, if it is.
	Live *LiveView `json:"live,omitempty"`
}

type LiveView struct {
	Since  time.Time `json:"since"`
	People int       `json:"people"`
	Locked bool      `json:"locked"`
}

func settingsOf(raw []byte) Settings {
	var s Settings
	_ = json.Unmarshal(raw, &s)
	return s
}

func repeatOf(raw []byte) *Repeat {
	if len(raw) == 0 {
		return nil
	}
	var r Repeat
	if json.Unmarshal(raw, &r) != nil {
		return nil
	}
	return &r
}

// role is a person's part in a meeting: organizer, cohost, member, or none.
func role(m db.Meeting, invitees []db.Invitee, userID uuid.UUID) (string, *db.Invitee) {
	if m.OrganizerID == userID {
		return "organizer", nil
	}
	for i := range invitees {
		if inv := &invitees[i]; inv.UserID != nil && *inv.UserID == userID {
			return inv.Role, inv
		}
	}
	return "none", nil
}

func (s *Service) view(m db.Meeting, invitees []db.Invitee, userID uuid.UUID) Meeting {
	you, inv := role(m, invitees, userID)
	out := Meeting{
		ID: m.ID.String(), Code: m.Code, Link: s.Link(m.Code), Kind: m.Kind, Title: m.Title, Description: m.Description,
		OrganizerID: m.OrganizerID.String(), StartsAt: m.StartsAt, TimeZone: m.TimeZone, Repeat: repeatOf(m.Repeat),
		Access: m.Access, WaitingRoom: m.WaitingRoom, E2EE: m.E2ee, Settings: settingsOf(m.Settings),
		Cancelled: m.CancelledAt != nil, Version: int(m.Version), You: you, CanEdit: you == "organizer" || you == "cohost",
		People: []Person{},
	}
	if m.Minutes != nil {
		out.Minutes = int(*m.Minutes)
	}
	if p, ok := s.Directory.Person(m.OrganizerID.String()); ok {
		out.OrganizerName = p.Name()
	}
	if inv != nil {
		out.Response = inv.Response
	}
	// The list of people is for those in the meeting's list; someone who only has the link sees the title.
	if you != "none" {
		for _, i := range invitees {
			out.People = append(out.People, s.person(i))
		}
	}
	return out
}

func (s *Service) person(i db.Invitee) Person {
	p := Person{ID: i.ID.String(), Role: i.Role, Response: i.Response}
	if i.UserID != nil {
		p.UserID = i.UserID.String()
		if d, ok := s.Directory.Person(p.UserID); ok {
			p.Name, p.Email = d.Name(), d.Email
		}
	} else if i.Email != nil {
		p.Email, p.Name, p.Guest = *i.Email, *i.Email, true
	}
	return p
}

// fill gives a new meeting what its creator did not choose: "Start a meeting now" asks for nothing but a title. It is
// as open as the organization allows, guests wait, and everything the organization allows is on.
func fill(in *Input, pol policy.Policy) {
	if in.Access == "" {
		for _, a := range []string{"invited_and_guests", "organization", "invited"} {
			if pol.AccessAllowed(a) {
				in.Access = a
				break
			}
		}
	}
	if in.WaitingRoom == "" {
		in.WaitingRoom = "guests"
	}
	if in.Settings == (Settings{}) {
		in.Settings = Settings{Reactions: true, Record: true, Captions: true, Breakout: true}
	}
}

// check validates an input against the organization's rules, for the person creating or changing the meeting.
func (s *Service) check(in *Input, pol policy.Policy, media policy.Media, userID string, creating bool) error {
	bad := map[string]string{}
	if creating {
		fill(in, pol)
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		bad["title"] = "required"
	} else if len([]rune(in.Title)) > 200 {
		bad["title"] = "At most 200 characters."
	}
	if len([]rune(in.Description)) > 5000 {
		bad["description"] = "At most 5000 characters."
	}
	if creating && in.Kind != "instant" && in.Kind != "scheduled" {
		bad["kind"] = "Choose an instant or a scheduled meeting."
	}
	if in.TimeZone == "" {
		in.TimeZone = "UTC"
	}
	loc, err := time.LoadLocation(in.TimeZone)
	if err != nil || len(in.TimeZone) > 64 {
		bad["timeZone"] = "Not a time zone."
		loc = time.UTC
	}
	if in.Kind == "scheduled" {
		switch {
		case in.StartsAt == nil:
			bad["startsAt"] = "required"
		case creating && in.StartsAt.Before(s.now().Add(-5*time.Minute)):
			bad["startsAt"] = "in_past"
		}
		if in.Minutes < 5 || in.Minutes > min(pol.MaxMinutes, 1440) {
			bad["minutes"] = "too_long"
			if in.Minutes < 5 {
				bad["minutes"] = "At least 5 minutes."
			}
		}
		if in.Repeat != nil && in.StartsAt != nil {
			for k, v := range in.Repeat.problems(in.StartsAt.In(loc), pol.RepeatMonths) {
				bad[k] = v
			}
		}
	} else {
		in.StartsAt, in.Minutes, in.Repeat = nil, 0, nil
	}
	if !pol.AccessAllowed(in.Access) {
		bad["access"] = "not_allowed"
	}
	if pol.OrgWaitingRoom == "always" { // the organization decided; there is nothing to choose
		in.WaitingRoom = "everyone"
	}
	if !pol.WaitingRoomAllowed(in.WaitingRoom, in.Access) {
		bad["waitingRoom"] = "not_allowed"
	}
	switch {
	case pol.E2EERequired(s.groups, userID):
		in.E2EE = true
	case in.E2EE && !pol.E2EEAllowed():
		bad["e2ee"] = "not_allowed"
	}
	st := &in.Settings
	if st.Share == "" {
		st.Share = pol.Share
	}
	if st.Chat == "" {
		st.Chat = pol.Chat
	}
	if !slices.Contains([]string{"everyone", "hosts"}, st.Share) {
		bad["settings.share"] = "Choose everyone or hosts."
	}
	if !slices.Contains([]string{"everyone", "hosts", "off"}, st.Chat) {
		bad["settings.chat"] = "Choose an option."
	}
	st.Reactions = st.Reactions && pol.Reactions
	st.Record = st.Record && pol.Recording && !in.E2EE
	st.Captions = st.Captions && pol.Captions && !in.E2EE
	if st.Mode != "" && (!media.OrganizerChooses || st.Mode != "auto" && !slices.Contains(media.Allowed, st.Mode)) {
		bad["settings.mode"] = "not_allowed"
	}
	if len(in.Invite) > 500 {
		bad["invite"] = "At most 500 people."
	}
	for i := range in.Invite {
		v := &in.Invite[i]
		if v.Role == "" {
			v.Role = "member"
		}
		switch {
		case v.Role != "member" && v.Role != "cohost":
			bad["invite"] = "Not a role."
		case v.UserID != "":
			if _, err := uuid.Parse(v.UserID); err != nil {
				bad["invite"] = "unknown_person"
			} else if p, ok := s.Directory.Person(v.UserID); !ok || p.Status == "deleted" {
				bad["invite"] = "unknown_person"
			}
		case v.Email != "":
			a, err := mail.ParseAddress(v.Email)
			if err != nil || a.Address != strings.TrimSpace(v.Email) || len(v.Email) > 254 {
				bad["invite"] = "Not an email address."
				continue
			}
			v.Email = a.Address
			if v.Role != "member" {
				bad["invite"] = "A guest can't be a co-host."
			}
			// A guest needs a meeting guests may join.
			if in.Access != "invited_and_guests" {
				bad["invite"] = "guests_not_allowed"
			}
		default:
			bad["invite"] = "Name a person or an email address."
		}
	}
	if len(bad) > 0 {
		return httpx.Invalid(bad)
	}
	return nil
}

// Create makes a meeting, its list of people, and (when asked) the invitations, in one transaction.
func (s *Service) Create(ctx context.Context, userID uuid.UUID, in Input) (Meeting, error) {
	pol, media, err := s.Rules(ctx)
	if err != nil {
		return Meeting{}, err
	}
	if !pol.MayCreate(s.groups, userID.String()) {
		return Meeting{}, errCantCreate
	}
	if err := s.check(&in, pol, media, userID.String(), true); err != nil {
		return Meeting{}, err
	}
	var out Meeting
	err = s.tx(ctx, func(q *db.Queries) error {
		var repeat []byte
		if in.Repeat != nil {
			repeat, _ = json.Marshal(in.Repeat)
		}
		settings, _ := json.Marshal(in.Settings)
		p := db.CreateMeetingParams{Kind: in.Kind, Title: in.Title, Description: in.Description, OrganizerID: userID,
			StartsAt: in.StartsAt, TimeZone: in.TimeZone, Repeat: repeat, Access: in.Access, WaitingRoom: in.WaitingRoom,
			E2ee: in.E2EE, Settings: settings}
		if in.Kind == "scheduled" {
			p.Minutes = ptr(int32(in.Minutes))
		}
		var m db.Meeting
		for range 5 { // a code taken by another meeting (unlikely) is drawn again
			p.Code = newCode()
			if m, err = q.CreateMeeting(ctx, p); !errors.Is(err, pgx.ErrNoRows) {
				break
			}
		}
		if err != nil {
			return err
		}
		invitees, err := s.invite(ctx, q, m, in.Invite, userID)
		if err != nil {
			return err
		}
		if in.Notify && m.Kind == "scheduled" {
			if err := s.queueInvitations(ctx, q, m, invitees, "invitation", nil); err != nil {
				return err
			}
		}
		if err := audit(ctx, q, &userID, "meeting_created", &m.ID, m.Title, map[string]any{"kind": m.Kind, "access": m.Access,
			"waitingRoom": m.WaitingRoom, "e2ee": m.E2ee, "invited": len(invitees)}); err != nil {
			return err
		}
		out = s.view(m, invitees, userID)
		return nil
	})
	return out, err
}

// invite adds people to the list; someone already in it keeps their place and gets the new role.
func (s *Service) invite(ctx context.Context, q *db.Queries, m db.Meeting, people []InviteIn, organizer uuid.UUID) ([]db.Invitee, error) {
	for _, v := range people {
		var err error
		if v.UserID != "" {
			id := uuid.MustParse(v.UserID)
			if id == organizer {
				continue
			}
			if inv, e := q.InviteeFor(ctx, db.InviteeForParams{MeetingID: m.ID, UserID: &id}); e == nil {
				err = q.SetInviteeRole(ctx, db.SetInviteeRoleParams{ID: inv.ID, Role: v.Role})
			} else if errors.Is(e, pgx.ErrNoRows) {
				_, err = q.AddInvitee(ctx, db.AddInviteeParams{MeetingID: m.ID, UserID: &id, Role: v.Role})
			} else {
				err = e
			}
		} else {
			email := v.Email
			if _, e := q.InviteeByEmail(ctx, db.InviteeByEmailParams{MeetingID: m.ID, Email: email}); errors.Is(e, pgx.ErrNoRows) {
				_, err = q.AddInvitee(ctx, db.AddInviteeParams{MeetingID: m.ID, Email: &email, Role: "member"})
			} else {
				err = e
			}
		}
		if err != nil {
			return nil, err
		}
	}
	return q.ListInvitees(ctx, m.ID)
}

// Get is a meeting as a person sees it. Someone outside its list sees it only if the link would let them in.
func (s *Service) Get(ctx context.Context, userID, id uuid.UUID) (Meeting, error) {
	q := s.q()
	m, err := q.GetMeeting(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Meeting{}, ErrNotFound
	}
	if err != nil {
		return Meeting{}, err
	}
	invitees, err := q.ListInvitees(ctx, m.ID)
	if err != nil {
		return Meeting{}, err
	}
	v := s.view(m, invitees, userID)
	if v.You == "none" && m.Access == "invited" {
		return Meeting{}, ErrNotFound
	}
	if s.Rooms != nil {
		v.Live = s.Rooms.Live(m.ID)
	}
	return v, nil
}

// Update changes a meeting: all of it, or one occurrence of a series. Organizers and co-hosts may.
func (s *Service) Update(ctx context.Context, userID, id uuid.UUID, in Input) (Meeting, error) {
	pol, media, err := s.Rules(ctx)
	if err != nil {
		return Meeting{}, err
	}
	var out Meeting
	err = s.tx(ctx, func(q *db.Queries) error {
		m, err := q.LockMeeting(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		invitees, err := q.ListInvitees(ctx, m.ID)
		if err != nil {
			return err
		}
		if you, _ := role(m, invitees, userID); you != "organizer" && you != "cohost" {
			if you == "none" {
				return ErrNotFound
			}
			return errNotAllowed
		}
		switch {
		case m.CancelledAt != nil:
			return errCancelled
		case in.Version != int(m.Version):
			return errStale
		}
		in.Kind = m.Kind
		// A running room stays as it started: people in it hold keys, or don't.
		if in.E2EE != m.E2ee && s.Rooms != nil && s.Rooms.open(m.ID) {
			return httpx.Invalid(map[string]string{"e2ee": "live"})
		}
		// The rules are those of the organizer, whoever changes the meeting.
		if err := s.check(&in, pol, media, m.OrganizerID.String(), false); err != nil {
			return err
		}
		if in.Occurrence != nil {
			if m.Kind != "scheduled" || m.Repeat == nil {
				return httpx.Invalid(map[string]string{"occurrence": "Not a repeating meeting."})
			}
			if err := s.isOccurrence(ctx, q, m, *in.Occurrence); err != nil {
				return err
			}
			if err := q.PutChange(ctx, db.PutChangeParams{MeetingID: m.ID, OriginalStart: *in.Occurrence, StartsAt: in.StartsAt,
				Minutes: ptr(int32(in.Minutes))}); err != nil {
				return err
			}
			if err := q.TouchMeeting(ctx, m.ID); err != nil {
				return err
			}
			m.Version++
		} else {
			var repeat []byte
			if in.Repeat != nil {
				repeat, _ = json.Marshal(in.Repeat)
			}
			settings, _ := json.Marshal(in.Settings)
			var minutes *int32
			if m.Kind == "scheduled" {
				minutes = ptr(int32(in.Minutes))
			}
			moved := m.Kind == "scheduled" && (!m.StartsAt.Equal(*in.StartsAt) || !jsonEqual(m.Repeat, repeat) || m.TimeZone != in.TimeZone)
			if m, err = q.UpdateMeeting(ctx, db.UpdateMeetingParams{ID: m.ID, Title: in.Title, Description: in.Description,
				StartsAt: in.StartsAt, Minutes: minutes, TimeZone: in.TimeZone, Repeat: repeat, Access: in.Access,
				WaitingRoom: in.WaitingRoom, E2ee: in.E2EE, Settings: settings}); err != nil {
				return err
			}
			// A series moved as a whole drops what was changed in single occurrences.
			if moved {
				if err := q.ClearChanges(ctx, m.ID); err != nil {
					return err
				}
			}
		}
		before := len(invitees)
		for _, r := range in.Remove {
			for _, i := range invitees {
				if i.ID.String() == r {
					if err := q.RemoveInvitee(ctx, i.ID); err != nil {
						return err
					}
				}
			}
		}
		if invitees, err = s.invite(ctx, q, m, in.Invite, m.OrganizerID); err != nil {
			return err
		}
		if in.Notify && m.Kind == "scheduled" {
			if err := s.queueInvitations(ctx, q, m, invitees, "update", in.Occurrence); err != nil {
				return err
			}
		}
		if err := audit(ctx, q, &userID, "meeting_changed", &m.ID, m.Title, map[string]any{"access": m.Access, "waitingRoom": m.WaitingRoom,
			"e2ee": m.E2ee, "occurrence": in.Occurrence, "invited": len(invitees) - before}); err != nil {
			return err
		}
		out = s.view(m, invitees, userID)
		return nil
	})
	if err == nil {
		s.changed(id)
	}
	return out, err
}

func jsonEqual(a, b []byte) bool {
	var x, y any
	_ = json.Unmarshal(a, &x)
	_ = json.Unmarshal(b, &y)
	ax, _ := json.Marshal(x)
	by, _ := json.Marshal(y)
	return string(ax) == string(by)
}

// isOccurrence checks that a time is the original start of one of a series' occurrences.
func (s *Service) isOccurrence(ctx context.Context, q *db.Queries, m db.Meeting, at time.Time) error {
	loc, _ := time.LoadLocation(m.TimeZone)
	if loc == nil {
		loc = time.UTC
	}
	r := repeatOf(m.Repeat)
	for _, t := range r.Between(m.StartsAt.In(loc), at.Add(-time.Second), at.Add(time.Second)) {
		if t.Equal(at) {
			return nil
		}
	}
	return httpx.Invalid(map[string]string{"occurrence": "No meeting of this series starts then."})
}

// Cancel cancels a meeting, or one occurrence of a series, and tells the people invited when asked.
func (s *Service) Cancel(ctx context.Context, userID, id uuid.UUID, occurrence *time.Time, notify bool) error {
	err := s.tx(ctx, func(q *db.Queries) error {
		m, err := q.LockMeeting(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		invitees, err := q.ListInvitees(ctx, m.ID)
		if err != nil {
			return err
		}
		if you, _ := role(m, invitees, userID); you != "organizer" && you != "cohost" {
			if you == "none" {
				return ErrNotFound
			}
			return errNotAllowed
		}
		if m.CancelledAt != nil {
			return nil
		}
		if occurrence != nil {
			if m.Repeat == nil {
				return httpx.Invalid(map[string]string{"occurrence": "Not a repeating meeting."})
			}
			if err := s.isOccurrence(ctx, q, m, *occurrence); err != nil {
				return err
			}
			if err := q.PutChange(ctx, db.PutChangeParams{MeetingID: m.ID, OriginalStart: *occurrence, Cancelled: true}); err != nil {
				return err
			}
			if err := q.TouchMeeting(ctx, m.ID); err != nil {
				return err
			}
		} else if err := q.CancelMeeting(ctx, m.ID); err != nil {
			return err
		}
		if notify && m.Kind == "scheduled" {
			if err := s.queueInvitations(ctx, q, m, invitees, "cancellation", occurrence); err != nil {
				return err
			}
		}
		return audit(ctx, q, &userID, "meeting_cancelled", &m.ID, m.Title, map[string]any{"occurrence": occurrence})
	})
	if err == nil {
		s.changed(id)
		if occurrence == nil && s.Rooms != nil {
			s.Rooms.End(id, "cancelled") // a cancelled meeting that is running ends now
		}
	}
	return err
}

// Respond records whether an invited person comes.
func (s *Service) Respond(ctx context.Context, userID, id uuid.UUID, response string) error {
	if response != "yes" && response != "no" && response != "maybe" {
		return httpx.Invalid(map[string]string{"response": "Choose yes, no or maybe."})
	}
	n, err := s.q().Respond(ctx, db.RespondParams{MeetingID: id, UserID: &userID, Response: response})
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}
