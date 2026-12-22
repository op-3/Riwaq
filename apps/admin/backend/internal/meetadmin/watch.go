package meetadmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
)

// Supervised viewing. A supervisor asks to watch one running meeting and says why; another supervisor approves; then
// they may watch it once, for a limited time. Off until someone who may change roles turns it on. Every step is in the
// audit log, and Meet tells everyone in the meeting (Meet's internal/live/watch.go).

const watchSetting = "meet.watch"

// WatchSettings are the organization's limits on it.
type WatchSettings struct {
	Enabled bool `json:"enabled"`
	Minutes int  `json:"minutes"` // the longest session
	// Departments whose people's meetings may be watched, with those below them; empty: every meeting.
	Departments []uuid.UUID `json:"departments"`
}

type Supervisor struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	DepartmentEn string    `json:"departmentEn"`
	DepartmentAr string    `json:"departmentAr"`
}

// Supervision is the page about it.
type Supervision struct {
	Settings  WatchSettings `json:"settings"`
	People    []Supervisor  `json:"people"`
	RoleID    uuid.UUID     `json:"roleId"`
	MayChange bool          `json:"mayChange"`
}

type Watch struct {
	db.MeetWatch
	Mine      bool       `json:"mine"`
	MayDecide bool       `json:"mayDecide"`
	Until     *time.Time `json:"until,omitempty"` // when it ends by itself, in the state it is in
}

var (
	errOff      = httpx.E(http.StatusConflict, "watch_off", "Supervisor access is turned off.")
	errAlone    = httpx.E(http.StatusConflict, "no_approver", "Nobody else has the supervisor role, so nobody can approve this.")
	errOpen     = httpx.E(http.StatusConflict, "watch_open", "You already have an open request.")
	errChanged  = httpx.E(http.StatusConflict, "watch_changed", "This request has already ended or changed.")
	errDepart   = httpx.E(http.StatusForbidden, "watch_department", "Supervisor access isn't allowed in this department's meetings.")
	errE2EE     = httpx.E(http.StatusConflict, "e2ee", "End-to-end encrypted meetings can't be watched.")
	errNoPerson = httpx.E(http.StatusForbidden, "person_required", "Sign in to do this.")
)

const answerWithin = 15 * time.Minute

// supervisor asks for the permission itself, with the fresh sign-in its role requires. Never an API key.
func supervisor(a *authz.Actor) error {
	if a.Key {
		return errNoPerson
	}
	_, err := a.Can(authz.MeetWatch, authz.Create)
	return err
}

func watchSettings(ctx context.Context, q *db.Queries) (WatchSettings, error) {
	v := WatchSettings{Minutes: 30, Departments: []uuid.UUID{}}
	row, err := q.GetSetting(ctx, watchSetting)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, nil
	}
	if err == nil {
		err = json.Unmarshal(row.Value, &v)
	}
	if v.Departments == nil {
		v.Departments = []uuid.UUID{}
	}
	return v, err
}

// roles asks who may turn supervised viewing on: whoever may change roles everywhere, not whoever runs Meet.
func roles(a *authz.Actor, action authz.Action) error {
	if a.Key {
		return errNoPerson
	}
	r, err := a.Can("roles", action)
	if err == nil && !r.All {
		return httpx.ErrForbidden
	}
	return err
}

func (s *Service) Supervision(ctx context.Context, a *authz.Actor) (Supervision, error) {
	out := Supervision{People: []Supervisor{}, MayChange: a.Holds("roles", authz.Change)}
	if err := may(a, authz.View); err != nil {
		if err2 := roles(a, authz.View); err2 != nil {
			return out, err
		}
	}
	q := db.New(s.Pool)
	var err error
	if out.Settings, err = watchSettings(ctx, q); err != nil {
		return out, err
	}
	rows, err := q.Supervisors(ctx)
	if err != nil {
		return out, err
	}
	for _, p := range rows {
		out.People = append(out.People, Supervisor{p.ID, p.Name, p.DepartmentEn, p.DepartmentAr})
	}
	list, err := q.ListRoles(ctx)
	for _, r := range list {
		if r.Key != nil && *r.Key == "meet_supervisor" {
			out.RoleID = r.ID
		}
	}
	return out, err
}

func (s *Service) SaveSupervision(ctx context.Context, a *authz.Actor, in WatchSettings) error {
	if err := roles(a, authz.Change); err != nil {
		return err
	}
	if !slices.Contains([]int{15, 30, 60, 120}, in.Minutes) {
		return httpx.Invalid(map[string]string{"minutes": "range"})
	}
	if in.Departments == nil {
		in.Departments = []uuid.UUID{}
	}
	return s.tx(ctx, func(q *db.Queries) error {
		before, err := watchSettings(ctx, q)
		if err != nil {
			return err
		}
		for _, d := range in.Departments {
			if t, err := q.DepartmentTree(ctx, []uuid.UUID{d}); err != nil {
				return err
			} else if len(t) == 0 {
				return httpx.Invalid(map[string]string{"departments": "unknown"})
			}
		}
		b, _ := json.Marshal(in)
		if err := q.SaveSetting(ctx, db.SaveSettingParams{Key: watchSetting, Value: b, UpdatedBy: &a.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "meet.watch.settings", Type: "settings", ResourceID: watchSetting, Before: before, After: in})
	})
}

func (s *Service) tx(ctx context.Context, f func(q *db.Queries) error) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error { return f(db.New(tx)) })
}

// Watches are the latest requests. Supervisors see them all, as does whoever may read the audit log.
func (s *Service) Watches(ctx context.Context, a *authz.Actor) ([]Watch, error) {
	holds := a.Holds(authz.MeetWatch, authz.Create)
	if !holds {
		if _, err := a.Can("audit", authz.View); err != nil {
			return nil, err
		}
	}
	if err := s.expire(ctx); err != nil {
		return nil, err
	}
	rows, err := db.New(s.Pool).Watches(ctx)
	out := make([]Watch, len(rows))
	for i, w := range rows {
		out[i] = view(w, a, holds)
	}
	return out, err
}

func view(w db.MeetWatch, a *authz.Actor, holds bool) Watch {
	v := Watch{MeetWatch: w, Mine: w.RequestedBy == a.ID, MayDecide: holds && w.State == "requested" && w.RequestedBy != a.ID}
	var t time.Time
	switch {
	case w.State == "requested":
		t = w.CreatedAt.Add(answerWithin)
	case w.State == "approved" && w.DecidedAt != nil:
		t = w.DecidedAt.Add(answerWithin)
	case w.State == "watching" && w.StartedAt != nil:
		t = w.StartedAt.Add(time.Duration(w.Minutes) * time.Minute)
	default:
		return v
	}
	v.Until = &t
	return v
}

// expire ends what ran out of time.
func (s *Service) expire(ctx context.Context) error {
	return s.tx(ctx, func(q *db.Queries) error {
		rows, err := q.ExpireWatches(ctx)
		for _, w := range rows {
			if w.State == "cancelled" {
				err = errors.Join(err, audit.Write(ctx, q, nil, event("meet.watch.expire", w)))
			}
		}
		return err
	})
}

func event(action string, w db.MeetWatch) audit.Event {
	return audit.Event{Action: action, Type: "meeting", ResourceID: w.MeetingID.String(), Resource: w.Title,
		Context: map[string]any{"request": w.ID, "supervisor": w.RequestedName, "reason": w.Reason, "minutes": w.Minutes}}
}

// meeting is what is needed of a running meeting to decide whether it may be watched.
type meeting struct {
	Title      string `json:"title"`
	Organizer  string `json:"organizer"`
	Department string `json:"departmentId"`
	E2EE       bool   `json:"e2ee"`
}

// watchable checks the meeting as it is now, against the settings as they are now.
func (s *Service) watchable(ctx context.Context, a *authz.Actor, id uuid.UUID) (meeting, WatchSettings, error) {
	var m meeting
	q := db.New(s.Pool)
	set, err := watchSettings(ctx, q)
	if err != nil {
		return m, set, err
	}
	if !set.Enabled {
		return m, set, errOff
	}
	b, err := s.Meet.Call(ctx, a, http.MethodGet, "/live/"+id.String(), nil)
	if err != nil {
		return m, set, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, set, ErrUnreachable
	}
	if m.E2EE {
		return m, set, errE2EE
	}
	if len(set.Departments) > 0 {
		tree, err := q.DepartmentTree(ctx, set.Departments)
		if err != nil {
			return m, set, err
		}
		if d, err := uuid.Parse(m.Department); err != nil || !slices.Contains(tree, d) {
			return m, set, errDepart
		}
	}
	return m, set, nil
}

// Ask requests to watch a meeting, and writes to the other supervisors.
func (s *Service) Ask(ctx context.Context, a *authz.Actor, id uuid.UUID, reason string) (Watch, error) {
	var out Watch
	if err := supervisor(a); err != nil {
		return out, err
	}
	if reason = strings.TrimSpace(reason); reason == "" || len([]rune(reason)) > 500 {
		return out, httpx.Invalid(map[string]string{"reason": "required"})
	}
	if err := s.expire(ctx); err != nil {
		return out, err
	}
	m, set, err := s.watchable(ctx, a, id)
	if err != nil {
		return out, err
	}
	err = s.tx(ctx, func(q *db.Queries) error {
		people, err := q.Supervisors(ctx)
		if err != nil {
			return err
		}
		people = slices.DeleteFunc(people, func(p db.SupervisorsRow) bool { return p.ID == a.ID })
		if len(people) == 0 {
			return errAlone
		}
		w, err := q.AskWatch(ctx, db.AskWatchParams{MeetingID: id, Title: m.Title, Organizer: m.Organizer, RequestedBy: a.ID, RequestedName: a.Name,
			Reason: reason, Minutes: int16(set.Minutes)})
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" {
			return errOpen
		}
		if err != nil {
			return err
		}
		for _, p := range people {
			if err := s.tell(ctx, q, p, "meet_watch_request", w); err != nil {
				return err
			}
		}
		out = view(w, a, true)
		return audit.Write(ctx, q, a, event("meet.watch.request", w))
	})
	return out, err
}

// Decide approves or denies someone else's request.
func (s *Service) Decide(ctx context.Context, a *authz.Actor, id uuid.UUID, approve bool, why string) (Watch, error) {
	var out Watch
	if err := supervisor(a); err != nil {
		return out, err
	}
	if why = strings.TrimSpace(why); len([]rune(why)) > 500 {
		return out, httpx.Invalid(map[string]string{"why": "too_long"})
	}
	state, action := "denied", "meet.watch.deny"
	if approve {
		state, action = "approved", "meet.watch.approve"
	}
	err := s.tx(ctx, func(q *db.Queries) error {
		w, err := q.DecideWatch(ctx, db.DecideWatchParams{ID: id, State: state, DecidedBy: &a.ID, DecidedName: a.Name, Decision: why})
		if errors.Is(err, pgx.ErrNoRows) {
			return errChanged
		}
		if err != nil {
			return err
		}
		people, err := q.Supervisors(ctx)
		if err != nil {
			return err
		}
		for _, p := range people {
			if p.ID == w.RequestedBy {
				if err := s.tell(ctx, q, p, "meet_watch_"+state, w); err != nil {
					return err
				}
			}
		}
		out = view(w, a, true)
		return audit.Write(ctx, q, a, event(action, w))
	})
	return out, err
}

// Start opens the meeting for the supervisor whose request was approved, and returns the address of the page to watch
// it on, which works once.
func (s *Service) Start(ctx context.Context, a *authz.Actor, id uuid.UUID) (string, error) {
	if err := supervisor(a); err != nil {
		return "", err
	}
	w, err := db.New(s.Pool).GetWatch(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && w.RequestedBy != a.ID {
		return "", httpx.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if _, _, err := s.watchable(ctx, a, w.MeetingID); err != nil { // it may have changed since it was asked
		return "", err
	}
	var page struct {
		URL string `json:"url"`
	}
	err = s.tx(ctx, func(q *db.Queries) error {
		w, err := q.StartWatch(ctx, db.StartWatchParams{ID: id, RequestedBy: a.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errChanged
		}
		if err != nil {
			return err
		}
		if err := audit.Write(ctx, q, a, event("meet.watch.start", w)); err != nil {
			return err
		}
		// Last, so that nobody watches without a record of it; if Meet refuses, nothing of this is kept.
		body, _ := json.Marshal(map[string]any{"user": a.ID, "name": w.RequestedName, "approver": w.DecidedName, "seconds": int(w.Minutes) * 60})
		b, err := s.Meet.Call(ctx, a, http.MethodPost, "/live/"+w.MeetingID.String()+"/watch", body)
		if err != nil {
			return err
		}
		return json.Unmarshal(b, &page)
	})
	return page.URL, err
}

// Stop takes back a request or an approval, or ends watching: the supervisor's own, or anyone's for a supervisor.
func (s *Service) Stop(ctx context.Context, a *authz.Actor, id uuid.UUID) error {
	if a.Key {
		return errNoPerson
	}
	if !a.Holds(authz.MeetWatch, authz.Create) {
		return httpx.ErrForbidden
	}
	return s.stop(ctx, a, id, "meet.watch.stop")
}

func (s *Service) stop(ctx context.Context, a *authz.Actor, id uuid.UUID, action string) error {
	q := db.New(s.Pool)
	w, err := q.GetWatch(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.ErrNotFound
	}
	if err != nil {
		return err
	}
	if w.State == "watching" {
		// Meet first: it is not over while Meet still shows them the meeting.
		_, err := s.Meet.Call(ctx, a, http.MethodDelete, "/live/"+w.MeetingID.String()+"/watch/"+w.RequestedBy.String(), nil)
		var he *httpx.Error
		if err != nil && !(errors.As(err, &he) && he.Status == http.StatusNotFound) {
			return err
		}
	}
	return s.tx(ctx, func(q *db.Queries) error {
		w, err := q.EndWatch(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return errChanged
		}
		if err != nil {
			return err
		}
		return audit.Write(ctx, q, a, event(action, w))
	})
}

// Run ends watching that may no longer go on: it was turned off, or the person lost the role or their account. And it
// notices when someone stopped on their own page.
func (s *Service) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.Check(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "checking supervised viewing", "error", err)
			}
		}
	}
}

func (s *Service) Check(ctx context.Context) error {
	if err := s.expire(ctx); err != nil {
		return err
	}
	q := db.New(s.Pool)
	now, err := q.Watching(ctx)
	if err != nil || len(now) == 0 {
		return err
	}
	set, err := watchSettings(ctx, q)
	if err != nil {
		return err
	}
	people, err := q.Supervisors(ctx)
	if err != nil {
		return err
	}
	for _, w := range now {
		if !set.Enabled || !slices.ContainsFunc(people, func(p db.SupervisorsRow) bool { return p.ID == w.RequestedBy }) {
			err = errors.Join(err, s.stop(ctx, nil, w.ID, "meet.watch.revoke"))
			continue
		}
		b, cerr := s.Meet.Call(ctx, nil, http.MethodGet, "/live/"+w.MeetingID.String(), nil)
		var he *httpx.Error
		over := errors.As(cerr, &he) && he.Status == http.StatusNotFound
		if cerr == nil {
			var v struct {
				Watched bool `json:"watched"`
			}
			over = json.Unmarshal(b, &v) == nil && !v.Watched
		}
		if over { // Meet wrote why in the audit log
			if _, e := q.EndWatch(ctx, w.ID); e != nil && !errors.Is(e, pgx.ErrNoRows) {
				err = errors.Join(err, e)
			}
		}
	}
	return err
}

// tell queues an email to one supervisor.
func (s *Service) tell(ctx context.Context, q *db.Queries, p db.SupervisorsRow, kind string, w db.MeetWatch) error {
	link := strings.TrimRight(s.PublicURL, "/") + "/meet/supervision"
	var subject, body string
	if p.Lang == "ar" {
		switch kind {
		case "meet_watch_request":
			subject = "رِواق: طلب متابعة إشرافية من " + w.RequestedName
			body = fmt.Sprintf("يطلب %s متابعة الاجتماع «%s» لمدة لا تتجاوز %d دقيقة.\r\nالسبب: %s\r\n\r\nينتهي الطلب تلقائيًا بعد 15 دقيقة.\r\n", w.RequestedName, w.Title, w.Minutes, w.Reason)
		case "meet_watch_approved":
			subject = "رِواق: تمت الموافقة على طلب المتابعة"
			body = fmt.Sprintf("وافق %s على طلبك متابعة الاجتماع «%s». ابدأ خلال 15 دقيقة.\r\n", w.DecidedName, w.Title)
		default:
			subject = "رِواق: رُفض طلب المتابعة"
			body = fmt.Sprintf("رفض %s طلبك متابعة الاجتماع «%s».\r\n", w.DecidedName, w.Title)
			if w.Decision != "" {
				body += "السبب: " + w.Decision + "\r\n"
			}
		}
		body += "\r\n" + link + "\r\n\r\nتصلك هذه الرسالة لأن لديك دور مشرف الاجتماعات.\r\n"
	} else {
		switch kind {
		case "meet_watch_request":
			subject = "Riwaq: " + w.RequestedName + " asks for supervisor access"
			body = fmt.Sprintf("%s asks to watch the meeting \"%s\" for up to %d minutes.\r\nReason: %s\r\n\r\nThe request ends by itself after 15 minutes.\r\n", w.RequestedName, w.Title, w.Minutes, w.Reason)
		case "meet_watch_approved":
			subject = "Riwaq: supervisor access approved"
			body = fmt.Sprintf("%s approved your request to watch the meeting \"%s\". Start within 15 minutes.\r\n", w.DecidedName, w.Title)
		default:
			subject = "Riwaq: supervisor access denied"
			body = fmt.Sprintf("%s denied your request to watch the meeting \"%s\".\r\n", w.DecidedName, w.Title)
			if w.Decision != "" {
				body += "Reason: " + w.Decision + "\r\n"
			}
		}
		body += "\r\n" + link + "\r\n\r\nYou receive this because you have the meeting supervisor role.\r\n"
	}
	// Names and reasons are people's own text: a line break in one must not become a header.
	subject = strings.NewReplacer("\r", " ", "\n", " ").Replace(subject)
	return q.AddDelivery(ctx, db.AddDeliveryParams{Kind: kind, ToUser: &p.ID, ToAddress: p.Email, Lang: p.Lang, Subject: subject, Body: body})
}
