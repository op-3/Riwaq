package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

var (
	// A reference by digest, as a release manifest names images, or a local tag the Agent made.
	digestRef = regexp.MustCompile(`^([a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?(/[a-z0-9]([a-z0-9._-]*[a-z0-9])?)+)@(sha256:[0-9a-f]{64})$`)
	localRef  = regexp.MustCompile(`^riwaq/[a-z][a-z0-9-]{0,30}:[0-9A-Za-z.-]{1,64}$`)
	imageID   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// ErrNoImage is returned when Docker has no image under that name.
var ErrNoImage = errors.New("engine: no such image")

// ImageID is the content ID of the image Docker holds under a name, or ErrNoImage.
func (c *Client) ImageID(ctx context.Context, ref string) (string, error) {
	if !digestRef.MatchString(ref) && !localRef.MatchString(ref) && !imageID.MatchString(ref) {
		return "", fmt.Errorf("engine: refused image reference %q", ref)
	}
	var d struct{ Id string }
	err := c.do(ctx, http.MethodGet, "/images/"+ref+"/json", nil, &d)
	if err != nil && strings.Contains(err.Error(), "answered 404") {
		return "", ErrNoImage
	}
	return d.Id, err
}

// Pull downloads an image by digest. Docker checks the content against the digest as it downloads.
func (c *Client) Pull(ctx context.Context, ref string, progress func(string)) error {
	m := digestRef.FindStringSubmatch(ref)
	if m == nil {
		return fmt.Errorf("engine: only an image named by its digest is pulled, not %q", ref)
	}
	return c.streamJSON(ctx, "/images/create", url.Values{"fromImage": {m[1]}, "tag": {m[6]}}, nil, progress)
}

// Load reads images that `docker save` wrote. Which of them are used is decided by their content IDs afterwards.
func (c *Client) Load(ctx context.Context, tar io.Reader, progress func(string)) error {
	return c.streamJSON(ctx, "/images/load", url.Values{"quiet": {"1"}}, tar, progress)
}

// Tag names an image by its content ID with a local name of the Agent's own (riwaq/<component>:<version>).
func (c *Client) Tag(ctx context.Context, id, local string) error {
	if !imageID.MatchString(id) || !localRef.MatchString(local) {
		return fmt.Errorf("engine: refused tag %q for %q", local, id)
	}
	repo, tag, _ := strings.Cut(local, ":")
	return c.do(ctx, http.MethodPost, "/images/"+id+"/tag", url.Values{"repo": {repo}, "tag": {tag}}, nil)
}

// Untag removes one of the Agent's local names. The image itself stays while anything still uses it.
func (c *Client) Untag(ctx context.Context, local string) error {
	if !localRef.MatchString(local) {
		return fmt.Errorf("engine: refused name %q", local)
	}
	err := c.do(ctx, http.MethodDelete, "/images/"+local, url.Values{"noprune": {"0"}}, nil)
	if err != nil && strings.Contains(err.Error(), "answered 409") {
		return nil // still in use
	}
	return err
}

var volumeName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,40}$`)

// RemoveVolume deletes one of the installation's volumes, by the name compose.yaml gives it. Only a volume that
// Compose made for this project is touched, and Docker refuses while a container still has it.
func (c *Client) RemoveVolume(ctx context.Context, name string) error {
	if !volumeName.MatchString(name) {
		return fmt.Errorf("engine: refused volume %q", name)
	}
	full := c.project + "_" + name
	var v struct{ Labels map[string]string }
	if err := c.do(ctx, http.MethodGet, "/volumes/"+full, nil, &v); err != nil {
		if strings.Contains(err.Error(), "answered 404") {
			return nil
		}
		return err
	}
	if v.Labels["com.docker.compose.project"] != c.project {
		return fmt.Errorf("engine: volume %q is not this installation's", full)
	}
	return c.do(ctx, http.MethodDelete, "/volumes/"+full, nil, nil)
}

// Version is the Docker Engine's version, major.minor.patch.
func (c *Client) Version(ctx context.Context) (string, error) {
	var v struct{ Version string }
	err := c.do(ctx, http.MethodGet, "/version", nil, &v)
	return v.Version, err
}

// streamJSON posts a request whose answer is a stream of JSON progress messages, and fails on the first error
// message. Progress is passed on once per layer state, not for every byte.
func (c *Client) streamJSON(ctx context.Context, path string, q url.Values, body io.Reader, progress func(string)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker"+path+"?"+q.Encode(), body)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/x-tar")
	}
	res, err := c.stream.Do(req)
	if err != nil {
		return fmt.Errorf("engine: docker is not answering: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		var e struct{ Message string }
		_ = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&e)
		return fmt.Errorf("engine: docker answered %d: %s", res.StatusCode, e.Message)
	}
	d := json.NewDecoder(res.Body)
	seen := map[string]bool{}
	for {
		var m struct {
			Status, ID, Stream string
			Error              string `json:"error"`
			ErrorDetail        struct{ Message string }
		}
		if err := d.Decode(&m); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return fmt.Errorf("engine: unreadable answer from docker: %w", err)
		}
		if m.Error != "" || m.ErrorDetail.Message != "" {
			return fmt.Errorf("engine: %s", strings.TrimSpace(m.Error+" "+m.ErrorDetail.Message))
		}
		line := strings.TrimSpace(strings.TrimSpace(m.ID+" "+m.Status) + m.Stream)
		if line != "" && !seen[line] && progress != nil && !strings.HasPrefix(m.Status, "Downloading") && !strings.HasPrefix(m.Status, "Extracting") {
			seen[line] = true
			progress(line[:min(len(line), 200)])
		}
	}
}

// Exec runs a fixed command in one of the installation's services, with standard input from stdin (may be nil)
// and its output to stdout and stderr. It returns the command's exit code. The command is never built by a shell:
// callers pass a fixed argument list.
func (c *Client) Exec(ctx context.Context, service string, cmd []string, env []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	s, err := c.Service(ctx, service)
	if err != nil {
		return -1, err
	}
	var created struct{ Id string }
	spec, _ := json.Marshal(map[string]any{"Cmd": cmd, "Env": env, "AttachStdin": stdin != nil, "AttachStdout": true, "AttachStderr": true, "Tty": false})
	if err := c.doBody(ctx, http.MethodPost, "/containers/"+s.container+"/exec", spec, &created); err != nil {
		return -1, err
	}
	if !containerID.MatchString(created.Id) {
		return -1, errors.New("engine: docker gave no exec ID")
	}
	conn, err := c.dial(ctx, "", "")
	if err != nil {
		return -1, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	start := []byte(`{"Detach":false,"Tty":false}`)
	fmt.Fprintf(conn, "POST /exec/%s/start HTTP/1.1\r\nHost: docker\r\nContent-Type: application/json\r\nConnection: Upgrade\r\nUpgrade: tcp\r\nContent-Length: %d\r\n\r\n%s", created.Id, len(start), start)
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, nil)
	if err != nil {
		return -1, fmt.Errorf("engine: exec did not start: %w", err)
	}
	if res.StatusCode != http.StatusSwitchingProtocols && res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return -1, fmt.Errorf("engine: exec answered %d: %s", res.StatusCode, bytes.TrimSpace(b))
	}
	fed := make(chan error, 1)
	if stdin != nil {
		go func() {
			_, err := io.Copy(conn, stdin)
			if cw, ok := conn.(interface{ CloseWrite() error }); ok {
				_ = cw.CloseWrite()
			}
			fed <- err
		}()
	} else {
		fed <- nil
	}
	if err := demux(br, stdout, stderr); err != nil {
		return -1, err
	}
	if err := <-fed; err != nil {
		return -1, fmt.Errorf("engine: writing to the command: %w", err)
	}
	for i := 0; i < 50; i++ {
		var st struct {
			Running  bool
			ExitCode int
		}
		if err := c.do(ctx, http.MethodGet, "/exec/"+created.Id+"/json", nil, &st); err != nil {
			return -1, err
		}
		if !st.Running {
			return st.ExitCode, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return -1, errors.New("engine: the command did not finish")
}

// demux splits Docker's multiplexed stream: 8-byte frame headers (stream, 0, 0, 0, size) before each part.
func demux(r io.Reader, stdout, stderr io.Writer) error {
	var head [8]byte
	for {
		if _, err := io.ReadFull(r, head[:]); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) {
				return errors.New("engine: the output ended in the middle of a frame")
			}
			return err
		}
		w := io.Discard
		switch head[0] {
		case 1:
			if stdout != nil {
				w = stdout
			}
		case 2:
			if stderr != nil {
				w = stderr
			}
		}
		if _, err := io.CopyN(w, r, int64(binary.BigEndian.Uint32(head[4:]))); err != nil {
			return err
		}
	}
}

// LogLine is one line a service wrote.
type LogLine struct {
	At     time.Time `json:"at"`
	Stream string    `json:"stream"` // stdout, stderr
	Text   string    `json:"text"`
}

// Logs returns the last lines (at most tail) a service wrote, after since when it is not zero.
func (c *Client) Logs(ctx context.Context, service string, since time.Time, tail int) ([]LogLine, error) {
	s, err := c.Service(ctx, service)
	if err != nil {
		return nil, err
	}
	q := url.Values{"stdout": {"1"}, "stderr": {"1"}, "timestamps": {"1"}, "tail": {fmt.Sprint(min(max(tail, 1), 5000))}}
	if !since.IsZero() {
		q.Set("since", fmt.Sprint(since.Unix()))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/containers/"+s.container+"/logs?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	res, err := c.stream.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return nil, fmt.Errorf("engine: docker answered %d", res.StatusCode)
	}
	var out, errs lineWriter
	out.stream, errs.stream = "stdout", "stderr"
	if err := demux(io.LimitReader(res.Body, 32<<20), &out, &errs); err != nil {
		return nil, err
	}
	all := append(out.lines, errs.lines...)
	sortLines(all)
	return all, nil
}

type lineWriter struct {
	stream string
	part   []byte
	lines  []LogLine
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.part = append(w.part, p...)
	for {
		i := bytes.IndexByte(w.part, '\n')
		if i < 0 {
			return len(p), nil
		}
		line := string(w.part[:i])
		w.part = w.part[i+1:]
		stamp, text, _ := strings.Cut(line, " ")
		at, _ := time.Parse(time.RFC3339Nano, stamp)
		w.lines = append(w.lines, LogLine{At: at, Stream: w.stream, Text: text[:min(len(text), 4000)]})
	}
}

func (c *Client) doBody(ctx context.Context, method, path string, body []byte, into any) error {
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("engine: docker is not answering: %w", err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		var e struct{ Message string }
		_ = json.Unmarshal(b, &e)
		return fmt.Errorf("engine: docker answered %d: %s", res.StatusCode, e.Message)
	}
	if into != nil {
		return json.Unmarshal(b, into)
	}
	return nil
}

func sortLines(l []LogLine) {
	slices.SortStableFunc(l, func(a, b LogLine) int { return a.At.Compare(b.At) })
}

// Helper starts a short-lived container of the Agent's own image to do what the Agent can't do from inside its
// container: replace that container. Its image is one of the Agent's local names (checked against the release
// before), its command is fixed by the caller, it has no network, and it removes itself when it ends.
func (c *Client) Helper(ctx context.Context, image string, cmd, env, binds []string) error {
	if !localRef.MatchString(image) || !strings.HasPrefix(image, "riwaq/agent:") {
		return fmt.Errorf("engine: refused helper image %q", image)
	}
	spec, _ := json.Marshal(map[string]any{
		"Image": image, "Cmd": cmd, "Env": env,
		"Labels":     map[string]string{"riwaq.installation": c.project, "riwaq.helper": "agent-update"},
		"HostConfig": map[string]any{"Binds": binds, "AutoRemove": true, "NetworkMode": "none", "SecurityOpt": []string{"no-new-privileges:true"}},
	})
	var created struct{ Id string }
	if err := c.doBody(ctx, http.MethodPost, "/containers/create?name="+url.QueryEscape(c.project+"-agent-update"), spec, &created); err != nil {
		return err
	}
	if !containerID.MatchString(created.Id) {
		return errors.New("engine: docker gave no container ID")
	}
	return c.do(ctx, http.MethodPost, "/containers/"+created.Id+"/start", nil, nil)
}
