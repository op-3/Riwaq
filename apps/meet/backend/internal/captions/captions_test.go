package captions

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeRecognizer answers with the length of what it got, so the test sees which audio went where.
type fakeRecognizer struct {
	mu    sync.Mutex
	calls []int
	busy  bool
}

func (f *fakeRecognizer) Transcribe(_ context.Context, pcm []int16, lang string, wait time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.busy {
		return "", ErrBusy
	}
	f.calls = append(f.calls, len(pcm))
	return lang + " " + strconv.Itoa(len(pcm)/rate*1000+len(pcm)%rate*1000/rate) + "ms", nil
}

func tone(ms int, amp float64) []int16 {
	out := make([]int16, rate*ms/1000)
	for i := range out {
		out[i] = int16(amp * 32767 * math.Sin(2*math.Pi*220*float64(i)/rate))
	}
	return out
}

func noise(ms int, amp float64) []int16 {
	out := make([]int16, rate*ms/1000)
	x := uint32(1)
	for i := range out {
		x = x*1664525 + 1013904223
		out[i] = int16(amp * 32767 * (float64(x>>16)/32768 - 1))
	}
	return out
}

func collect(t *testing.T, s *Stream, got *[]Caption, mu *sync.Mutex, n int) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		mu.Lock()
		k := 0
		for _, c := range *got {
			if c.Final {
				k++
			}
		}
		mu.Unlock()
		if k >= n {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("waited for %d finals: %+v", n, *got)
		}
	}
}

// Speech between quiet room noise is cut into utterances at pauses; long speech at MaxSegment; a click is ignored.
func TestStreamCutsUtterances(t *testing.T) {
	f := &fakeRecognizer{}
	var mu sync.Mutex
	var got []Caption
	s := NewStream(context.Background(), "ar", f, func(c Caption) { mu.Lock(); got = append(got, c); mu.Unlock() })
	clock := time.Unix(0, 0)
	s.now = func() time.Time { return clock }
	feed := func(pcm []int16) {
		for i := 0; i < len(pcm); i += frame {
			s.Write(pcm[i:min(i+frame, len(pcm))])
			clock = clock.Add(20 * time.Millisecond)
		}
	}
	feed(noise(2000, 0.002)) // the room: the floor settles
	feed(tone(100, 0.3))     // a click: too short to be speech
	feed(noise(1000, 0.002))
	feed(tone(1500, 0.3)) // an utterance
	feed(noise(1000, 0.002))
	collect(t, s, &got, &mu, 1)
	feed(tone(12000, 0.3)) // longer than MaxSegment: cut there
	feed(noise(1000, 0.002))
	s.Close(time.Second)
	collect(t, s, &got, &mu, 3)

	f.mu.Lock()
	defer f.mu.Unlock()
	var finals []Caption
	for _, c := range got {
		if c.Final {
			finals = append(finals, c)
		}
	}
	// 1.5 s of speech, with up to 200 ms before it and the 600 ms pause after it.
	if n := f.calls[0]; n < rate*1500/1000 || n > rate*2400/1000 {
		t.Fatalf("first utterance: %d samples", n)
	}
	if finals[0].Text == "" || finals[0].Seq != 0 || finals[1].Seq != 1 || finals[2].Seq != 2 {
		t.Fatalf("finals: %+v", finals)
	}
	for _, n := range f.calls {
		if n > int(MaxSegment/time.Second)*rate {
			t.Fatalf("a segment longer than MaxSegment: %d samples", n)
		}
	}
	// Interims were asked for while the long utterance went on.
	if len(f.calls) <= 3 {
		t.Fatalf("no interim recognitions: %v", f.calls)
	}
}

// When every worker is busy a final is dropped, and the service learns it is behind.
func TestStreamBehind(t *testing.T) {
	f := &fakeRecognizer{busy: true}
	behind := make(chan struct{}, 1)
	s := NewStream(context.Background(), "en", f, func(Caption) {})
	s.Behind = func() { behind <- struct{}{} }
	s.Write(noise(1000, 0.002))
	s.Write(tone(1000, 0.3))
	s.Close(time.Second)
	select {
	case <-behind:
	case <-time.After(3 * time.Second):
		t.Fatal("not told it was behind")
	}
}

// slowInterim holds an interim until it is given up; a final answers at once.
type slowInterim struct{ given chan struct{} }

func (f slowInterim) Transcribe(ctx context.Context, _ []int16, _ string, wait time.Duration) (string, error) {
	if wait > 0 {
		return "final", nil
	}
	<-ctx.Done()
	close(f.given)
	return "", ctx.Err()
}

// A final doesn't wait for the interim before it.
func TestFinalGivesUpInterim(t *testing.T) {
	f := slowInterim{make(chan struct{})}
	got := make(chan Caption, 1)
	s := NewStream(context.Background(), "ar", f, func(c Caption) { got <- c })
	s.speech = minSpeech
	s.recognize(tone(500, 0.3), false)
	s.cur, s.on = tone(1000, 0.3), true
	s.Close(3 * time.Second)
	select {
	case c := <-got:
		if !c.Final || c.Text != "final" {
			t.Fatalf("got %+v", c)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the final waited for the interim")
	}
	<-f.given
}

func TestCleanDropsPhantoms(t *testing.T) {
	for in, want := range map[string]string{
		"اشتركوا في القناة":         "",
		" Thank you for watching! ": "",
		"[Music]":                   "",
		"...":                       "",
		"(تصفيق) أهلا بكم في الاجتماع":                  "أهلا بكم في الاجتماع",
		"The budget is ready [inaudible].":              "The budget is ready .",
		"مرحبا":                                         "مرحبا",
		"هل " + strings.Repeat("تريد أن ", 90) + "نبدأ": "هل تريد أن نبدأ",
		strings.Repeat("نحن ", 60):                      "نحن",
		"no no no, wait":                                "no no no, wait",
	} {
		if got := clean(in); got != want {
			t.Errorf("clean(%q) = %q, want %q", in, got, want)
		}
	}
}

// A model is downloaded (resumed after an interruption), kept only when its checksum matches, and removed.
func TestStoreDownload(t *testing.T) {
	body := []byte("pretend this is a ggml model file, all weights and no code")
	sum := sha256.Sum256(body)
	var mu sync.Mutex
	ranges := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ranges = append(ranges, r.Header.Get("Range"))
		mu.Unlock()
		http.ServeContent(w, r, "m.bin", time.Time{}, bytesReader(body))
	}))
	defer srv.Close()
	old := Catalog
	defer func() { Catalog = old }()
	Catalog = []Model{
		{ID: "good", Files: []File{{Name: "good.bin", URL: srv.URL, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body))}, {Name: "encoder.bin", URL: srv.URL, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body))}}},
		{ID: "bad", Files: []File{{Name: "bad.bin", URL: srv.URL, SHA256: hex.EncodeToString(make([]byte, 32)), Size: int64(len(body))}}},
	}
	dir := t.TempDir()
	// Half of it is already there, from an earlier try.
	if err := os.WriteFile(filepath.Join(dir, "good.bin.part"), body[:20], 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Store{Dir: dir}
	if err := s.Download("nope"); err != ErrUnknownModel {
		t.Fatalf("unknown model: %v", err)
	}
	for _, id := range []string{"good", "bad"} {
		if err := s.Download(id); err != nil {
			t.Fatal(err)
		}
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		st := s.State()
		if st["good"].State == "installed" && st["bad"].State == "failed" {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("states: %+v", st)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "good.bin")); string(b) != string(body) {
		t.Fatalf("installed file: %q", b)
	}
	if _, err := os.Stat(filepath.Join(dir, "bad.bin")); !os.IsNotExist(err) {
		t.Fatalf("a file with the wrong checksum was kept: %v", err)
	}
	mu.Lock()
	resumed := false
	for _, r := range ranges {
		resumed = resumed || r == "bytes=20-"
	}
	mu.Unlock()
	if !resumed {
		t.Fatalf("the download did not resume: %v", ranges)
	}
	if p, ok := s.Installed("good"); !ok || p.ID != "good" || s.State()["good"].Done != 2*int64(len(body)) {
		t.Fatalf("installed: %+v %v", p, ok)
	}
	if err := s.Remove("good"); err != nil {
		t.Fatal(err)
	}
	if s.State()["good"].State != "absent" {
		t.Fatalf("removed: %+v", s.State()["good"])
	}
}

func TestSettings(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	if st := loadSettings(p); st.Enabled || st.Workers != 1 || st.Threads != 4 {
		t.Fatalf("defaults: %+v", st)
	}
	for _, bad := range []Settings{
		{Models: map[string]string{"ar": "nope"}, Workers: 1, Threads: 4}, {Workers: 0, Threads: 4}, {Workers: 1, Threads: 99},
		{Models: map[string]string{"en": "audar-flash"}, Workers: 1, Threads: 4}, // Arabic only
		{Enabled: true, Workers: 1, Threads: 4}} {
		if bad.valid() {
			t.Fatalf("accepted %+v", bad)
		}
	}
	in := Settings{Enabled: true, Models: map[string]string{"ar": "audar-flash", "en": "whisper-small"}, Workers: 2, Threads: 3}
	if err := saveSettings(p, in); err != nil {
		t.Fatal(err)
	}
	if st := loadSettings(p); !reflect.DeepEqual(st, in) {
		t.Fatalf("saved %+v, read %+v", in, st)
	}
}

func TestWav(t *testing.T) {
	b := wav([]int16{1, -1, 300})
	if len(b) != 44+6 || string(b[:4]) != "RIFF" || string(b[8:16]) != "WAVEfmt " || string(b[36:40]) != "data" ||
		binary.LittleEndian.Uint32(b[24:]) != 16000 || binary.LittleEndian.Uint16(b[34:]) != 16 || binary.LittleEndian.Uint32(b[40:]) != 6 {
		t.Fatalf("header: %x", b[:44])
	}
}

type readSeeker struct{ *strings.Reader }

func bytesReader(b []byte) readSeeker { return readSeeker{strings.NewReader(string(b))} }

// A file copied in by hand (a server without internet) is used only after it is checked, without downloading it;
// a file checked as an earlier version is replaced; an installed model is not downloaded again.
func TestStoreCopiedIn(t *testing.T) {
	body := []byte("weights copied in by an administrator")
	sum := sha256.Sum256(body)
	var mu sync.Mutex
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		mu.Unlock()
		http.ServeContent(w, r, "m.bin", time.Time{}, bytesReader(body))
	}))
	defer srv.Close()
	old := Catalog
	defer func() { Catalog = old }()
	Catalog = []Model{{ID: "m", Files: []File{{Name: "m.bin", URL: srv.URL, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body))}}}}
	dir := t.TempDir()
	s := &Store{Dir: dir}
	wait := func(state string) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); s.State()["m"].State != state; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("state %+v, want %s", s.State()["m"], state)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "m.bin"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Installed("m"); ok || s.State()["m"].State != "unverified" {
		t.Fatalf("a file nobody checked is used: %+v", s.State()["m"])
	}
	_ = s.Download("m")
	wait("installed")
	_ = s.Download("m") // installed: nothing to do
	wait("installed")
	mu.Lock()
	if requests != 0 {
		t.Fatalf("downloaded %d times", requests)
	}
	mu.Unlock()

	// The file was checked as another version: shown as outdated, and installing downloads the current one.
	if err := os.WriteFile(filepath.Join(dir, "m.bin.sha256"), []byte("0000\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if st := s.State()["m"].State; st != "outdated" {
		t.Fatalf("an earlier version: %s", st)
	}
	_ = s.Download("m")
	wait("installed")
	mu.Lock()
	if requests != 1 {
		t.Fatalf("requests: %d", requests)
	}
	mu.Unlock()
}
