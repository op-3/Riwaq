//go:build e2e

package captions

// An end-to-end check of a running caption service (the image, with whisper.cpp), the way an administrator and
// Meet use it. Opt in:
//
//	CAPTIONS_URL=http://127.0.0.1:8095 CAPTIONS_SECRET=... CAPTIONS_MODEL=whisper-small CAPTIONS_WAV=speech.wav \
//	CAPTIONS_LANG=ar go test -tags e2e -run TestLiveService -v ./internal/captions
//
// The model file must already be in the service's models folder (copied in by hand): installing it checks it.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestLiveService(t *testing.T) {
	base, secret := os.Getenv("CAPTIONS_URL"), os.Getenv("CAPTIONS_SECRET")
	model, wavPath, lang := os.Getenv("CAPTIONS_MODEL"), os.Getenv("CAPTIONS_WAV"), os.Getenv("CAPTIONS_LANG")
	if base == "" || secret == "" || model == "" || wavPath == "" || lang == "" {
		t.Skip("set CAPTIONS_URL, CAPTIONS_SECRET, CAPTIONS_MODEL, CAPTIONS_WAV and CAPTIONS_LANG")
	}
	call := func(method, path string, body any) Status {
		t.Helper()
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, base+path, rd)
		req.Header.Set("Authorization", "Bearer "+secret)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode >= 300 {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, b)
		}
		var st Status
		_ = json.Unmarshal(b, &st)
		return st
	}
	// Without the secret: refused.
	if res, err := http.Get(base + "/v1/status"); err != nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status without the secret: %v %v", res, err)
	}
	state := func(st Status) string {
		for _, m := range st.Models {
			if m.ID == model {
				return m.State
			}
		}
		return ""
	}
	st := call("GET", "/v1/status", nil)
	t.Logf("before: model %s, service %s, host %+v", state(st), st.State, st.Host)
	call("POST", "/v1/models/"+model, nil)
	for end := time.Now().Add(2 * time.Minute); state(st) != "installed"; time.Sleep(time.Second) {
		if st = call("GET", "/v1/status", nil); state(st) == "failed" || time.Now().After(end) {
			t.Fatalf("install: %+v", st.Models)
		}
	}
	st = call("PUT", "/v1/settings", Settings{Enabled: true, Models: map[string]string{lang: model}, Workers: 1, Threads: 4})
	for end := time.Now().Add(2 * time.Minute); st.State != "ready"; time.Sleep(time.Second) {
		if st = call("GET", "/v1/status", nil); time.Now().After(end) {
			t.Fatalf("not ready: %+v", st)
		}
	}
	t.Logf("ready: workers %+v", st.Workers)

	b, err := os.ReadFile(wavPath)
	if err != nil {
		t.Fatal(err)
	}
	pcm := b[44:] // 16 kHz mono 16-bit, from ffmpeg
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, _, err := websocket.Dial(ctx, strings.Replace(base, "http", "ws", 1)+"/v1/stream?lang="+lang,
		&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + secret}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	start := time.Now()
	go func() {
		// 100 ms pieces at the pace of speech, then a second of quiet, then the end.
		for i := 0; i < len(pcm); i += 3200 {
			_ = c.Write(ctx, websocket.MessageBinary, pcm[i:min(i+3200, len(pcm))])
			time.Sleep(100 * time.Millisecond)
		}
		_ = c.Write(ctx, websocket.MessageBinary, make([]byte, 32000))
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"t":"end"}`))
	}()
	var finals []string
	for {
		_, m, err := c.Read(ctx)
		if err != nil {
			break
		}
		var v struct {
			T     string `json:"t"`
			Text  string `json:"text"`
			Final bool   `json:"final"`
		}
		_ = json.Unmarshal(m, &v)
		t.Logf("%6.1fs %s final=%v %s", time.Since(start).Seconds(), v.T, v.Final, v.Text)
		if v.Final && v.Text != "" {
			finals = append(finals, v.Text)
		}
	}
	if len(finals) == 0 {
		t.Fatal("no caption")
	}
	st = call("GET", "/v1/status", nil)
	t.Logf("delay %+v, behind %d, workers %+v", st.Delay, st.Behind, st.Workers)
	if st.Delay.Measured == 0 {
		t.Fatal("delay not measured")
	}
}
