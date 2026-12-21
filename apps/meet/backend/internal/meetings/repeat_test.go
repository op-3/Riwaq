package meetings

import (
	"testing"
	"time"
	_ "time/tzdata"
)

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	l, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func list(ts []time.Time) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.Format("2006-01-02 Mon 15:04 MST")
	}
	return out
}

func same(t *testing.T, got []time.Time, want ...string) {
	t.Helper()
	g := list(got)
	if len(g) != len(want) {
		t.Fatalf("got %d: %v\nwant %d: %v", len(g), g, len(want), want)
	}
	for i := range g {
		if g[i] != want[i] {
			t.Fatalf("at %d got %s, want %s (all: %v)", i, g[i], want[i], g)
		}
	}
}

func TestRepeat(t *testing.T) {
	muscat := zone(t, "Asia/Muscat")
	berlin := zone(t, "Europe/Berlin")
	first := time.Date(2026, 12, 21, 14, 0, 0, 0, muscat) // a Monday
	far := first.AddDate(5, 0, 0)

	// Every Monday until 29 March 2027, as in the design: 15 meetings.
	weekly := &Repeat{Freq: "weekly", Days: []int{1}, Until: "2027-03-29"}
	all := weekly.Between(first, first, far)
	if len(all) != 15 || list(all)[14] != "2027-03-29 Mon 14:00 +04" {
		t.Fatalf("weekly: %v", list(all))
	}
	// A window in the middle: only what falls in it.
	same(t, weekly.Between(first, first.AddDate(0, 0, 6), first.AddDate(0, 0, 15)),
		"2026-12-28 Mon 14:00 +04", "2027-01-04 Mon 14:00 +04")

	// Several days a week, starting mid-week: days before the first meeting in its week don't count.
	wed := time.Date(2026, 12, 23, 9, 30, 0, 0, muscat)
	same(t, (&Repeat{Freq: "weekly", Days: []int{4, 1}, Count: 4}).Between(wed, wed, far),
		"2026-12-24 Thu 09:30 +04", "2026-12-28 Mon 09:30 +04", "2026-12-31 Thu 09:30 +04", "2027-01-04 Mon 09:30 +04")

	// Every other day, five times.
	same(t, (&Repeat{Freq: "daily", Interval: 2, Count: 5}).Between(first, first, far),
		"2026-12-21 Mon 14:00 +04", "2026-12-23 Wed 14:00 +04", "2026-12-25 Fri 14:00 +04", "2026-12-27 Sun 14:00 +04", "2026-12-29 Tue 14:00 +04")

	// Clocks change in Berlin on 28 March 2027: the meeting stays at 09:00 local time.
	b := time.Date(2027, 3, 26, 9, 0, 0, 0, berlin)
	same(t, (&Repeat{Freq: "daily", Count: 4}).Between(b, b, far),
		"2027-03-26 Fri 09:00 CET", "2027-03-27 Sat 09:00 CET", "2027-03-28 Sun 09:00 CEST", "2027-03-29 Mon 09:00 CEST")

	// The 31st of each month: months without one are skipped, and they don't count.
	m := time.Date(2027, 1, 31, 10, 0, 0, 0, muscat)
	same(t, (&Repeat{Freq: "monthly", Count: 3}).Between(m, m, far),
		"2027-01-31 Sun 10:00 +04", "2027-03-31 Wed 10:00 +04", "2027-05-31 Mon 10:00 +04")

	// No end: bounded by the window and by MaxOccurrences.
	if n := len((&Repeat{Freq: "daily"}).Between(first, first, first.AddDate(10, 0, 0))); n != MaxOccurrences {
		t.Fatalf("an endless series listed %d", n)
	}
}

func TestRepeatProblems(t *testing.T) {
	first := time.Date(2026, 12, 21, 14, 0, 0, 0, zone(t, "Asia/Muscat"))
	for _, c := range []struct {
		r     Repeat
		max   int
		field string
		code  string
	}{
		{Repeat{Freq: "weekly", Days: []int{1}, Until: "2027-03-29"}, 12, "", ""},
		{Repeat{Freq: "weekly", Days: []int{1}}, 12, "repeat.until", "never_not_allowed"},
		{Repeat{Freq: "weekly", Days: []int{1}}, 0, "", ""},
		{Repeat{Freq: "weekly", Until: "2028-01-10"}, 12, "repeat.until", "too_long"},
		{Repeat{Freq: "weekly", Count: 52}, 12, "", ""},
		{Repeat{Freq: "weekly", Count: 60}, 12, "repeat.count", "too_long"},
		{Repeat{Freq: "daily", Until: "2026-12-20"}, 12, "repeat.until", "The end comes before the first meeting."},
		{Repeat{Freq: "yearly", Count: 2}, 12, "repeat.freq", "Choose daily, weekly or monthly."},
		{Repeat{Freq: "daily", Days: []int{1}, Count: 2}, 12, "repeat.days", "Days are for weekly meetings."},
		{Repeat{Freq: "weekly", Days: []int{7}, Count: 2}, 12, "repeat.days", "Not a day of the week."},
		{Repeat{Freq: "weekly", Count: 2, Until: "2027-01-01"}, 12, "repeat.until", "Choose an end date or a number of meetings, not both."},
		{Repeat{Freq: "weekly", Until: "29/03/2027"}, 12, "repeat.until", "Not a date."},
	} {
		bad := c.r.problems(first, c.max)
		if c.field == "" && len(bad) > 0 || c.field != "" && bad[c.field] != c.code {
			t.Errorf("%+v (max %d): %v, want %s=%s", c.r, c.max, bad, c.field, c.code)
		}
	}
}
