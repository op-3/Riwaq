package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"riwaq/admin/internal/agent"
	"riwaq/admin/internal/db"
)

// System is something about the installation itself: a newer release, or an update, backup or restore that ended
// badly. Version is the release concerned; Code the failure's code.
type System struct {
	Topic, Kind, Ref string
	Version, Code    string
	Scope            string
}

// Raise records it once (by kind and ref), and queues email to those who may view the topic's area, as the
// administrators chose for the topic. A second Raise of the same thing does nothing.
func (s *Service) Raise(ctx context.Context, n System) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		set, err := load(ctx, q)
		if err != nil {
			return err
		}
		ch := set.channels(n.Topic)
		data, err := json.Marshal(map[string]string{"version": n.Version, "code": n.Code, "scope": n.Scope, "ref": n.Ref})
		if err != nil {
			return err
		}
		row, err := q.RaiseNotification(ctx, db.RaiseNotificationParams{Topic: n.Topic, Kind: n.Kind, Ref: n.Ref, Data: data, Shown: ch.InApp})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // told before
		} else if err != nil {
			return err
		}
		if !ch.Email {
			return nil
		}
		to, err := q.WhoMaySee(ctx, string(Topics[n.Topic]))
		if err != nil {
			return err
		}
		for _, p := range to {
			subject, body := systemText(n, p.Lang, s.base)
			id := row.ID
			if err := q.AddDelivery(ctx, db.AddDeliveryParams{NotificationID: &id, Kind: n.Kind, ToUser: &p.ID, ToAddress: p.Email, Lang: p.Lang, Subject: subject, Body: body}); err != nil {
				return err
			}
		}
		return nil
	})
}

func (set Settings) channels(topic string) Channels {
	switch topic {
	case "updates":
		return set.Updates
	case "backup":
		return set.Backup
	}
	return set.Security
}

// systemText is the message in the reader's language, with a link to the page where it is dealt with.
func systemText(n System, lang, base string) (subject, body string) {
	page := base + "/updates"
	if n.Topic == "backup" {
		page = base + "/backup"
	}
	if lang == "ar" {
		switch n.Kind {
		case "update_available":
			subject, body = "رِواق: الإصدار "+n.Version+" متاح", "صدر إصدار أحدث من رِواق وتحقق الخادم من توقيعه: "+n.Version+".\r\n"
		case "update_failed":
			subject, body = "رِواق: لم يكتمل التحديث إلى "+n.Version, "لم يكتمل التحديث إلى "+n.Version+" (الرمز: "+n.Code+").\r\n"
		case "update_rolled_back":
			subject, body = "رِواق: أُعيد التثبيت إلى ما كان عليه بعد فشل التحديث", "فشل التحديث إلى "+n.Version+"، فأعاد الوكيل التثبيت إلى الإصدار السابق.\r\n"
		case "backup_failed":
			subject, body = "رِواق: فشلت نسخة احتياطية", "لم تكتمل نسخة احتياطية (الرمز: "+n.Code+").\r\n"
		case "restore_failed":
			subject, body = "رِواق: فشلت الاستعادة", "لم تكتمل استعادة من نسخة احتياطية (الرمز: "+n.Code+").\r\n"
		}
		return subject, body + "\r\nالتفاصيل:\r\n" + page + "\r\n\r\nتصلك هذه الرسالة لأنك تستطيع عرض هذا القسم في لوحة الإدارة.\r\n"
	}
	switch n.Kind {
	case "update_available":
		subject, body = "Riwaq "+n.Version+" is available", "A newer release of Riwaq was published and its signature checked by your server: "+n.Version+".\r\n"
	case "update_failed":
		subject, body = "Riwaq: the update to "+n.Version+" did not finish", fmt.Sprintf("The update to %s did not finish (code: %s).\r\n", n.Version, n.Code)
	case "update_rolled_back":
		subject, body = "Riwaq: an update failed and was undone", "The update to "+n.Version+" failed, and the Agent put the installation back as it was.\r\n"
	case "backup_failed":
		subject, body = "Riwaq: a backup failed", "A backup did not finish (code: "+n.Code+").\r\n"
	case "restore_failed":
		subject, body = "Riwaq: a restore failed", "A restore from a backup did not finish (code: "+n.Code+").\r\n"
	}
	return subject, body + "\r\nDetails:\r\n" + page + "\r\n\r\nYou receive this because you can view this section of Riwaq Admin.\r\n"
}

// Watched is what the watcher reads: the Agent's latest operations of a family, and the newest verified release
// that is newer than the installed one ("" when there is none).
type Watched struct {
	Operations func(ctx context.Context, family string) ([]agent.Operation, error)
	Newer      func(ctx context.Context) (string, error)
}

// Ended badly is told only when it ended within this long, so that turning this on does not tell old news.
const recent = 24 * time.Hour

// Watch raises what ended badly on the Agent and a newer release, once a minute until ctx ends. An Agent that is
// absent or does not answer is not news here: Monitoring shows it.
func (s *Service) Watch(ctx context.Context, w Watched) {
	for {
		s.watchOnce(ctx, w, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

func (s *Service) watchOnce(ctx context.Context, w Watched, now time.Time) {
	var found []System
	if v, err := w.Newer(ctx); err == nil && v != "" {
		found = append(found, System{Topic: "updates", Kind: "update_available", Ref: v, Version: v})
	}
	for _, family := range []string{"update", "backup"} {
		ops, err := w.Operations(ctx, family)
		if err != nil {
			continue
		}
		for _, op := range ops {
			if op.State != "failed" || op.EndedAt == nil || now.Sub(*op.EndedAt) > recent {
				continue
			}
			code := ""
			if op.Failure != nil {
				code = op.Failure.Code
			}
			switch op.Kind {
			case "update.apply":
				kind := "update_failed"
				if code == "rolled_back" {
					kind = "update_rolled_back"
				}
				found = append(found, System{Topic: "updates", Kind: kind, Ref: op.ID, Version: op.Params["version"], Code: code})
			case "backup.create":
				found = append(found, System{Topic: "backup", Kind: "backup_failed", Ref: op.ID, Code: code, Scope: op.Params["scope"]})
			case "backup.restore":
				found = append(found, System{Topic: "backup", Kind: "restore_failed", Ref: op.ID, Code: code, Scope: op.Params["scope"]})
			}
		}
	}
	for _, n := range found {
		if err := s.Raise(ctx, n); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "a notification was not recorded", "kind", n.Kind, "error", err)
		}
	}
}
