package mail

import (
	"context"
	"encoding/base64"
	"os"
	"strings"
	"testing"
	"time"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/testdb"
	"riwaq/common/seal"
)

// The standard wording shown in Admin is the email theme's own.
func TestStandardWordingIsTheThemes(t *testing.T) {
	for _, lang := range langs {
		raw, err := os.ReadFile("../../../../../infrastructure/keycloak/theme/riwaq/email/messages/messages_" + lang + ".properties")
		if err != nil {
			t.Fatal(err)
		}
		theme := map[string]string{}
		for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
			if k, v, is := strings.Cut(line, "="); is && !strings.HasPrefix(line, "#") {
				theme[k] = v
			}
		}
		for _, id := range TemplateIDs {
			w, keys := standard[id][lang], themeKeys[id]
			for i, got := range []string{w.Subject, w.Title, w.Text, w.Button} {
				if theme[keys[i]] != got || got == "" {
					t.Errorf("%s %s: Admin shows %q, the theme says %q", lang, keys[i], got, theme[keys[i]])
				}
				if strings.ContainsAny(got, "'{}") {
					t.Errorf("%s %s has a character that MessageFormat reads specially: %q", lang, keys[i], got)
				}
			}
		}
	}
}

func TestTemplates(t *testing.T) {
	ctx, pool := context.Background(), testdb.New(t)
	box, _ := seal.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	kc := &fakeKC{}
	s := New(pool, box, kc)
	root := testdb.Actor(t, pool, authz.Actor{ID: testdb.Admin(t, pool, "root@x.example", "super_admin", nil), Name: "Root", AuthTime: time.Now()})
	auditor := testdb.Actor(t, pool, authz.Actor{ID: testdb.Admin(t, pool, "audit@x.example", "auditor", nil), Name: "Audit", AuthTime: time.Now()})
	expect := func(what, field, want string, err error) {
		t.Helper()
		if got := code(err, field); got != want {
			t.Errorf("%s: got %s, want %s", what, got, want)
		}
	}
	good := Wording{Subject: "Welcome", Title: "Welcome to {organization}", Text: "Hello,\r\nyou're in {organization}. {x} <b>bold</b> & more", Button: "Start"}

	_, err := s.Templates(ctx, auditor)
	expect("list without the permission", "", "forbidden", err)
	expect("save without the permission", "", "forbidden", s.SaveTemplate(ctx, auditor, "invitation", "en", good))
	expect("restore without the permission", "", "forbidden", s.RestoreTemplate(ctx, auditor, "invitation", "en"))
	expect("an unknown template", "", "not_found", s.SaveTemplate(ctx, root, "newsletter", "en", good))
	expect("an unknown language", "", "not_found", s.SaveTemplate(ctx, root, "invitation", "fr", good))
	expect("no subject", "subject", "required", s.SaveTemplate(ctx, root, "invitation", "en", Wording{Title: "a", Text: "b", Button: "c", Subject: " \n "}))
	expect("a long button", "button", "too_long", s.SaveTemplate(ctx, root, "invitation", "en", Wording{Subject: "a", Title: "a", Text: "b", Button: strings.Repeat("ج", 41)}))
	expect("a long message", "text", "too_long", s.SaveTemplate(ctx, root, "invitation", "en", Wording{Subject: "a", Title: "a", Text: strings.Repeat("x", 1001), Button: "c"}))

	all, err := s.Templates(ctx, root)
	if err != nil || len(all) != 2 || all[0].ID != "invitation" || all[0].Langs["en"].Custom || all[0].Langs["ar"].Subject != standard["invitation"]["ar"].Subject {
		t.Fatalf("before any change: %+v, %v", all, err)
	}

	// A subject can't smuggle a second header line in.
	sly := good
	sly.Subject = "Welcome\r\nBcc: someone@else.example"
	expect("save", "", "ok", s.SaveTemplate(ctx, root, "invitation", "en", sly))
	all, _ = s.Templates(ctx, root)
	if got := all[0].Langs["en"]; !got.Custom || got.Subject != "Welcome Bcc: someone@else.example" || got.Text != "Hello,\nyou're in {organization}. {x} <b>bold</b> & more" || all[0].Langs["ar"].Custom || all[1].Langs["en"].Custom {
		t.Errorf("after saving: %+v", all)
	}

	// What the sign-in service gets: escaped for MessageFormat, the organization as its first argument, the rest left to the theme.
	shown := "never"
	if err := s.showTemplates(ctx, &shown); err != nil {
		t.Fatal(err)
	}
	en := kc.set["en"]
	if len(en) != 4 || en["executeActionsSubject"] != "Welcome Bcc: someone@else.example" || en["inviteTitle"] != "Welcome to {0}" ||
		en["inviteText"] != "Hello,\nyou''re in {0}. '{'x'}' <b>bold</b> & more" || en["inviteButton"] != "Start" {
		t.Errorf("handed over for English: %q", en)
	}
	if strings.Join(kc.unset["en"], ",") != "passwordResetSubject,resetTitle,resetText,resetButton" || len(kc.set["ar"]) != 0 || len(kc.unset["ar"]) != 8 {
		t.Errorf("left to the theme: %v and %v", kc.unset["en"], kc.unset["ar"])
	}
	// Nothing changed: nothing is handed over again. The sign-in service away: tried again later.
	kc.set = nil
	if err := s.showTemplates(ctx, &shown); err != nil || kc.set != nil {
		t.Errorf("handed over again without a change: %v", err)
	}
	expect("save Arabic", "", "ok", s.SaveTemplate(ctx, root, "password_reset", "ar", Wording{Subject: "كلمة مرور", Title: "كلمة مرور جديدة", Text: "افتح الرابط", Button: "اختيار"}))
	kc.fail = true
	before := shown
	if err := s.showTemplates(ctx, &shown); err == nil || shown != before {
		t.Error("a failed hand-over counted as done")
	}
	kc.fail = false
	if err := s.showTemplates(ctx, &shown); err != nil || kc.set["ar"]["resetTitle"] != "كلمة مرور جديدة" {
		t.Errorf("not handed over after the sign-in service came back: %v", err)
	}

	// Saving the standard wording, or restoring, gives the text back to the theme.
	expect("save the standard wording", "", "ok", s.SaveTemplate(ctx, root, "invitation", "en", standard["invitation"]["en"]))
	expect("restore", "", "ok", s.RestoreTemplate(ctx, root, "password_reset", "ar"))
	expect("restore again", "", "ok", s.RestoreTemplate(ctx, root, "password_reset", "ar"))
	all, _ = s.Templates(ctx, root)
	if all[0].Langs["en"].Custom || all[1].Langs["ar"].Custom {
		t.Errorf("after restoring: %+v", all)
	}
	if err := s.showTemplates(ctx, &shown); err != nil || len(kc.set["en"]) != 0 || len(kc.unset["en"]) != 8 || len(kc.unset["ar"]) != 8 {
		t.Errorf("not given back to the theme: %v %v", kc.set, err)
	}
	var actions string
	if err := pool.QueryRow(ctx, `SELECT string_agg(action || ' ' || resource_id, ', ' ORDER BY at, id) FROM audit_events WHERE action LIKE 'mail.template%'`).Scan(&actions); err != nil ||
		actions != "mail.template invitation.en, mail.template password_reset.ar, mail.template_restore invitation.en, mail.template_restore password_reset.ar" {
		t.Errorf("recorded %q, %v", actions, err)
	}
}
