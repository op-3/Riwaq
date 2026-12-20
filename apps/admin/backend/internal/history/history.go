// Package history reads the installation's metrics back from Prometheus for Admin's Health and Metrics pages.
// Prometheus is on the private metrics network; nothing here is sent anywhere else. A figure Prometheus does not
// have is reported as missing, never as zero or as "up".
package history

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"riwaq/admin/internal/authz"
	"riwaq/common/httpx"
)

// Client asks Prometheus. URL empty: this installation keeps no history.
type Client struct {
	URL  string
	HTTP *http.Client
	Now  func() time.Time
}

// Bars is how many intervals the Health page shows for each service, over the last 24 hours.
const Bars = 16

// Health is each service's last 24 hours, and the apps' median response times over the last hour.
type Health struct {
	Available bool                  `json:"available"` // Prometheus answered
	From      time.Time             `json:"from"`
	Services  map[string][]*float64 `json:"services"` // per service, Bars shares of time it ran; null: not measured
	Median    map[string]float64    `json:"median"`   // per app, seconds
}

// Series is a measured value over time; gaps stay gaps.
type Series []Point

type Point struct {
	At    time.Time `json:"at"`
	Value float64   `json:"value"`
}

// Metrics is the server's load over a period.
type Metrics struct {
	Available   bool      `json:"available"`
	From        time.Time `json:"from"`
	StepSeconds int       `json:"stepSeconds"`
	CPU         Series    `json:"cpu"`         // share in use
	MemoryUsed  Series    `json:"memoryUsed"`  // bytes
	MemoryTotal *float64  `json:"memoryTotal"` // bytes, latest
	DiskUsed    Series    `json:"diskUsed"`    // bytes
	DiskTotal   *float64  `json:"diskTotal"`
	Network     Series    `json:"network"` // bytes a second, in and out
}

// Ranges are the periods the Metrics page offers.
var Ranges = map[string]time.Duration{"24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour, "90d": 90 * 24 * time.Hour}

func may(a *authz.Actor) error {
	r, err := a.Can("monitoring", authz.View)
	if err != nil {
		return err
	}
	if !r.All {
		return httpx.ErrForbidden
	}
	return nil
}

func (c *Client) now() time.Time {
	if c != nil && c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

type sample struct {
	Metric map[string]string `json:"metric"`
	Values [][2]any          `json:"values"` // range
	Value  [2]any            `json:"value"`  // instant
}

// ask runs one query: a range query when step > 0.
func (c *Client) ask(ctx context.Context, query string, from, to time.Time, step time.Duration) ([]sample, error) {
	q := url.Values{"query": {query}}
	path := "/api/v1/query"
	if step > 0 {
		path = "/api/v1/query_range"
		q.Set("start", strconv.FormatInt(from.Unix(), 10))
		q.Set("end", strconv.FormatInt(to.Unix(), 10))
		q.Set("step", strconv.Itoa(int(step.Seconds())))
	} else {
		q.Set("time", strconv.FormatInt(to.Unix(), 10))
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL+path+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var body struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			Result []sample `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, res.Body, 16<<20)).Decode(&body); err != nil {
		return nil, fmt.Errorf("prometheus: %w", err)
	}
	if body.Status != "success" {
		return nil, fmt.Errorf("prometheus: %s", body.Error)
	}
	return body.Data.Result, nil
}

func number(v any) (time.Time, float64, bool) {
	at, ok1 := v.([2]any)[0].(float64)
	s, ok2 := v.([2]any)[1].(string)
	if !ok1 || !ok2 {
		return time.Time{}, 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return time.Time{}, 0, false
	}
	return time.Unix(int64(at), 0).UTC(), f, true
}

func points(s sample) Series {
	out := Series{}
	for _, v := range s.Values {
		if at, f, ok := number([2]any(v)); ok {
			out = append(out, Point{At: at, Value: f})
		}
	}
	return out
}

// Health reads each service's last 24 hours.
func (c *Client) Health(ctx context.Context, a *authz.Actor) (Health, error) {
	if err := may(a); err != nil {
		return Health{}, err
	}
	step := 24 * time.Hour / Bars
	to := c.now().Truncate(time.Minute)
	from := to.Add(-step * (Bars - 1))
	out := Health{From: from.Add(-step), Services: map[string][]*float64{}, Median: map[string]float64{}}
	if c == nil || c.URL == "" {
		return out, nil
	}
	ups, err := c.ask(ctx, fmt.Sprintf("avg by (service) (avg_over_time(riwaq_service_up[%ds]))", int(step.Seconds())), from, to, step)
	if err != nil {
		return out, nil // not answering: the page says history is not available
	}
	out.Available = true
	for _, s := range ups {
		bars := make([]*float64, Bars)
		for _, p := range points(s) {
			if i := int(p.At.Sub(from) / step); i >= 0 && i < Bars {
				v := p.Value
				bars[i] = &v
			}
		}
		out.Services[s.Metric["service"]] = bars
	}
	medians, err := c.ask(ctx, `histogram_quantile(0.5, sum by (app, le) (rate(riwaq_http_request_seconds_bucket{job="riwaq"}[1h])))`, to, to, 0)
	if err == nil {
		for _, s := range medians {
			if _, f, ok := number(s.Value); ok {
				out.Median[s.Metric["app"]] = f
			}
		}
	}
	return out, nil
}

var errRange = httpx.Invalid(map[string]string{"range": "unknown"})

// Metrics reads the server's load over the period named: 24h, 7d, 30d or 90d, in about 120 steps.
func (c *Client) Metrics(ctx context.Context, a *authz.Actor, period string) (Metrics, error) {
	if err := may(a); err != nil {
		return Metrics{}, err
	}
	span, ok := Ranges[period]
	if !ok {
		return Metrics{}, errRange
	}
	step := span / 120
	to := c.now().Truncate(time.Minute)
	from := to.Add(-span)
	out := Metrics{From: from, StepSeconds: int(step.Seconds()), CPU: Series{}, MemoryUsed: Series{}, DiskUsed: Series{}, Network: Series{}}
	if c == nil || c.URL == "" {
		return out, nil
	}
	w := int(step.Seconds())
	queries := []struct {
		q    string
		into *Series
	}{
		{fmt.Sprintf("avg_over_time(riwaq_host_cpu_used_ratio[%ds])", w), &out.CPU},
		{fmt.Sprintf("avg_over_time(riwaq_host_memory_total_bytes[%ds]) - avg_over_time(riwaq_host_memory_available_bytes[%ds])", w, w), &out.MemoryUsed},
		{fmt.Sprintf("avg_over_time(riwaq_host_disk_total_bytes[%ds]) - avg_over_time(riwaq_host_disk_available_bytes[%ds])", w, w), &out.DiskUsed},
		{fmt.Sprintf("avg_over_time(riwaq_host_network_receive_bytes_per_second[%ds]) + avg_over_time(riwaq_host_network_transmit_bytes_per_second[%ds])", w, w), &out.Network},
	}
	for i, x := range queries {
		res, err := c.ask(ctx, x.q, from, to, step)
		if err != nil {
			if i == 0 {
				return out, nil // Prometheus not answering
			}
			return out, errors.Join(errors.New("prometheus stopped answering"), err)
		}
		out.Available = true
		if len(res) > 0 {
			*x.into = points(res[0])
		}
	}
	latest := func(q string) *float64 {
		res, err := c.ask(ctx, q, to, to, 0)
		if err != nil || len(res) == 0 {
			return nil
		}
		if _, f, ok := number(res[0].Value); ok {
			return &f
		}
		return nil
	}
	out.MemoryTotal = latest("last_over_time(riwaq_host_memory_total_bytes[1h])")
	out.DiskTotal = latest("last_over_time(riwaq_host_disk_total_bytes[1h])")
	return out, nil
}
