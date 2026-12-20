// Package compose runs the official Docker Compose plugin for this installation, with a fixed list of
// arguments and without a shell. Callers name services from a fixed list; nothing from a request becomes an
// argument.
package compose

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Project is one installation: its directory holds compose.yaml, config/riwaq.env and secrets/secrets.env.
type Project struct {
	Binary string // the Compose plugin, run as a standalone program
	Dir    string // /opt/riwaq
	Name   string // the Compose project name
	Docker string // the Docker socket
	State  string // a directory of the Agent's own, for Compose's configuration
}

var service = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)

// Up starts or updates the given services and waits until they are healthy (or running, without a check).
func (p Project) Up(ctx context.Context, log func(string), services ...string) error {
	if err := p.pull(ctx, log, services); err != nil {
		return err
	}
	return p.run(ctx, log, nil, nil, append([]string{"up", "--detach", "--wait", "--wait-timeout", "600", "--remove-orphans=false"}, services...)...)
}

// PullWaits are the pauses before downloading missing images again: a registry that does not answer for a
// moment does not stop an installation or an update.
var PullWaits = []time.Duration{15 * time.Second, 45 * time.Second}

// pull downloads the images of the services that this server does not have yet. Images are named by digest in
// compose.yaml, so a download is checked against it.
func (p Project) pull(ctx context.Context, log func(string), services []string) error {
	args := append([]string{"pull", "--quiet", "--policy", "missing"}, services...)
	err := p.run(ctx, log, nil, nil, args...)
	for _, wait := range PullWaits {
		if err == nil || ctx.Err() != nil {
			break
		}
		log(fmt.Sprintf("Downloading images failed; trying again in %s", wait))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		err = p.run(ctx, log, nil, nil, args...)
	}
	return err
}

// Run runs a one-off command of a service and removes its container afterwards: "admin migrate".
func (p Project) Run(ctx context.Context, log func(string), service string, args ...string) error {
	return p.run(ctx, log, nil, nil, append([]string{"run", "--rm", "--no-deps", "--quiet-pull", service}, args...)...)
}

// Stream runs a one-off command of a service like Run, with stdin and stdout passed through untouched: data, not
// lines. Its messages, on stderr, go to log.
func (p Project) Stream(ctx context.Context, log func(string), stdin io.Reader, stdout io.Writer, service string, args ...string) error {
	return p.run(ctx, log, stdin, stdout, append([]string{"run", "--rm", "--no-deps", "--quiet-pull", "--no-TTY", service}, args...)...)
}

// Remove stops and removes the given services, of a profile or ("") of no profile. Volumes are never removed.
func (p Project) Remove(ctx context.Context, log func(string), profile string, services ...string) error {
	args := []string{"rm", "--stop", "--force"}
	if profile != "" {
		args = append([]string{"--profile", profile}, args...)
	}
	return p.run(ctx, log, nil, nil, append(args, services...)...)
}

func (p Project) run(ctx context.Context, log func(string), stdin io.Reader, stdout io.Writer, args ...string) error {
	for i, a := range args {
		// Every argument is either a fixed option or a service or profile name; anything else is a bug.
		if !strings.HasPrefix(a, "--") && !service.MatchString(a) && !(i > 0 && args[i-1] == "--wait-timeout") {
			return fmt.Errorf("compose: refused argument %q", a)
		}
	}
	base := []string{"--project-name", p.Name, "--project-directory", p.Dir}
	// The products installed from the Application Center are Compose profiles, listed in the settings.
	for _, app := range p.apps() {
		base = append(base, "--profile", app)
	}
	base = append(base, "--env-file", filepath.Join(p.Dir, "config", "riwaq.env"), "--env-file", filepath.Join(p.Dir, "secrets", "secrets.env"),
		"-f", filepath.Join(p.Dir, "compose.yaml"), "--ansi", "never", "--progress", "plain")
	cmd := exec.CommandContext(ctx, p.Binary, append(base, args...)...)
	cmd.Dir = p.Dir
	// Only what Compose needs: no variable of the Agent's own reaches it, so none can change the project.
	cmd.Env = []string{"DOCKER_HOST=unix://" + p.Docker, "DOCKER_CONFIG=" + filepath.Join(p.State, "docker"), "HOME=" + p.State, "PATH=/usr/local/bin"}
	cmd.Stdin = stdin
	var out io.ReadCloser
	var err error
	if stdout != nil {
		cmd.Stdout = stdout
		out, err = cmd.StderrPipe()
	} else {
		out, err = cmd.StdoutPipe()
		cmd.Stderr = cmd.Stdout
	}
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(p.State, "docker"), 0o700); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	var wg sync.WaitGroup
	wg.Go(func() { lines(out, log) })
	wg.Wait()
	if err := cmd.Wait(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return fmt.Errorf("docker compose %s ended with code %d", args[0], exit.ExitCode())
		}
		return err
	}
	return nil
}

// apps reads RIWAQ_APPS from the settings: the installed products, each a Compose profile.
func (p Project) apps() []string {
	raw, err := os.ReadFile(filepath.Join(p.Dir, "config", "riwaq.env"))
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(raw), "\n") {
		// The malware scanner is a profile of its own, on while Drive's scanning is.
		if strings.TrimSpace(line) == "RIWAQ_SCANNER=on" || strings.TrimSpace(line) == `RIWAQ_SCANNER="on"` {
			out = append(out, "scanner")
		}
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "RIWAQ_APPS="); ok {
			for _, a := range strings.Split(strings.Trim(v, `"`), ",") {
				if a = strings.TrimSpace(a); service.MatchString(a) {
					out = append(out, a)
				}
			}
		}
	}
	return out
}

// lines passes Compose's output on, one line at a time and cut to a sensible length.
func lines(r io.Reader, log func(string)) {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 64*1024), 64*1024)
	for s.Scan() {
		if t := strings.TrimSpace(s.Text()); t != "" {
			log(t[:min(len(t), 300)])
		}
	}
}
