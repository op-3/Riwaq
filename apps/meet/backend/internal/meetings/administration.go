package meetings

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"riwaq/common/httpx"
	"riwaq/meet/internal/db"
	"riwaq/meet/internal/live"
)

// What administrators see and do with meetings and recordings. Admin authorizes every one of these.

// LiveDetails is one running meeting: its people's connections and what happened in it.
type LiveDetails struct {
	Running
	Details live.Details `json:"details"`
	Events  []EventView  `json:"events"`
}

func (rs *Rooms) Details(ctx context.Context, id uuid.UUID) (*LiveDetails, error) {
	lr := rs.running(id)
	if lr == nil {
		return nil, ErrNotFound
	}
	v := &LiveDetails{Events: []EventView{}}
	if !lr.room.Do(func(r *live.Room) { v.Details, v.Running = r.Details(), lr.view(r) }) || v.Since.IsZero() {
		return nil, ErrNotFound
	}
	rs.organizer(ctx, &v.Running)
	lr.smu.Lock()
	ses := lr.session
	lr.smu.Unlock()
	if ses != nil {
		var err error
		if v.Events, err = rs.Service.events(ctx, ses.ID); err != nil {
			return nil, err
		}
	}
	return v, nil
}

// view must be called on the room's goroutine.
func (lr *liveRoom) view(r *live.Room) Running {
	v := Running{MeetingID: lr.meeting.String(), Title: lr.title, E2EE: lr.e2ee, Locked: r.Locked(), Since: r.StartedAt(), Mode: string(r.Mode().Mode)}
	v.People, v.Waiting = r.Count()
	d := r.Details()
	v.People = len(d.People) // with those in breakout rooms
	v.Server, v.Recording, v.Watched = d.Server, d.Recording != "", d.Watched != nil
	for _, p := range d.People {
		if p.Guest {
			v.Guests++
		}
		if p.Report == nil {
			continue
		}
		v.Measured++
		v.Kbps += p.Report.SendKbps
		switch p.Report.Quality {
		case "good":
			v.Good++
		case "poor", "lost":
			v.Poor++
		}
	}
	return v
}

func (rs *Rooms) organizer(ctx context.Context, v *Running) {
	id, _ := uuid.Parse(v.MeetingID)
	if m, err := rs.Service.q().GetMeeting(ctx, id); err == nil {
		v.OrganizerID = m.OrganizerID.String()
		if p, ok := rs.Service.Directory.Person(v.OrganizerID); ok {
			v.Organizer, v.Department = p.Name(), p.DepartmentID
		}
	}
}

// Overview is the figures at the top of Admin's Meet page. Days are the organization's.
type Overview struct {
	Live       []Running       `json:"live"`
	Today      int             `json:"meetingsToday"`
	Average    *int            `json:"averageMinutes,omitempty"` // of today's meetings that ended; none: none has
	Days       []DayCount      `json:"days"`                     // the last 30, today last
	Modes      map[string]int  `json:"modes"`                    // meetings of the last 7 days, by the mode used longest
	Failures   int             `json:"failures"`                 // reconnections in the last 24 hours
	Recordings RecordingTotals `json:"recordings"`
	Services   Services        `json:"services"`
}

type RecordingTotals struct {
	Kept      int        `json:"kept"`
	Bytes     int64      `json:"bytes"`
	Retired   int        `json:"retiredThisMonth"`
	Waiting   int        `json:"waiting"`
	Failed    int        `json:"failed"`
	Running   int        `json:"running"`
	LastSaved *time.Time `json:"lastSaved,omitempty"`
}

// Services are the optional parts: "ready", "down" or "off" (not installed).
type Services struct {
	Recording string `json:"recording"`
	Drive     string `json:"drive"`
	Captions  string `json:"captions"`
}

func (s *Service) recordingTotals(ctx context.Context) (RecordingTotals, error) {
	t, err := s.q().RecordingTotals(ctx)
	return RecordingTotals{Kept: int(t.Kept), Bytes: t.Bytes, Retired: int(t.Retired), Waiting: int(t.Waiting), Failed: int(t.Failed),
		Running: int(t.Running), LastSaved: t.LastSaved}, err
}

func (s *Service) Overview(ctx context.Context) (*Overview, error) {
	zone, now := s.zone(), s.now()
	y, m, d := now.In(zone).Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, zone)
	rep, err := s.Report(ctx, today.AddDate(0, 0, -29), now, "")
	if err != nil {
		return nil, err
	}
	o := &Overview{Live: s.Rooms.Running(ctx), Days: rep.Meetings.Days, Modes: map[string]int{}, Services: s.services(ctx)}
	if o.Recordings, err = s.recordingTotals(ctx); err != nil {
		return nil, err
	}
	ended, minutes := 0, 0
	for _, r := range rep.Meetings.Rows { // newest first
		if !r.Started.Before(today) {
			o.Today++
			if r.Ended != nil {
				ended++
				minutes += r.Minutes
			}
		}
	}
	if ended > 0 {
		o.Average = ptr(minutes / ended)
	}
	week, err := s.Report(ctx, today.AddDate(0, 0, -6), now, "")
	if err != nil {
		return nil, err
	}
	for _, r := range week.Meetings.Rows {
		if r.Mode != "" {
			o.Modes[r.Mode]++
		}
	}
	day, err := s.Report(ctx, now.Add(-24*time.Hour), now, "")
	if err != nil {
		return nil, err
	}
	o.Failures = int(day.Quality.Reconnects)
	return o, nil
}

func (s *Service) services(ctx context.Context) Services {
	v := Services{Recording: "off", Drive: "off", Captions: "off"}
	if rs := s.Rooms.Recordings; rs != nil {
		v.Recording, v.Drive = "down", "down"
		if rs.Place != nil && rs.Place.HasRecorder() {
			v.Recording = "ready"
		}
		if rs.Drive != nil && rs.Drive.Alive(ctx) {
			v.Drive = "ready"
		}
	}
	if s.Rooms.Captions != nil {
		v.Captions = "down"
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if _, err := s.Rooms.Captions.Admin(c, "GET", "/v1/status", nil); err == nil {
			v.Captions = "ready"
		}
	}
	return v
}

// AdminRecording is a recording as administrators see it: where it is and whose, never a way to open it.
type AdminRecording struct {
	RecordingView
	OwnerID    uuid.UUID `json:"ownerId"`
	Department string    `json:"departmentId,omitempty"`
	Tries      int       `json:"tries"`
}

func (s *Service) AdminRecordings(ctx context.Context) ([]AdminRecording, RecordingTotals, error) {
	rows, err := s.q().AllRecordings(ctx)
	if err != nil {
		return nil, RecordingTotals{}, err
	}
	out := make([]AdminRecording, len(rows))
	for i, r := range rows {
		v := s.recordingView(r, uuid.Nil)
		v.Open, v.Retry = "", r.State == "failed" && s.keptFile(r.File)
		out[i] = AdminRecording{RecordingView: v, OwnerID: r.OwnerID, Department: s.department(r.OwnerID), Tries: int(r.Tries)}
	}
	t, err := s.recordingTotals(ctx)
	return out, t, err
}

// AdminDeleteRecording removes a recording for the organization: it goes to its owner's Drive trash, and the owner is
// told why.
func (s *Service) AdminDeleteRecording(ctx context.Context, by *uuid.UUID, id uuid.UUID, reason string) error {
	r, err := s.adminRecording(ctx, id)
	if err != nil {
		return err
	}
	if r.State == "starting" || r.State == "recording" {
		return httpx.E(409, "recording", "The meeting is still being recorded.")
	}
	if err := s.Rooms.Recordings.remove(ctx, r, by, "administrator"); err != nil {
		var de *DriveError
		if errors.As(err, &de) || r.DriveItem != nil {
			return httpx.E(502, "drive_unreachable", "Drive doesn't answer, so the recording was not deleted.")
		}
		return err
	}
	return s.tellOwner(ctx, r, reason)
}

func (s *Service) adminRecording(ctx context.Context, id uuid.UUID) (db.Recording, error) {
	if s.Rooms == nil || s.Rooms.Recordings == nil || s.Rooms.Recordings.Drive == nil {
		return db.Recording{}, errNoRecordings
	}
	r, err := s.q().GetRecording(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && r.State == "deleted" {
		return r, ErrNotFound
	}
	return r, err
}

// AdminRetryRecordings tries again to save failed recordings whose files are still kept: one, or all (nil).
func (s *Service) AdminRetryRecordings(ctx context.Context, id *uuid.UUID) (int, error) {
	var rows []db.Recording
	if id != nil {
		r, err := s.adminRecording(ctx, *id)
		if err != nil {
			return 0, err
		}
		rows = []db.Recording{r}
	} else {
		all, err := s.q().AllRecordings(ctx)
		if err != nil {
			return 0, err
		}
		rows = all
	}
	n := 0
	for _, r := range rows {
		if r.State != "failed" || !s.keptFile(r.File) {
			continue
		}
		if _, err := s.q().SetRecordingState(ctx, db.SetRecordingStateParams{ID: r.ID, State: "processing"}); err != nil {
			return n, err
		}
		n++
	}
	if id != nil && n == 0 {
		return 0, httpx.E(409, "not_failed", "There is nothing to try again.")
	}
	return n, nil
}

// Running is every meeting running now, longest first.
func (rs *Rooms) Running(ctx context.Context) []Running {
	out := []Running{}
	for _, lr := range rs.all() {
		var v Running
		if lr.room.Do(func(r *live.Room) { v = lr.view(r) }) && !v.Since.IsZero() {
			rs.organizer(ctx, &v)
			out = append(out, v)
		}
	}
	slices.SortFunc(out, func(a, b Running) int { return cmp.Or(a.Since.Compare(b.Since), cmp.Compare(a.MeetingID, b.MeetingID)) })
	return out
}
