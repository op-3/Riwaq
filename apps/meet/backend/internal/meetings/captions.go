package meetings

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"riwaq/meet/internal/live"
)

// Captions connects live meetings to the optional caption service (cmd/captions). For each participant who
// speaks while captions are on in their meeting, it keeps one stream to the service; the text that comes back goes
// to the room, which shows it to the people who see captions. Nothing is written anywhere.
type Captions struct {
	URL    string // the service's internal address, http://meet-captions:8095
	Secret string
	HTTP   *http.Client
	Log    *slog.Logger
	// Changed is called when the languages recognized have changed: open meetings are told.
	Changed func()
	every   time.Duration // how often the service is asked; 10 seconds by default

	ready   atomic.Pointer[[]string] // the languages recognized now
	mu      sync.Mutex
	streams map[streamKey]*speechStream
	warned  map[*live.Room]time.Time
	// After a stream could not be opened, no new one is tried until then: speech meanwhile is dropped.
	downUntil time.Time
}

type streamKey struct {
	room *live.Room
	from string
}

type speechStream struct {
	lang   string
	in     chan []byte
	cancel context.CancelFunc
}

// idleAfter: a stream nobody speaks into (the microphone is off) is closed; the next speech opens another.
const idleAfter = 20 * time.Second

func (c *Captions) log() *slog.Logger {
	if c.Log != nil {
		return c.Log
	}
	return slog.Default()
}

// Ready: the service answers and recognizes this language now. Rooms offer only such languages.
func (c *Captions) Ready(lang string) bool {
	if c == nil {
		return false
	}
	ls := c.ready.Load()
	return ls != nil && slices.Contains(*ls, lang)
}

// Run keeps Ready current until ctx ends.
func (c *Captions) Run(ctx context.Context) {
	t := time.NewTicker(cmp.Or(c.every, 10*time.Second))
	defer t.Stop()
	for {
		var st struct {
			Languages []string `json:"languages"`
		}
		if err := c.call(ctx, http.MethodGet, "/v1/status", nil, &st); err != nil {
			st.Languages = nil
		}
		if was := c.ready.Swap(&st.Languages); was != nil && !slices.Equal(*was, st.Languages) && c.Changed != nil {
			c.Changed()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// CaptionsError is the service's refusal, passed on to Admin.
type CaptionsError struct {
	Status int
	Code   string
}

func (e *CaptionsError) Error() string {
	return fmt.Sprintf("captions service: %d %s", e.Status, e.Code)
}

var ErrNoCaptions = errors.New("the caption service is not installed")

func (c *Captions) call(ctx context.Context, method, path string, body any, out any) error {
	if c == nil || c.URL == "" {
		return ErrNoCaptions
	}
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.URL, "/")+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Secret)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	res, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		var p struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(b, &p)
		return &CaptionsError{Status: res.StatusCode, Code: p.Code}
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

// Admin passes an administrator's request to the service: status, models, settings. The body is the service's JSON.
func (c *Captions) Admin(ctx context.Context, method, path string, body any) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.call(ctx, method, path, body, &out)
	return out, err
}

// Speech implements live.Captioner. It never blocks the connection: when the stream is behind, audio is dropped.
func (c *Captions) Speech(room *live.Room, from, lang string, pcm []byte) {
	k := streamKey{room, from}
	c.mu.Lock()
	defer c.mu.Unlock() // Silent closes streams under the same lock, so a send never meets a closed one
	if time.Now().Before(c.downUntil) {
		return
	}
	s := c.streams[k]
	if s != nil && s.lang != lang {
		s.cancel()
		delete(c.streams, k)
		s = nil
	}
	if s == nil {
		if c.streams == nil {
			c.streams = map[streamKey]*speechStream{}
		}
		ctx, cancel := context.WithCancel(context.Background())
		s = &speechStream{lang: lang, in: make(chan []byte, 64), cancel: cancel}
		c.streams[k] = s
		go c.run(ctx, k, s)
	}
	select {
	case s.in <- pcm:
	default:
	}
}

// Silent implements live.Captioner.
func (c *Captions) Silent(room *live.Room, from string) {
	k := streamKey{room, from}
	c.mu.Lock()
	if s := c.streams[k]; s != nil {
		close(s.in) // what was said so far is still recognized
		delete(c.streams, k)
	}
	c.mu.Unlock()
}

func (c *Captions) drop(k streamKey, s *speechStream) {
	c.mu.Lock()
	if c.streams[k] == s {
		delete(c.streams, k)
	}
	c.mu.Unlock()
	s.cancel()
}

func (c *Captions) run(ctx context.Context, k streamKey, s *speechStream) {
	defer c.drop(k, s)
	u := strings.Replace(strings.TrimRight(c.URL, "/"), "http", "ws", 1) + "/v1/stream?lang=" + url.QueryEscape(s.lang)
	dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	conn, _, err := websocket.Dial(dctx, u, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + c.Secret}}})
	cancel()
	if err != nil {
		c.log().Warn("captions stream not opened", "error", err)
		c.ready.Store(nil)
		c.mu.Lock()
		c.downUntil = time.Now().Add(10 * time.Second)
		c.mu.Unlock()
		c.tell(k.room, "captions_unavailable")
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(64 << 10)
	read := make(chan struct{})
	go func() {
		defer close(read)
		for {
			_, b, err := conn.Read(ctx)
			if err != nil {
				s.cancel()
				return
			}
			var m struct {
				T     string `json:"t"`
				Seq   int    `json:"seq"`
				Text  string `json:"text"`
				Final bool   `json:"final"`
			}
			if json.Unmarshal(b, &m) != nil {
				continue
			}
			switch m.T {
			case "caption":
				k.room.Do(func(r *live.Room) { r.Captioned(k.from, m.Seq, m.Text, m.Final) })
			case "behind":
				c.tell(k.room, "captions_behind")
			}
		}
	}()
	idle := time.NewTimer(idleAfter)
	defer idle.Stop()
	for {
		select {
		case pcm, ok := <-s.in:
			if !ok { // the speaker stopped: the service sends what is left, then closes
				if conn.Write(ctx, websocket.MessageText, []byte(`{"t":"end"}`)) == nil {
					select {
					case <-read:
					case <-time.After(40 * time.Second):
					}
				}
				return
			}
			if conn.Write(ctx, websocket.MessageBinary, pcm) != nil {
				return
			}
			idle.Reset(idleAfter)
		case <-idle.C:
			c.drop(k, s)
			_ = conn.Close(websocket.StatusNormalClosure, "")
			return
		case <-ctx.Done():
			return
		}
	}
}

// tell the people who see captions in a room that some speech is not captioned, at most every 30 seconds.
func (c *Captions) tell(room *live.Room, why string) {
	c.mu.Lock()
	if c.warned == nil {
		c.warned = map[*live.Room]time.Time{}
	}
	if time.Since(c.warned[room]) < 30*time.Second {
		c.mu.Unlock()
		return
	}
	c.warned[room] = time.Now()
	for r, t := range c.warned {
		if time.Since(t) > time.Hour {
			delete(c.warned, r)
		}
	}
	c.mu.Unlock()
	room.Do(func(r *live.Room) { r.CaptionsProblem(why) })
}
