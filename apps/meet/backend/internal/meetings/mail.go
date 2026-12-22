package meetings

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"riwaq/meet/internal/db"
)

// Invitations, changes and cancellations are written here in each person's language and queued; Admin sends them
// with the organization's mail settings (see DeliverMail).

type words struct {
	invited, changed, cancelled, cancelledOne, join, accept, decline, link, code, agenda, footer, footerCancel string
	days                                                                                                       [7]string
	months                                                                                                     [12]string
	every                                                                                                      func(r *Repeat, first time.Time, w words) string
}

var en = words{
	invited: "%s invited you to a meeting", changed: "%s changed a meeting", cancelled: "%s cancelled a meeting",
	cancelledOne: "%s cancelled one meeting of a series",
	join:         "Join the meeting", accept: "Accept", decline: "Decline", link: "Link", code: "Code", agenda: "Agenda",
	footer:       "A calendar file is attached. This meeting may have a waiting room. Sent by Riwaq for %s.",
	footerCancel: "A calendar file is attached to remove it from your calendar. Sent by Riwaq for %s.",
	days:         [7]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"},
	months:       [12]string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"},
	every:        everyEn,
}

var ar = words{
	invited: "دعاك %s إلى اجتماع", changed: "غيّر %s اجتماعًا", cancelled: "ألغى %s اجتماعًا", cancelledOne: "ألغى %s اجتماعًا واحدًا من سلسلة",
	join: "الانضمام إلى الاجتماع", accept: "القبول", decline: "الرفض", link: "الرابط", code: "الرمز", agenda: "جدول الأعمال",
	footer:       "مرفق ملف تقويم. قد تكون للاجتماع غرفة انتظار. أرسلته رِواق لصالح %s.",
	footerCancel: "مرفق ملف تقويم لإزالته من تقويمك. أرسلته رِواق لصالح %s.",
	days:         [7]string{"الأحد", "الاثنين", "الثلاثاء", "الأربعاء", "الخميس", "الجمعة", "السبت"},
	months:       [12]string{"يناير", "فبراير", "مارس", "أبريل", "مايو", "يونيو", "يوليو", "أغسطس", "سبتمبر", "أكتوبر", "نوفمبر", "ديسمبر"},
	every:        everyAr,
}

// when is "Monday 21 December, 14:00–14:45 (Asia/Muscat, GMT+4)", in Western digits in both languages.
func when(w words, start time.Time, minutes int) string {
	end := start.Add(time.Duration(minutes) * time.Minute)
	_, off := start.Zone()
	sign := "+"
	if off < 0 {
		sign, off = "-", -off
	}
	gmt := fmt.Sprintf("GMT%s%d", sign, off/3600)
	if off%3600 != 0 {
		gmt += fmt.Sprintf(":%02d", off%3600/60)
	}
	return fmt.Sprintf("%s %d %s %d, %s–%s (%s, %s)", w.days[start.Weekday()], start.Day(), w.months[start.Month()-1], start.Year(),
		start.Format("15:04"), end.Format("15:04"), start.Location().String(), gmt)
}

func day(w words, d string) string {
	t, err := time.Parse(time.DateOnly, d)
	if err != nil {
		return d
	}
	return fmt.Sprintf("%d %s %d", t.Day(), w.months[t.Month()-1], t.Year())
}

func dayList(w words, r *Repeat, first time.Time, and string) string {
	ds := r.Days
	if len(ds) == 0 {
		ds = []int{int(first.Weekday())}
	}
	names := make([]string, len(ds))
	for i, d := range ds {
		names[i] = w.days[d]
	}
	if len(names) == 1 {
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + and + names[len(names)-1]
}

func everyEn(r *Repeat, first time.Time, w words) string {
	var s string
	n := r.every()
	switch r.Freq {
	case "daily":
		s = "Every day"
		if n > 1 {
			s = fmt.Sprintf("Every %d days", n)
		}
	case "weekly":
		s = "Every " + dayList(w, r, first, " and ")
		if n > 1 {
			s = fmt.Sprintf("Every %d weeks on %s", n, dayList(w, r, first, " and "))
		}
	case "monthly":
		s = fmt.Sprintf("Every month on day %d", first.Day())
		if n > 1 {
			s = fmt.Sprintf("Every %d months on day %d", n, first.Day())
		}
	}
	switch {
	case r.Until != "":
		s += " until " + day(w, r.Until)
	case r.Count > 0:
		s += fmt.Sprintf(", %d times", r.Count)
	}
	return s
}

func everyAr(r *Repeat, first time.Time, w words) string {
	var s string
	n := r.every()
	switch r.Freq {
	case "daily":
		s = "كل يوم"
		if n > 1 {
			s = fmt.Sprintf("كل %d أيام", n)
		}
	case "weekly":
		s = "كل " + dayList(w, r, first, " و")
		if n > 1 {
			s = fmt.Sprintf("كل %d أسابيع يوم %s", n, dayList(w, r, first, " و"))
		}
	case "monthly":
		s = fmt.Sprintf("كل شهر في اليوم %d", first.Day())
		if n > 1 {
			s = fmt.Sprintf("كل %d أشهر في اليوم %d", n, first.Day())
		}
	}
	switch {
	case r.Until != "":
		s += " حتى " + day(w, r.Until)
	case r.Count > 0:
		s += fmt.Sprintf("، %d مرة", r.Count)
	}
	return s
}

var page = template.Must(template.New("mail").Parse(`<!doctype html>
<html lang="{{.Lang}}" dir="{{.Dir}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"></head>
<body style="margin:0;padding:24px;background:#f0f0f0;font-family:'Readex Pro',Arial,sans-serif;color:#1f1f23">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0"><tr><td align="center">
<table role="presentation" width="620" cellpadding="0" cellspacing="0" style="max-width:620px;background:#fff;border-radius:16px">
<tr><td style="padding:36px">
<p style="margin:0 0 20px;font-size:16px;font-weight:500">{{.Brand}}</p>
<h1 style="margin:0 0 24px;font-size:28px;font-weight:400;line-height:1.3">{{.Heading}}</h1>
<p style="margin:0 0 4px;font-size:16px;font-weight:600">{{.Title}}</p>
<p style="margin:0 0 4px;font-size:14px"><bdi>{{.When}}</bdi></p>
{{if .Every}}<p style="margin:0 0 4px;font-size:13px;color:#6b6b74">{{.Every}}</p>{{end}}
{{if .Link}}<p style="margin:20px 0 20px">
<a href="{{.Link}}" style="display:inline-block;background:#1f1f23;color:#fff;text-decoration:none;border-radius:999px;padding:10px 18px;font-size:14px">{{.Join}}</a>
{{if .Accept}}<a href="{{.Accept}}" style="display:inline-block;border:1px solid #d6d6db;color:#1f1f23;text-decoration:none;border-radius:999px;padding:9px 17px;font-size:14px;margin-inline-start:8px">{{.AcceptLabel}}</a>
<a href="{{.Decline}}" style="display:inline-block;color:#1f1f23;text-decoration:none;padding:10px 12px;font-size:14px">{{.DeclineLabel}}</a>{{end}}
</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="border-top:1px solid #e6e6ea;border-bottom:1px solid #e6e6ea;font-size:14px">
<tr><td style="padding:14px 0;color:#6b6b74;width:150px">{{.LinkLabel}}</td><td style="padding:14px 0;font-weight:500"><bdi>{{.Link}}</bdi></td></tr>
<tr><td style="padding:14px 0;color:#6b6b74">{{.CodeLabel}}</td><td style="padding:14px 0;font-weight:500"><bdi>{{.Code}}</bdi></td></tr>
{{if .Agenda}}<tr><td style="padding:14px 0;color:#6b6b74;vertical-align:top">{{.AgendaLabel}}</td><td style="padding:14px 0;font-weight:500;white-space:pre-line">{{.Agenda}}</td></tr>{{end}}
</table>{{end}}
<p style="margin:20px 0 0;font-size:12px;color:#6b6b74">{{.Footer}}</p>
</td></tr></table></td></tr></table></body></html>`))

type letter struct {
	Lang, Dir, Brand, Heading, Title, When, Every, Join, Link, Accept, Decline, AcceptLabel, DeclineLabel string
	LinkLabel, CodeLabel, Code, AgendaLabel, Agenda, Footer                                               string
}

// queueInvitations writes one message to each person on the list (not to the organizer) about the meeting:
// kind invitation, update or cancellation; occurrence names one occurrence of a series.
func (s *Service) queueInvitations(ctx context.Context, q *db.Queries, m db.Meeting, invitees []db.Invitee, kind string, occurrence *time.Time) error {
	org := s.Directory.Organization()
	organizer, _ := s.Directory.Person(m.OrganizerID.String())
	loc, err := time.LoadLocation(m.TimeZone)
	if err != nil {
		loc = time.UTC
	}
	start, minutes := m.StartsAt.In(loc), int(*m.Minutes)
	if occurrence != nil {
		start = occurrence.In(loc)
		if kind == "update" { // the occurrence as it is now
			if cs, err := q.ChangesOf(ctx, []uuid.UUID{m.ID}); err == nil {
				for _, c := range cs {
					if c.OriginalStart.Equal(*occurrence) && c.StartsAt != nil {
						start = c.StartsAt.In(loc)
						if c.Minutes != nil {
							minutes = int(*c.Minutes)
						}
					}
				}
			}
		}
	}
	cal := calendar(m, organizer.Email, organizer.Name(), invitees, kind, occurrence, start, minutes, s.Link(m.Code))
	for _, inv := range invitees {
		to, lang := "", org.DefaultLang
		if inv.UserID != nil {
			p, ok := s.Directory.Person(inv.UserID.String())
			if !ok || p.Status != "active" && p.Status != "invited" {
				continue
			}
			to = p.Email
			if p.Lang != "" {
				lang = p.Lang
			}
		} else if inv.Email != nil {
			to = *inv.Email
		}
		if lang != "ar" {
			lang = "en"
		}
		if to == "" {
			continue
		}
		w, dir, orgName := en, "ltr", org.NameEn
		if lang == "ar" {
			w, dir = ar, "rtl"
			if org.NameAr != "" {
				orgName = org.NameAr
			}
		}
		if orgName == "" {
			orgName = org.NameEn
		}
		head := w.invited
		switch {
		case kind == "update":
			head = w.changed
		case kind == "cancellation" && occurrence != nil:
			head = w.cancelledOne
		case kind == "cancellation":
			head = w.cancelled
		}
		l := letter{Lang: lang, Dir: dir, Brand: map[string]string{"en": "Riwaq Meet", "ar": "اجتماعات رِواق"}[lang],
			Heading: fmt.Sprintf(head, organizer.Name()), Title: m.Title, When: when(w, start, minutes),
			LinkLabel: w.link, CodeLabel: w.code, Code: strings.ReplaceAll(m.Code, "-", " "), AgendaLabel: w.agenda, Agenda: m.Description,
			Footer: fmt.Sprintf(w.footer, orgName)}
		if r := repeatOf(m.Repeat); r != nil && occurrence == nil {
			l.Every = w.every(r, m.StartsAt.In(loc), w)
		}
		if kind == "cancellation" {
			l.Footer = fmt.Sprintf(w.footerCancel, orgName)
		} else {
			l.Join, l.Link = w.join, s.Link(m.Code)
			if inv.UserID != nil { // answering needs signing in; a guest's calendar answers for them
				l.Accept, l.Decline = l.Link+"?respond=yes", l.Link+"?respond=no"
				l.AcceptLabel, l.DeclineLabel = w.accept, w.decline
			}
		}
		var html bytes.Buffer
		if err := page.Execute(&html, l); err != nil {
			return err
		}
		text := l.Heading + "\n\n" + l.Title + "\n" + l.When + "\n"
		if l.Every != "" {
			text += l.Every + "\n"
		}
		if l.Link != "" {
			text += "\n" + w.link + ": " + l.Link + "\n" + w.code + ": " + l.Code + "\n"
			if l.Agenda != "" {
				text += "\n" + w.agenda + ":\n" + l.Agenda + "\n"
			}
		}
		text += "\n" + l.Footer + "\n"
		ref := fmt.Sprintf("%s:%s:%d:%s", m.ID, kind, m.Version, inv.ID)
		if occurrence != nil {
			ref += ":" + occurrence.UTC().Format(time.RFC3339)
		}
		if err := q.QueueMail(ctx, db.QueueMailParams{Ref: ref, Kind: kind, MeetingID: &m.ID, ToUser: inv.UserID, ToAddress: to, Lang: lang,
			Subject: l.Heading + ": " + m.Title, Body: text, Html: html.String(), Calendar: cal}); err != nil {
			return err
		}
	}
	return nil
}

// MailSender hands queued email to Admin's private listener, with the secret Meet reads the directory with.
type MailSender struct {
	URL    string
	Secret string
	Client *http.Client
}

type outgoing struct {
	ID       uuid.UUID `json:"id"`
	Kind     string    `json:"kind"`
	ToUser   *string   `json:"toUser,omitempty"`
	To       string    `json:"to"`
	Lang     string    `json:"lang"`
	Subject  string    `json:"subject"`
	Text     string    `json:"text"`
	HTML     string    `json:"html,omitempty"`
	Calendar string    `json:"calendar,omitempty"`
}

func (m *MailSender) send(ctx context.Context, msg outgoing) (int, error) {
	b, err := json.Marshal(msg)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(m.URL, "/")+"/internal/v1/mail", bytes.NewReader(b))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+m.Secret)
	req.Header.Set("Content-Type", "application/json")
	res, err := m.Client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	return res.StatusCode, nil
}

// SendMail hands what is due to Admin. A message Admin refuses as invalid is dropped (and logged without its
// content); one that could not be handed over waits longer each time, for up to a day.
func (s *Service) SendMail(ctx context.Context, m *MailSender) (int, error) {
	sent := 0
	err := s.tx(ctx, func(q *db.Queries) error {
		due, err := q.DueMail(ctx)
		if err != nil {
			return err
		}
		for _, d := range due {
			msg := outgoing{ID: d.ID, Kind: "meet." + d.Kind, To: d.ToAddress, Lang: d.Lang, Subject: d.Subject, Text: d.Body, HTML: d.Html, Calendar: d.Calendar}
			if d.ToUser != nil {
				msg.ToUser = ptr(d.ToUser.String())
			}
			status, err := m.send(ctx, msg)
			switch {
			case err == nil && status == http.StatusOK:
				sent++
				err = q.MailSent(ctx, d.ID)
			case err == nil && status >= 400 && status < 500 && status != http.StatusTooManyRequests:
				slog.WarnContext(ctx, "Admin refused an email", "mail", d.ID, "kind", d.Kind, "status", status)
				err = q.MailSent(ctx, d.ID)
			case d.Attempts >= 12:
				slog.WarnContext(ctx, "an email could not be handed to Admin", "mail", d.ID, "kind", d.Kind, "attempts", d.Attempts+1)
				err = q.MailSent(ctx, d.ID)
			default:
				wait := min(30*(1<<d.Attempts), 86400)
				err = q.MailLater(ctx, db.MailLaterParams{ID: d.ID, WaitSeconds: float64(wait)})
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	return sent, err
}

// AuditSender delivers the audit outbox to Admin, as Drive's does.
type AuditSender struct {
	URL    string
	Secret string
	Client *http.Client
}

type auditEvent struct {
	ID           uuid.UUID       `json:"id"`
	At           time.Time       `json:"at"`
	ActorID      *uuid.UUID      `json:"actorId"`
	Action       string          `json:"action"`
	ResourceType string          `json:"resourceType"`
	ResourceID   string          `json:"resourceId"`
	ResourceName string          `json:"resourceName"`
	Context      json.RawMessage `json:"context"`
}

// SendAudit delivers what is waiting, oldest first.
func (s *Service) SendAudit(ctx context.Context, a *AuditSender) (int, error) {
	q := s.q()
	sent := 0
	for {
		rows, err := q.PendingAudit(ctx)
		if err != nil || len(rows) == 0 {
			return sent, err
		}
		events := make([]auditEvent, len(rows))
		ids := make([]uuid.UUID, len(rows))
		for i, r := range rows {
			e := auditEvent{ID: r.ID, At: r.At, ActorID: r.ActorID, Action: r.Action, ResourceType: "meet", ResourceName: r.Name, Context: r.Data}
			if r.MeetingID != nil {
				e.ResourceType, e.ResourceID = "meeting", r.MeetingID.String()
			}
			events[i], ids[i] = e, r.ID
		}
		b, err := json.Marshal(map[string]any{"events": events})
		if err != nil {
			return sent, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(a.URL, "/")+"/internal/v1/audit", bytes.NewReader(b))
		if err != nil {
			return sent, err
		}
		req.Header.Set("Authorization", "Bearer "+a.Secret)
		req.Header.Set("Content-Type", "application/json")
		res, err := a.Client.Do(req)
		if err != nil {
			return sent, err
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return sent, fmt.Errorf("admin answered %d", res.StatusCode)
		}
		if err := q.AuditSent(ctx, ids); err != nil {
			return sent, err
		}
		sent += len(rows)
	}
}

// Deliver sends the audit and mail outboxes every few seconds until ctx ends. While Admin is away they wait.
func (s *Service) Deliver(ctx context.Context, a *AuditSender, m *MailSender) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		if _, err := s.SendAudit(ctx, a); err != nil && ctx.Err() == nil {
			slog.DebugContext(ctx, "audit events wait for Admin", "error", err)
		}
		if _, err := s.SendMail(ctx, m); err != nil && ctx.Err() == nil {
			slog.DebugContext(ctx, "email waits for Admin", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// tellOwner writes to the organizer whose recording an administrator deleted, with the reason they gave.
func (s *Service) tellOwner(ctx context.Context, r db.Recording, reason string) error {
	p, ok := s.Directory.Person(r.OwnerID.String())
	if !ok || p.Email == "" || p.Status != "active" {
		return nil
	}
	org := s.Directory.Organization()
	l := letter{Lang: "en", Dir: "ltr", Brand: "Riwaq Meet", Heading: "An administrator deleted a recording of your meeting", Title: r.Title,
		AgendaLabel: "Reason", Agenda: reason, Footer: fmt.Sprintf("If it was in Drive, it is in your trash there until the trash is emptied. Sent by Riwaq for %s.", org.NameEn)}
	w := en
	if cmp.Or(p.Lang, org.DefaultLang) == "ar" {
		w = ar
		l = letter{Lang: "ar", Dir: "rtl", Brand: "اجتماعات رِواق", Heading: "حذف مسؤول تسجيلًا لاجتماعك", Title: r.Title,
			AgendaLabel: "السبب", Agenda: reason, Footer: fmt.Sprintf("إن كان في درايف فهو في سلة المحذوفات لديك حتى تُفرَّغ. أرسلته رِواق لصالح %s.", cmp.Or(org.NameAr, org.NameEn))}
	}
	l.When = when(w, r.StartedAt.In(s.zone()), max(1, int(recordedFor(r).Minutes())))
	var html bytes.Buffer
	if err := page.Execute(&html, l); err != nil {
		return err
	}
	text := l.Heading + "\n\n" + l.Title + "\n" + l.When + "\n\n" + l.AgendaLabel + ": " + reason + "\n\n" + l.Footer + "\n"
	return s.q().QueueMail(ctx, db.QueueMailParams{Ref: "recording:" + r.ID.String(), Kind: "recording_deleted", MeetingID: &r.MeetingID, ToUser: &r.OwnerID,
		ToAddress: p.Email, Lang: l.Lang, Subject: l.Heading + ": " + r.Title, Body: text, Html: html.String()})
}

// recordedFor is how long a recording is, as far as it is known.
func recordedFor(r db.Recording) time.Duration {
	if r.DurationMs != nil {
		return time.Duration(*r.DurationMs) * time.Millisecond
	}
	if r.EndedAt != nil {
		return r.EndedAt.Sub(r.StartedAt)
	}
	return 0
}
