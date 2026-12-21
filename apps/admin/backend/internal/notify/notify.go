// Package notify tells administrators about things Riwaq noticed: in Admin's notification panel, and by email
// through a queue that survives restarts and retries.
package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/mail"
	"riwaq/common/httpx"
)

const key = "notifications"

// Topics are the subjects somebody can be told about, each with the area whose readers are told.
// Only topics that something really raises are here.
var Topics = map[string]authz.Area{"security": "security", "updates": "updates", "backup": "backup"}

type Channels struct {
	InApp bool `json:"inApp"`
	Email bool `json:"email"`
}

type Settings struct {
	Security Channels `json:"security"`
	Updates  Channels `json:"updates"`
	Backup   Channels `json:"backup"`
}

type mailer interface {
	SendMessage(ctx context.Context, m mail.Message) error
}

type Service struct {
	pool *pgxpool.Pool
	q    *db.Queries
	mail mailer
	base string // Admin's public address, for links in messages
	// Events passes what happened on to webhooks, in the same transaction. Nil when nothing listens.
	Events func(ctx context.Context, q *db.Queries, event string, data any) error
}

func New(pool *pgxpool.Pool, mail mailer, publicURL string) *Service {
	return &Service{pool: pool, q: db.New(pool), mail: mail, base: publicURL}
}

func load(ctx context.Context, q *db.Queries) (Settings, error) {
	s := Settings{Security: Channels{true, true}, Updates: Channels{true, true}, Backup: Channels{true, true}}
	row, err := q.GetSetting(ctx, key)
	if err == pgx.ErrNoRows {
		return s, nil
	} else if err != nil {
		return s, err
	}
	return s, json.Unmarshal(row.Value, &s)
}

func settingsFor(a *authz.Actor, action authz.Action) error {
	if r, err := a.Can("settings", action); err != nil {
		return err
	} else if !r.All {
		return httpx.ErrForbidden
	}
	return nil
}

func (s *Service) Settings(ctx context.Context, a *authz.Actor) (Settings, error) {
	if err := settingsFor(a, authz.View); err != nil {
		return Settings{}, err
	}
	return load(ctx, s.q)
}

func (s *Service) SaveSettings(ctx context.Context, a *authz.Actor, in Settings) (Settings, error) {
	if err := settingsFor(a, authz.Change); err != nil {
		return in, err
	}
	return in, pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		old, err := load(ctx, q)
		if err != nil {
			return err
		}
		value, err := json.Marshal(in)
		if err != nil {
			return err
		}
		if err := q.SaveSetting(ctx, db.SaveSettingParams{Key: key, Value: value, UpdatedBy: &a.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "settings.notifications", Type: "settings", ResourceID: key, Before: old, After: in})
	})
}

// SecurityAlerts turns alerts that nobody was told about yet into notifications and queued email. It runs inside
// the transaction that raised the alerts, so an alert and the telling of it are saved together.
func (s *Service) SecurityAlerts(ctx context.Context, q *db.Queries) error {
	set, err := load(ctx, q)
	if err != nil {
		return err
	}
	raised, err := q.NotifyAlerts(ctx, set.Security.InApp)
	if err != nil || len(raised) == 0 {
		return err
	}
	if s.Events != nil { // webhooks hear of it whatever administrators chose for themselves
		for _, n := range raised {
			var d struct {
				AlertID uuid.UUID `json:"alertId"`
				Person  string    `json:"person"`
				Count   int       `json:"count"`
			}
			if err := json.Unmarshal(n.Data, &d); err != nil {
				return err
			}
			event := map[string]string{"account_locked": "account.locked", "failed_signins": "signins.failed"}[n.Kind]
			if err := s.Events(ctx, q, event, map[string]any{"alertId": d.AlertID, "account": d.Person, "failedAttempts": d.Count, "link": s.base + "/security/alerts/" + d.AlertID.String()}); err != nil {
				return err
			}
		}
	}
	if !set.Security.Email {
		return nil
	}
	to, err := q.WhoMaySee(ctx, string(Topics["security"]))
	if err != nil {
		return err
	}
	for _, n := range raised {
		var d struct {
			AlertID uuid.UUID `json:"alertId"`
			Person  string    `json:"person"`
			Count   int       `json:"count"`
		}
		if err := json.Unmarshal(n.Data, &d); err != nil {
			return err
		}
		link := s.base + "/security/alerts/" + d.AlertID.String()
		for _, p := range to {
			subject, body := text(n.Kind, p.Lang, d.Person, d.Count, link)
			id := n.ID
			if err := q.AddDelivery(ctx, db.AddDeliveryParams{NotificationID: &id, Kind: n.Kind, ToUser: &p.ID, ToAddress: p.Email, Lang: p.Lang, Subject: subject, Body: body}); err != nil {
				return err
			}
		}
	}
	return nil
}

// text is the message in the reader's language. The wording is fixed; an editor for it does not exist yet.
func text(kind, lang, person string, count int, link string) (subject, body string) {
	locked := kind == "account_locked"
	if lang == "ar" {
		subject = fmt.Sprintf("رِواق: محاولات دخول فاشلة متكررة لحساب %s", person)
		body = fmt.Sprintf("سجّل رِواق محاولات دخول فاشلة متكررة لحساب %s خلال ساعة. عددها: %d.\r\n", person, count)
		if locked {
			subject = fmt.Sprintf("رِواق: أُقفل حساب %s", person)
			body += "أقفلت خدمة الدخول الحساب مؤقتًا.\r\n"
		}
		return subject, body + "\r\nراجع التنبيه:\r\n" + link + "\r\n\r\nتصلك هذه الرسالة لأنك تستطيع عرض قسم الأمان في لوحة الإدارة.\r\n"
	}
	subject = fmt.Sprintf("Riwaq: %d failed sign-ins for %s", count, person)
	body = fmt.Sprintf("Riwaq recorded %d failed sign-ins for %s within an hour.\r\n", count, person)
	if locked {
		subject = fmt.Sprintf("Riwaq: the account of %s was locked", person)
		body += "The sign-in service locked the account for a while.\r\n"
	}
	return subject, body + "\r\nReview the alert:\r\n" + link + "\r\n\r\nYou receive this because you can view Security in Riwaq Admin.\r\n"
}

// Waits before each further attempt. After the last one the message is marked failed and can be sent again by hand.
var waits = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour}

// Deliver sends the messages that are due and returns how many it tried.
func (s *Service) Deliver(ctx context.Context) (n int, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		due, err := q.DueDeliveries(ctx)
		if err != nil {
			return err
		}
		n = len(due)
		for _, d := range due {
			failure := s.mail.SendMessage(ctx, mail.Message{To: d.ToAddress, Subject: d.Subject, Text: d.Body, HTML: d.Html, Calendar: d.Calendar})
			if failure == nil {
				err = q.DeliverySent(ctx, d.ID)
			} else {
				code, wait := "mail_failed", 0
				var e *httpx.Error
				if errors.As(failure, &e) {
					code = e.Code
				}
				if int(d.Attempts) < len(waits) {
					wait = int(waits[d.Attempts].Seconds())
				}
				slog.WarnContext(ctx, "a notification email was not sent", "delivery", d.ID, "attempt", d.Attempts+1, "code", code, "gave_up", wait == 0)
				err = q.DeliveryFailed(ctx, db.DeliveryFailedParams{ID: d.ID, LastError: code, WaitSeconds: int32(wait)})
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	return n, err
}

// Run delivers every 15 seconds and forgets what is older than 90 days once a day, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	var cleaned time.Time
	for {
		if _, err := s.Deliver(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "notification email", "error", err)
		}
		if time.Since(cleaned) > 24*time.Hour {
			if err := s.q.ForgetOldNotifications(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "old notifications stay for now", "error", err)
			}
			cleaned = time.Now()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

type Notification struct {
	ID        uuid.UUID       `json:"id"`
	Topic     string          `json:"topic"`
	Kind      string          `json:"kind"`
	Data      json.RawMessage `json:"data"`
	CreatedAt time.Time       `json:"createdAt"`
	Unread    bool            `json:"unread"`
}

type Panel struct {
	Items  []Notification `json:"items"` // the latest 20
	Unread int64          `json:"unread"`
	Topics []string       `json:"topics"` // those the reader may see
}

// topics are the ones whose area the reader may view for the whole organization. Nobody is refused: somebody
// without any simply has an empty panel.
func topics(a *authz.Actor) []string {
	out := []string{}
	for topic, area := range Topics {
		if r, err := a.Can(area, authz.View); err == nil && r.All {
			out = append(out, topic)
		}
	}
	return out
}

func (s *Service) Panel(ctx context.Context, a *authz.Actor, topic string) (Panel, error) {
	p := Panel{Items: []Notification{}, Topics: topics(a)}
	if topic != "" {
		if _, ok := Topics[topic]; !ok {
			return p, httpx.Invalid(map[string]string{"topic": "unknown"})
		}
	}
	rows, err := s.q.ListNotifications(ctx, db.ListNotificationsParams{UserID: a.ID, Topics: p.Topics, Topic: topic})
	if err != nil {
		return p, err
	}
	for _, r := range rows {
		p.Items = append(p.Items, Notification{r.ID, r.Topic, r.Kind, r.Data, r.CreatedAt, r.Unread})
	}
	p.Unread, err = s.q.CountUnread(ctx, db.CountUnreadParams{UserID: a.ID, Topics: p.Topics})
	return p, err
}

func (s *Service) MarkRead(ctx context.Context, a *authz.Actor) error {
	return s.q.MarkRead(ctx, a.ID)
}

type DeliveryFilter struct {
	Search, State        string
	Days, Page, PageSize int
}

func (s *Service) Deliveries(ctx context.Context, a *authz.Actor, f DeliveryFilter) ([]db.ListDeliveriesRow, int64, error) {
	if err := settingsFor(a, authz.View); err != nil {
		return nil, 0, err
	}
	if f.State != "" && f.State != "waiting" && f.State != "sent" && f.State != "failed" {
		return nil, 0, httpx.Invalid(map[string]string{"status": "unknown"})
	}
	rows, err := s.q.ListDeliveries(ctx, db.ListDeliveriesParams{Since: time.Now().AddDate(0, 0, -f.Days), State: f.State, Search: f.Search, PageSize: int32(f.PageSize), Skip: int32((f.Page - 1) * f.PageSize)})
	total := int64(0)
	if len(rows) > 0 {
		total = rows[0].Total
	}
	return rows, total, err
}

// Resend queues a failed message again, with its attempts starting over.
func (s *Service) Resend(ctx context.Context, a *authz.Actor, id uuid.UUID) error {
	if err := settingsFor(a, authz.Change); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		n, err := q.ResendDelivery(ctx, id)
		if err != nil {
			return err
		}
		if n == 0 {
			return httpx.E(http.StatusConflict, "not_failed", "Only a message that failed can be sent again.")
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "notification.resend", Type: "delivery", ResourceID: id.String()})
	})
}
