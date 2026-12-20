// Package drivereport asks Drive, on its private listener, for the figures Admin's Drive pages show. Admin never
// reads Drive's database; what it gets are names, sizes and counts, and nothing that opens a file.
package drivereport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"riwaq/admin/internal/authz"
	"riwaq/common/httpx"
)

// Client reaches Drive. Nil when Drive is not installed.
type Client struct {
	URL    string // Drive's private listener, such as http://drive:8090
	Secret string // the secret Drive reads the directory with, which Drive also checks here
	HTTP   *http.Client
}

var (
	ErrAbsent      = httpx.E(http.StatusConflict, "drive_absent", "Riwaq Drive is not installed.")
	ErrUnreachable = httpx.E(http.StatusServiceUnavailable, "drive_unreachable", "Riwaq Drive did not answer. Its figures can't be shown until it does.")
)

// Report returns Drive's figures as Drive gave them, to someone who may see Drive's administration everywhere.
func (c *Client) Report(ctx context.Context, a *authz.Actor) (json.RawMessage, error) {
	if r, err := a.Can("drive", authz.View); err != nil {
		return nil, err
	} else if !r.All {
		return nil, httpx.ErrForbidden
	}
	if c == nil || c.URL == "" || c.Secret == "" {
		return nil, ErrAbsent
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.URL, "/")+"/internal/v1/report", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Secret)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, ErrUnreachable
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, ErrUnreachable
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return nil, ErrUnreachable
	}
	if !json.Valid(b) {
		return nil, errors.New("drive: the report is not JSON")
	}
	return b, nil
}
