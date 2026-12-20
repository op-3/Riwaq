package mail

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
)

// The emails that the sign-in service sends are worded by its email theme. An administrator's wording is kept
// here and handed to the sign-in service as overrides of the theme's texts, which it supports per language.
const templatesKey = "mail.templates"

// Placeholder is the one thing that can be inserted, in the heading and the message.
const Placeholder = "{organization}"

type Wording struct {
	Subject string `json:"subject"`
	Title   string `json:"title"`
	Text    string `json:"text"`
	Button  string `json:"button"`
}

type ShownWording struct {
	Wording
	Custom bool `json:"custom"`
}

type Template struct {
	ID    string                  `json:"id"`
	Langs map[string]ShownWording `json:"langs"`
}

var (
	TemplateIDs = []string{"invitation", "password_reset"}
	langs       = []string{"en", "ar"}
	// themeKeys are the texts in infrastructure/keycloak/theme/riwaq/email: subject, heading, message, button.
	themeKeys = map[string][4]string{
		"invitation":     {"executeActionsSubject", "inviteTitle", "inviteText", "inviteButton"},
		"password_reset": {"passwordResetSubject", "resetTitle", "resetText", "resetButton"},
	}
	// standard is the theme's own wording, shown until someone changes it. A test keeps it equal to the theme.
	standard = map[string]map[string]Wording{
		"invitation": {
			"en": {"Your Riwaq account is waiting", "Set up your account", "An administrator created a Riwaq account for you. Open the link to finish setting it up.", "Set up account"},
			"ar": {"حسابك في رِواق بانتظارك", "جهّز حسابك", "أنشأ لك أحد المشرفين حسابًا في رِواق. افتح الرابط لإكمال إعداده.", "إعداد الحساب"},
		},
		"password_reset": {
			"en": {"Choose a new Riwaq password", "Choose a new password", "Someone asked for a new password for your Riwaq account. If it was you, open the link.", "Choose password"},
			"ar": {"اختر كلمة مرور جديدة لرِواق", "اختر كلمة مرور جديدة", "طُلبت كلمة مرور جديدة لحسابك في رِواق. إن كان الطلب منك فافتح الرابط.", "اختيار كلمة المرور"},
		},
	}
)

// changed is what was saved: template, then language.
type changed map[string]map[string]Wording

func loadChanged(ctx context.Context, q *db.Queries) (changed, error) {
	out := changed{}
	row, err := q.GetSetting(ctx, templatesKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	} else if err != nil {
		return nil, err
	}
	return out, json.Unmarshal(row.Value, &out)
}

func settingsAll(a *authz.Actor, action authz.Action) error {
	if r, err := a.Can("settings", action); err != nil {
		return err
	} else if !r.All {
		return httpx.ErrForbidden
	}
	return nil
}

func (s *Service) Templates(ctx context.Context, a *authz.Actor) ([]Template, error) {
	if err := settingsAll(a, authz.View); err != nil {
		return nil, err
	}
	saved, err := loadChanged(ctx, s.q)
	if err != nil {
		return nil, err
	}
	out := make([]Template, 0, len(TemplateIDs))
	for _, id := range TemplateIDs {
		t := Template{ID: id, Langs: map[string]ShownWording{}}
		for _, lang := range langs {
			if w, is := saved[id][lang]; is {
				t.Langs[lang] = ShownWording{w, true}
			} else {
				t.Langs[lang] = ShownWording{standard[id][lang], false}
			}
		}
		out = append(out, t)
	}
	return out, nil
}

// oneLine keeps a subject, heading or button on one line and free of control characters.
func oneLine(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' }), " ")
}

func clean(w Wording) (Wording, error) {
	w = Wording{strings.TrimSpace(oneLine(w.Subject)), strings.TrimSpace(oneLine(w.Title)), strings.TrimSpace(w.Text), strings.TrimSpace(oneLine(w.Button))}
	w.Text = strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ReplaceAll(w.Text, "\r\n", "\n"))
	bad := map[string]string{}
	for name, f := range map[string]struct {
		value string
		most  int
	}{"subject": {w.Subject, 150}, "title": {w.Title, 100}, "text": {w.Text, 1000}, "button": {w.Button, 40}} {
		if f.value == "" {
			bad[name] = "required"
		} else if utf8.RuneCountInString(f.value) > f.most {
			bad[name] = "too_long"
		}
	}
	if len(bad) > 0 {
		return w, httpx.Invalid(bad)
	}
	return w, nil
}

func known(id, lang string) bool {
	return slices.Contains(TemplateIDs, id) && slices.Contains(langs, lang)
}

// SaveTemplate keeps the wording. Saving the standard wording is the same as restoring it.
func (s *Service) SaveTemplate(ctx context.Context, a *authz.Actor, id, lang string, w Wording) error {
	if err := settingsAll(a, authz.Change); err != nil {
		return err
	}
	if !known(id, lang) {
		return httpx.ErrNotFound
	}
	w, err := clean(w)
	if err != nil {
		return err
	}
	return s.setTemplate(ctx, a, id, lang, &w)
}

func (s *Service) RestoreTemplate(ctx context.Context, a *authz.Actor, id, lang string) error {
	if err := settingsAll(a, authz.Change); err != nil {
		return err
	}
	if !known(id, lang) {
		return httpx.ErrNotFound
	}
	return s.setTemplate(ctx, a, id, lang, nil)
}

func (s *Service) setTemplate(ctx context.Context, a *authz.Actor, id, lang string, w *Wording) error {
	if w != nil && *w == standard[id][lang] {
		w = nil
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if err := q.LockSetting(ctx, templatesKey); err != nil {
			return err
		}
		saved, err := loadChanged(ctx, q)
		if err != nil {
			return err
		}
		before, was := saved[id][lang]
		if (w == nil && !was) || (w != nil && was && before == *w) {
			return nil
		}
		action, after := "mail.template_restore", any(nil)
		if w == nil {
			delete(saved[id], lang)
		} else {
			if saved[id] == nil {
				saved[id] = map[string]Wording{}
			}
			saved[id][lang], action, after = *w, "mail.template", *w
		}
		value, _ := json.Marshal(saved)
		if err := q.SaveSetting(ctx, db.SaveSettingParams{Key: templatesKey, Value: value, UpdatedBy: &a.ID}); err != nil {
			return err
		}
		var old any
		if was {
			old = before
		}
		return audit.Write(ctx, q, a, audit.Event{Action: action, Type: "mail_template", ResourceID: id + "." + lang, Before: old, After: after})
	})
	if err == nil {
		s.nudgeTemplates()
	}
	return err
}

// The sign-in service formats its texts with Java's MessageFormat, where quotes and braces are special.
var messageFormat = strings.NewReplacer("'", "''", "{", "'{'", "}", "'}'")

// themeTexts turns what was saved into the theme's texts for one language: those to set, and those to leave to the theme.
// The heading and the message get the organization's name as their first argument.
func themeTexts(saved changed, lang string) (set map[string]string, unset []string) {
	set = map[string]string{}
	for _, id := range TemplateIDs {
		keys := themeKeys[id]
		w, is := saved[id][lang]
		if !is {
			unset = append(unset, keys[:]...)
			continue
		}
		named := func(s string) string {
			return strings.ReplaceAll(messageFormat.Replace(s), messageFormat.Replace(Placeholder), "{0}")
		}
		set[keys[0]], set[keys[1]], set[keys[2]], set[keys[3]] = messageFormat.Replace(w.Subject), named(w.Title), named(w.Text), messageFormat.Replace(w.Button)
	}
	return set, unset
}

func (s *Service) nudgeTemplates() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// showTemplates hands the wording to the sign-in service when it differs from what was handed over last.
func (s *Service) showTemplates(ctx context.Context, shown *string) error {
	saved, err := loadChanged(ctx, s.q)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(saved)
	if string(raw) == *shown {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for _, lang := range langs {
		set, unset := themeTexts(saved, lang)
		if err := s.kc.SetTexts(ctx, lang, set, unset); err != nil {
			return err
		}
	}
	*shown = string(raw)
	slog.InfoContext(ctx, "email wording handed to the sign-in service", "changed", len(slices.Collect(maps.Keys(saved))))
	return nil
}

// RunTemplates keeps the sign-in service's email wording equal to what is saved: at start, after a change, and
// every minute in case the sign-in service was away. Until ctx ends.
func (s *Service) RunTemplates(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	shown := "never"
	for {
		if err := s.showTemplates(ctx, &shown); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "email wording will be handed over again", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
	}
}
