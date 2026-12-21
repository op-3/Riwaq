// Package feed tells the other Riwaq products what changed: people, groups, departments, apps and who may open them.
//
// A product asks for everything after the last entry it has seen. Each entry carries the thing as it is now, or
// nothing when it is gone, so a product that reads from zero ends up with a full copy. It is served on the private
// network only, to products that show a secret of their own.
package feed

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
)

// Change is one thing as it is now. Data is null when the thing no longer exists.
type Change struct {
	Seq    int64           `json:"seq"`
	Entity string          `json:"entity"` // user, group, membership, department, app, access, organization
	ID     string          `json:"id"`
	Data   json.RawMessage `json:"data"`
}

type Page struct {
	Changes []Change `json:"changes"`
	Next    int64    `json:"next"` // ask for what comes after this
	More    bool     `json:"more"` // there was more than fits; ask again at once
}

const (
	maxPage   = 1000
	minSecret = 32
)

var errNotAllowed = httpx.E(http.StatusUnauthorized, "unauthorized", "This address is for Riwaq products.")

type Service struct {
	pool *pgxpool.Pool
	q    *db.Queries
}

func New(pool *pgxpool.Pool) *Service { return &Service{pool: pool, q: db.New(pool)} }

func hash(secret string) []byte {
	h := sha256.Sum256([]byte(secret))
	return h[:]
}

// SetSecret stores what a product will show to read the feed. The installer chooses it; only its hash is kept.
func (s *Service) SetSecret(ctx context.Context, app, secret string) error {
	if len(secret) < minSecret {
		return errors.New("feed: the secret must be at least 32 characters")
	}
	n, err := s.q.SetFeedToken(ctx, db.SetFeedTokenParams{ID: app, FeedTokenHash: hash(secret)})
	if err == nil && n == 0 {
		return errors.New("feed: no such product is installed")
	}
	return err
}

// Reader says which product shows this secret.
func (s *Service) Reader(ctx context.Context, secret string) (string, error) {
	if len(secret) < minSecret {
		return "", errNotAllowed
	}
	// The stored value is the hash of a long random secret, so looking it up tells an attacker nothing useful.
	app, err := s.q.FeedReader(ctx, hash(secret))
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errNotAllowed
	}
	return app, err
}

// Changes returns up to limit things that changed after the entry numbered after, oldest first.
// Something that changed several times appears once, at its latest entry.
func (s *Service) Changes(ctx context.Context, after int64, limit int) (*Page, error) {
	if limit < 1 || limit > maxPage {
		limit = maxPage
	}
	out := &Page{Changes: []Change{}, Next: after}
	// One snapshot for the list and for the things it names: a thing is never newer than the entries read.
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		rows, err := q.FeedPage(ctx, db.FeedPageParams{After: after, N: int32(limit)})
		if err != nil {
			return err
		}
		type key struct{ entity, id string }
		latest := map[key]int64{}
		ids := map[string][]string{}
		for _, r := range rows {
			k := key{r.Entity, r.ID}
			if _, seen := latest[k]; !seen {
				ids[r.Entity] = append(ids[r.Entity], r.ID)
			}
			latest[k] = r.Seq
			out.Next = r.Seq
		}
		out.More = len(rows) == limit
		data := map[key]json.RawMessage{}
		uuids := func(entity string) []uuid.UUID {
			list := make([]uuid.UUID, 0, len(ids[entity]))
			for _, id := range ids[entity] {
				if u, err := uuid.Parse(id); err == nil {
					list = append(list, u)
				}
			}
			return list
		}
		put := func(entity, id string, raw []byte) { data[key{entity, id}] = raw }
		if len(ids["user"]) > 0 {
			got, err := q.FeedUsers(ctx, uuids("user"))
			if err != nil {
				return err
			}
			for _, r := range got {
				put("user", r.ID, r.Data)
			}
		}
		if len(ids["group"]) > 0 {
			got, err := q.FeedGroups(ctx, uuids("group"))
			if err != nil {
				return err
			}
			for _, r := range got {
				put("group", r.ID, r.Data)
			}
		}
		if len(ids["membership"]) > 0 {
			got, err := q.FeedMemberships(ctx, uuids("membership"))
			if err != nil {
				return err
			}
			for _, r := range got {
				put("membership", r.ID, r.Data)
			}
		}
		if len(ids["department"]) > 0 {
			got, err := q.FeedDepartments(ctx, uuids("department"))
			if err != nil {
				return err
			}
			for _, r := range got {
				put("department", r.ID, r.Data)
			}
		}
		if len(ids["app"]) > 0 {
			got, err := q.FeedApps(ctx, ids["app"])
			if err != nil {
				return err
			}
			for _, r := range got {
				put("app", r.ID, r.Data)
			}
		}
		if len(ids["access"]) > 0 {
			got, err := q.FeedAccess(ctx, ids["access"])
			if err != nil {
				return err
			}
			for _, r := range got {
				put("access", r.ID, r.Data)
			}
		}
		if len(ids["organization"]) > 0 {
			got, err := q.FeedOrganization(ctx)
			if err != nil {
				return err
			}
			for _, r := range got {
				put("organization", r.ID, r.Data)
			}
		}
		for _, r := range rows {
			k := key{r.Entity, r.ID}
			if latest[k] != r.Seq {
				continue
			}
			raw := data[k]
			if raw == nil {
				raw = json.RawMessage("null")
			}
			out.Changes = append(out.Changes, Change{Seq: r.Seq, Entity: r.Entity, ID: r.ID, Data: raw})
		}
		return nil
	})
	return out, err
}

// Run clears out entries that a newer entry about the same thing has replaced, so the feed stays as long as the
// directory is large, not as long as its history.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if n, err := s.q.CompactFeed(ctx); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "the change feed was not cleared", "error", err)
		} else if n > 0 {
			slog.InfoContext(ctx, "change feed cleared", "entries", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Compact does one clearing now.
func (s *Service) Compact(ctx context.Context) (int64, error) { return s.q.CompactFeed(ctx) }

// Handler serves the feed. It belongs on the private listener, never behind the public proxy.
func (s *Service) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(httpx.Base)
	r.NotFound(httpx.Handler(func(http.ResponseWriter, *http.Request) error { return httpx.ErrNotFound }))
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Get("/internal/v1/directory/changes", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		secret, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !found {
			return errNotAllowed
		}
		if _, err := s.Reader(r.Context(), secret); err != nil {
			return err
		}
		q := r.URL.Query()
		after, err := strconv.ParseInt(q.Get("after"), 10, 64)
		if q.Get("after") == "" {
			after, err = 0, nil
		}
		if err != nil || after < 0 {
			return httpx.Invalid(map[string]string{"after": "invalid"})
		}
		limit := maxPage
		if v := q.Get("limit"); v != "" {
			if limit, err = strconv.Atoi(v); err != nil || limit < 1 || limit > maxPage {
				return httpx.Invalid(map[string]string{"limit": "invalid"})
			}
		}
		page, err := s.Changes(r.Context(), after, limit)
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "no-store")
		httpx.JSON(w, http.StatusOK, page)
		return nil
	}))
	r.Post("/internal/v1/audit", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		secret, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !found {
			return errNotAllowed
		}
		app, err := s.Reader(r.Context(), secret)
		if err != nil {
			return err
		}
		var in struct {
			Events []AppEvent `json:"events"`
		}
		if err := httpx.Decode(w, r, &in); err != nil {
			return err
		}
		n, err := s.Report(r.Context(), app, in.Events)
		if err != nil {
			return err
		}
		httpx.JSON(w, http.StatusOK, map[string]int{"accepted": len(in.Events), "new": n})
		return nil
	}))
	r.Post("/internal/v1/mail", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		secret, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !found {
			return errNotAllowed
		}
		app, err := s.Reader(r.Context(), secret)
		if err != nil {
			return err
		}
		var in AppMail
		if err := httpx.Decode(w, r, &in); err != nil {
			return err
		}
		if err := s.QueueMail(r.Context(), app, in); err != nil {
			return err
		}
		httpx.JSON(w, http.StatusOK, map[string]bool{"queued": true})
		return nil
	}))
	return r
}

// AppEvent is something a product reports for the organization's audit log.
type AppEvent struct {
	ID           uuid.UUID       `json:"id"`
	At           time.Time       `json:"at"`
	ActorID      *uuid.UUID      `json:"actorId"`
	Action       string          `json:"action"`
	ResourceType string          `json:"resourceType"`
	ResourceID   string          `json:"resourceId"`
	ResourceName string          `json:"resourceName"`
	Context      json.RawMessage `json:"context"`
}

// Report records a product's events. A product writes only its own actions ("drive." for Drive), so it can never
// pass for Admin or another product; an event already received is kept once.
func (s *Service) Report(ctx context.Context, app string, events []AppEvent) (int, error) {
	if len(events) > 500 {
		return 0, httpx.Invalid(map[string]string{"events": "too_many"})
	}
	for _, e := range events {
		ctxJSON := e.Context
		if len(ctxJSON) == 0 {
			ctxJSON = json.RawMessage("{}")
		}
		if e.ID == uuid.Nil || !strings.HasPrefix(e.Action, app+".") || len(e.Action) > 100 || len(e.ResourceName) > 300 || len(ctxJSON) > 16<<10 ||
			!json.Valid(ctxJSON) || ctxJSON[0] != '{' {
			return 0, httpx.Invalid(map[string]string{"events": "invalid"})
		}
	}
	n := 0
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		for _, e := range events {
			ctxJSON := e.Context
			if len(ctxJSON) == 0 {
				ctxJSON = json.RawMessage("{}")
			}
			added, err := q.AppAudit(ctx, db.AppAuditParams{ID: e.ID, At: e.At, App: app, ActorID: e.ActorID, Action: e.Action,
				ResourceType: e.ResourceType, ResourceID: e.ResourceID, ResourceName: e.ResourceName, Context: ctxJSON})
			if err != nil {
				return err
			}
			n += int(added)
		}
		return nil
	})
	return n, err
}
