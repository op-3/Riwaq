package ops

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"riwaq/agent/internal/settings"
)

// Compose is what the install operations need from Docker Compose.
type Compose interface {
	Up(ctx context.Context, log func(string), services ...string) error
	Remove(ctx context.Context, log func(string), profile string, services ...string) error
}

// handover keeps the server's own addresses leading to the setup wizard while Caddy already serves the final
// ones, so that the progress page stays open. Once the wizard is gone, they lead to the new address.
const handover = `# Written by Riwaq Agent during setup and removed when setup is cleaned up.
{$RIWAQ_SETUP_SITES} {
	tls internal
	reverse_proxy setup:8080
	handle_errors {
		redir {$RIWAQ_HOME} 302
	}
}
`

// Install holds the three operations that turn the setup environment into an installation.
type Install struct {
	Dir     string // /opt/riwaq
	Compose Compose
	Now     func() time.Time
}

func (in Install) log(r *Run) func(string) { return func(s string) { r.Log("info", "%s", s) } }

func noParams(_ context.Context, p map[string]string) error {
	if len(p) != 0 {
		return &Refused{"bad_params", "This operation takes no parameters."}
	}
	return nil
}

// Configure writes the settings, installs an uploaded certificate and starts the database, the session store
// and the sign-in service. It is repeatable: each step leaves the same result when run again.
func (in Install) Configure() Kind {
	return Kind{
		Steps:      []string{"settings", "certificate", "services"},
		Repeatable: true,
		Check: func(_ context.Context, p map[string]string) error {
			if _, err := settings.Parse(p); err != nil {
				return &Refused{"bad_params", err.Error()}
			}
			return nil
		},
		Run: func(ctx context.Context, r *Run) error {
			s, err := settings.Parse(r.Params)
			if err != nil {
				return &Refused{"bad_params", err.Error()}
			}
			r.Step("settings", "")
			if err := settings.Update(filepath.Join(in.Dir, "config", "riwaq.env"), s.Env()); err != nil {
				return err
			}
			r.Log("info", "Settings written: %s", s.Layout)
			r.Step("certificate", "")
			if s.TLS == "own" {
				if err := in.certificate(s.Hosts()); err != nil {
					return err
				}
				r.Log("info", "The uploaded certificate covers %v and is installed", s.Hosts())
			} else {
				r.Log("info", "A public certificate is requested when the web server starts with the final addresses")
			}
			r.Step("services", "")
			return in.Compose.Up(ctx, in.log(r), "postgres", "valkey", "keycloak")
		},
	}
}

// certificate checks the certificate and key the wizard left in run/upload and moves them to certs/.
func (in Install) certificate(hosts []string) error {
	upload, certs := filepath.Join(in.Dir, "run", "upload"), filepath.Join(in.Dir, "certs")
	pem, err := regular(filepath.Join(upload, "site.pem"))
	if errors.Is(err, os.ErrNotExist) {
		// Already moved by an earlier run of this step.
		if pem, err = os.ReadFile(filepath.Join(certs, "site.pem")); err != nil {
			return &Refused{"no_certificate", "No certificate was uploaded."}
		}
		key, err := os.ReadFile(filepath.Join(certs, "site.key"))
		if err != nil {
			return &Refused{"no_certificate", "The certificate's key is missing."}
		}
		return check(pem, key, hosts, in.Now())
	} else if err != nil {
		return err
	}
	key, err := regular(filepath.Join(upload, "site.key"))
	var refused *Refused
	if errors.As(err, &refused) {
		return err
	} else if err != nil {
		return &Refused{"no_certificate", "The certificate's key is missing."}
	}
	if err := check(pem, key, hosts, in.Now()); err != nil {
		return err
	}
	if err := os.MkdirAll(certs, 0o755); err != nil {
		return err
	}
	if err := write(filepath.Join(certs, "site.pem"), pem, 0o644); err != nil {
		return err
	}
	if err := write(filepath.Join(certs, "site.key"), key, 0o600); err != nil {
		return err
	}
	return errors.Join(os.Remove(filepath.Join(upload, "site.pem")), os.Remove(filepath.Join(upload, "site.key")))
}

// regular reads a file the wizard left, only if it is a plain file of reasonable size: the wizard's user can
// write that directory, and a link there must not make the Agent read something else.
func regular(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 256*1024 {
		return nil, &Refused{"bad_certificate", "The uploaded file is not a plain file of a sensible size."}
	}
	return os.ReadFile(path)
}

func check(certPEM, keyPEM []byte, hosts []string, now time.Time) error {
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return &Refused{"bad_certificate", "The certificate and the key do not belong together, or one of them is not readable."}
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return &Refused{"bad_certificate", "The certificate is not readable."}
	}
	if now.After(leaf.NotAfter) || now.Before(leaf.NotBefore) {
		return &Refused{"bad_certificate", "The certificate is not valid now."}
	}
	for _, h := range hosts {
		if err := leaf.VerifyHostname(h); err != nil {
			return &Refused{"bad_certificate", fmt.Sprintf("The certificate does not cover %s.", h)}
		}
	}
	return nil
}

func write(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".new"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Finish starts Admin, Portal and the web server with the final addresses, keeping the server's own addresses on the
// setup wizard.
func (in Install) Finish() Kind {
	return Kind{
		Steps:      []string{"handover", "admin", "portal", "web"},
		Repeatable: true,
		Check:      noParams,
		Run: func(ctx context.Context, r *Run) error {
			r.Step("handover", "")
			dir := filepath.Join(in.Dir, "config", "caddy")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			if err := write(filepath.Join(dir, "handover.caddy"), []byte(handover), 0o644); err != nil {
				return err
			}
			r.Step("admin", "")
			if err := in.Compose.Up(ctx, in.log(r), "admin"); err != nil {
				return err
			}
			// Portal reads the directory from Admin, so it starts once Admin runs.
			r.Step("portal", "")
			if err := in.Compose.Up(ctx, in.log(r), "portal", "prometheus"); err != nil {
				return err
			}
			r.Step("web", "")
			return in.Compose.Up(ctx, in.log(r), "caddy")
		},
	}
}

// Cleanup removes what only setup needed: the setup code's hash, the setup addresses, the handover of the server's
// own addresses, and last the wizard itself, so that a wizard that is gone means everything else is done.
// The web server is not restarted: people are signing in to Admin right now. The configuration it has loaded sends
// the server's own addresses to the wizard, which is gone, so they are redirected to Admin; its next start no
// longer serves them at all.
func (in Install) Cleanup() Kind {
	return Kind{
		Steps:      []string{"handover", "setup"},
		Repeatable: true,
		Check:      noParams,
		Run: func(ctx context.Context, r *Run) error {
			r.Step("handover", "")
			if err := settings.Update(filepath.Join(in.Dir, "secrets", "secrets.env"), nil, "SETUP_CODE_HASH"); err != nil {
				return err
			}
			// A browser sends no server name to an IP address; from the next start such a visitor gets the
			// installation's own certificate instead of the setup one.
			env := filepath.Join(in.Dir, "config", "riwaq.env")
			host, err := settings.Get(env, "RIWAQ_SITE")
			if err == nil && host == "" {
				host, err = settings.Get(env, "RIWAQ_ADMIN_HOST")
			}
			if err != nil {
				return err
			}
			if host == "" {
				return &Refused{Code: "not_configured", Detail: "The installation's address is not set."}
			}
			if err := settings.Update(env, map[string]string{"RIWAQ_DEFAULT_SNI": host}, "RIWAQ_SETUP_SITES"); err != nil {
				return err
			}
			if err := os.Remove(filepath.Join(in.Dir, "config", "caddy", "handover.caddy")); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			r.Step("setup", "")
			if err := in.Compose.Remove(ctx, in.log(r), "setup", "setup"); err != nil {
				return err
			}
			r.Log("info", "The setup wizard, its addresses and the setup code are gone")
			return nil
		},
	}
}
