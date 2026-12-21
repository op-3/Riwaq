package feed

import (
	"context"
	"errors"
	"net/http"
	netmail "net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"riwaq/admin/internal/db"
	"riwaq/admin/internal/mail"
	"riwaq/common/httpx"
)

// AppMail is a message a product hands to Admin to send with the organization's mail server (Meet's invitations).
type AppMail struct {
	ID       uuid.UUID  `json:"id"` // the product's own: a message handed over twice is sent once
	Kind     string     `json:"kind"`
	ToUser   *uuid.UUID `json:"toUser"`
	To       string     `json:"to"`
	Lang     string     `json:"lang"`
	Subject  string     `json:"subject"`
	Text     string     `json:"text"`
	HTML     string     `json:"html"`
	Calendar string     `json:"calendar"`
}

// AppMailPerHour is how many messages one product may hand over in an hour. A product that is compromised can't
// use the organization's mail server for more than that.
const AppMailPerHour = 2000

var errMailLimit = httpx.E(http.StatusTooManyRequests, "mail_limit", "Too many messages this hour.")

// QueueMail checks a product's message and queues it with Admin's own, to be sent, retried and listed in the
// delivery log like them. A product sends only its own kinds of message ("meet." for Meet).
func (s *Service) QueueMail(ctx context.Context, app string, m AppMail) error {
	bad := map[string]string{}
	if m.ID == uuid.Nil {
		bad["id"] = "required"
	}
	if !strings.HasPrefix(m.Kind, app+".") || len(m.Kind) > 100 {
		bad["kind"] = "invalid"
	}
	if a, err := netmail.ParseAddress(m.To); err != nil || a.Name != "" || a.Address != m.To || len(m.To) > 254 {
		bad["to"] = "invalid"
	}
	if m.Lang != "en" && m.Lang != "ar" {
		bad["lang"] = "invalid"
	}
	if m.Subject == "" || utf8.RuneCountInString(m.Subject) > 300 || strings.ContainsAny(m.Subject, "\r\n") {
		bad["subject"] = "invalid"
	}
	if m.Text == "" || len(m.Text) > 64<<10 || len(m.HTML) > 256<<10 || len(m.Calendar) > 128<<10 {
		bad["body"] = "too_long"
	}
	if !utf8.ValidString(m.Subject + m.Text + m.HTML + m.Calendar) {
		bad["body"] = "invalid"
	}
	if m.Calendar != "" {
		if method := mail.CalendarMethod(m.Calendar); !strings.HasPrefix(m.Calendar, "BEGIN:VCALENDAR\r\n") || method != "REQUEST" && method != "CANCEL" {
			bad["calendar"] = "invalid"
		}
	}
	if len(bad) > 0 {
		return httpx.Invalid(bad)
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		n, err := q.AppDeliveriesSince(ctx, db.AppDeliveriesSinceParams{App: app, Since: time.Now().Add(-time.Hour)})
		if err != nil {
			return err
		}
		if n >= AppMailPerHour {
			return errMailLimit
		}
		// The person is linked when Admin knows them (their deliveries are listed with them); a guest is not.
		var to *uuid.UUID
		if m.ToUser != nil {
			if _, err := q.GetUser(ctx, *m.ToUser); err == nil {
				to = m.ToUser
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		_, err = q.AddAppDelivery(ctx, db.AddAppDeliveryParams{Kind: m.Kind, ToUser: to, ToAddress: m.To, Lang: m.Lang, Subject: m.Subject,
			Body: m.Text, App: app, Ref: &m.ID, Html: m.HTML, Calendar: m.Calendar})
		return err
	})
}
