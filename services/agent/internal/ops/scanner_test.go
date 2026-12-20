package ops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"riwaq/agent/internal/settings"
)

func TestScanner(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	os.MkdirAll(filepath.Join(dir, "config"), 0o755)
	env := filepath.Join(dir, "config", "riwaq.env")
	os.WriteFile(env, []byte("RIWAQ_APPS=\nRIWAQ_SCANNER=\nRIWAQ_SCAN_ADDR=\n"), 0o644)
	c := &fakeCompose{}
	m, err := Open(ctx, filepath.Join(dir, "ops"), map[string]Kind{"drive.scanner": Scanner{Dir: dir, Compose: c}.Kind()})
	if err != nil {
		t.Fatal(err)
	}
	var refused *Refused
	if _, err := m.Start(ctx, "drive.scanner", map[string]string{"state": "on"}, k1, who, ""); !errors.As(err, &refused) || refused.Code != "no_drive" {
		t.Fatalf("without Drive: %v", err)
	}
	settings.Update(env, map[string]string{"RIWAQ_APPS": "drive"})
	for _, p := range []map[string]string{{"state": "maybe"}, {"state": "on", "image": "x"}} {
		if _, err := m.Start(ctx, "drive.scanner", p, k1, who, ""); !errors.As(err, &refused) || refused.Code != "bad_params" {
			t.Fatalf("%v: %v", p, err)
		}
	}
	run := func(state, key string) Operation {
		t.Helper()
		o, err := m.Start(ctx, "drive.scanner", map[string]string{"state": state}, key, who, "")
		if err != nil {
			t.Fatal(err)
		}
		m.Wait()
		got, _ := m.Get(o.ID)
		return got
	}

	// On: the scanner healthy first, then Drive given its address.
	if o := run("on", k1); o.State != Done {
		t.Fatalf("on: %+v", o.Failure)
	}
	if !slices.Equal(c.calls, []string{"up clamav", "up drive"}) {
		t.Fatalf("on: %v", c.calls)
	}
	if v, _ := settings.Get(env, "RIWAQ_SCAN_ADDR"); v != scanAddr {
		t.Fatalf("address: %q", v)
	}

	// A scanner that does not start: Drive is not told it exists, so files keep waiting.
	settings.Update(env, map[string]string{"RIWAQ_SCAN_ADDR": "", "RIWAQ_SCANNER": ""})
	c.calls, c.fail = nil, "clamav"
	if o := run("on", k2); o.State != Failed || o.Failure.Code != "scanner_failed" {
		t.Fatalf("failing: %+v", o)
	}
	if v, _ := settings.Get(env, "RIWAQ_SCAN_ADDR"); v != "" || slices.Contains(c.calls, "up drive") {
		t.Fatalf("Drive told of a scanner that did not start: %q %v", v, c.calls)
	}

	// Off: Drive first, then the scanner removed with its profile.
	c.calls, c.fail = nil, ""
	if o := run("off", k3); o.State != Done {
		t.Fatalf("off: %+v", o.Failure)
	}
	if !slices.Equal(c.calls, []string{"up drive", "rm scanner clamav"}) {
		t.Fatalf("off: %v", c.calls)
	}
	if v, _ := settings.Get(env, "RIWAQ_SCANNER"); v != "off" {
		t.Fatalf("profile: %q", v)
	}
}
