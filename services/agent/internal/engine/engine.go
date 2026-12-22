// Package engine is the Agent's only door to Docker. It speaks the Engine API with a fixed set of requests and
// sees one Compose project: this installation's. Every other container on the server is outside its reach.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	projectLabel = "com.docker.compose.project"
	serviceLabel = "com.docker.compose.service"
)

// ErrUnknown is returned for a service that is not in this installation.
var ErrUnknown = errors.New("engine: no such service in this installation")

var (
	projectName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	containerID = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Service is one managed container as Docker reports it.
type Service struct {
	Name     string    `json:"name"`     // the Compose service name
	State    string    `json:"state"`    // running, starting, unhealthy, stopped
	Health   string    `json:"health"`   // healthy, unhealthy, starting, or "" when the service has no check
	Since    time.Time `json:"since"`    // when it last started, or stopped
	Restarts int       `json:"restarts"` // by Docker's restart policy
	Image    string    `json:"image"`    // as deployed
	ImageID  string    `json:"imageId"`  // what actually runs
	ExitCode *int      `json:"exitCode"` // when stopped
	// RestartWith names the services this one is declared to be restarted with, by Compose's
	// depends_on: {<service>: {restart: true}}. It is how a service that can't recover from a restart of what it
	// depends on says so.
	RestartWith []string `json:"restartWith,omitempty"`
	container   string   // never leaves the Agent
}

type Client struct {
	http    *http.Client
	stream  *http.Client // no idle connections: pulls, loads and logs can take long and hold one
	dial    func(ctx context.Context, _, _ string) (net.Conn, error)
	project string
}

// New connects to the Docker socket. project is the Compose project of this installation.
func New(socket, project string) (*Client, error) {
	if !projectName.MatchString(project) {
		return nil, fmt.Errorf("engine: %q is not a Compose project name", project)
	}
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", socket)
	}
	return &Client{project: project, dial: dial, http: &http.Client{Transport: &http.Transport{DialContext: dial, MaxIdleConns: 4, IdleConnTimeout: time.Minute}},
		stream: &http.Client{Transport: &http.Transport{DialContext: dial, DisableKeepAlives: true}}}, nil
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, into any) error {
	u := "http://docker" + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		return err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("engine: docker is not answering: %w", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	// 304: the container was already in the wanted state.
	if res.StatusCode >= 300 && res.StatusCode != http.StatusNotModified {
		var e struct{ Message string }
		_ = json.Unmarshal(body, &e)
		return fmt.Errorf("engine: docker answered %d: %s", res.StatusCode, e.Message)
	}
	if into != nil {
		return json.Unmarshal(body, into)
	}
	return nil
}

const dependsLabel = "com.docker.compose.depends_on"

// crashLoop is how many times Docker has started a service again by itself before "starting" is no longer believed.
const crashLoop = 3

// restartWith reads Compose's record of depends_on: "postgres:service_healthy:true,valkey:service_started:false",
// the last field saying whether the service is restarted with that dependency.
func restartWith(label string) []string {
	var out []string
	for _, d := range strings.Split(label, ",") {
		if f := strings.Split(strings.TrimSpace(d), ":"); len(f) == 3 && f[2] == "true" && f[0] != "" {
			out = append(out, f[0])
		}
	}
	return out
}

// stateOf is a service's state in Riwaq's words, from Docker's status, its health check and how often Docker started it
// again by itself. A service that stops after each start is not on its way up, however fresh the present try is.
func stateOf(status, health string, restarts int) string {
	switch {
	case status != "running" && status != "restarting":
		return "stopped"
	case status == "restarting" || health == "starting":
		if restarts >= crashLoop {
			return "unhealthy"
		}
		return "starting"
	case health == "unhealthy":
		return "unhealthy"
	}
	return "running"
}

// Services lists this installation's containers, by service name.
func (c *Client) Services(ctx context.Context) ([]Service, error) {
	filter, _ := json.Marshal(map[string][]string{"label": {projectLabel + "=" + c.project}})
	var listed []struct {
		ID     string `json:"Id"`
		Labels map[string]string
	}
	if err := c.do(ctx, http.MethodGet, "/containers/json", url.Values{"all": {"1"}, "filters": {string(filter)}}, &listed); err != nil {
		return nil, err
	}
	out := make([]Service, 0, len(listed))
	for _, l := range listed {
		// The filter is the boundary; the label is checked again in case a daemon ignores a filter it does not know.
		if l.Labels[projectLabel] != c.project || l.Labels[serviceLabel] == "" || !containerID.MatchString(l.ID) {
			continue
		}
		var d struct {
			Image        string
			RestartCount int
			Config       struct{ Image string }
			State        struct {
				Status, StartedAt, FinishedAt string
				ExitCode                      int
				Health                        *struct{ Status string }
			}
		}
		if err := c.do(ctx, http.MethodGet, "/containers/"+l.ID+"/json", nil, &d); err != nil {
			return nil, err
		}
		s := Service{Name: l.Labels[serviceLabel], Restarts: d.RestartCount, Image: d.Config.Image, ImageID: d.Image, container: l.ID}
		s.RestartWith = restartWith(l.Labels[dependsLabel])
		if d.State.Health != nil {
			s.Health = d.State.Health.Status
		}
		if s.State = stateOf(d.State.Status, s.Health, d.RestartCount); s.State == "stopped" {
			s.Since, _ = time.Parse(time.RFC3339Nano, d.State.FinishedAt)
			code := d.State.ExitCode
			s.ExitCode = &code
		}
		if s.Since.IsZero() || s.State != "stopped" {
			s.Since, _ = time.Parse(time.RFC3339Nano, d.State.StartedAt)
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Service finds one service of this installation by its name. A caller never names a container.
func (c *Client) Service(ctx context.Context, name string) (Service, error) {
	all, err := c.Services(ctx)
	if err != nil {
		return Service{}, err
	}
	for _, s := range all {
		if s.Name == name {
			return s, nil
		}
	}
	return Service{}, ErrUnknown
}

// Stop asks the service to stop and gives it the time to finish what it is doing.
func (c *Client) Stop(ctx context.Context, name string, grace time.Duration) error {
	s, err := c.Service(ctx, name)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodPost, "/containers/"+s.container+"/stop", url.Values{"t": {strconv.Itoa(int(grace.Seconds()))}}, nil)
}

// Remove deletes a stopped service's container. Its volumes stay.
func (c *Client) Remove(ctx context.Context, name string) error {
	s, err := c.Service(ctx, name)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodDelete, "/containers/"+s.container, nil, nil)
}

func (c *Client) Start(ctx context.Context, name string) error {
	s, err := c.Service(ctx, name)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodPost, "/containers/"+s.container+"/start", nil, nil)
}

// Ping tells whether Docker answers.
func (c *Client) Ping(ctx context.Context) error {
	return c.do(ctx, http.MethodGet, "/_ping", nil, nil)
}
