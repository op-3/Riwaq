package meetings

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/google/uuid"

	"riwaq/common/httpx"
	"riwaq/meet/internal/db"
)

// Reports for administrators over a span of time, from what Meet recorded: sessions, attendance, the measured
// connections and the media servers' figures. A department filters meetings by their organizer's and attendance by
// each person's.

type Report struct {
	From      time.Time          `json:"from"`
	Until     time.Time          `json:"until"`
	Meetings  MeetingsReport     `json:"meetings"`
	People    []DepartmentReport `json:"attendance"`
	Usage     UsageReport        `json:"usage"`
	Quality   QualityReport      `json:"quality"`
	Servers   []ServerReport     `json:"servers"`
	Events    []db.ServerEvent   `json:"serverEvents"`
	Truncated bool               `json:"truncated"` // more meetings than a report reads
}

type MeetingRow struct {
	SessionID  uuid.UUID  `json:"sessionId"`
	MeetingID  uuid.UUID  `json:"meetingId"`
	Title      string     `json:"title"`
	Organizer  string     `json:"organizer"`
	Department string     `json:"departmentId,omitempty"`
	Started    time.Time  `json:"startedAt"`
	Ended      *time.Time `json:"endedAt,omitempty"`
	Reason     string     `json:"endedReason,omitempty"`
	Minutes    int        `json:"minutes"`
	People     int        `json:"people"`
	Guests     int        `json:"guests"`
	Peak       int        `json:"peak"`
	E2EE       bool       `json:"e2ee"`
	Recorded   bool       `json:"recorded"`
	Mode       string     `json:"mode"`              // the one used longest; empty: none
	GoodPct    *int       `json:"goodPct,omitempty"` // of the measured time; none: not measured
}

type DayCount struct {
	Day      string `json:"day"` // in the organization's time zone
	Meetings int    `json:"meetings"`
	People   int    `json:"people"` // the most at one moment
}

type MeetingsReport struct {
	Count     int          `json:"count"`
	Minutes   int          `json:"minutes"` // all meetings together
	Average   int          `json:"averageMinutes"`
	People    int          `json:"people"` // each person once
	Guests    int          `json:"guests"`
	Encrypted int          `json:"encrypted"`
	Days      []DayCount   `json:"days"`
	Rows      []MeetingRow `json:"rows"`
}

type DepartmentReport struct {
	Department string `json:"departmentId"` // empty: no department; "guests": people from outside
	People     int    `json:"people"`
	Meetings   int    `json:"meetings"`
	Minutes    int    `json:"minutes"`
}

type UsageReport struct {
	ModeSeconds map[string]int64 `json:"modeSeconds"`
	Features    map[string]int   `json:"features"` // meetings that used each
	Recorded    int              `json:"recorded"`
	RecordFails int              `json:"recordingFailures"`
}

type QualityReport struct {
	GoodS      int64            `json:"goodSeconds"`
	FairS      int64            `json:"fairSeconds"`
	PoorS      int64            `json:"poorSeconds"`
	RelayedS   int64            `json:"relayedSeconds"`
	Causes     map[string]int64 `json:"causeSeconds"`
	RTTms      *float64         `json:"rttMs,omitempty"`
	LossPct    *float64         `json:"lossPct,omitempty"`
	Reconnects int64            `json:"reconnects"`
	Networks   []NetworkQuality `json:"networks"` // by server group; empty name: none
	Ended      map[string]int   `json:"endedReasons"`
}

type NetworkQuality struct {
	Network string `json:"network"`
	People  int    `json:"people"`
	GoodS   int64  `json:"goodSeconds"`
	FairS   int64  `json:"fairSeconds"`
	PoorS   int64  `json:"poorSeconds"`
}

type ServerReport struct {
	ServerID string    `json:"serverId"`
	PeakHour time.Time `json:"peakHour"`
	PeakCPU  float32   `json:"peakCpuPct"`
}

const reportRows = 500

// zone is the organization's time zone, in which days are counted.
func (s *Service) zone() *time.Location {
	if l, err := time.LoadLocation(cmp.Or(s.Directory.Organization().TimeZone, "UTC")); err == nil {
		return l
	}
	return time.UTC
}

func (s *Service) department(user uuid.UUID) string {
	p, _ := s.Directory.Person(user.String())
	return p.DepartmentID
}

// Visit is one person's time in one meeting, for an export.
type Visit struct {
	SessionID  uuid.UUID  `json:"sessionId"`
	Name       string     `json:"name"`
	Guest      bool       `json:"guest"`
	Department string     `json:"departmentId,omitempty"`
	Joined     time.Time  `json:"joinedAt"`
	Left       *time.Time `json:"leftAt,omitempty"`
}

// Export is the report with every meeting and, if asked, who was in each and when.
func (s *Service) Export(ctx context.Context, from, until time.Time, department string, attendance bool) ([]MeetingRow, []Visit, error) {
	r, err := s.report(ctx, from, until, department, 20000)
	if err != nil {
		return nil, nil, err
	}
	out := []Visit{}
	if !attendance {
		return r.Meetings.Rows, out, nil
	}
	in := map[uuid.UUID]bool{}
	for _, m := range r.Meetings.Rows {
		in[m.SessionID] = true
	}
	rows, err := s.q().VisitsBetween(ctx, db.VisitsBetweenParams{Since: from, Until: until})
	for _, v := range rows {
		if !in[v.SessionID] {
			continue
		}
		x := Visit{SessionID: v.SessionID, Name: v.Name, Guest: v.UserID == nil, Joined: v.JoinedAt, Left: v.LeftAt}
		if v.UserID != nil {
			x.Department = s.department(*v.UserID)
		}
		out = append(out, x)
	}
	return r.Meetings.Rows, out, err
}

func (s *Service) Report(ctx context.Context, from, until time.Time, department string) (*Report, error) {
	return s.report(ctx, from, until, department, reportRows)
}

func (s *Service) report(ctx context.Context, from, until time.Time, department string, rowsMost int) (*Report, error) {
	if !from.Before(until) || until.Sub(from) > 400*24*time.Hour {
		return nil, httpx.Invalid(map[string]string{"from": "invalid"})
	}
	q, zone, now := s.q(), s.zone(), s.now()
	sessions, err := q.SessionsBetween(ctx, db.SessionsBetweenParams{Since: from, Until: until})
	if err != nil {
		return nil, err
	}
	visits, err := q.VisitsBetween(ctx, db.VisitsBetweenParams{Since: from, Until: until})
	if err != nil {
		return nil, err
	}
	r := &Report{From: from, Until: until, Truncated: len(sessions) == 20000 || len(visits) == 200000,
		Meetings: MeetingsReport{Rows: []MeetingRow{}, Days: []DayCount{}},
		Usage:    UsageReport{ModeSeconds: map[string]int64{}, Features: map[string]int{}},
		Quality:  QualityReport{Causes: map[string]int64{}, Networks: []NetworkQuality{}, Ended: map[string]int{}}, People: []DepartmentReport{}, Servers: []ServerReport{}}
	counted := map[uuid.UUID]bool{}
	days := map[string]int{}
	for _, x := range sessions {
		dep := s.department(x.OrganizerID)
		if department != "" && dep != department {
			continue
		}
		counted[x.ID] = true
		end := now
		if x.EndedAt != nil {
			end = *x.EndedAt
		}
		row := MeetingRow{SessionID: x.ID, MeetingID: x.MeetingID, Title: x.Title, Department: dep, Started: x.StartedAt, Ended: x.EndedAt,
			Minutes: int(end.Sub(x.StartedAt).Round(time.Minute).Minutes()), People: int(x.People), Guests: int(x.Guests), Peak: int(x.Peak),
			E2EE: x.E2ee, Recorded: x.Recorded > 0}
		if p, ok := s.Directory.Person(x.OrganizerID.String()); ok {
			row.Organizer = p.Name()
		}
		if x.EndedReason != nil {
			row.Reason = *x.EndedReason
			r.Quality.Ended[row.Reason]++
		}
		if all := x.GoodS + x.FairS + x.PoorS; all > 0 {
			row.GoodPct = ptr(int(x.GoodS * 100 / all))
		}
		var modes map[string]int64
		_ = json.Unmarshal(x.Modes, &modes)
		most := int64(0)
		for m, sec := range modes {
			r.Usage.ModeSeconds[m] += sec
			if m != "none" && (sec > most || sec == most && m < row.Mode) {
				most, row.Mode = sec, m
			}
		}
		for _, f := range x.Features {
			r.Usage.Features[f]++
		}
		if x.Recorded > 0 {
			r.Usage.Recorded++
		}
		r.Usage.RecordFails += int(x.RecordFailed)
		m := &r.Meetings
		m.Count++
		m.Minutes += row.Minutes
		if x.E2ee {
			m.Encrypted++
		}
		days[x.StartedAt.In(zone).Format(time.DateOnly)]++
		if len(m.Rows) < rowsMost {
			m.Rows = append(m.Rows, row)
		}
	}
	if r.Meetings.Count > 0 {
		r.Meetings.Average = r.Meetings.Minutes / r.Meetings.Count
	}
	s.visits(r, visits, counted, department, now)

	peaks := map[string]int{}
	if department == "" { // the people of one department's meetings aren't counted moment by moment
		rows, err := q.PeakPerDay(ctx, db.PeakPerDayParams{Since: from, Until: until, Zone: zone.String()})
		if err != nil {
			return nil, err
		}
		for _, p := range rows {
			peaks[p.Day] = int(p.People)
		}
	}
	for d := from.In(zone); d.Before(until); d = d.AddDate(0, 0, 1) {
		k := d.Format(time.DateOnly)
		r.Meetings.Days = append(r.Meetings.Days, DayCount{Day: k, Meetings: days[k], People: peaks[k]})
	}

	cpu, err := q.ServerPeaks(ctx, db.ServerPeaksParams{Since: from, Until: until})
	if err != nil {
		return nil, err
	}
	for _, p := range cpu {
		r.Servers = append(r.Servers, ServerReport{ServerID: p.ServerID, PeakHour: p.Hour, PeakCPU: p.Cpu})
	}
	r.Events, err = q.ServerEvents(ctx, db.ServerEventsParams{Since: from})
	return r, err
}

func (s *Service) visits(r *Report, visits []db.VisitsBetweenRow, counted map[uuid.UUID]bool, department string, now time.Time) {
	type dep struct {
		people, meetings map[string]bool
		minutes          float64
	}
	deps, nets := map[string]*dep{}, map[string]*NetworkQuality{}
	netPeople := map[string]map[string]bool{}
	people, guests := map[string]bool{}, map[string]bool{}
	var rtt, loss, measured float64
	for _, v := range visits {
		who, in := "guest:"+v.ID.String(), "guests"
		switch {
		case v.UserID != nil:
			who, in = v.UserID.String(), s.department(*v.UserID)
		case v.GuestID != nil:
			who = "guest:" + v.GuestID.String()
		}
		if department == "" || in == department {
			d := deps[in]
			if d == nil {
				d = &dep{people: map[string]bool{}, meetings: map[string]bool{}}
				deps[in] = d
			}
			end := now
			if v.LeftAt != nil {
				end = *v.LeftAt
			}
			d.people[who], d.meetings[v.SessionID.String()] = true, true
			d.minutes += end.Sub(v.JoinedAt).Minutes()
		}
		if !counted[v.SessionID] {
			continue
		}
		if v.UserID != nil {
			people[who] = true
		} else {
			guests[who] = true
		}
		k := &r.Quality
		k.GoodS += int64(v.GoodS)
		k.FairS += int64(v.FairS)
		k.PoorS += int64(v.PoorS)
		k.RelayedS += int64(v.RelayedS)
		k.Reconnects += int64(v.Reconnects)
		sec := float64(v.GoodS + v.FairS + v.PoorS)
		if v.RttMs != nil && v.LossPct != nil {
			rtt += float64(*v.RttMs) * sec
			loss += float64(*v.LossPct) * sec
			measured += sec
		}
		var causes map[string]int64
		_ = json.Unmarshal(v.Causes, &causes)
		for c, n := range causes {
			k.Causes[c] += n
		}
		n := nets[v.Network]
		if n == nil {
			n = &NetworkQuality{Network: v.Network}
			nets[v.Network], netPeople[v.Network] = n, map[string]bool{}
		}
		netPeople[v.Network][who] = true
		n.GoodS += int64(v.GoodS)
		n.FairS += int64(v.FairS)
		n.PoorS += int64(v.PoorS)
	}
	if measured > 0 {
		r.Quality.RTTms, r.Quality.LossPct = ptr(rtt/measured), ptr(loss/measured)
	}
	r.Meetings.People, r.Meetings.Guests = len(people), len(guests)
	for id, d := range deps {
		r.People = append(r.People, DepartmentReport{Department: id, People: len(d.people), Meetings: len(d.meetings), Minutes: int(d.minutes)})
	}
	slices.SortFunc(r.People, func(a, b DepartmentReport) int {
		return cmp.Or(cmp.Compare(b.Minutes, a.Minutes), cmp.Compare(a.Department, b.Department))
	})
	for name, n := range nets {
		n.People = len(netPeople[name])
		r.Quality.Networks = append(r.Quality.Networks, *n)
	}
	slices.SortFunc(r.Quality.Networks, func(a, b NetworkQuality) int { return cmp.Compare(a.Network, b.Network) })
}

// EventView is something that happened in a meeting.
type EventView struct {
	At   time.Time       `json:"at"`
	Kind string          `json:"kind"`
	Name string          `json:"name,omitempty"`
	Data json.RawMessage `json:"data"`
}

func (s *Service) events(ctx context.Context, session uuid.UUID) ([]EventView, error) {
	rows, err := s.q().SessionEvents(ctx, session)
	if err != nil {
		return nil, err
	}
	out := make([]EventView, len(rows))
	for i, e := range rows {
		out[i] = EventView{At: e.At, Kind: e.Kind, Name: e.Name, Data: e.Data}
	}
	return out, nil
}
