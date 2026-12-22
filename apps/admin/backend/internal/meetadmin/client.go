// Package meetadmin is Admin's side of Riwaq Meet. Admin decides which administrator may do what and records it; Meet,
// on its private listener, checks the values, applies them and gives the figures. Admin never reads Meet's database.
package meetadmin

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"riwaq/admin/internal/authz"
	"riwaq/common/httpx"
)

// Client reaches Meet. Nil when Meet is not installed.
type Client struct {
	URL    string // Meet's private listener, such as http://meet:8090
	Secret string // the secret Meet reads the directory with, which Meet also checks here
	HTTP   *http.Client
}

var (
	ErrAbsent      = httpx.E(http.StatusConflict, "meet_absent", "Riwaq Meet is not installed.")
	ErrUnreachable = httpx.E(http.StatusServiceUnavailable, "meet_unreachable", "Riwaq Meet did not answer.")
)

// Call makes one request for an administrator who was already authorized. Meet's refusals come back as they are.
func (c *Client) Call(ctx context.Context, a *authz.Actor, method, path string, body json.RawMessage) (json.RawMessage, error) {
	if c == nil || c.URL == "" || c.Secret == "" {
		return nil, ErrAbsent
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var in io.Reader
	if body != nil {
		in = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.URL, "/")+"/internal/v1"+path, in)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Secret)
	if a != nil && !a.Key {
		req.Header.Set("X-Riwaq-Actor", a.ID.String())
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, ErrUnreachable
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return nil, ErrUnreachable
	}
	switch {
	case res.StatusCode < 300:
		if len(b) > 0 && !json.Valid(b) {
			return nil, ErrUnreachable
		}
		return b, nil
	case res.StatusCode == http.StatusUnauthorized: // the secrets don't match: nothing the administrator did
		return nil, ErrUnreachable
	}
	var e httpx.Error
	if json.Unmarshal(b, &e) != nil || e.Code == "" {
		return nil, ErrUnreachable
	}
	e.Status = res.StatusCode
	return nil, &e
}
