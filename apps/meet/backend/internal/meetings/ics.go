package meetings

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"riwaq/meet/internal/db"
)

// calendar writes the iCalendar (RFC 5545) attachment for an invitation, change or cancellation, so calendar
// programs add, move or remove the meeting. Times carry the meeting's own time zone, defined in the file, so a
// series stays at the same local time when the clocks change.
func calendar(m db.Meeting, organizerEmail, organizerName string, invitees []db.Invitee, kind string, occurrence *time.Time, start time.Time, minutes int, link string) string {
	loc := start.Location()
	var b strings.Builder
	line := func(s string) { fold(&b, s) }
	method := "REQUEST"
	if kind == "cancellation" {
		method = "CANCEL"
	}
	line("BEGIN:VCALENDAR")
	line("VERSION:2.0")
	line("PRODID:-//Riwaq//Meet//EN")
	line("CALSCALE:GREGORIAN")
	line("METHOD:" + method)
	first := *m.StartsAt
	last := first.AddDate(2, 0, 0)
	if r := repeatOf(m.Repeat); r != nil && r.Until != "" {
		if u, err := time.Parse(time.DateOnly, r.Until); err == nil {
			last = u.AddDate(0, 0, 1)
		}
	}
	timezone(&b, loc, first.AddDate(0, 0, -1), last)
	line("BEGIN:VEVENT")
	line("UID:" + m.ID.String() + "@riwaq")
	line(fmt.Sprintf("SEQUENCE:%d", m.Version))
	line("DTSTAMP:" + time.Now().UTC().Format("20060102T150405Z"))
	local := func(t time.Time) string { return ";TZID=" + loc.String() + ":" + t.In(loc).Format("20060102T150405") }
	if occurrence != nil {
		line("RECURRENCE-ID" + local(*occurrence))
		line("DTSTART" + local(start))
	} else {
		line("DTSTART" + local(m.StartsAt.In(loc)))
		minutes = int(*m.Minutes)
	}
	line(fmt.Sprintf("DURATION:PT%dM", minutes))
	if r := repeatOf(m.Repeat); r != nil && occurrence == nil {
		line("RRULE:" + rrule(r, m.StartsAt.In(loc)))
	}
	line("SUMMARY:" + text(m.Title))
	if kind != "cancellation" {
		desc := link
		if m.Description != "" {
			desc += "\n\n" + m.Description
		}
		line("DESCRIPTION:" + text(desc))
		line("LOCATION:" + text(link))
		line("URL:" + link)
	}
	if organizerEmail != "" {
		line("ORGANIZER;CN=" + param(organizerName) + ":mailto:" + organizerEmail)
	}
	for _, i := range invitees {
		if i.Email != nil {
			line("ATTENDEE;ROLE=REQ-PARTICIPANT;RSVP=TRUE:mailto:" + *i.Email)
		}
	}
	if kind == "cancellation" {
		line("STATUS:CANCELLED")
	} else {
		line("STATUS:CONFIRMED")
	}
	line("END:VEVENT")
	line("END:VCALENDAR")
	return b.String()
}

func rrule(r *Repeat, first time.Time) string {
	parts := []string{"FREQ=" + strings.ToUpper(r.Freq), fmt.Sprintf("INTERVAL=%d", r.every())}
	if r.Freq == "weekly" {
		names := []string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}
		ds := r.Days
		if len(ds) == 0 {
			ds = []int{int(first.Weekday())}
		}
		var by []string
		for _, d := range ds {
			by = append(by, names[d])
		}
		parts = append(parts, "BYDAY="+strings.Join(by, ","))
	}
	switch {
	case r.Until != "":
		// The last day as the end of that day in the meeting's time zone, in UTC as RFC 5545 asks.
		if u, err := time.ParseInLocation(time.DateOnly, r.Until, first.Location()); err == nil {
			parts = append(parts, "UNTIL="+u.AddDate(0, 0, 1).Add(-time.Second).UTC().Format("20060102T150405Z"))
		}
	case r.Count > 0:
		parts = append(parts, fmt.Sprintf("COUNT=%d", r.Count))
	}
	return strings.Join(parts, ";")
}

// timezone defines the meeting's time zone by its offset changes between from and to, read from the system's
// time zone data.
func timezone(b *strings.Builder, loc *time.Location, from, to time.Time) {
	fold(b, "BEGIN:VTIMEZONE")
	fold(b, "TZID:"+loc.String())
	offset := func(t time.Time) int { _, o := t.In(loc).Zone(); return o }
	ofs := func(o int) string {
		sign := "+"
		if o < 0 {
			sign, o = "-", -o
		}
		return fmt.Sprintf("%s%02d%02d", sign, o/3600, o%3600/60)
	}
	part := func(at time.Time, fromOff, toOff int) {
		kind := "STANDARD"
		if toOff > fromOff {
			kind = "DAYLIGHT"
		}
		fold(b, "BEGIN:"+kind)
		// DTSTART is the local time, before the change, at which it happens.
		fold(b, "DTSTART:"+at.UTC().Add(time.Duration(fromOff)*time.Second).Format("20060102T150405"))
		fold(b, "TZOFFSETFROM:"+ofs(fromOff))
		fold(b, "TZOFFSETTO:"+ofs(toOff))
		name, _ := at.In(loc).Zone()
		fold(b, "TZNAME:"+name)
		fold(b, "END:"+kind)
	}
	prev := offset(from)
	part(from.Truncate(24*time.Hour), prev, prev)
	for d := from; d.Before(to); d = d.Add(24 * time.Hour) {
		next := offset(d.Add(24 * time.Hour))
		if next == prev {
			continue
		}
		lo, hi := d, d.Add(24*time.Hour) // find the changing second
		for hi.Sub(lo) > time.Second {
			mid := lo.Add(hi.Sub(lo) / 2)
			if offset(mid) == prev {
				lo = mid
			} else {
				hi = mid
			}
		}
		part(hi, prev, next)
		prev = next
	}
	fold(b, "END:VTIMEZONE")
}

// text escapes a TEXT value.
func text(s string) string {
	return strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\r\n", `\n`, "\n", `\n`).Replace(s)
}

// param quotes a parameter value.
func param(s string) string { return `"` + strings.ReplaceAll(s, `"`, "'") + `"` }

// fold writes a content line, folded at 75 octets without splitting a character.
func fold(b *strings.Builder, s string) {
	limit := 75
	for len(s) > limit {
		cut := limit
		limit = 74 // a continuation line starts with a space
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		b.WriteString(s[:cut] + "\r\n ")
		s = s[cut:]
	}
	b.WriteString(s + "\r\n")
}
