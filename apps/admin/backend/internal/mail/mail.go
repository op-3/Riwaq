// Package mail keeps the mail server settings and sends test messages.
package mail

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net/http"
	netmail "net/mail"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/keycloak"
	"riwaq/common/httpx"
	"riwaq/common/seal"
	"riwaq/common/trust"
)

// Key is the settings row. The password is sealed and bound to it.
const Key = "mail"

type Config struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Security    string `json:"security"` // starttls, tls or none
	Username    string `json:"username"`
	FromAddress string `json:"fromAddress"`
	FromName    string `json:"fromName"`
}

// View never contains the password.
type View struct {
	Config
	Configured  bool `json:"configured"`
	HasPassword bool `json:"hasPassword"`
}

type Input struct {
	Config
	Password *string `json:"password"` // nil keeps the stored one
}

type keycloakMail interface {
	SetMail(context.Context, keycloak.Mail) error
	SetTexts(ctx context.Context, lang string, set map[string]string, unset []string) error
}

type Service struct {
	pool *pgxpool.Pool
	q    *db.Queries
	box  *seal.Box
	kc   keycloakMail
	wake chan struct{} // the email wording changed
	// Trust adds the organization's own certificate authorities to the public ones. Nil: the public ones only.
	Trust *trust.Store
}

func New(pool *pgxpool.Pool, box *seal.Box, kc keycloakMail) *Service {
	return &Service{pool: pool, q: db.New(pool), box: box, kc: kc, wake: make(chan struct{}, 1)}
}

func (s *Service) load(ctx context.Context, q *db.Queries) (c Config, password string, found bool, err error) {
	row, err := q.GetSetting(ctx, Key)
	if errors.Is(err, pgx.ErrNoRows) {
		return Config{Port: 587, Security: "starttls"}, "", false, nil
	} else if err != nil {
		return c, "", false, err
	}
	if err = json.Unmarshal(row.Value, &c); err != nil {
		return c, "", false, err
	}
	if row.Sealed != nil {
		plain, err := s.box.Open(row.Sealed, "settings."+Key)
		if err != nil {
			return c, "", false, err
		}
		password = string(plain)
	}
	return c, password, true, nil
}

func (s *Service) Get(ctx context.Context, a *authz.Actor) (View, error) {
	if _, err := a.Can("settings", authz.View); err != nil {
		return View{}, err
	}
	c, password, found, err := s.load(ctx, s.q)
	return View{c, found, password != ""}, err
}

func (c *Config) problems() map[string]string {
	c.Host, c.Username, c.FromAddress, c.FromName = strings.TrimSpace(c.Host), strings.TrimSpace(c.Username), strings.TrimSpace(c.FromAddress), strings.TrimSpace(c.FromName)
	bad := map[string]string{}
	if c.Host == "" {
		bad["host"] = "required"
	} else if len(c.Host) > 253 || strings.ContainsAny(c.Host, " /:@\r\n\t") {
		bad["host"] = "unknown_host"
	}
	if c.Port < 1 || c.Port > 65535 {
		bad["port"] = "unknown_port"
	}
	if c.Security != "starttls" && c.Security != "tls" && c.Security != "none" {
		bad["security"] = "unknown"
	} else if c.Security == "none" && c.Username != "" {
		bad["security"] = "needs_encryption" // The password would cross the network in the clear.
	}
	if at, err := netmail.ParseAddress(c.FromAddress); err != nil || at.Address != c.FromAddress || !strings.Contains(c.FromAddress, ".") {
		bad["fromAddress"] = "incomplete"
	}
	if len([]rune(c.FromName)) > 100 {
		bad["fromName"] = "too_long"
	} else if strings.ContainsAny(c.FromName, "\r\n") {
		bad["fromName"] = "unknown"
	}
	if len(c.Username) > 254 {
		bad["username"] = "too_long"
	}
	return bad
}

func (s *Service) Save(ctx context.Context, a *authz.Actor, in Input) (View, error) {
	if r, err := a.Can("settings", authz.Change); err != nil {
		return View{}, err
	} else if !r.All {
		return View{}, httpx.ErrForbidden
	}
	bad := in.Config.problems()
	var out View
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		old, password, found, err := s.load(ctx, q)
		if err != nil {
			return err
		}
		switch {
		case in.Username == "":
			password = ""
		case in.Password != nil:
			password = *in.Password
		case password != "" && (old.Host != in.Host || old.Port != in.Port || old.Security != in.Security || old.Username != in.Username):
			// Otherwise the stored password could be sent to a server of the administrator's choice.
			bad["password"] = "enter_again"
		}
		if in.Username != "" && password == "" && bad["password"] == "" {
			bad["password"] = "required"
		}
		if len(password) > 500 {
			bad["password"] = "too_long"
		}
		if len(bad) > 0 {
			return httpx.Invalid(bad)
		}
		value, err := json.Marshal(in.Config)
		if err != nil {
			return err
		}
		var sealed []byte
		if password != "" {
			sealed = s.box.Seal([]byte(password), "settings."+Key)
		}
		if err := q.SaveSetting(ctx, db.SaveSettingParams{Key: Key, Value: value, Sealed: sealed, UpdatedBy: &a.ID}); err != nil {
			return err
		}
		var before any
		if found {
			before = old
		}
		if err := audit.Write(ctx, q, a, audit.Event{Action: "settings.mail", Type: "settings", ResourceID: Key, Resource: in.Host, Before: before, After: in.Config,
			Context: map[string]any{"passwordChanged": in.Password != nil}}); err != nil {
			return err
		}
		// Last, so that a failure here undoes the rest.
		if err := s.kc.SetMail(ctx, keycloak.Mail{Host: in.Host, Port: in.Port, Security: in.Security, Username: in.Username, Password: password,
			FromAddress: in.FromAddress, FromName: in.FromName}); err != nil {
			return err
		}
		out = View{in.Config, true, password != ""}
		return nil
	})
	return out, err
}

// Send sends one text message with the stored settings. The error carries a code that says at which step it failed.
func (s *Service) Send(ctx context.Context, to, subject, body string) error {
	return s.SendMessage(ctx, Message{To: to, Subject: subject, Text: body})
}

// SendMessage sends one message, with its HTML and calendar parts when it has them.
func (s *Service) SendMessage(ctx context.Context, m Message) error {
	c, password, found, err := s.load(ctx, s.q)
	if err != nil {
		return err
	} else if !found {
		return httpx.E(http.StatusConflict, "mail_not_set_up", "Set up the mail server first.")
	}
	return send(ctx, s.Trust.Pool(), c, password, m)
}

const (
	testSubject = "Riwaq test message"
	testBody    = "This message confirms that Riwaq can send email.\r\n\r\nهذه الرسالة تؤكد أن رِواق يستطيع إرسال البريد.\r\n"
)

// TestWith sends the test message with settings that are not stored yet: the setup wizard checks them
// before anything is installed.
func TestWith(ctx context.Context, roots *x509.CertPool, c Config, password, to string) error {
	if bad := c.problems(); len(bad) > 0 {
		return httpx.Invalid(bad)
	}
	return send(ctx, roots, c, password, Message{To: to, Subject: testSubject, Text: testBody})
}

// Test sends a message to the administrator who asked, and to nobody else.
func (s *Service) Test(ctx context.Context, a *authz.Actor) error {
	if r, err := a.Can("settings", authz.Change); err != nil {
		return err
	} else if !r.All {
		return httpx.ErrForbidden
	}
	c, password, found, err := s.load(ctx, s.q)
	if err != nil {
		return err
	} else if !found {
		return httpx.E(http.StatusConflict, "mail_not_set_up", "Set up the mail server first.")
	}
	u, err := s.q.GetUser(ctx, a.ID)
	if err != nil {
		return err
	}
	sendErr := send(ctx, s.Trust.Pool(), c, password, Message{To: u.User.Email, Subject: testSubject, Text: testBody})
	e := audit.Event{Action: "settings.mail_test", Type: "settings", ResourceID: Key, Resource: c.Host}
	if sendErr != nil {
		e.Outcome = "failed"
	}
	if err := audit.Write(ctx, s.q, a, e); err != nil {
		return err
	}
	return sendErr
}
