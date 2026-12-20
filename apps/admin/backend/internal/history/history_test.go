package history

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/testdb"
)

func TestHistory(t *testing.T) {
	ctx, pool := context.Background(), testdb.New(t)
	actor := func(email, role string) *authz.Actor {
		return testdb.Actor(t, pool, authz.Actor{ID: testdb.Admin(t, pool, email, role, nil), Name: "Tester", AuthTime: time.Now()})
	}
	root, nobody := actor("root@x.example", "super_admin"), actor("people@x.example", "user_admin")
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	step := 24 * time.Hour / Bars
	from := now.Add(-step * (Bars - 1))

	var asked []string
	prom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		asked = append(asked, r.URL.Path+" "+q)
		res := []map[string]any{}
		switch {
		case strings.Contains(q, "riwaq_service_up"):
			// postgres measured in the first and the last interval only, and down for half of the last one.
			res = append(res, map[string]any{"metric": map[string]string{"service": "postgres"}, "values": [][2]any{
				{float64(from.Unix()), "1"}, {float64(now.Unix()), "0.5"}}})
		case strings.Contains(q, "histogram_quantile"):
			res = append(res, map[string]any{"metric": map[string]string{"app": "admin"}, "value": [2]any{float64(now.Unix()), "0.012"}},
				map[string]any{"metric": map[string]string{"app": "drive"}, "value": [2]any{float64(now.Unix()), "NaN"}})
		case strings.Contains(q, "cpu_used_ratio"):
			res = append(res, map[string]any{"metric": map[string]string{}, "values": [][2]any{{float64(now.Add(-time.Hour).Unix()), "0.41"}}})
		case strings.Contains(q, "last_over_time(riwaq_host_memory_total_bytes"):
			res = append(res, map[string]any{"metric": map[string]string{}, "value": [2]any{float64(now.Unix()), "68719476736"}})
		}
		json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": res}})
	}))
	defer prom.Close()
	c := &Client{URL: prom.URL, Now: func() time.Time { return now }}

	if _, err := c.Health(ctx, nobody); err == nil {
		t.Fatal("someone without monitoring read the history")
	}
	h, err := c.Health(ctx, root)
	if err != nil || !h.Available {
		t.Fatal(h, err)
	}
	pg := h.Services["postgres"]
	if len(pg) != Bars || pg[0] == nil || *pg[0] != 1 || pg[Bars-1] == nil || *pg[Bars-1] != 0.5 || pg[1] != nil {
		t.Fatalf("bars: %v", pg)
	}
	// A median that Prometheus can't compute is left out, not sent as zero.
	if h.Median["admin"] != 0.012 || len(h.Median) != 1 {
		t.Fatalf("medians: %v", h.Median)
	}

	if _, err := c.Metrics(ctx, root, "1y"); err == nil {
		t.Fatal("an unknown range was accepted")
	}
	m, err := c.Metrics(ctx, root, "7d")
	if err != nil || !m.Available || len(m.CPU) != 1 || m.CPU[0].Value != 0.41 || m.MemoryTotal == nil || m.DiskTotal != nil || len(m.Network) != 0 {
		t.Fatalf("metrics: %+v %v", m, err)
	}
	if m.StepSeconds != int((7 * 24 * time.Hour / 120).Seconds()) {
		t.Fatalf("step %d", m.StepSeconds)
	}

	// Without Prometheus: nothing is claimed.
	prom.Close()
	if h, err := c.Health(ctx, root); err != nil || h.Available || len(h.Services) != 0 {
		t.Fatalf("down: %+v %v", h, err)
	}
	if h, err := (*Client)(nil).Health(ctx, root); err != nil || h.Available {
		t.Fatalf("none: %+v %v", h, err)
	}
}
