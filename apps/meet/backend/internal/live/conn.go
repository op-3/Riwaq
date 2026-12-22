package live

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Ticket lets one page open one live connection: issued over the authenticated API right before, used once,
// valid for a minute. The WebSocket address carries only the ticket, never a session or a token.
type Ticket struct {
	Room    *Room
	Who     Identity
	Wait    bool // the meeting's waiting room applies to this person
	Expires time.Time
}

type Tickets struct {
	mu   sync.Mutex
	m    map[string]Ticket
	Now  func() time.Time
	Life time.Duration
}

func (t *Tickets) Issue(room *Room, who Identity, wait bool) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[string]Ticket{}
	}
	if t.Now == nil {
		t.Now = time.Now
	}
	if t.Life == 0 {
		t.Life = time.Minute
	}
	now := t.Now()
	for k, v := range t.m {
		if now.After(v.Expires) {
			delete(t.m, k)
		}
	}
	k := token() + token()
	t.m[k] = Ticket{Room: room, Who: who, Wait: wait, Expires: now.Add(t.Life)}
	return k
}

// Use returns the ticket's room and identity once; a second use, an unknown or an expired ticket fails.
func (t *Tickets) Use(k string) (Ticket, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	v, ok := t.m[k]
	delete(t.m, k)
	if !ok || t.Now().After(v.Expires) {
		return Ticket{}, false
	}
	return v, true
}

// Forget drops the unused tickets of the people it is true for.
func (t *Tickets) Forget(who func(Identity) bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, v := range t.m {
		if who(v.Who) {
			delete(t.m, k)
		}
	}
}

type hello struct {
	T      string `json:"t"`
	Caps   Caps   `json:"caps"`
	Resume string `json:"resume"`
}

// Limits on what one page may send. Media never passes here; signaling, chat and reports are small.
const (
	readLimit    = 80 << 10
	perSecond    = 40
	burst        = 120
	helloWithin  = 10 * time.Second
	pingEvery    = 15 * time.Second
	writeTimeout = 10 * time.Second
	// Speech for captions: 16 kHz 16-bit audio is 32,000 bytes a second; a page may send a little more, in bursts.
	speechPerSecond = 40000
	speechBurst     = 80000
)

// Serve upgrades the request to a WebSocket and connects it to the ticket's room until either side ends.
// The caller has checked the origin and used the ticket.
func Serve(w http.ResponseWriter, r *http.Request, t Ticket) error {
	c, err := websocket.Accept(w, r, nil) // nil options: the Origin must be this server's own host
	if err != nil {
		return err
	}
	defer c.CloseNow()
	c.SetReadLimit(readLimit)
	ctx := r.Context()
	first, cancel := context.WithTimeout(ctx, helloWithin)
	var h hello
	_, b, err := c.Read(first)
	cancel()
	if err != nil || json.Unmarshal(b, &h) != nil || h.T != "hello" {
		c.Close(websocket.StatusPolicyViolation, "hello expected")
		return nil
	}
	o, ok := t.Room.Join(ctx, t.Who, h.Caps, h.Resume, t.Wait)
	if !ok {
		why := o.Refused
		if why == "" {
			why = "ended"
		}
		c.Close(websocket.StatusNormalClosure, why)
		return nil
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		defer stop()
		tokens, last := float64(burst), time.Now()
		speech, heard := float64(speechBurst), time.Now()
		for {
			typ, b, err := c.Read(ctx)
			if err != nil {
				return
			}
			now := time.Now()
			if typ == websocket.MessageBinary { // speech for captions; the room drops it unless captions are on
				speech = min(speechBurst, speech+now.Sub(heard).Seconds()*speechPerSecond)
				heard = now
				if speech < float64(len(b)) {
					c.Close(websocket.StatusPolicyViolation, "too_much_speech")
					return
				}
				speech -= float64(len(b))
				t.Room.Speech(o.Peer.ID, b)
				continue
			}
			tokens = min(burst, tokens+now.Sub(last).Seconds()*perSecond)
			last = now
			if tokens < 1 {
				c.Close(websocket.StatusPolicyViolation, "too_many_messages")
				return
			}
			tokens--
			var m In
			if json.Unmarshal(b, &m) != nil || m.T == "" {
				continue
			}
			t.Room.Receive(o.Peer, &m)
		}
	}()
	ping := time.NewTicker(pingEvery)
	defer ping.Stop()
	write := func(b []byte) error {
		wctx, cancel := context.WithTimeout(ctx, writeTimeout)
		defer cancel()
		return c.Write(wctx, websocket.MessageText, b)
	}
	for {
		select {
		case b := <-o.Send:
			if err := write(b); err != nil {
				t.Room.Lost(o)
				return nil
			}
		case why := <-o.Kick:
			// Whatever is still queued goes first, so that the page sees why it was closed.
			for drained := false; !drained; {
				select {
				case b := <-o.Send:
					_ = write(b)
				default:
					drained = true
				}
			}
			c.Close(websocket.StatusNormalClosure, why)
			if why == "too_slow" {
				t.Room.Lost(o) // still in the meeting, without a connection: the grace period starts
			}
			return nil
		case <-ping.C:
			pctx, cancel := context.WithTimeout(ctx, writeTimeout)
			err := c.Ping(pctx)
			cancel()
			if err != nil {
				t.Room.Lost(o)
				return nil
			}
		case <-ctx.Done():
			t.Room.Lost(o)
			return nil
		}
	}
}
