// Package host measures the server the Agent runs on: processor, memory, network and disk. The numbers are the
// whole server's, read from its /proc (mounted read-only into the Agent) and from the installation's file system.
package host

import (
	"bufio"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Resources is one reading. A part that could not be measured is nil, and the caller says so.
type Resources struct {
	At      time.Time `json:"at"`
	CPU     *CPU      `json:"cpu"`
	Memory  *Memory   `json:"memory"`
	Disk    *Disk     `json:"disk"`
	Network *Network  `json:"network"`
}

type CPU struct {
	UsedPercent float64 `json:"usedPercent"` // over the last interval
	Cores       int     `json:"cores"`
}

type Memory struct {
	TotalBytes     uint64 `json:"totalBytes"`
	AvailableBytes uint64 `json:"availableBytes"`
}

type Disk struct {
	TotalBytes     uint64 `json:"totalBytes"`
	AvailableBytes uint64 `json:"availableBytes"` // to an ordinary process
}

type Network struct {
	ReceivedBytesPerSecond uint64 `json:"receivedBytesPerSecond"`
	SentBytesPerSecond     uint64 `json:"sentBytesPerSecond"`
}

type Sampler struct {
	proc, disk string
	every      time.Duration

	mu   sync.Mutex
	last Resources
}

// New prepares a sampler. proc is the server's /proc; disk is a path on the file system that holds Riwaq's data.
func New(proc, disk string, every time.Duration) *Sampler {
	return &Sampler{proc: proc, disk: disk, every: every}
}

// Latest is the most recent reading. Before the second sample, processor and network use are not known.
func (s *Sampler) Latest() Resources {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

type counters struct {
	at           time.Time
	busy, total  uint64
	cores        int
	rx, tx       uint64
	cpuOK, netOK bool
}

// Run samples until the context ends.
func (s *Sampler) Run(ctx context.Context) {
	prev := s.read()
	s.publish(prev, prev)
	t := time.NewTicker(s.every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			now := s.read()
			s.publish(prev, now)
			prev = now
		}
	}
}

func (s *Sampler) read() counters {
	c := counters{at: time.Now()}
	if busy, total, cores, err := cpuTimes(filepath.Join(s.proc, "stat")); err == nil {
		c.busy, c.total, c.cores, c.cpuOK = busy, total, cores, true
	}
	// /proc/net belongs to whoever reads it. Process 1 is the server's own network.
	if rx, tx, err := netBytes(filepath.Join(s.proc, "1", "net", "dev")); err == nil {
		c.rx, c.tx, c.netOK = rx, tx, true
	}
	return c
}

func (s *Sampler) publish(prev, now counters) {
	r := Resources{At: now.at.UTC()}
	if total, avail, err := memory(filepath.Join(s.proc, "meminfo")); err == nil {
		r.Memory = &Memory{total, avail}
	}
	if total, avail, err := diskSpace(s.disk); err == nil {
		r.Disk = &Disk{total, avail}
	}
	secs := now.at.Sub(prev.at).Seconds()
	if prev.cpuOK && now.cpuOK && now.total > prev.total && now.busy >= prev.busy {
		r.CPU = &CPU{float64(now.busy-prev.busy) / float64(now.total-prev.total) * 100, now.cores}
	}
	if prev.netOK && now.netOK && secs > 0 && now.rx >= prev.rx && now.tx >= prev.tx {
		r.Network = &Network{uint64(float64(now.rx-prev.rx) / secs), uint64(float64(now.tx-prev.tx) / secs)}
	}
	s.mu.Lock()
	s.last = r
	s.mu.Unlock()
}

func lines(path string, each func(string)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		each(sc.Text())
	}
	return sc.Err()
}

// cpuTimes reads the totals since boot: time not idle, all time, and the number of processors.
func cpuTimes(path string) (busy, total uint64, cores int, err error) {
	found := false
	err = lines(path, func(l string) {
		f := strings.Fields(l)
		if len(f) < 5 || !strings.HasPrefix(f[0], "cpu") {
			return
		}
		if f[0] != "cpu" {
			cores++
			return
		}
		var v [8]uint64 // user nice system idle iowait irq softirq steal
		for i := 0; i < len(v) && i+1 < len(f); i++ {
			v[i], _ = strconv.ParseUint(f[i+1], 10, 64)
		}
		for _, x := range v {
			total += x
		}
		busy, found = total-v[3]-v[4], true
	})
	if err == nil && !found {
		err = errors.New("host: no processor line")
	}
	return
}

func memory(path string) (total, available uint64, err error) {
	seen := 0
	err = lines(path, func(l string) {
		f := strings.Fields(l)
		if len(f) < 2 {
			return
		}
		kb, _ := strconv.ParseUint(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			total, seen = kb*1024, seen+1
		case "MemAvailable:":
			available, seen = kb*1024, seen+1
		}
	})
	if err == nil && seen != 2 {
		err = errors.New("host: memory totals not found")
	}
	return
}

// netBytes adds up what the server's real interfaces carried. Loopback and the virtual interfaces Docker makes
// for containers are left out: their traffic never left the server, or is counted on the real interface.
func netBytes(path string) (rx, tx uint64, err error) {
	seen := false
	err = lines(path, func(l string) {
		name, rest, ok := strings.Cut(l, ":")
		if !ok {
			return
		}
		name = strings.TrimSpace(name)
		for _, p := range []string{"lo", "veth", "docker", "br-", "virbr", "tun", "tap"} {
			if name == p || (p != "lo" && strings.HasPrefix(name, p)) {
				return
			}
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			return
		}
		r, _ := strconv.ParseUint(f[0], 10, 64)
		t, _ := strconv.ParseUint(f[8], 10, 64)
		rx, tx, seen = rx+r, tx+t, true
	})
	if err == nil && !seen {
		err = errors.New("host: no network interface")
	}
	return
}
