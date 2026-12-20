package mail

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/keycloak"
	"riwaq/admin/internal/mail/mailtest"
	"riwaq/admin/internal/testdb"
	"riwaq/common/httpx"
	"riwaq/common/seal"
)

type fakeKC struct {
	last  keycloak.Mail
	set   map[string]map[string]string // per language
	unset map[string][]string
	fail  bool
}

func (f *fakeKC) SetMail(_ context.Context, m keycloak.Mail) error {
	if f.fail {
		return errors.New("keycloak is down")
	}
	f.last = m
	return nil
}

func (f *fakeKC) SetTexts(_ context.Context, lang string, set map[string]string, unset []string) error {
	if f.fail {
		return errors.New("keycloak is down")
	}
	if f.set == nil {
		f.set, f.unset = map[string]map[string]string{}, map[string][]string{}
	}
	f.set[lang], f.unset[lang] = set, unset
	return nil
}

func code(err error, field string) string {
	var e *httpx.Error
	if errors.As(err, &e) {
		if e.Fields != nil {
			return e.Fields[field]
		}
		return e.Code
	}
	if err != nil {
		return err.Error()
	}
	return "ok"
}

func TestMail(t *testing.T) {
	ctx, pool := context.Background(), testdb.New(t)
	box, _ := seal.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	kc := &fakeKC{}
	s := New(pool, box, kc)
	root := testdb.Actor(t, pool, authz.Actor{ID: testdb.Admin(t, pool, "root@x.example", "super_admin", nil), Name: "Root", AuthTime: time.Now()})
	audit := testdb.Actor(t, pool, authz.Actor{ID: testdb.Admin(t, pool, "audit@x.example", "auditor", nil), Name: "Audit", AuthTime: time.Now()})
	secret, other := "s3cret-value", "other"
	in := Input{Config: Config{Host: "mail.x.example", Port: 587, Security: "starttls", Username: "riwaq", FromAddress: "riwaq@x.example", FromName: "رِواق"}, Password: &secret}
	expect := func(what, field, want string, err error) {
		t.Helper()
		if got := code(err, field); got != want {
			t.Errorf("%s: got %s, want %s", what, got, want)
		}
	}

	_, err := s.Get(ctx, audit)
	expect("an auditor reads", "", "forbidden", err)
	_, err = s.Save(ctx, audit, in)
	expect("an auditor writes", "", "forbidden", err)
	expect("test before setup", "", "mail_not_set_up", s.Test(ctx, root))

	for field, change := range map[string]func(*Config){
		"host": func(c *Config) { c.Host = "evil.example/x" }, "port": func(c *Config) { c.Port = 0 }, "security": func(c *Config) { c.Security = "none" },
		"fromAddress": func(c *Config) { c.FromAddress = "a@x.example\r\nBcc: b@x.example" }, "fromName": func(c *Config) { c.FromName = "a\r\nBcc: b" },
	} {
		bad := in
		change(&bad.Config)
		if _, err := s.Save(ctx, root, bad); code(err, field) == "" || err == nil {
			t.Errorf("bad %s was accepted: %v", field, err)
		}
	}

	kc.fail = true
	if _, err = s.Save(ctx, root, in); err == nil {
		t.Error("saved although Keycloak failed")
	}
	if v, _ := s.Get(ctx, root); v.Configured {
		t.Error("a failed save left settings behind")
	}
	kc.fail = false
	v, err := s.Save(ctx, root, in)
	if err != nil || !v.HasPassword || kc.last.Password != secret {
		t.Fatalf("%+v %v %+v", v, err, kc.last)
	}

	in.Password, in.FromName = nil, "Riwaq"
	_, err = s.Save(ctx, root, in)
	expect("keep the password", "password", "ok", err)
	if kc.last.Password != secret {
		t.Error("the password was lost")
	}
	in.Host = "attacker.example"
	_, err = s.Save(ctx, root, in)
	expect("send the stored password elsewhere", "password", "enter_again", err)
	in.Password = &other
	_, err = s.Save(ctx, root, in)
	expect("new server with its own password", "password", "ok", err)

	var leaks int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM audit_events e WHERE e::text LIKE '%s3cret%') + (SELECT count(*) FROM settings s WHERE s.value::text LIKE '%s3cret%' OR position('s3cret' in encode(s.sealed, 'escape')) > 0)`).Scan(&leaks); err != nil || leaks != 0 {
		t.Errorf("the password is readable in %d rows %v", leaks, err)
	}

	server, refusing := mailtest.Start(t, false), mailtest.Start(t, true)
	plain := Input{Config: Config{Host: "127.0.0.1", Port: server.Port, Security: "none", FromAddress: "riwaq@x.example", FromName: "رِواق"}}
	if _, err := s.Save(ctx, root, plain); err != nil {
		t.Fatal(err)
	}
	expect("test", "", "ok", s.Test(ctx, root))
	if m := server.Next(t); !strings.Contains(m, "To: <root@x.example>") || !strings.Contains(m, "=?utf-8?") {
		t.Errorf("message: %s", m)
	}
	for want, change := range map[string]func(*Config){
		"mail_encryption": func(c *Config) { c.Security = "starttls" }, "mail_refused": func(c *Config) { c.Port = refusing.Port }, "mail_unreachable": func(c *Config) { c.Port = 1 },
	} {
		bad := plain
		change(&bad.Config)
		if _, err := s.Save(ctx, root, bad); err != nil {
			t.Fatal(err)
		}
		expect(want, "", want, s.Test(ctx, root))
	}
}
