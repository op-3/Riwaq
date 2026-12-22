package captions

import (
	"context"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// Service is the caption service: models, settings, an engine for each model in use, and the streams Meet opens. Only Meet talks to it,
// on the internal network, with CAPTIONS_SECRET.
type Service struct {
	Store    *Store
	Programs Programs
	DataDir  string
	Secret   string
	// MaxStreams: speakers recognized at once (Meet opens one stream per speaker who is talking with captions on).
	MaxStreams int
	Log        *slog.Logger

	mu       sync.Mutex
	settings Settings
	engines  map[string]*engineFor // by model ID
	streams  atomic.Int64
	behind   atomic.Int64
	loaded   bool
	took     []time.Duration // the latest finals' recognition times, newest last
}

type engineFor struct {
	*Engine
	workers, threads int
}

// recordTook keeps a final's recognition time; Status reports over the latest 100.
func (s *Service) recordTook(d time.Duration) {
	s.mu.Lock()
	s.took = append(s.took, d)
	if len(s.took) > 100 {
		s.took = s.took[len(s.took)-100:]
	}
	s.mu.Unlock()
}

func (s *Service) delay() (median, p90 int64, n int) {
	s.mu.Lock()
	ds := slices.Clone(s.took)
	s.mu.Unlock()
	if len(ds) == 0 {
		return 0, 0, 0
	}
	slices.Sort(ds)
	return ds[len(ds)/2].Milliseconds(), ds[len(ds)*9/10].Milliseconds(), len(ds)
}

func (s *Service) settingsPath() string { return filepath.Join(s.DataDir, "settings.json") }

func (s *Service) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.loaded {
		s.settings, s.loaded = loadSettings(s.settingsPath()), true
	}
	return s.settings
}

// Run keeps the engines as the settings say, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		s.reconcile()
		select {
		case <-ctx.Done():
			s.mu.Lock()
			defer s.mu.Unlock()
			for _, e := range s.engines {
				e.Stop()
			}
			return
		case <-t.C:
		}
	}
}

func (s *Service) reconcile() {
	st := s.Settings()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.engines == nil {
		s.engines = map[string]*engineFor{}
	}
	for i, c := range Catalog {
		m, installed := s.Store.Installed(c.ID)
		want, e := st.uses(c.ID) && installed, s.engines[c.ID]
		if e != nil && (!want || e.workers != st.Workers || e.threads != st.Threads) {
			e.Stop()
			delete(s.engines, c.ID)
			e = nil
		}
		if want && e == nil {
			e = &engineFor{&Engine{Programs: s.Programs, Port: 18100 + 10*i, Log: s.Log}, st.Workers, st.Threads}
			e.Start(m, s.Store.Dir, st.Workers, st.Threads)
			s.engines[c.ID] = e
		}
	}
}

// Status is what an administrator sees of the service.
type Status struct {
	Settings Settings `json:"settings"`
	State    string   `json:"state"` // off, no_model, starting, ready, failing
	// Languages that are recognized now, and each model in use with its workers.
	Languages []string                `json:"languages"`
	Workers   map[string][]WorkerView `json:"workers"`
	Streams   int64                   `json:"streams"`
	Behind    int64                   `json:"behind"` // finals dropped because every worker was busy, since the service started
	// Delay: how long recognizing an utterance took, after the pause that ends it (PauseMs), over the latest
	// Measured finals; nothing until there are some.
	Delay  DelayView   `json:"delay"`
	Host   HostView    `json:"host"`
	Models []ModelView `json:"models"`
}

type DelayView struct {
	MedianMs int64 `json:"medianMs"`
	P90Ms    int64 `json:"p90Ms"`
	Measured int   `json:"measured"`
	PauseMs  int64 `json:"pauseMs"`
}

type ModelView struct {
	Model
	Install
}

// HostView is the machine the service runs on, as far as it can tell from inside its container.
type HostView struct {
	CPUs     int    `json:"cpus"`
	MemTotal int64  `json:"memTotalMB"`
	MemFree  int64  `json:"memAvailableMB"`
	DiskFree int64  `json:"diskFreeMB"`
	ModelsMB int64  `json:"modelsMB"`
	GPU      string `json:"gpu"` // "none": this version recognizes on the CPU only
}

func (s *Service) Status() Status {
	st := s.Settings()
	out := Status{Settings: st, Languages: []string{}, Workers: map[string][]WorkerView{}, Streams: s.streams.Load(), Behind: s.behind.Load(), Host: s.host()}
	out.Delay.MedianMs, out.Delay.P90Ms, out.Delay.Measured = s.delay()
	out.Delay.PauseMs = endPause * 20
	states := s.Store.State()
	for _, m := range Catalog {
		out.Models = append(out.Models, ModelView{m, states[m.ID]})
	}
	if !st.Enabled {
		out.State = "off"
		return out
	}
	// The service is as well as its worst language.
	out.State = "ready"
	for _, lang := range []string{"ar", "en"} {
		id := st.Models[lang]
		if id == "" {
			continue
		}
		e := s.engine(id)
		if e == nil {
			out.State = "starting"
			if states[id].State != "installed" {
				out.State = "no_model"
			}
			continue
		}
		ws := e.Workers()
		out.Workers[id] = ws
		if e.Running() {
			out.Languages = append(out.Languages, lang)
			continue
		}
		if out.State == "ready" {
			out.State = "starting"
		}
		if slices.ContainsFunc(ws, func(w WorkerView) bool { return w.Restarts > 0 }) {
			out.State = "failing"
		}
	}
	return out
}

func (s *Service) engine(id string) *Engine {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.engines[id]; e != nil {
		return e.Engine
	}
	return nil
}

func (s *Service) host() HostView {
	h := HostView{CPUs: runtime.NumCPU(), GPU: "none"}
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			f := strings.Fields(l)
			if len(f) >= 2 {
				var kb int64
				_ = json.Unmarshal([]byte(f[1]), &kb)
				switch f[0] {
				case "MemTotal:":
					h.MemTotal = kb / 1024
				case "MemAvailable:":
					h.MemFree = kb / 1024
				}
			}
		}
	}
	h.DiskFree = diskFreeMB(s.Store.Dir)
	if es, err := os.ReadDir(s.Store.Dir); err == nil {
		for _, e := range es {
			if i, err := e.Info(); err == nil {
				h.ModelsMB += i.Size() >> 20
			}
		}
	}
	return h
}

func (s *Service) authorized(r *http.Request) bool {
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	return s.Secret != "" && subtle.ConstantTimeCompare([]byte(got), []byte(s.Secret)) == 1
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func problem(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]any{"status": status, "code": code})
}

// Handler: GET /health (no secret: the container's health check); the rest needs the secret.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })
	auth := func(f http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !s.authorized(r) {
				problem(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			f(w, r)
		}
	}
	mux.HandleFunc("GET /v1/status", auth(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, s.Status()) }))
	mux.HandleFunc("POST /v1/models/{id}", auth(func(w http.ResponseWriter, r *http.Request) {
		if err := s.Store.Download(r.PathValue("id")); errors.Is(err, ErrUnknownModel) {
			problem(w, 404, "not_found")
			return
		}
		writeJSON(w, 202, s.Status())
	}))
	mux.HandleFunc("DELETE /v1/models/{id}", auth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if s.Settings().uses(id) {
			problem(w, 409, "model_in_use") // choose another model or turn captions off first
			return
		}
		if err := s.Store.Remove(id); errors.Is(err, ErrUnknownModel) {
			problem(w, 404, "not_found")
			return
		} else if err != nil {
			problem(w, 500, "remove_failed")
			return
		}
		writeJSON(w, 200, s.Status())
	}))
	mux.HandleFunc("PUT /v1/settings", auth(func(w http.ResponseWriter, r *http.Request) {
		var in Settings
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil || !in.valid() {
			problem(w, 422, "invalid")
			return
		}
		for _, id := range in.Models {
			if _, ok := s.Store.Installed(id); in.Enabled && !ok {
				problem(w, 409, "model_not_installed")
				return
			}
		}
		if err := saveSettings(s.settingsPath(), in); err != nil {
			problem(w, 500, "save_failed")
			return
		}
		s.mu.Lock()
		s.settings, s.loaded = in, true
		s.mu.Unlock()
		s.reconcile()
		writeJSON(w, 200, s.Status())
	}))
	mux.HandleFunc("GET /v1/stream", auth(s.stream))
	return mux
}

// stream: a WebSocket per speaker. In: binary messages of 16 kHz mono 16-bit little-endian samples. Out: text
// messages {"t":"caption",seq,text,final} and {"t":"behind"}. ?lang=ar|en is the language spoken.
func (s *Service) stream(w http.ResponseWriter, r *http.Request) {
	lang := r.URL.Query().Get("lang")
	if lang != "ar" && lang != "en" {
		problem(w, 422, "invalid_language")
		return
	}
	eng := s.engine(s.Settings().Models[lang])
	if eng == nil || !eng.Running() {
		problem(w, 503, "not_ready")
		return
	}
	if n := s.streams.Add(1); s.MaxStreams > 0 && n > int64(s.MaxStreams) {
		s.streams.Add(-1)
		problem(w, 503, "too_many_streams")
		return
	}
	defer s.streams.Add(-1)
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(64 << 10)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	out := make(chan any, 32)
	st := NewStream(ctx, lang, eng, func(cp Caption) {
		select {
		case out <- map[string]any{"t": "caption", "seq": cp.Seq, "text": cp.Text, "final": cp.Final}:
		default:
		}
	})
	st.Took = s.recordTook
	st.Behind = func() {
		s.behind.Add(1)
		select {
		case out <- map[string]any{"t": "behind"}:
		default:
		}
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case m := <-out:
				b, _ := json.Marshal(m)
				if c.Write(ctx, websocket.MessageText, b) != nil {
					cancel()
					return
				}
			}
		}
	}()
	for {
		typ, b, err := c.Read(ctx)
		if err != nil {
			st.Close(finalWait + 30*time.Second) // the last utterance's text still goes out
			time.Sleep(100 * time.Millisecond)
			return
		}
		if typ == websocket.MessageText { // {"t":"end"}: the speaker stopped; what is left goes out, then it closes
			st.Close(finalWait + 30*time.Second)
			time.Sleep(100 * time.Millisecond)
			_ = c.Close(websocket.StatusNormalClosure, "")
			return
		}
		if len(b)%2 != 0 {
			continue
		}
		pcm := make([]int16, len(b)/2)
		for i := range pcm {
			pcm[i] = int16(binary.LittleEndian.Uint16(b[2*i:]))
		}
		st.Write(pcm)
	}
}
