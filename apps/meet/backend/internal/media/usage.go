package media

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Usage is what a media server's own figures say, over the time between the last two readings.
type Usage struct {
	At          time.Time `json:"at"`
	CPUPct      float64   `json:"cpuPct"` // of all the processors LiveKit may use
	MemoryBytes int64     `json:"memoryBytes"`
	InBps       int64     `json:"inBps"`
	OutBps      int64     `json:"outBps"`
}

// peoplePerCPU is how many people in meetings the built-in server is set to take for each of its processors, until an
// administrator sets another number. Measured with tests/media/load on a laptop's processor (i7-1265U): meetings of
// ten in which everyone sends a 400 kbit/s camera used one processor for every twelve people, with nothing lost. Half
// of that leaves room for the rest of Riwaq on the same server and for meetings that need more.
const peoplePerCPU = 6

// PeopleFor is the built-in server's capacity on a machine with so many processors.
func PeopleFor(cpus int) int { return max(1, cpus) * peoplePerCPU }

// counters are the figures read once: totals since the server started.
type counters struct {
	at              time.Time
	started         float64
	cpu, in, out    float64
	memory, threads float64
}

// readCounters reads LiveKit's Prometheus page. LiveKit gives no machine-wide figures, only its own process's.
func readCounters(ctx context.Context, c *http.Client, url string, now time.Time) (counters, error) {
	r := counters{at: now}
	ctx, cancel := context.WithTimeout(ctx, checkWithin)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return r, err
	}
	if c == nil {
		c = http.DefaultClient
	}
	res, err := c.Do(req)
	if err != nil {
		return r, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return r, fmt.Errorf("figures: %d", res.StatusCode)
	}
	want := map[string]*float64{"process_cpu_seconds_total": &r.cpu, "process_resident_memory_bytes": &r.memory, "go_sched_gomaxprocs_threads": &r.threads,
		"process_network_receive_bytes_total": &r.in, "process_network_transmit_bytes_total": &r.out, "process_start_time_seconds": &r.started}
	found := 0
	lines := bufio.NewScanner(io.LimitReader(res.Body, 4<<20))
	for lines.Scan() {
		name, value, ok := strings.Cut(lines.Text(), " ")
		if to := want[name]; ok && to != nil {
			if *to, err = strconv.ParseFloat(value, 64); err != nil {
				return r, err
			}
			found++
		}
	}
	if err := lines.Err(); err != nil {
		return r, err
	}
	if found != len(want) || r.threads < 1 {
		return r, fmt.Errorf("figures: this is not a LiveKit server's page")
	}
	return r, nil
}

// since turns two readings into what the server used between them; nothing when it restarted meanwhile.
func (r counters) since(before counters) *Usage {
	s := r.at.Sub(before.at).Seconds()
	if before.at.IsZero() || s <= 0 || r.started != before.started || r.cpu < before.cpu || r.in < before.in || r.out < before.out {
		return nil
	}
	return &Usage{At: r.at, CPUPct: min(100, (r.cpu-before.cpu)/s/r.threads*100), MemoryBytes: int64(r.memory),
		InBps: int64((r.in - before.in) * 8 / s), OutBps: int64((r.out - before.out) * 8 / s)}
}

// WatchUsage reads every server's figures every so often, until ctx ends.
func (p *Placement) WatchUsage(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		p.measure(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (p *Placement) measure(ctx context.Context) {
	type target struct {
		id, url string
		http    *http.Client
	}
	p.mu.Lock()
	var ts []target
	for id, n := range p.nodes {
		if n.cfg.Metrics != "" && n.cfg.State != Disabled {
			ts = append(ts, target{id, n.cfg.Metrics, n.cfg.HTTP})
		}
	}
	p.mu.Unlock()
	done := make(chan struct{}, len(ts))
	for _, t := range ts {
		go func() {
			defer func() { done <- struct{}{} }()
			now, err := readCounters(ctx, t.http, t.url, time.Now())
			p.mu.Lock()
			defer p.mu.Unlock()
			n := p.nodes[t.id]
			if n == nil {
				return
			}
			if err != nil {
				// A figure that can't be read is not shown as the last one that could.
				n.health.Usage, n.counters = nil, counters{}
				return
			}
			n.health.Usage, n.counters = now.since(n.counters), now
		}()
	}
	for range ts {
		<-done
	}
}
