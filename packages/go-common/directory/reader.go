package directory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Schema is what a product's migrations create for its copy, in its own database:
//
//	CREATE TABLE directory_copy (entity text NOT NULL, id text NOT NULL, data jsonb NOT NULL, PRIMARY KEY (entity, id));
//	CREATE TABLE directory_cursor (only_row boolean PRIMARY KEY DEFAULT true CHECK (only_row), next bigint NOT NULL, read_at timestamptz NOT NULL);
//
// The product's app role needs SELECT, INSERT, UPDATE and DELETE on both.
const Schema = `CREATE TABLE directory_copy (entity text NOT NULL, id text NOT NULL, data jsonb NOT NULL, PRIMARY KEY (entity, id));
CREATE TABLE directory_cursor (only_row boolean PRIMARY KEY DEFAULT true CHECK (only_row), next bigint NOT NULL, read_at timestamptz NOT NULL);`

// Reader follows Admin's feed into a Copy and the product's database.
type Reader struct {
	Copy   *Copy
	Pool   *pgxpool.Pool
	Feed   string // Admin's internal address, e.g. http://admin:8082
	Secret string // the product's own secret for the feed
	Every  time.Duration
	Client *http.Client

	mu     sync.Mutex
	loaded bool      // the copy holds what the database held, or what Admin sent
	readAt time.Time // the last time Admin answered
	next   int64
}

// Ready says whether the copy can be used to decide. A product refuses requests until it is: an empty copy would
// let nobody in, which is safe, but it would also say that every app and person is unknown.
func (r *Reader) Ready() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.loaded
}

// ReadAt is when Admin last answered. A product shows how old its copy is when that is long ago.
func (r *Reader) ReadAt() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.readAt
}

// Load reads the copy the product kept, so that it can decide at once after a restart, Admin down or not.
func (r *Reader) Load(ctx context.Context) error {
	rows, err := r.Pool.Query(ctx, `SELECT entity, id, data FROM directory_copy`)
	if err != nil {
		return err
	}
	var changes []Change
	for rows.Next() {
		var ch Change
		if err := rows.Scan(&ch.Entity, &ch.ID, &ch.Data); err != nil {
			return err
		}
		changes = append(changes, ch)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := r.Copy.Apply(changes); err != nil {
		return err
	}
	var next int64
	var at time.Time
	err = r.Pool.QueryRow(ctx, `SELECT next, read_at FROM directory_cursor`).Scan(&next, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // never read: the first answer from Admin makes it ready
	} else if err != nil {
		return err
	}
	r.mu.Lock()
	r.next, r.readAt, r.loaded = next, at, true
	r.mu.Unlock()
	return nil
}

type page struct {
	Changes []Change `json:"changes"`
	Next    int64    `json:"next"`
	More    bool     `json:"more"`
}

// Step asks Admin once for what changed, keeps it and applies it. It reports whether there is more to read.
func (r *Reader) Step(ctx context.Context) (bool, error) {
	r.mu.Lock()
	after := r.next
	r.mu.Unlock()
	u := strings.TrimRight(r.Feed, "/") + "/internal/v1/directory/changes?" + url.Values{"after": {strconv.FormatInt(after, 10)}, "limit": {"1000"}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+r.Secret)
	client := r.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return false, fmt.Errorf("directory feed: %s", res.Status)
	}
	var p page
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<20)).Decode(&p); err != nil {
		return false, err
	}
	now := time.Now().UTC()
	tx, err := r.Pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	for _, ch := range p.Changes {
		if isNull(ch.Data) {
			_, err = tx.Exec(ctx, `DELETE FROM directory_copy WHERE entity = $1 AND id = $2`, ch.Entity, ch.ID)
		} else {
			_, err = tx.Exec(ctx, `INSERT INTO directory_copy (entity, id, data) VALUES ($1, $2, $3)
				ON CONFLICT (entity, id) DO UPDATE SET data = excluded.data`, ch.Entity, ch.ID, []byte(ch.Data))
		}
		if err != nil {
			return false, err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO directory_cursor (next, read_at) VALUES ($1, $2)
		ON CONFLICT (only_row) DO UPDATE SET next = excluded.next, read_at = excluded.read_at`, p.Next, now); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	if err := r.Copy.Apply(p.Changes); err != nil {
		return false, err
	}
	r.mu.Lock()
	r.next, r.readAt = p.Next, now
	// Ready once everything that existed has been read.
	if !p.More {
		r.loaded = true
	}
	r.mu.Unlock()
	return p.More, nil
}

// Run follows the feed until ctx ends. Failures are logged and retried; the copy stays as it was meanwhile.
func (r *Reader) Run(ctx context.Context) {
	every := r.Every
	if every == 0 {
		every = 3 * time.Second
	}
	wait := time.Duration(0)
	failing := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		more, err := r.Step(ctx)
		switch {
		case err != nil && ctx.Err() == nil:
			if !failing {
				slog.WarnContext(ctx, "the directory feed can't be read; deciding from the copy", "error", err)
			}
			failing, wait = true, min(max(2*wait, every), time.Minute)
		case more:
			failing, wait = false, 0
		default:
			if failing {
				slog.InfoContext(ctx, "the directory feed answers again")
			}
			failing, wait = false, every
		}
	}
}
