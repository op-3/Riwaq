// Package webhooks posts to addresses an administrator chose when something happens in Riwaq.
// Each post is signed, queued in the database so it survives restarts, and retried on failure.
package webhooks

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
	"riwaq/common/seal"
	"riwaq/common/trust"
)

const (
	most    = 20
	timeout = 10 * time.Second
	// TestEvent is sent on request, to any webhook, whatever it asked for.
	TestEvent = "test"
)

// Events are the things a webhook can ask for. Only what Riwaq really raises is here.
var Events = []string{"account.locked", "signins.failed"}

var waits = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour}

var (
	errTooMany = httpx.E(http.StatusConflict, "too_many_webhooks", "There are too many webhooks.")
	errOff     = httpx.E(http.StatusConflict, "webhook_off", "This webhook is switched off.")
)

type Service struct {
	pool  *pgxpool.Pool
	q     *db.Queries
	box   *seal.Box
	wake  chan struct{}
	local bool           // tests post to this machine
	roots *x509.CertPool // tests trust their own server; nil means the system's
	// Trust adds the organization's own certificate authorities to the public ones.
	Trust *trust.Store
}

func New(pool *pgxpool.Pool, box *seal.Box) *Service {
	return &Service{pool: pool, q: db.New(pool), box: box, wake: make(chan struct{}, 1)}
}

type Last struct {
	State  string    `json:"state"`
	Status *int32    `json:"status"`
	Error  string    `json:"error"`
	At     time.Time `json:"at"`
}

type Webhook struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	URL       string    `json:"url"`
	Events    []string  `json:"events"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"createdAt"`
	Last      *Last     `json:"last,omitempty"`
}

type Detail struct {
	Webhook
	Deliveries []db.RecentWebhookDeliveriesRow `json:"deliveries"`
}

type Input struct {
	Name    string   `json:"name"`
	URL     string   `json:"url"`
	Events  []string `json:"events"`
	Enabled *bool    `json:"enabled"` // nil keeps what it was; a new webhook starts switched on
}

// Created carries the signing secret, which is otherwise shown only when someone asks for it.
type Created struct {
	ID     uuid.UUID `json:"id"`
	Secret string    `json:"secret"`
}

func whole(a *authz.Actor, action authz.Action) error {
	if r, err := a.Can("settings", action); err != nil {
		return err
	} else if !r.All {
		return httpx.ErrForbidden
	}
	return nil
}

// person is for the secret: an API key may list webhooks, but never read what signs them.
func person(a *authz.Actor) error {
	if a.Key {
		return httpx.ErrForbidden
	}
	return whole(a, authz.Change)
}

func context_(id uuid.UUID) string { return "webhook." + id.String() }

func check(in *Input) error {
	in.Name, in.URL = strings.TrimSpace(in.Name), strings.TrimSpace(in.URL)
	bad := map[string]string{}
	if in.Name == "" {
		bad["name"] = "required"
	} else if len(in.Name) > 80 {
		bad["name"] = "too_long"
	}
	u, err := url.Parse(in.URL)
	switch {
	case in.URL == "":
		bad["url"] = "required"
	case err != nil || len(in.URL) > 500 || u.Host == "" || u.Hostname() == "" || u.User != nil || u.Fragment != "":
		bad["url"] = "unknown_url"
	case u.Scheme != "https":
		bad["url"] = "needs_https"
	}
	slices.Sort(in.Events)
	in.Events = slices.Compact(in.Events)
	if len(in.Events) == 0 {
		bad["events"] = "required"
	}
	for _, e := range in.Events {
		if !slices.Contains(Events, e) {
			bad["events"] = "unknown"
		}
	}
	if len(bad) > 0 {
		return httpx.Invalid(bad)
	}
	return nil
}

func shown(w db.Webhook) Webhook {
	return Webhook{ID: w.ID, Name: w.Name, URL: w.Url, Events: w.Events, Enabled: w.Enabled, CreatedAt: w.CreatedAt}
}

func (s *Service) List(ctx context.Context, a *authz.Actor) ([]Webhook, error) {
	if err := whole(a, authz.View); err != nil {
		return nil, err
	}
	rows, err := s.q.ListWebhooks(ctx)
	out := make([]Webhook, 0, len(rows))
	for _, r := range rows {
		w := Webhook{ID: r.ID, Name: r.Name, URL: r.Url, Events: r.Events, Enabled: r.Enabled, CreatedAt: r.CreatedAt}
		if r.LastState != nil && r.LastAt != nil {
			w.Last = &Last{State: *r.LastState, Status: r.LastStatus, At: *r.LastAt}
			if r.LastError != nil {
				w.Last.Error = *r.LastError
			}
		}
		out = append(out, w)
	}
	return out, err
}

func (s *Service) Get(ctx context.Context, a *authz.Actor, id uuid.UUID) (Detail, error) {
	var out Detail
	if err := whole(a, authz.View); err != nil {
		return out, err
	}
	w, err := s.q.GetWebhook(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, httpx.ErrNotFound
	} else if err != nil {
		return out, err
	}
	out.Webhook = shown(w)
	out.Deliveries, err = s.q.RecentWebhookDeliveries(ctx, id)
	if out.Deliveries == nil {
		out.Deliveries = []db.RecentWebhookDeliveriesRow{}
	}
	return out, err
}

func (s *Service) Create(ctx context.Context, a *authz.Actor, in Input) (Created, error) {
	out := Created{ID: uuid.Must(uuid.NewV7()), Secret: "whsec_" + seal.Token()}
	if err := person(a); err != nil {
		return Created{}, err
	}
	if err := check(&in); err != nil {
		return Created{}, err
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if n, err := q.CountWebhooks(ctx); err != nil {
			return err
		} else if n >= most {
			return errTooMany
		}
		if err := q.InsertWebhook(ctx, db.InsertWebhookParams{ID: out.ID, Name: in.Name, Url: in.URL, Secret: s.box.Seal([]byte(out.Secret), context_(out.ID)), Events: in.Events, CreatedBy: &a.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "webhook.create", Type: "webhook", ResourceID: out.ID.String(), Resource: in.Name,
			After: map[string]any{"url": in.URL, "events": in.Events}})
	})
	if err != nil {
		return Created{}, err
	}
	return out, nil
}

func (s *Service) Update(ctx context.Context, a *authz.Actor, id uuid.UUID, in Input) error {
	if err := whole(a, authz.Change); err != nil {
		return err
	}
	if err := check(&in); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		old, err := q.LockWebhook(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		} else if err != nil {
			return err
		}
		on := old.Enabled
		if in.Enabled != nil {
			on = *in.Enabled
		}
		if old.Name == in.Name && old.Url == in.URL && slices.Equal(old.Events, in.Events) && old.Enabled == on {
			return nil
		}
		if err := q.UpdateWebhook(ctx, db.UpdateWebhookParams{ID: id, Name: in.Name, Url: in.URL, Events: in.Events, Enabled: on}); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "webhook.update", Type: "webhook", ResourceID: id.String(), Resource: in.Name,
			Before: map[string]any{"name": old.Name, "url": old.Url, "events": old.Events, "enabled": old.Enabled},
			After:  map[string]any{"name": in.Name, "url": in.URL, "events": in.Events, "enabled": on}})
	})
}

func (s *Service) Delete(ctx context.Context, a *authz.Actor, id uuid.UUID) error {
	if err := whole(a, authz.Change); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		old, err := q.LockWebhook(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		} else if err != nil {
			return err
		}
		if err := q.DeleteWebhook(ctx, id); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "webhook.delete", Type: "webhook", ResourceID: id.String(), Resource: old.Name, Before: map[string]any{"url": old.Url, "events": old.Events}})
	})
}

// Secret shows the signing secret to someone who could replace it anyway, and records that it was shown.
func (s *Service) Secret(ctx context.Context, a *authz.Actor, id uuid.UUID) (string, error) {
	if err := person(a); err != nil {
		return "", err
	}
	var secret string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		w, err := q.GetWebhook(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		} else if err != nil {
			return err
		}
		plain, err := s.box.Open(w.Secret, context_(id))
		if err != nil {
			return err
		}
		secret = string(plain)
		return audit.Write(ctx, q, a, audit.Event{Action: "webhook.secret_view", Type: "webhook", ResourceID: id.String(), Resource: w.Name})
	})
	return secret, err
}

// NewSecret replaces the signing secret. Posts already waiting are signed with the new one.
func (s *Service) NewSecret(ctx context.Context, a *authz.Actor, id uuid.UUID) (string, error) {
	if err := person(a); err != nil {
		return "", err
	}
	secret := "whsec_" + seal.Token()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		w, err := q.LockWebhook(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		} else if err != nil {
			return err
		}
		if err := q.SetWebhookSecret(ctx, db.SetWebhookSecretParams{ID: id, Secret: s.box.Seal([]byte(secret), context_(id))}); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "webhook.secret_new", Type: "webhook", ResourceID: id.String(), Resource: w.Name})
	})
	if err != nil {
		return "", err
	}
	return secret, nil
}

// body is what is posted. The delivery id lets the receiver drop a repeat.
func body(id uuid.UUID, event string, data any) (string, error) {
	b, err := json.Marshal(map[string]any{"id": id, "event": event, "at": time.Now().UTC().Format(time.RFC3339), "data": data})
	return string(b), err
}

// Queue writes one post for every switched-on webhook that asked for the event. It runs in the caller's
// transaction, so what happened and the telling of it are saved together.
func (s *Service) Queue(ctx context.Context, q *db.Queries, event string, data any) error {
	ids, err := q.WebhooksFor(ctx, event)
	for _, hook := range ids {
		if err != nil {
			break
		}
		id := uuid.Must(uuid.NewV7())
		var b string
		if b, err = body(id, event, data); err == nil {
			err = q.AddWebhookDelivery(ctx, db.AddWebhookDeliveryParams{ID: id, WebhookID: hook, Event: event, Body: b})
		}
	}
	if err == nil && len(ids) > 0 {
		s.nudge()
	}
	return err
}

// Test queues a test post now.
func (s *Service) Test(ctx context.Context, a *authz.Actor, id uuid.UUID) error {
	if err := whole(a, authz.Change); err != nil {
		return err
	}
	w, err := s.q.GetWebhook(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.ErrNotFound
	} else if err != nil {
		return err
	}
	if !w.Enabled {
		return errOff
	}
	delivery := uuid.Must(uuid.NewV7())
	b, err := body(delivery, TestEvent, map[string]any{"message": "This is a test from Riwaq."})
	if err != nil {
		return err
	}
	if err := s.q.AddWebhookDelivery(ctx, db.AddWebhookDeliveryParams{ID: delivery, WebhookID: id, Event: TestEvent, Body: b}); err != nil {
		return err
	}
	s.nudge()
	return nil
}

func (s *Service) nudge() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Sign is the value of X-Riwaq-Signature: the time, and an HMAC-SHA256 over "time.body" with the webhook's secret.
// The receiver recomputes it and refuses old times, so a captured post can't be replayed later.
func Sign(secret string, at time.Time, body string) string {
	t := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(t + "." + body))
	return "t=" + t + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

var errAddress = errors.New("webhooks: this address is not allowed")

// client never follows redirects and never connects to this machine or to link-local addresses (where cloud
// metadata lives), whatever the name resolves to. Private addresses are allowed: Riwaq usually runs inside a network.
func (s *Service) client() *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return errAddress
		}
		ip := ap.Addr().Unmap()
		if ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || (ip.IsLoopback() && !s.local) {
			return errAddress
		}
		return nil
	}}
	roots := s.roots
	if roots == nil {
		roots = s.Trust.Pool()
	}
	return &http.Client{Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{Proxy: nil, DialContext: dialer.DialContext, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots},
			TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: timeout, DisableKeepAlives: true}}
}

// post sends one delivery. It returns the HTTP status when the other side answered, and a code of ours when it failed.
func (s *Service) post(ctx context.Context, c *http.Client, d db.DueWebhookDeliveriesRow) (status *int32, code string) {
	secret, err := s.box.Open(d.Secret, context_(d.WebhookID))
	if err != nil {
		return nil, "hook_secret"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.Url, strings.NewReader(d.Body))
	if err != nil {
		return nil, "hook_address"
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Riwaq-Webhook")
	req.Header.Set("X-Riwaq-Event", d.Event)
	req.Header.Set("X-Riwaq-Delivery", d.ID.String())
	req.Header.Set("X-Riwaq-Signature", Sign(string(secret), time.Now(), d.Body))
	res, err := c.Do(req)
	if err != nil {
		var netErr net.Error
		switch {
		case errors.Is(err, errAddress):
			return nil, "hook_address"
		case trust.Reason(err) == "unknown_authority":
			return nil, "hook_certificate"
		case trust.Reason(err) != "":
			return nil, "hook_tls_" + trust.Reason(err)
		case errors.As(err, &netErr) && netErr.Timeout(), errors.Is(err, context.DeadlineExceeded):
			return nil, "hook_timeout"
		}
		return nil, "hook_unreachable"
	}
	defer res.Body.Close()
	_, _ = io.CopyN(io.Discard, res.Body, 64<<10) // the answer is not kept
	got := int32(res.StatusCode)
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return &got, "hook_status"
	}
	return &got, ""
}

// Deliver sends the posts that are due and returns how many it tried.
func (s *Service) Deliver(ctx context.Context) (n int, err error) {
	c := s.client()
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		due, err := q.DueWebhookDeliveries(ctx)
		if err != nil {
			return err
		}
		n = len(due)
		for _, d := range due {
			var status *int32
			code, took := "webhook_off", int32(0)
			if d.Enabled {
				start := time.Now()
				status, code = s.post(ctx, c, d)
				took = int32(time.Since(start).Milliseconds())
			}
			if code == "" {
				err = q.WebhookDelivered(ctx, db.WebhookDeliveredParams{ID: d.ID, Status: status, Ms: &took})
			} else {
				wait := 0
				if d.Enabled && int(d.Attempts) < len(waits) { // a webhook that was switched off gets nothing more
					wait = int(waits[d.Attempts].Seconds())
				}
				slog.WarnContext(ctx, "a webhook post failed", "delivery", d.ID, "webhook", d.WebhookID, "attempt", d.Attempts+1, "code", code, "gave_up", wait == 0)
				err = q.WebhookNotDelivered(ctx, db.WebhookNotDeliveredParams{ID: d.ID, Status: status, Ms: &took, LastError: code, WaitSeconds: int32(wait)})
			}
			if err != nil {
				return fmt.Errorf("webhooks: %w", err)
			}
		}
		return nil
	})
	return n, err
}

// Run delivers when something is queued and every 15 seconds, and forgets old posts once a day, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	var cleaned time.Time
	for {
		for {
			n, err := s.Deliver(ctx)
			if err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "webhook delivery", "error", err)
			}
			if err != nil || n < 10 {
				break
			}
		}
		if time.Since(cleaned) > 24*time.Hour {
			if err := s.q.ForgetOldWebhookDeliveries(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "old webhook posts stay for now", "error", err)
			}
			cleaned = time.Now()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
	}
}
