package ops

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"riwaq/agent/internal/settings"
)

// scanAddr is where Drive reaches the malware scanner, on the scan network only.
const scanAddr = "clamav:3310"

// Scanner starts and removes the malware scanner (ClamAV) when Admin turns Drive's malware scanning on or off, so
// that it uses no memory while scanning is off. The image is pinned by digest in compose.yaml, which the signed
// release brings. Its signatures stay in their volume when it is removed.
type Scanner struct {
	Dir     string // /opt/riwaq
	Compose Compose
}

func (s Scanner) check(_ context.Context, p map[string]string) error {
	for k := range p {
		if k != "state" {
			return &Refused{"bad_params", fmt.Sprintf("Unknown parameter %q.", k)}
		}
	}
	if p["state"] != "on" && p["state"] != "off" {
		return &Refused{"bad_params", "Say on or off."}
	}
	env := filepath.Join(s.Dir, "config", "riwaq.env")
	if _, err := os.Stat(env); err != nil {
		return &Refused{"not_configured", "The installation is not set up yet."}
	}
	if !slices.Contains((Updates{Dir: s.Dir}).installedApps(), "drive") {
		return &Refused{"no_drive", "Drive is not installed."}
	}
	return nil
}

// Kind turns the scanner on (started, healthy, then Drive told where it is) or off (Drive told there is none, then
// the scanner removed). Running it again gives the same result.
func (s Scanner) Kind() Kind {
	return Kind{Steps: []string{"settings", "scanner", "drive"}, Repeatable: true, Check: s.check, Run: s.run}
}

func (s Scanner) run(ctx context.Context, r *Run) error {
	env := filepath.Join(s.Dir, "config", "riwaq.env")
	log := func(line string) { r.Log("info", "%s", line) }
	on := r.Params["state"] == "on"
	r.Step("settings", "")
	if on {
		// The profile first, so that Compose knows the service; Drive learns its address once it is healthy.
		if err := settings.Update(env, map[string]string{"RIWAQ_SCANNER": "on"}); err != nil {
			return err
		}
		r.Step("scanner", "")
		r.Log("info", "Starting the malware scanner; loading its signatures can take a few minutes")
		if err := s.Compose.Up(ctx, log, "clamav"); err != nil {
			return &Refused{"scanner_failed", "The malware scanner did not start: " + err.Error() + ". Files wait, locked, until it runs."}
		}
		r.Step("drive", "")
		if err := settings.Update(env, map[string]string{"RIWAQ_SCAN_ADDR": scanAddr}); err != nil {
			return err
		}
		if err := s.Compose.Up(ctx, log, "drive"); err != nil {
			return err
		}
		r.Log("info", "Drive checks new files with the malware scanner")
		return nil
	}
	if err := settings.Update(env, map[string]string{"RIWAQ_SCAN_ADDR": ""}); err != nil {
		return err
	}
	r.Step("drive", "")
	if err := s.Compose.Up(ctx, log, "drive"); err != nil {
		return err
	}
	r.Step("scanner", "")
	if err := s.Compose.Remove(ctx, log, "scanner", "clamav"); err != nil {
		return err
	}
	if err := settings.Update(env, map[string]string{"RIWAQ_SCANNER": "off"}); err != nil {
		return err
	}
	r.Log("info", "The malware scanner is stopped and removed; its signatures are kept")
	return nil
}
