package meetings

import (
	"slices"
	"time"
)

// Repeat is how a scheduled meeting repeats. Times are counted on the wall clock of the meeting's time zone, so a
// 09:00 meeting stays at 09:00 when the clocks change.
type Repeat struct {
	Freq     string `json:"freq"`               // daily, weekly, monthly
	Interval int    `json:"interval,omitempty"` // every n days, weeks or months; 0 means 1
	Days     []int  `json:"days,omitempty"`     // weekly: the weekdays, 0 Sunday to 6 Saturday; none: the first one's
	Until    string `json:"until,omitempty"`    // the last day, YYYY-MM-DD in the meeting's time zone
	Count    int    `json:"count,omitempty"`    // or how many times in all
}

// MaxOccurrences bounds a series whatever the organization allows.
const MaxOccurrences = 1000

func (r *Repeat) every() int {
	if r.Interval < 1 {
		return 1
	}
	return r.Interval
}

// problems says what is wrong with the rule for a series starting at first (in its own time zone) when series
// may last at most maxMonths (0: no limit).
func (r *Repeat) problems(first time.Time, maxMonths int) map[string]string {
	bad := map[string]string{}
	switch r.Freq {
	case "daily", "weekly", "monthly":
	default:
		bad["repeat.freq"] = "Choose daily, weekly or monthly."
	}
	if r.Interval < 0 || r.Interval > 99 {
		bad["repeat.interval"] = "Between 1 and 99."
	}
	for _, d := range r.Days {
		if d < 0 || d > 6 {
			bad["repeat.days"] = "Not a day of the week."
		}
	}
	if len(r.Days) > 0 && r.Freq != "weekly" {
		bad["repeat.days"] = "Days are for weekly meetings."
	}
	if r.Count < 0 || r.Count > MaxOccurrences {
		bad["repeat.count"] = "Between 1 and 1000 meetings."
	}
	if r.Until != "" && r.Count != 0 {
		bad["repeat.until"] = "Choose an end date or a number of meetings, not both."
	}
	var until time.Time
	if r.Until != "" {
		d, err := time.ParseInLocation(time.DateOnly, r.Until, first.Location())
		switch {
		case err != nil:
			bad["repeat.until"] = "Not a date."
		case d.Before(dateOf(first)):
			bad["repeat.until"] = "The end comes before the first meeting."
		default:
			until = d
		}
	}
	if len(bad) > 0 {
		return bad
	}
	if maxMonths > 0 {
		limit := dateOf(first).AddDate(0, maxMonths, 0)
		switch {
		case r.Until == "" && r.Count == 0:
			bad["repeat.until"] = "never_not_allowed"
		case r.Until != "" && until.After(limit):
			bad["repeat.until"] = "too_long"
		case r.Count > 0:
			if all := r.Between(first, first, limit.AddDate(0, 0, 1)); len(all) < r.Count {
				bad["repeat.count"] = "too_long"
			}
		}
	}
	return bad
}

func dateOf(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// Between lists the starts of the occurrences of a series whose first one starts at first, from from (inclusive)
// to to (exclusive), at most MaxOccurrences of them. first's location is the meeting's time zone.
func (r *Repeat) Between(first, from, to time.Time) []time.Time {
	loc := first.Location()
	h, mi, s := first.Clock()
	at := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, h, mi, s, 0, loc) }
	var last time.Time
	if r.Until != "" {
		if d, err := time.ParseInLocation(time.DateOnly, r.Until, loc); err == nil {
			last = d.AddDate(0, 0, 1) // the whole of that day
		}
	}
	var out []time.Time
	n := 0
	// emit takes the next start in order; it says whether to go on.
	emit := func(t time.Time) bool {
		if t.Before(first) {
			return true
		}
		if !last.IsZero() && !t.Before(last) {
			return false
		}
		n++
		if r.Count > 0 && n > r.Count || n > MaxOccurrences || !t.Before(to) {
			return false
		}
		if !t.Before(from) {
			out = append(out, t)
		}
		return true
	}
	y, m, d := first.Date()
	switch r.Freq {
	case "daily":
		for i := 0; ; i += r.every() {
			if !emit(at(y, m, d+i)) {
				return out
			}
		}
	case "weekly":
		days := slices.Clone(r.Days)
		if len(days) == 0 {
			days = []int{int(first.Weekday())}
		}
		slices.Sort(days)
		days = slices.Compact(days)
		sunday := d - int(first.Weekday())
		for w := 0; ; w += r.every() {
			for _, wd := range days {
				if !emit(at(y, m, sunday+7*w+wd)) {
					return out
				}
			}
		}
	case "monthly":
		for i := 0; ; i += r.every() {
			t := at(y, m+time.Month(i), d)
			if t.Day() != d { // no such day that month (the 31st, say): skipped, as calendars do
				if n >= MaxOccurrences || !t.Before(to) || !last.IsZero() && !t.Before(last) {
					return out
				}
				continue
			}
			if !emit(t) {
				return out
			}
		}
	}
	return out
}
