package meetings

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"riwaq/common/httpx"
	"riwaq/meet/internal/db"
)

// Occurrence is one time a scheduled meeting happens, as a person's calendar shows it.
type Occurrence struct {
	MeetingID     string    `json:"meetingId"`
	Code          string    `json:"code"`
	Link          string    `json:"link"`
	Title         string    `json:"title"`
	Start         time.Time `json:"start"`
	End           time.Time `json:"end"`
	TimeZone      string    `json:"timeZone"`
	Series        bool      `json:"series"`
	Original      time.Time `json:"original"` // its start before any change: what names it in a series
	Moved         bool      `json:"moved"`
	OrganizerName string    `json:"organizerName"`
	You           string    `json:"you"`
	Response      string    `json:"response,omitempty"`
	E2EE          bool      `json:"e2ee"`
	People        int       `json:"people"`
	Version       int       `json:"version"`
	Live          *LiveView `json:"live,omitempty"`
}

// MaxWindow is the longest stretch of time one list covers.
const MaxWindow = 400 * 24 * time.Hour

// Upcoming lists the occurrences of the scheduled meetings a person organizes or is invited to between from and to:
// view "all", "invitations" (organized by someone else) or "mine" (organized by them).
func (s *Service) Upcoming(ctx context.Context, userID uuid.UUID, from, to time.Time, view string) ([]Occurrence, error) {
	if !to.After(from) || to.Sub(from) > MaxWindow {
		return nil, httpx.Invalid(map[string]string{"to": "At most 400 days after from."})
	}
	if view == "" {
		view = "all"
	}
	if view != "all" && view != "invitations" && view != "mine" {
		return nil, httpx.Invalid(map[string]string{"view": "Choose all, invitations or mine."})
	}
	q := s.q()
	// A meeting that started before from but is still going counts: look back by the longest a meeting can last.
	ms, err := q.ScheduledFor(ctx, db.ScheduledForParams{UserID: userID, Before: to, After: from})
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(ms))
	for i, m := range ms {
		ids[i] = m.ID
	}
	invs, err := q.InviteesOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	changes, err := q.ChangesOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	byMeeting := map[uuid.UUID][]db.Invitee{}
	for _, i := range invs {
		byMeeting[i.MeetingID] = append(byMeeting[i.MeetingID], i)
	}
	changed := map[uuid.UUID]map[int64]db.OccurrenceChange{}
	for _, c := range changes {
		if changed[c.MeetingID] == nil {
			changed[c.MeetingID] = map[int64]db.OccurrenceChange{}
		}
		changed[c.MeetingID][c.OriginalStart.Unix()] = c
	}
	out := []Occurrence{}
	for _, m := range ms {
		you, inv := role(m, byMeeting[m.ID], userID)
		if view == "mine" && you != "organizer" || view == "invitations" && you == "organizer" {
			continue
		}
		base := Occurrence{MeetingID: m.ID.String(), Code: m.Code, Link: s.Link(m.Code), Title: m.Title, TimeZone: m.TimeZone,
			Series: m.Repeat != nil, You: you, E2EE: m.E2ee, People: len(byMeeting[m.ID]) + 1, Version: int(m.Version)}
		if p, ok := s.Directory.Person(m.OrganizerID.String()); ok {
			base.OrganizerName = p.Name()
		}
		if inv != nil {
			base.Response = inv.Response
		}
		if s.Rooms != nil {
			base.Live = s.Rooms.Live(m.ID)
		}
		length := time.Duration(*m.Minutes) * time.Minute
		starts := []time.Time{*m.StartsAt}
		if r := repeatOf(m.Repeat); r != nil {
			loc, err := time.LoadLocation(m.TimeZone)
			if err != nil {
				loc = time.UTC
			}
			// Occurrences moved into the window from outside it are found by their changes below.
			starts = r.Between(m.StartsAt.In(loc), from.Add(-24*time.Hour), to)
		}
		seen := map[int64]bool{}
		add := func(orig time.Time) {
			o := base
			o.Original, o.Start, o.End = orig, orig, orig.Add(length)
			if c, ok := changed[m.ID][orig.Unix()]; ok {
				if c.Cancelled {
					return
				}
				o.Moved = true
				if c.StartsAt != nil {
					o.Start = *c.StartsAt
				}
				if c.Minutes != nil {
					o.End = o.Start.Add(time.Duration(*c.Minutes) * time.Minute)
				}
			}
			if o.End.After(from) && o.Start.Before(to) && !seen[orig.Unix()] {
				seen[orig.Unix()] = true
				out = append(out, o)
			}
		}
		for _, t := range starts {
			add(t)
		}
		for _, c := range changed[m.ID] {
			if !c.Cancelled && c.StartsAt != nil && !seen[c.OriginalStart.Unix()] {
				add(c.OriginalStart)
			}
		}
	}
	slices.SortFunc(out, func(a, b Occurrence) int { return a.Start.Compare(b.Start) })
	return out, nil
}

// Past is one session in a person's history.
type Past struct {
	SessionID string     `json:"sessionId"`
	MeetingID string     `json:"meetingId"`
	Title     string     `json:"title"`
	Code      string     `json:"code"`
	Kind      string     `json:"kind"`
	Started   time.Time  `json:"started"`
	Ended     *time.Time `json:"ended"`
	Reason    string     `json:"reason"`
	People    int        `json:"people"`
	Peak      int        `json:"peak"`
	E2EE      bool       `json:"e2ee"`
	Organizer bool       `json:"organizer"`
}

// History lists the sessions a person was in or organized, newest first, before a time (for paging).
func (s *Service) History(ctx context.Context, userID uuid.UUID, before time.Time, limit int) ([]Past, error) {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	rows, err := s.q().History(ctx, db.HistoryParams{UserID: userID, Before: before, Lim: int32(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]Past, len(rows))
	for i, r := range rows {
		out[i] = Past{SessionID: r.SessionID.String(), MeetingID: r.MeetingID.String(), Title: r.Title, Code: r.Code, Kind: r.Kind,
			Started: r.StartedAt, Ended: r.EndedAt, People: int(r.People), Peak: int(r.Peak), E2EE: r.E2ee, Organizer: r.OrganizerID == userID}
		if r.EndedReason != nil {
			out[i].Reason = *r.EndedReason
		}
	}
	return out, nil
}

// Attended is one person's time in a session.
type Attended struct {
	Name    string     `json:"name"`
	UserID  string     `json:"userId,omitempty"`
	Role    string     `json:"role"`
	Guest   bool       `json:"guest"`
	Joined  time.Time  `json:"joined"`
	Left    *time.Time `json:"left"`
	Seconds int        `json:"seconds"`
}

// SessionAttendance is who was in a session and for how long. The organizer and co-hosts see everyone; someone
// else who was there sees only their own time.
func (s *Service) SessionAttendance(ctx context.Context, userID, sessionID uuid.UUID) (Past, []Attended, error) {
	q := s.q()
	ses, err := q.GetSession(ctx, sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Past{}, nil, ErrNotFound
	}
	if err != nil {
		return Past{}, nil, err
	}
	m, err := q.GetMeeting(ctx, ses.MeetingID)
	if err != nil {
		return Past{}, nil, err
	}
	invs, err := q.ListInvitees(ctx, m.ID)
	if err != nil {
		return Past{}, nil, err
	}
	rows, err := q.Attendance(ctx, ses.ID)
	if err != nil {
		return Past{}, nil, err
	}
	you, _ := role(m, invs, userID)
	everyone := you == "organizer" || you == "cohost" || slices.Contains(ses.Cohosts, userID)
	var out []Attended
	was := false
	end := s.now()
	if ses.EndedAt != nil {
		end = *ses.EndedAt
	}
	for _, a := range rows {
		mine := a.UserID != nil && *a.UserID == userID
		was = was || mine
		if !everyone && !mine {
			continue
		}
		left := end
		if a.LeftAt != nil {
			left = *a.LeftAt
		}
		x := Attended{Name: a.Name, Role: a.Role, Guest: a.Role == "guest", Joined: a.JoinedAt, Left: a.LeftAt, Seconds: int(left.Sub(a.JoinedAt).Seconds())}
		if a.UserID != nil {
			x.UserID = a.UserID.String()
		}
		out = append(out, x)
	}
	if !everyone && !was {
		return Past{}, nil, ErrNotFound
	}
	p := Past{SessionID: ses.ID.String(), MeetingID: m.ID.String(), Title: m.Title, Code: m.Code, Kind: m.Kind, Started: ses.StartedAt,
		Ended: ses.EndedAt, Peak: int(ses.Peak), E2EE: ses.E2ee, Organizer: m.OrganizerID == userID}
	if ses.EndedReason != nil {
		p.Reason = *ses.EndedReason
	}
	people := map[string]bool{}
	for _, a := range rows {
		k := a.Name
		if a.UserID != nil {
			k = a.UserID.String()
		} else if a.GuestID != nil {
			k = a.GuestID.String()
		}
		people[k] = true
	}
	p.People = len(people)
	return p, out, nil
}

// ChatLine is one chat message kept from a session.
type ChatLine struct {
	Name string    `json:"name"`
	Text string    `json:"text"`
	At   time.Time `json:"at"`
	Mine bool      `json:"mine"`
	// Guest: said by a guest from outside the organization.
	Guest bool `json:"guest"`
}

// SessionChat is what was said in a session, for the people who may see its attendance: those who were in it and
// those who ran the meeting.
func (s *Service) SessionChat(ctx context.Context, userID, sessionID uuid.UUID) ([]ChatLine, error) {
	if _, _, err := s.SessionAttendance(ctx, userID, sessionID); err != nil {
		return nil, err
	}
	rows, err := s.q().SessionChat(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	out := make([]ChatLine, 0, len(rows))
	for _, c := range rows {
		out = append(out, ChatLine{Name: c.Name, Text: c.Text, At: c.SentAt, Mine: c.UserID != nil && *c.UserID == userID,
			Guest: c.UserID == nil})
	}
	return out, nil
}

// Preferences are the person's saved Meet settings, or nil.
func (s *Service) Preferences(ctx context.Context, userID uuid.UUID) ([]byte, error) {
	b, err := s.q().GetPreferences(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return b, err
}

func (s *Service) SetPreferences(ctx context.Context, userID uuid.UUID, data []byte) error {
	return s.q().PutPreferences(ctx, db.PutPreferencesParams{UserID: userID, Data: data})
}
