package meetadmin

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
)

// Export writes a period's meetings as a file for a spreadsheet: a line for each meeting or, with attendance, for
// each person in each meeting. Taking it out is recorded before the first byte leaves.
func (s *Service) Export(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	if err := may(a, authz.View); err != nil {
		return err
	}
	q, attendance := url.Values{}, r.URL.Query().Get("attendance") == "yes"
	for _, k := range []string{"from", "until", "department", "attendance"} {
		if v := r.URL.Query().Get(k); v != "" {
			q.Set(k, v)
		}
	}
	b, err := s.Meet.Call(r.Context(), a, http.MethodGet, "/reports/export?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	var got struct {
		Meetings []struct {
			SessionID               uuid.UUID
			Title                   string
			Organizer               string
			Department              string     `json:"departmentId"`
			Started                 time.Time  `json:"startedAt"`
			Ended                   *time.Time `json:"endedAt"`
			Minutes, People, Guests int
			E2EE, Recorded          bool
			Mode                    string
			GoodPct                 *int
		}
		Visits []struct {
			SessionID  uuid.UUID
			Name       string
			Guest      bool
			Department string     `json:"departmentId"`
			Joined     time.Time  `json:"joinedAt"`
			Left       *time.Time `json:"leftAt"`
		}
	}
	if err := json.Unmarshal(b, &got); err != nil {
		return ErrUnreachable
	}
	dq := db.New(s.Pool)
	deps, err := dq.AllDepartmentNames(r.Context())
	if err != nil {
		return err
	}
	dep := func(id string) string {
		for _, d := range deps {
			if d.ID.String() == id {
				return d.NameEn + " / " + d.NameAr
			}
		}
		return ""
	}
	if err := audit.Write(context.WithoutCancel(r.Context()), dq, a, audit.Event{Action: "meet.report.export", Type: "meet",
		Context: map[string]any{"from": q.Get("from"), "until": q.Get("until"), "department": q.Get("department"), "attendance": attendance, "meetings": len(got.Meetings)}}); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="riwaq-meetings-`+time.Now().UTC().Format(time.DateOnly)+`.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("\xEF\xBB\xBF")) // so spreadsheets read Arabic names correctly
	out := csv.NewWriter(w)
	defer out.Flush()
	at := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	head := []string{"meeting", "organizer", "department", "started", "ended", "minutes", "people", "guests", "mode", "end_to_end_encrypted", "recorded", "good_quality_percent"}
	if attendance {
		head = append(head, "person", "guest", "person_department", "joined", "left")
	}
	_ = out.Write(head)
	in := map[uuid.UUID][]int{}
	for i, v := range got.Visits {
		in[v.SessionID] = append(in[v.SessionID], i)
	}
	for _, m := range got.Meetings {
		good := ""
		if m.GoodPct != nil {
			good = strconv.Itoa(*m.GoodPct)
		}
		row := []string{cell(m.Title), cell(m.Organizer), cell(dep(m.Department)), at(&m.Started), at(m.Ended), strconv.Itoa(m.Minutes), strconv.Itoa(m.People),
			strconv.Itoa(m.Guests), m.Mode, strconv.FormatBool(m.E2EE), strconv.FormatBool(m.Recorded), good}
		if !attendance {
			_ = out.Write(row)
			continue
		}
		for _, i := range in[m.SessionID] {
			v := got.Visits[i]
			_ = out.Write(append(row[:len(row):len(row)], cell(v.Name), strconv.FormatBool(v.Guest), cell(dep(v.Department)), at(&v.Joined), at(v.Left)))
		}
	}
	return nil
}

// cell keeps a spreadsheet from running what someone typed as a formula.
func cell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}
