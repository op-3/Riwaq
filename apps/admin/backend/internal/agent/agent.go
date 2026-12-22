// Package agent is Admin's side of its contract with Riwaq Agent. Admin decides who may ask;
// the Agent decides what can be done. Admin never sees Docker.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"riwaq/agent/release"
	"riwaq/common/httpx"
)

var (
	// ErrAbsent: this installation was started without an Agent (a development machine).
	ErrAbsent      = httpx.E(http.StatusServiceUnavailable, "agent_absent", "This installation runs without Riwaq Agent.")
	ErrUnreachable = httpx.E(http.StatusServiceUnavailable, "agent_unreachable", "Riwaq Agent is not answering.")
)

type Service struct {
	Name        string    `json:"name"`
	State       string    `json:"state"`
	Health      string    `json:"health"`
	Since       time.Time `json:"since"`
	Restarts    int       `json:"restarts"`
	Image       string    `json:"image"`
	ImageID     string    `json:"imageId"`
	ExitCode    *int      `json:"exitCode"`
	RestartWith []string  `json:"restartWith"`
}

type Resources struct {
	At  time.Time `json:"at"`
	CPU *struct {
		UsedPercent float64 `json:"usedPercent"`
		Cores       int     `json:"cores"`
	} `json:"cpu"`
	Memory *struct {
		TotalBytes     uint64 `json:"totalBytes"`
		AvailableBytes uint64 `json:"availableBytes"`
	} `json:"memory"`
	Disk *struct {
		TotalBytes     uint64 `json:"totalBytes"`
		AvailableBytes uint64 `json:"availableBytes"`
	} `json:"disk"`
	Network *struct {
		ReceivedBytesPerSecond uint64 `json:"receivedBytesPerSecond"`
		SentBytesPerSecond     uint64 `json:"sentBytesPerSecond"`
	} `json:"network"`
}

type Actor struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Step struct {
	Name      string     `json:"name"`
	State     string     `json:"state"`
	Detail    string     `json:"detail,omitempty"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
}

type Line struct {
	At    time.Time `json:"at"`
	Level string    `json:"level"`
	Text  string    `json:"text"`
}

type Operation struct {
	ID      string            `json:"id"`
	Kind    string            `json:"kind"`
	Params  map[string]string `json:"params"`
	Actor   Actor             `json:"actor"`
	State   string            `json:"state"`
	Steps   []Step            `json:"steps"`
	Failure *struct {
		Code   string `json:"code"`
		Detail string `json:"detail"`
	} `json:"failure,omitempty"`
	RetryOf   string     `json:"retryOf,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
	Log       []Line     `json:"log"`
}

type Status struct {
	Version   string     `json:"version"`
	Name      string     `json:"name"`
	StartedAt time.Time  `json:"startedAt"`
	Running   *Operation `json:"running"`
	Release   *Installed `json:"release"`
}

// Component is one image of the installed release: its version, content ID and download size.
type Component struct {
	Version string `json:"version"`
	ID      string `json:"id"`
	Size    int64  `json:"size"`
}

// Installed is the installed release as the Agent reads it from the installation.
type Installed struct {
	Version      string               `json:"version"`
	Channel      string               `json:"channel"`
	Published    time.Time            `json:"published"`
	Commit       string               `json:"commit"`
	Components   map[string]Component `json:"components"`
	Requirements release.Requirements `json:"requirements"`
	// The products this release can install (Application Center). Its signature was checked when it was
	// installed, and the Agent checks it again before it installs one.
	Catalog []release.App `json:"catalog"`
	// The products and optional parts that are installed. Agents before 0.2 don't say.
	Apps []string `json:"apps"`
}

type Client struct {
	http      *http.Client
	tokenFile string
}

// New returns nil when no socket is configured: every call then answers ErrAbsent.
func New(socket, tokenFile string) *Client {
	if socket == "" {
		return nil
	}
	return &Client{tokenFile: tokenFile, http: &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{
		MaxIdleConns: 4, IdleConnTimeout: time.Minute,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", socket)
		}}}}
}

func (c *Client) do(ctx context.Context, method, path string, body, into any) error {
	if c == nil {
		return ErrAbsent
	}
	// Read each time: the installer may replace the secret, and it must never sit in the environment.
	token, err := os.ReadFile(c.tokenFile)
	if err != nil {
		slog.ErrorContext(ctx, "the Agent's secret can't be read", "error", err)
		return ErrUnreachable
	}
	var send io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		send = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://agent"+path, send)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	res, err := c.http.Do(req)
	if err != nil {
		slog.WarnContext(ctx, "the Agent is not answering", "error", err)
		return ErrUnreachable
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return ErrUnreachable
	}
	if res.StatusCode >= 300 {
		var p struct{ Code, Detail, Operation string }
		_ = json.Unmarshal(raw, &p)
		switch res.StatusCode {
		case http.StatusNotFound:
			return httpx.ErrNotFound
		case http.StatusConflict, http.StatusUnprocessableEntity:
			// The Agent's refusals are written for an administrator and carry nothing of its insides.
			e := httpx.E(res.StatusCode, "agent_"+p.Code, p.Detail)
			if p.Operation != "" {
				e.Fields = map[string]string{"operation": p.Operation}
			}
			return e
		}
		slog.ErrorContext(ctx, "the Agent refused Admin", "status", res.StatusCode, "code", p.Code)
		return ErrUnreachable
	}
	if into != nil {
		return json.Unmarshal(raw, into)
	}
	return nil
}

func (c *Client) Status(ctx context.Context) (Status, error) {
	var out Status
	return out, c.do(ctx, http.MethodGet, "/v1/status", nil, &out)
}

func (c *Client) Services(ctx context.Context) ([]Service, time.Time, error) {
	var out struct {
		Services  []Service `json:"services"`
		CheckedAt time.Time `json:"checkedAt"`
	}
	err := c.do(ctx, http.MethodGet, "/v1/services", nil, &out)
	return out.Services, out.CheckedAt, err
}

func (c *Client) Resources(ctx context.Context) (Resources, error) {
	var out Resources
	return out, c.do(ctx, http.MethodGet, "/v1/resources", nil, &out)
}

func (c *Client) Operations(ctx context.Context, kind, before string, limit int) ([]Operation, error) {
	var out struct {
		Operations []Operation `json:"operations"`
	}
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if kind != "" {
		q.Set("kind", kind)
	}
	if before != "" {
		q.Set("before", before)
	}
	return out.Operations, c.do(ctx, http.MethodGet, "/v1/operations?"+q.Encode(), nil, &out)
}

func (c *Client) Operation(ctx context.Context, id string) (Operation, error) {
	var out Operation
	return out, c.do(ctx, http.MethodGet, "/v1/operations/"+url.PathEscape(id), nil, &out)
}

// Start asks for an operation. key makes the request safe to repeat: the same key never starts a second one.
func (c *Client) Start(ctx context.Context, kind string, params map[string]string, key uuid.UUID, by Actor) (Operation, error) {
	var out Operation
	return out, c.do(ctx, http.MethodPost, "/v1/operations", map[string]any{"kind": kind, "params": params, "key": key.String(), "actor": by}, &out)
}

func (c *Client) Retry(ctx context.Context, id string, key uuid.UUID, by Actor) (Operation, error) {
	var out Operation
	return out, c.do(ctx, http.MethodPost, "/v1/operations/"+url.PathEscape(id)+"/retry", map[string]any{"key": key.String(), "actor": by}, &out)
}
