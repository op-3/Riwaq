package backup

import (
	"slices"
	"testing"
	"time"
)

func TestDue(t *testing.T) {
	riyadh, _ := time.LoadLocation("Asia/Riyadh")
	at := func(s string) time.Time { v, _ := time.ParseInLocation("2006-01-02 15:04", s, riyadh); return v }
	now := at("2026-12-17 10:30") // a Thursday
	cases := []struct {
		s    Schedule
		want string
	}{
		{Schedule{Every: "day", At: "02:00"}, "2026-12-17 02:00"},
		{Schedule{Every: "day", At: "11:00"}, "2026-12-16 11:00"},
		{Schedule{Every: "hours", Hours: 4}, "2026-12-17 08:00"},
		{Schedule{Every: "week", At: "03:00", Weekday: 5}, "2026-12-11 03:00"},
		{Schedule{Every: "week", At: "03:00", Weekday: 4}, "2026-12-17 03:00"},
		{Schedule{Every: "month", At: "01:00", Weekday: 5}, "2026-12-04 01:00"},
		{Schedule{Every: "month", At: "01:00", Weekday: 6}, "2026-12-05 01:00"},
	}
	for _, c := range cases {
		if got := c.s.Due(now, riyadh); !got.Equal(at(c.want)) {
			t.Errorf("%+v: %s, want %s", c.s, got.In(riyadh), c.want)
		}
	}
	// The first Friday of the month has not come yet on 2 January: December's counts.
	if got := (Schedule{Every: "month", At: "01:00", Weekday: 5}).Due(at("2027-01-01 00:30"), riyadh); !got.Equal(at("2026-12-04 01:00")) {
		t.Errorf("month boundary: %s", got)
	}
}

func TestSettingsCheck(t *testing.T) {
	if err := Defaults().Check(); err != nil {
		t.Fatal(err)
	}
	bad := []func(s *Settings){
		func(s *Settings) { s.TimeZone = "Mars/Olympus" },
		func(s *Settings) { s.Schedules[0].At = "25:00" },
		func(s *Settings) { s.Schedules[0].Scope = "/etc" },
		func(s *Settings) { s.Schedules[0].Every = "hours"; s.Schedules[0].Hours = 0 },
		func(s *Settings) { s.Schedules = append(s.Schedules, s.Schedules[0]) },
		func(s *Settings) { s.Keep.Daily = 0 },
	}
	for i, change := range bad {
		s := Defaults()
		change(&s)
		if s.Check() == nil {
			t.Errorf("case %d accepted", i)
		}
	}
}

func TestExpired(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	verified := now
	var all []Description
	// A scheduled backup every day for 100 days, a manual one 200 days ago, an update backup 10 and 40 days ago.
	for i := 0; i < 100; i++ {
		c := now.AddDate(0, 0, -i).Add(-10 * time.Hour)
		all = append(all, Description{ID: NewID(c), Created: c, Reason: Scheduled, VerifiedAt: &verified})
	}
	manual := Description{ID: "m", Created: now.AddDate(0, 0, -200), Reason: Manual, VerifiedAt: &verified}
	upd10 := Description{ID: "u10", Created: now.AddDate(0, 0, -10), Reason: Update, VerifiedAt: &verified}
	upd40 := Description{ID: "u40", Created: now.AddDate(0, 0, -40), Reason: Update, VerifiedAt: &verified}
	all = append(all, manual, upd10, upd40)
	gone := Expired(all, Keep{Daily: 7, Weekly: 4, Monthly: 3}, now, time.UTC)
	kept := len(all) - len(gone)
	if slices.Contains(gone, "m") || slices.Contains(gone, "u10") || !slices.Contains(gone, "u40") {
		t.Errorf("manual or recent update backup removed, or the old update backup kept: %v", gone)
	}
	// 7 daily, about 4 weekly and about 3 monthly overlap; between 10 and 16 scheduled backups stay.
	if kept < 12 || kept > 18 {
		t.Errorf("kept %d", kept)
	}
	for _, d := range all[:7] {
		if slices.Contains(gone, d.ID) {
			t.Errorf("a backup of the last 7 days was removed")
		}
	}
	// The newest verified backup is never removed, even when the rules would.
	if len(Expired([]Description{manual}, Keep{Daily: 1, Manual: 30}, now, time.UTC)) != 0 {
		t.Error("the only verified backup was removed")
	}
}
