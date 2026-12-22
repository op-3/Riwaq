package captions

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MaxSegment is the longest stretch of speech recognized at once. The engine's audio window is set to it, which is
// what makes short segments fast: Whisper otherwise encodes 30 s whatever the length (measured: 38 s for one
// 30 s window with 4 threads of the benchmark laptop).
const MaxSegment = 10 * time.Second

// audioCtx is the encoder window for MaxSegment: 50 frames a second, with a little room.
const audioCtx = int(MaxSegment/time.Second)*50 + 64

// Programs are the recognition servers in the image.
type Programs struct {
	Whisper string // whisper.cpp's whisper-server
	VAD     string // Silero VAD model for whisper.cpp
	Llama   string // llama.cpp's llama-server
}

// Engine runs one model's recognition server as workers, one recognition at a time each, on loopback ports.
type Engine struct {
	Programs Programs
	Port     int // the first worker's; the next ones follow
	Log      *slog.Logger

	mu      sync.Mutex
	workers []*worker
	free    chan *worker
	stop    context.CancelFunc
}

type worker struct {
	llama    bool
	n        int
	port     int
	mu       sync.Mutex
	cmd      *exec.Cmd
	up       bool
	restarts int
	err      string
}

// WorkerView is one worker as the status shows it.
type WorkerView struct {
	Up       bool    `json:"up"`
	Restarts int     `json:"restarts"`
	Error    string  `json:"error,omitempty"`
	RSSMB    int     `json:"rssMB"`
	CPUSecs  float64 `json:"cpuSeconds"`
}

var ErrNotRunning = errors.New("captions engine is not running")

// Start (or restart) workers with this model, whose files are in dir.
func (e *Engine) Start(m Model, dir string, workers, threads int) {
	e.Stop()
	ctx, cancel := context.WithCancel(context.Background())
	e.mu.Lock()
	e.stop = cancel
	e.free = make(chan *worker, workers)
	e.workers = nil
	for i := 0; i < workers; i++ {
		w := &worker{n: i, port: e.Port + i, llama: m.engine == "llama"}
		e.workers = append(e.workers, w)
		go e.run(ctx, w, m, dir, threads)
	}
	e.mu.Unlock()
}

// Stop ends every worker.
func (e *Engine) Stop() {
	e.mu.Lock()
	stop := e.stop
	e.stop, e.workers, e.free = nil, nil, nil
	e.mu.Unlock()
	if stop != nil {
		stop()
	}
}

func (e *Engine) log() *slog.Logger {
	if e.Log != nil {
		return e.Log
	}
	return slog.Default()
}

// command is the worker's server, decoding greedily as in the benchmark.
func (e *Engine) command(w *worker, m Model, dir string, threads int) (string, []string) {
	args := []string{"-m", filepath.Join(dir, m.Files[0].Name), "-t", strconv.Itoa(threads), "--host", "127.0.0.1", "--port", strconv.Itoa(w.port)}
	if w.llama {
		return e.Programs.Llama, append(args, "--mmproj", filepath.Join(dir, m.Files[1].Name), "-c", "2048", "-np", "1", "--jinja")
	}
	return e.Programs.Whisper, append(args, "-ac", strconv.Itoa(audioCtx), "-nt", "-sns", "-nf", "-bs", "1", "-bo", "1", "--vad", "-vm", e.Programs.VAD)
}

// run keeps one worker's process alive, waiting longer after each crash.
func (e *Engine) run(ctx context.Context, w *worker, m Model, dir string, threads int) {
	bin, args := e.command(w, m, dir, threads)
	wait := time.Second
	for ctx.Err() == nil {
		cmd := exec.CommandContext(ctx, bin, args...)
		var stderr bytes.Buffer
		cmd.Stderr = &limited{w: &stderr, n: 64 << 10}
		started := time.Now()
		if err := cmd.Start(); err != nil {
			w.set(false, err.Error())
		} else {
			w.mu.Lock()
			w.cmd = cmd
			w.mu.Unlock()
			go e.ready(ctx, w)
			err := cmd.Wait()
			w.mu.Lock()
			w.cmd = nil
			w.mu.Unlock()
			if ctx.Err() != nil {
				return
			}
			msg := "stopped"
			if err != nil {
				msg = err.Error()
			}
			w.set(false, msg)
			e.log().Warn("captions worker stopped", "worker", w.n, "error", msg, "tail", tail(stderr.String(), 400))
		}
		w.mu.Lock()
		w.restarts++
		w.mu.Unlock()
		if time.Since(started) > time.Minute {
			wait = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, time.Minute)
	}
}

// ready waits for the worker to answer, then offers it for work.
func (e *Engine) ready(ctx context.Context, w *worker) {
	for ctx.Err() == nil {
		res, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/health", w.port))
		if err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				w.set(true, "")
				e.mu.Lock()
				if e.free != nil {
					select {
					case e.free <- w:
					default:
					}
				}
				e.mu.Unlock()
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (w *worker) set(up bool, err string) {
	w.mu.Lock()
	w.up, w.err = up, err
	w.mu.Unlock()
}

// Running reports whether at least one worker answers.
func (e *Engine) Running() bool {
	for _, v := range e.Workers() {
		if v.Up {
			return true
		}
	}
	return false
}

// Workers describes each worker, with its process's memory and CPU time where the system tells them.
func (e *Engine) Workers() []WorkerView {
	e.mu.Lock()
	ws := append([]*worker(nil), e.workers...)
	e.mu.Unlock()
	out := make([]WorkerView, len(ws))
	for i, w := range ws {
		w.mu.Lock()
		out[i] = WorkerView{Up: w.up, Restarts: w.restarts, Error: w.err}
		if w.cmd != nil && w.cmd.Process != nil {
			out[i].RSSMB, out[i].CPUSecs = processUsage(w.cmd.Process.Pid)
		}
		w.mu.Unlock()
	}
	return out
}

// Transcribe recognizes 16 kHz mono speech. wait: how long to wait for a free worker; 0 means only if one is free now.
func (e *Engine) Transcribe(ctx context.Context, pcm []int16, lang string, wait time.Duration) (string, error) {
	e.mu.Lock()
	free := e.free
	e.mu.Unlock()
	if free == nil {
		return "", ErrNotRunning
	}
	var w *worker
	if wait == 0 {
		select {
		case w = <-free:
		default:
			return "", ErrBusy
		}
	} else {
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case w = <-free:
		case <-t.C:
			return "", ErrBusy
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	text, err := w.infer(ctx, pcm, lang)
	if err != nil && ctx.Err() != nil { // nobody wants it any more; the worker is fine
		select {
		case free <- w:
		default:
		}
		return "", ctx.Err()
	}
	if err != nil {
		e.log().Warn("captions recognition failed", "worker", w.n, "error", err) // never the speech or its text
		w.set(false, err.Error())
		go e.ready(context.Background(), w) // back when it answers again
		return "", err
	}
	select {
	case free <- w:
	default:
	}
	return text, nil
}

var ErrBusy = errors.New("captions are behind: every worker is busy")

func (w *worker) infer(ctx context.Context, pcm []int16, lang string) (string, error) {
	if w.llama {
		return w.chat(ctx, pcm)
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "speech.wav")
	_, _ = fw.Write(wav(pcm))
	_ = mw.WriteField("language", lang)
	_ = mw.WriteField("response_format", "json")
	_ = mw.WriteField("temperature", "0")
	_ = mw.Close()
	var out struct {
		Text  string `json:"text"`
		Error string `json:"error"`
	}
	if err := w.post(ctx, "/inference", mw.FormDataContentType(), &body, &out); err != nil {
		return "", err
	}
	if out.Error != "" {
		return "", errors.New(out.Error)
	}
	return strings.TrimSpace(out.Text), nil
}

// chat asks llama-server, with the instruction Audar's model card gives. The answer is
// "language Arabic<asr_text>" and the text; maxTokens is room for more words than 10 s of speech holds.
func (w *worker) chat(ctx context.Context, pcm []int16) (string, error) {
	const maxTokens = 200
	type part map[string]any
	body, _ := json.Marshal(part{"temperature": 0, "max_tokens": maxTokens, "cache_prompt": false, "messages": []part{
		{"role": "system", "content": "فرّغ الكلام العربي التالي."},
		{"role": "user", "content": []part{{"type": "input_audio", "input_audio": part{"data": wav(pcm), "format": "wav"}}}},
	}}) // encoding/json writes the WAV's bytes as base64
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := w.post(ctx, "/v1/chat/completions", "application/json", bytes.NewReader(body), &out); err != nil {
		return "", err
	}
	if len(out.Choices) == 0 {
		return "", errors.New("engine answered nothing")
	}
	text := out.Choices[0].Message.Content
	if _, after, ok := strings.Cut(text, "<asr_text>"); ok {
		text = after
	}
	return strings.TrimSpace(text), nil
}

func (w *worker) post(ctx context.Context, path, contentType string, body io.Reader, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d%s", w.port, path), body)
	req.Header.Set("Content-Type", contentType)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("engine answered %d", res.StatusCode)
	}
	return json.Unmarshal(b, out)
}

// wav wraps 16 kHz mono 16-bit samples in a WAV header.
func wav(pcm []int16) []byte {
	var b bytes.Buffer
	n := uint32(len(pcm) * 2)
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, 36+n)
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(16000), uint32(32000), uint16(2), uint16(16)} {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, n)
	_ = binary.Write(&b, binary.LittleEndian, pcm)
	return b.Bytes()
}

type limited struct {
	w io.Writer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	if l.n > 0 {
		k := min(len(p), l.n)
		_, _ = l.w.Write(p[:k])
		l.n -= k
	}
	return len(p), nil
}

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

// processUsage reads a process's resident memory and CPU time from /proc; zero where there is none.
func processUsage(pid int) (rssMB int, cpu float64) {
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid)); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(l, "VmRSS:") {
				if f := strings.Fields(l); len(f) >= 2 {
					kb, _ := strconv.Atoi(f[1])
					rssMB = kb / 1024
				}
			}
		}
	}
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		s := string(b)
		if i := strings.LastIndexByte(s, ')'); i > 0 {
			f := strings.Fields(s[i+1:])
			if len(f) > 13 {
				ut, _ := strconv.ParseFloat(f[11], 64)
				st, _ := strconv.ParseFloat(f[12], 64)
				cpu = (ut + st) / 100 // clock ticks: 100 a second on Linux
			}
		}
	}
	return rssMB, cpu
}
