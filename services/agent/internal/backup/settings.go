package backup

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"time"
)

// Schedule is one recurring backup.
type Schedule struct {
	ID      string `json:"id"`
	Scope   string `json:"scope"`
	Every   string `json:"every"`             // day, hours, week, month
	Hours   int    `json:"hours,omitempty"`   // for "hours": 1 to 24
	At      string `json:"at,omitempty"`      // HH:MM for day, week and month
	Weekday int    `json:"weekday,omitempty"` // 0 Sunday … 6 Saturday, for week and month (the first such day)
	On      bool   `json:"on"`
}

// Keep says how long backups are kept. Zero means "until deleted" for manual backups only.
type Keep struct {
	Daily   int `json:"daily"`   // days every scheduled backup is kept
	Weekly  int `json:"weekly"`  // weeks the newest backup of each week is kept
	Monthly int `json:"monthly"` // months the newest backup of each month is kept
	Manual  int `json:"manual"`  // days; 0 = until deleted
}

type Settings struct {
	Schedules []Schedule `json:"schedules"`
	Keep      Keep       `json:"keep"`
	Second    bool       `json:"second"` // copy each backup to the second destination
	TimeZone  string     `json:"timeZone"`
	// Last run of each schedule, kept with the settings so that a restart neither repeats nor skips one.
	Last map[string]time.Time `json:"last,omitempty"`
}

// Defaults: everything every night, kept 14 days, 8 weeks and 12 months. Administrators change this in Admin.
func Defaults() Settings {
	return Settings{Schedules: []Schedule{{ID: "nightly", Scope: Everything, Every: "day", At: "02:00", On: true}},
		Keep: Keep{Daily: 14, Weekly: 8, Monthly: 12}, TimeZone: "UTC"}
}

var (
	scheduleID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`)
	clock      = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
)

// Check refuses settings that can't be followed.
func (s Settings) Check() error {
	if len(s.Schedules) > 10 {
		return errors.New("at most 10 schedules")
	}
	if _, err := time.LoadLocation(s.TimeZone); err != nil || s.TimeZone == "" {
		return errors.New("unknown time zone")
	}
	seen := map[string]bool{}
	for _, sc := range s.Schedules {
		if !scheduleID.MatchString(sc.ID) || seen[sc.ID] {
			return fmt.Errorf("schedule %q: bad name", sc.ID)
		}
		seen[sc.ID] = true
		if sc.Scope != Everything && sc.Scope != Database {
			return fmt.Errorf("schedule %q: bad scope", sc.ID)
		}
		switch sc.Every {
		case "hours":
			if sc.Hours < 1 || sc.Hours > 24 || sc.At != "" {
				return fmt.Errorf("schedule %q: hours must be 1 to 24", sc.ID)
			}
		case "day", "week", "month":
			if !clock.MatchString(sc.At) || sc.Weekday < 0 || sc.Weekday > 6 || sc.Hours != 0 {
				return fmt.Errorf("schedule %q: bad time", sc.ID)
			}
		default:
			return fmt.Errorf("schedule %q: bad interval", sc.ID)
		}
	}
	k := s.Keep
	if k.Daily < 1 || k.Daily > 365 || k.Weekly < 0 || k.Weekly > 260 || k.Monthly < 0 || k.Monthly > 120 || k.Manual < 0 || k.Manual > 3650 {
		return errors.New("bad retention")
	}
	return nil
}

// LoadSettings reads the settings, or the defaults when there are none yet.
func LoadSettings(path string) (Settings, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Defaults(), nil
	} else if err != nil {
		return Settings{}, err
	}
	var s Settings
	if err := json.Unmarshal(raw, &s); err != nil {
		return Settings{}, err
	}
	return s, s.Check()
}

func SaveSettings(path string, s Settings) error {
	if err := s.Check(); err != nil {
		return err
	}
	return writeJSON(path, s)
}

// Due is the latest time at or before now when the schedule should have run.
func (sc Schedule) Due(now time.Time, loc *time.Location) time.Time {
	now = now.In(loc)
	var h, m int
	fmt.Sscanf(sc.At, "%d:%d", &h, &m)
	day := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, loc)
	switch sc.Every {
	case "hours":
		mid := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
		steps := int(now.Sub(mid) / (time.Duration(sc.Hours) * time.Hour))
		return mid.Add(time.Duration(steps*sc.Hours) * time.Hour)
	case "day":
		if day.After(now) {
			day = day.AddDate(0, 0, -1)
		}
		return day
	case "week":
		for day.After(now) || int(day.Weekday()) != sc.Weekday {
			day = day.AddDate(0, 0, -1)
		}
		return day
	case "month":
		// The first given weekday of the month.
		for months := 0; months < 3; months++ {
			first := time.Date(now.Year(), now.Month()-time.Month(months), 1, h, m, 0, 0, loc)
			for int(first.Weekday()) != sc.Weekday {
				first = first.AddDate(0, 0, 1)
			}
			if !first.After(now) {
				return first
			}
		}
	}
	return time.Time{}
}

// Expired returns the backups the retention rules no longer keep. The newest verified backup is always kept, and
// so is a backup an update or restore took within the last 30 days.
func Expired(all []Description, k Keep, now time.Time, loc *time.Location) []string {
	keep := map[string]bool{}
	sorted := slices.Clone(all)
	slices.SortFunc(sorted, func(a, b Description) int { return b.Created.Compare(a.Created) })
	for _, d := range sorted {
		if d.VerifiedAt != nil {
			keep[d.ID] = true
			break
		}
	}
	week, month := map[string]bool{}, map[string]bool{}
	for _, d := range sorted {
		age := now.Sub(d.Created)
		switch d.Reason {
		case Manual:
			if k.Manual == 0 || age < time.Duration(k.Manual)*24*time.Hour {
				keep[d.ID] = true
			}
		case Update, Safety:
			if age < 30*24*time.Hour {
				keep[d.ID] = true
			}
		case Scheduled:
			if age < time.Duration(k.Daily)*24*time.Hour {
				keep[d.ID] = true
			}
			if d.VerifiedAt == nil {
				continue
			}
			local := d.Created.In(loc)
			y, w := local.ISOWeek()
			wk, mk := fmt.Sprintf("%d-%d", y, w), local.Format("2006-01")
			if !week[wk] && age < time.Duration(k.Weekly)*7*24*time.Hour {
				week[wk], keep[d.ID] = true, true
			}
			if !month[mk] && local.After(now.In(loc).AddDate(0, -k.Monthly, 0)) {
				month[mk], keep[d.ID] = true, true
			}
		}
	}
	var out []string
	for _, d := range sorted {
		if !keep[d.ID] {
			out = append(out, d.ID)
		}
	}
	return out
}
