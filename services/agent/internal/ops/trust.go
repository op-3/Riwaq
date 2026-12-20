package ops

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"riwaq/agent/internal/engine"
)

var fingerprint = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Trust replaces the set of certificate authorities the organization added for its own servers. Admin and the setup
// wizard leave a new authority in run/upload/trust/<fingerprint>.pem; the Agent checks it again, because that
// directory is writable by them, and alone writes the trust directory that Keycloak and the Riwaq services read.
// Then it restarts the sign-in service, which reads its trust store only when it starts.
type Trust struct {
	Dir    string // /opt/riwaq
	Docker Docker
	Now    func() time.Time
	Wait   time.Duration // how long the sign-in service may take to become healthy
}

func (t Trust) Kind() Kind {
	return Kind{
		Steps:      []string{"authorities", "sign-in"},
		Repeatable: true,
		Check: func(_ context.Context, p map[string]string) error {
			_, err := wanted(p)
			return err
		},
		Run: func(ctx context.Context, r *Run) error {
			set, err := wanted(r.Params)
			if err != nil {
				return err
			}
			r.Step("authorities", "")
			if err := t.write(r, set); err != nil {
				return err
			}
			r.Step("sign-in", "")
			s, err := t.Docker.Service(ctx, "keycloak")
			if errors.Is(err, engine.ErrUnknown) || (err == nil && s.State != "running") {
				r.Log("info", "The sign-in service is not running; it reads the authorities when it starts")
				return nil
			} else if err != nil {
				return err
			}
			r.Log("info", "Restarting the sign-in service so that it reads the authorities. Signing in is unavailable until it is back")
			if err := t.Docker.Stop(ctx, "keycloak", 30*time.Second); err != nil {
				return err
			}
			if err := t.Docker.Start(ctx, "keycloak"); err != nil {
				return err
			}
			return settle(ctx, t.Docker, r, "keycloak", t.Wait)
		},
	}
}

func wanted(p map[string]string) ([]string, error) {
	v, ok := p["set"]
	if len(p) != 1 || !ok {
		return nil, &Refused{"bad_params", "trust.update takes one parameter: set, the fingerprints to trust."}
	}
	var set []string
	for f := range strings.SplitSeq(v, ",") {
		if f == "" {
			continue
		}
		if !fingerprint.MatchString(f) || slices.Contains(set, f) {
			return nil, &Refused{"bad_params", "set must list distinct SHA-256 fingerprints in lower-case hex."}
		}
		set = append(set, f)
	}
	if len(set) > 50 {
		return nil, &Refused{"bad_params", "At most 50 authorities can be trusted."}
	}
	return set, nil
}

func (t Trust) write(r *Run, set []string) error {
	dir, upload := filepath.Join(t.Dir, "trust"), filepath.Join(t.Dir, "run", "upload", "trust")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		return err
	}
	for _, f := range set {
		target := filepath.Join(dir, f+".pem")
		if text, err := os.ReadFile(target); err == nil && authorityOK(text, f, time.Time{}) == nil {
			continue // already trusted; its dates are not checked again, removing it is the administrator's choice
		}
		text, err := regular(filepath.Join(upload, f+".pem"))
		if errors.Is(err, os.ErrNotExist) {
			return &Refused{"no_certificate", "The authority " + f[:16] + "… was not uploaded."}
		} else if err != nil {
			return &Refused{"bad_certificate", "The uploaded authority " + f[:16] + "… is not a plain file of a sensible size."}
		}
		if err := authorityOK(text, f, t.Now()); err != nil {
			return err
		}
		if err := write(target, text, 0o644); err != nil {
			return err
		}
		r.Log("info", "Trusting the authority %s…", f[:16])
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		f, _ := strings.CutSuffix(e.Name(), ".pem")
		if slices.Contains(set, f) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
		if fingerprint.MatchString(f) {
			r.Log("info", "No longer trusting the authority %s…", f[:16])
		}
	}
	// What was uploaded is used up; whatever else lies there is stale.
	if err := os.RemoveAll(upload); err != nil {
		return err
	}
	r.Log("info", "%d authorities of the organization are trusted", len(set))
	return nil
}

// authorityOK accepts exactly one PEM certificate of a certificate authority whose fingerprint is f. With a non-zero
// now, it must also be valid then.
func authorityOK(text []byte, f string, now time.Time) error {
	block, rest := pem.Decode(text)
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
		return &Refused{"bad_certificate", "The uploaded authority is not exactly one PEM certificate."}
	}
	sum := sha256.Sum256(block.Bytes)
	if hex.EncodeToString(sum[:]) != f {
		return &Refused{"bad_certificate", "The uploaded authority is not the one named."}
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return &Refused{"bad_certificate", "The uploaded authority can't be read."}
	}
	if !c.BasicConstraintsValid || !c.IsCA || (c.KeyUsage != 0 && c.KeyUsage&x509.KeyUsageCertSign == 0) {
		return &Refused{"bad_certificate", "The uploaded certificate is not a certificate authority's."}
	}
	if !now.IsZero() && (now.Before(c.NotBefore) || now.After(c.NotAfter)) {
		return &Refused{"bad_certificate", "The uploaded authority is not valid now."}
	}
	return nil
}
