package host

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func write(t *testing.T, root, name, text string) {
	t.Helper()
	p := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

const netHead = "Inter-|   Receive                                                |  Transmit\n face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n"

func TestSampler(t *testing.T) {
	proc := t.TempDir()
	//                    user nice system idle iowait irq softirq steal
	write(t, proc, "stat", "cpu  1000 0 500 8000 500 0 0 0 0 0\ncpu0 500 0 250 4000 250 0 0 0 0 0\ncpu1 500 0 250 4000 250 0 0 0 0 0\nintr 1\n")
	write(t, proc, "meminfo", "MemTotal:       16000000 kB\nMemFree:          100000 kB\nMemAvailable:    6000000 kB\n")
	write(t, proc, "1/net/dev", netHead+"    lo: 999999 1 0 0 0 0 0 0 999999 1 0 0 0 0 0 0\n  eth0: 1000 1 0 0 0 0 0 0 2000 1 0 0 0 0 0 0\nveth1a: 5555 1 0 0 0 0 0 0 5555 1 0 0 0 0 0 0\ndocker0: 7777 1 0 0 0 0 0 0 7777 1 0 0 0 0 0 0\nbr-9f3: 8888 1 0 0 0 0 0 0 8888 1 0 0 0 0 0 0\n")
	s := New(proc, proc, time.Hour)
	first := s.read()
	s.publish(first, first)
	if r := s.Latest(); r.CPU != nil || r.Network != nil {
		t.Errorf("one sample gave a rate: %+v %+v", r.CPU, r.Network)
	}
	if r := s.Latest(); r.Memory == nil || r.Memory.TotalBytes != 16000000*1024 || r.Memory.AvailableBytes != 6000000*1024 {
		t.Errorf("memory: %+v", r.Memory)
	}

	// Later: 1000 more ticks, 250 of them busy; 10 000 bytes in and 4 000 out on the real interface.
	write(t, proc, "stat", "cpu  1150 0 600 8700 550 0 0 0 0 0\ncpu0 1 0 1 1 1 0 0 0 0 0\ncpu1 1 0 1 1 1 0 0 0 0 0\n")
	write(t, proc, "1/net/dev", netHead+"    lo: 1999999 1 0 0 0 0 0 0 1999999 1 0 0 0 0 0 0\n  eth0: 11000 1 0 0 0 0 0 0 6000 1 0 0 0 0 0 0\nveth1a: 995555 1 0 0 0 0 0 0 995555 1 0 0 0 0 0 0\n")
	second := s.read()
	second.at = first.at.Add(2 * time.Second)
	s.publish(first, second)
	r := s.Latest()
	if r.CPU == nil || r.CPU.UsedPercent != 25 || r.CPU.Cores != 2 {
		t.Errorf("processor: %+v", r.CPU)
	}
	if r.Network == nil || r.Network.ReceivedBytesPerSecond != 5000 || r.Network.SentBytesPerSecond != 2000 {
		t.Errorf("network: %+v", r.Network)
	}

	// What can't be read is reported as not measured, never as zero.
	empty := New(t.TempDir(), filepath.Join(t.TempDir(), "gone"), time.Hour)
	a := empty.read()
	empty.publish(a, a)
	if r := empty.Latest(); r.CPU != nil || r.Memory != nil || r.Network != nil || r.Disk != nil {
		t.Errorf("unreadable: %+v", r)
	}
	// Counters that went backwards (a reboot between samples) give no rate.
	s.publish(second, first)
	if r := s.Latest(); r.CPU != nil || r.Network != nil {
		t.Errorf("backwards: %+v %+v", r.CPU, r.Network)
	}
}
