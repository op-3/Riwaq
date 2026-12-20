package mail

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/http"
	netmail "net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"riwaq/common/httpx"
	"riwaq/common/seal"
	"riwaq/common/trust"
)

// loginAuth is for servers that do not offer PLAIN, such as Microsoft 365.
type loginAuth struct{ user, password string }

func (l loginAuth) Start(s *smtp.ServerInfo) (string, []byte, error) {
	if !s.TLS {
		return "", nil, errors.New("mail: not encrypted")
	}
	return "LOGIN", nil, nil
}

func (l loginAuth) Next(prompt []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	if strings.HasPrefix(strings.ToLower(string(prompt)), "user") {
		return []byte(l.user), nil
	}
	return []byte(l.password), nil
}

// send reports at which step it failed. The server's own words go to the log only.
// A refused certificate is named: unknown authority, wrong name, expired (mail_tls_<reason>).
func send(ctx context.Context, roots *x509.CertPool, c Config, password, to, subject, body string) error {
	fail := func(code, title string, err error) error {
		slog.WarnContext(ctx, "email failed", "step", code, "error", err)
		return httpx.E(http.StatusBadGateway, code, title)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tlsConfig := &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12, RootCAs: roots}
	encryption := func(err error) error {
		if r := trust.Reason(err); r != "" {
			return fail("mail_tls_"+r, "The mail server's certificate was refused.", err)
		}
		return fail("mail_encryption", "The encrypted connection failed.", err)
	}
	conn, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(c.Host, strconv.Itoa(c.Port)))
	if err != nil {
		return fail("mail_unreachable", "The mail server can't be reached.", err)
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	if c.Security == "tls" {
		secure := tls.Client(conn, tlsConfig)
		if err := secure.HandshakeContext(ctx); err != nil {
			return encryption(err)
		}
		conn = secure
	}
	client, err := smtp.NewClient(conn, c.Host)
	if err != nil {
		return fail("mail_unreachable", "The mail server can't be reached.", err)
	}
	if c.Security == "starttls" {
		if err := client.StartTLS(tlsConfig); err != nil {
			return encryption(err)
		}
	}
	if c.Username != "" {
		var auth smtp.Auth = smtp.PlainAuth("", c.Username, password, c.Host)
		if _, methods := client.Extension("AUTH"); !strings.Contains(" "+methods+" ", " PLAIN ") {
			auth = loginAuth{c.Username, password}
		}
		if err := client.Auth(auth); err != nil {
			return fail("mail_credentials", "The mail server refused the user name or password.", err)
		}
	}
	from := netmail.Address{Name: c.FromName, Address: c.FromAddress}
	domain := c.FromAddress[strings.LastIndexByte(c.FromAddress, '@')+1:]
	msg := fmt.Sprintf("From: %s\r\nTo: <%s>\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@%s>\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n%s\r\n",
		from.String(), to, mime.QEncoding.Encode("utf-8", subject), time.Now().Format(time.RFC1123Z), seal.Token(), domain, wrap(base64.StdEncoding.EncodeToString([]byte(body))))
	if err = client.Mail(c.FromAddress); err == nil {
		err = client.Rcpt(to)
	}
	if err == nil {
		w, derr := client.Data()
		if err = derr; err == nil {
			if _, err = w.Write([]byte(msg)); err == nil {
				err = w.Close()
			}
		}
	}
	if err != nil {
		return fail("mail_refused", "The mail server refused the message.", err)
	}
	_ = client.Quit()
	return nil
}

// wrap keeps base64 lines inside the 76 characters that MIME allows.
func wrap(s string) string {
	var b strings.Builder
	for len(s) > 76 {
		b.WriteString(s[:76] + "\r\n")
		s = s[76:]
	}
	return b.String() + s
}
