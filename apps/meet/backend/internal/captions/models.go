// Package captions is Riwaq Meet's optional live-caption service: speech recognition on the organization's own
// server, with models an administrator installs. Speech arrives as 16 kHz audio from each speaker's page through
// Meet; text goes back to the meeting and is never stored.
package captions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Model is one speech-recognition model the service can install. Each file comes from a pinned revision and is
// checked against its SHA-256 before it is used; ggml and gguf files hold weights only (no code is loaded from them).
type Model struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Files     []File   `json:"files"` // the first is the model; Audar's second is its audio encoder
	Languages []string `json:"languages"`
	License   string   `json:"license"`
	// LicenseURL: the terms an administrator accepts by installing the model.
	LicenseURL string `json:"licenseUrl"`
	// RAMMB: memory one worker held in the benchmark, on Threads CPU threads.
	RAMMB   int `json:"ramMB"`
	Threads int `json:"threads"`
	// WordErrors: the benchmark's word error rate in percent, by set; Speed: seconds of work for each second of
	// speech (docs/architecture/meet.md says on what).
	WordErrors map[string]float64 `json:"wordErrors"`
	Speed      float64            `json:"speed"`
	// Default: the languages this model is recommended for.
	Default []string `json:"default"`

	engine string // whisper, llama
}

// File is one file of a model.
type File struct {
	Name   string `json:"name"`
	URL    string `json:"-"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

const (
	whisperRepo = "https://huggingface.co/ggerganov/whisper.cpp/resolve/5359861c739e955e79d9a303bcbc70fb988958b1/"
	audarRepo   = "https://huggingface.co/audarai/Audar-ASR-V1-Flash/resolve/54274d39245beba38f30048128e231d4176bd91d/"
)

// Catalog is the models this version of the service supports: the ones that keep up with speech on a CPU. Whisper
// medium and large-v3-turbo were measured too, and need 2 to 3 seconds for each second of speech.
var Catalog = []Model{
	{ID: "audar-flash", Name: "Audar ASR V1 Flash", engine: "llama", Languages: []string{"ar"}, Default: []string{"ar"},
		License: "AudarAI Open License v1.0", LicenseURL: "https://huggingface.co/audarai/Audar-ASR-V1-Flash",
		RAMMB: 1790, Threads: 4, Speed: 0.63,
		WordErrors: map[string]float64{"msa": 29.2, "najdi": 35.3, "gulf": 55.4, "emirati": 49.8},
		Files: []File{
			{Name: "Audar-ASR-V1-Flash-Q8_0.gguf", URL: audarRepo + "Audar-ASR-V1-Flash-Q8_0.gguf",
				SHA256: "1b01c707fcf162ef8e844a89f0833bd0d005933342e0c37fa8da164497a9fb38", Size: 639442784},
			{Name: "mmproj-Audar-ASR-V1-Flash.gguf", URL: audarRepo + "mmproj-Audar-ASR-V1-Flash.gguf",
				SHA256: "73f06fc82a009b4a9d6c825782a3676cb553402b3a5ecc27ae77a92caa6b7fa9", Size: 378575424},
		}},
	{ID: "whisper-small", Name: "Whisper small", engine: "whisper", Languages: []string{"ar", "en"}, Default: []string{"en"},
		License: "MIT", LicenseURL: "https://github.com/openai/whisper/blob/main/LICENSE",
		RAMMB: 400, Threads: 4, Speed: 0.55,
		WordErrors: map[string]float64{"english": 7.8, "msa": 56.4, "najdi": 59.2, "gulf": 77.0, "emirati": 73.7},
		Files: []File{{Name: "ggml-small-q8_0.bin", URL: whisperRepo + "ggml-small-q8_0.bin",
			SHA256: "49c8fb02b65e6049d5fa6c04f81f53b867b5ec9540406812c643f177317f779f", Size: 264464607}}},
}

func modelByID(id string) (Model, bool) {
	for _, m := range Catalog {
		if m.ID == id {
			return m, true
		}
	}
	return Model{}, false
}

// Install is a model's state on this server.
type Install struct {
	// absent, downloading, verifying, installed, failed; unverified (copied in by hand, not checked yet);
	// outdated (an earlier version of the model: installing replaces it).
	State string     `json:"state"`
	Done  int64      `json:"done"` // bytes downloaded
	Error string     `json:"error,omitempty"`
	At    *time.Time `json:"at,omitempty"`
}

// Store keeps models in a directory: <file> once verified, <file>.part while downloading.
type Store struct {
	Dir  string
	HTTP *http.Client

	mu      sync.Mutex
	work    map[string]*Install
	cancels map[string]context.CancelFunc
}

var ErrUnknownModel = errors.New("unknown model")

func (s *Store) path(f File) string { return filepath.Join(s.Dir, f.Name) }

// A model file is used only once its SHA-256 has been checked; the check is recorded beside it.
func (s *Store) mark(f File) string { return s.path(f) + ".sha256" }

// checked is the SHA-256 the file was checked as; empty when it is not here or was not checked.
func (s *Store) checked(f File) string {
	if _, err := os.Stat(s.path(f)); err != nil {
		return ""
	}
	b, _ := os.ReadFile(s.mark(f))
	return strings.TrimSpace(string(b))
}

func (s *Store) onDisk(m Model) Install {
	in := Install{State: "installed"}
	for _, f := range m.Files {
		st, err := os.Stat(s.path(f))
		if err != nil {
			return Install{State: "absent"}
		}
		in.Done += st.Size()
		t := st.ModTime()
		in.At = &t
		switch s.checked(f) {
		case f.SHA256:
		case "": // copied in by hand (a server without internet): installing it checks it first
			if in.State == "installed" {
				in.State = "unverified"
			}
		default: // checked as another version, which this release no longer uses
			in.State = "outdated"
		}
	}
	return in
}

// State of every catalog model.
func (s *Store) State() map[string]Install {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]Install{}
	for _, m := range Catalog {
		if w := s.work[m.ID]; w != nil {
			out[m.ID] = *w
			continue
		}
		out[m.ID] = s.onDisk(m)
	}
	return out
}

// Installed reports whether every file of the model is on disk and checked.
func (s *Store) Installed(id string) (Model, bool) {
	m, ok := modelByID(id)
	return m, ok && s.State()[id].State == "installed"
}

// Download fetches a model in the background, resuming a partial file, and keeps it only if its SHA-256 matches.
func (s *Store) Download(id string) error {
	m, ok := modelByID(id)
	if !ok {
		return ErrUnknownModel
	}
	s.mu.Lock()
	if s.work == nil {
		s.work, s.cancels = map[string]*Install{}, map[string]context.CancelFunc{}
	}
	if w := s.work[id]; w != nil && (w.State == "downloading" || w.State == "verifying") || w == nil && s.onDisk(m).State == "installed" {
		s.mu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.work[id], s.cancels[id] = &Install{State: "downloading"}, cancel
	s.mu.Unlock()
	go func() {
		var err error
		var before int64 // bytes of the files already done
		for _, f := range m.Files {
			if err = s.fetch(ctx, m.ID, f, before); err != nil {
				break
			}
			before += f.Size
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.cancels, id)
		if err != nil {
			s.work[id] = &Install{State: "failed", Error: err.Error()}
			return
		}
		delete(s.work, id)
	}()
	return nil
}

func (s *Store) progress(id string, f func(*Install)) {
	s.mu.Lock()
	if w := s.work[id]; w != nil {
		f(w)
	}
	s.mu.Unlock()
}

func (s *Store) fetch(ctx context.Context, id string, m File, before int64) error {
	if err := os.MkdirAll(s.Dir, 0o750); err != nil {
		return err
	}
	part := s.path(m) + ".part"
	switch _, err := os.Stat(s.path(m)); {
	case err != nil: // not here
	case s.checked(m) == m.SHA256:
		return nil
	case s.checked(m) != "": // an earlier version: replaced, not resumed
		_ = os.Remove(s.path(m))
		_ = os.Remove(part)
	default: // copied in by hand: checked like a finished download
		_ = os.Rename(s.path(m), part)
	}
	_ = os.Remove(s.mark(m))
	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	defer f.Close()
	have, _ := f.Seek(0, io.SeekEnd)
	if have > m.Size {
		have = 0
		_ = f.Truncate(0)
		_, _ = f.Seek(0, io.SeekStart)
	}
	if have < m.Size {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, m.URL, nil)
		if have > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
		}
		c := s.HTTP
		if c == nil {
			c = http.DefaultClient
		}
		res, err := c.Do(req)
		if err != nil {
			return fmt.Errorf("download: %w", err)
		}
		defer res.Body.Close()
		switch {
		case res.StatusCode == http.StatusOK && have > 0: // the source ignored the range: start over
			have = 0
			_ = f.Truncate(0)
			_, _ = f.Seek(0, io.SeekStart)
		case res.StatusCode != http.StatusOK && res.StatusCode != http.StatusPartialContent:
			return fmt.Errorf("download: the source answered %d", res.StatusCode)
		}
		buf := make([]byte, 1<<20)
		for done := have; ; {
			n, rerr := res.Body.Read(buf)
			if n > 0 {
				if done+int64(n) > m.Size {
					return errors.New("download: larger than expected")
				}
				if _, err := f.Write(buf[:n]); err != nil {
					return err
				}
				done += int64(n)
				s.progress(id, func(w *Install) { w.State, w.Done = "downloading", before+done })
			}
			if errors.Is(rerr, io.EOF) {
				break
			}
			if rerr != nil {
				return fmt.Errorf("download: %w", rerr)
			}
		}
	}
	s.progress(id, func(w *Install) { w.State, w.Done = "verifying", before+m.Size })
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	r, err := os.Open(part)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(h, r)
	r.Close()
	if err != nil {
		return err
	}
	if n != m.Size || hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		_ = os.Remove(part)
		return errors.New("the file's checksum doesn't match the catalog: it was discarded")
	}
	f.Close()
	if err := os.Rename(part, s.path(m)); err != nil {
		return err
	}
	return os.WriteFile(s.mark(m), []byte(m.SHA256+"\n"), 0o640)
}

// Remove cancels a download and deletes the model's files.
func (s *Store) Remove(id string) error {
	m, ok := modelByID(id)
	if !ok {
		return ErrUnknownModel
	}
	s.mu.Lock()
	if c := s.cancels[id]; c != nil {
		c()
	}
	delete(s.work, id)
	s.mu.Unlock()
	for _, f := range m.Files {
		for _, p := range []string{s.mark(f), s.path(f), s.path(f) + ".part"} {
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

// Settings are what the administrator chose, kept in the data directory.
type Settings struct {
	Enabled bool              `json:"enabled"`
	Models  map[string]string `json:"models"`  // language spoken: the model that recognizes it
	Workers int               `json:"workers"` // recognitions at once for each model; each holds the model in memory
	Threads int               `json:"threads"` // CPU threads per worker
}

func (s Settings) valid() bool {
	for lang, id := range s.Models {
		if m, ok := modelByID(id); !ok || !slices.Contains(m.Languages, lang) {
			return false
		}
	}
	return (!s.Enabled || len(s.Models) > 0) && s.Workers >= 1 && s.Workers <= 8 && s.Threads >= 1 && s.Threads <= 32
}

// uses: the settings give the model work.
func (s Settings) uses(id string) bool {
	for _, m := range s.Models {
		if s.Enabled && m == id {
			return true
		}
	}
	return false
}

func loadSettings(path string) Settings {
	st := Settings{Models: map[string]string{}, Workers: 1, Threads: 4}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	if !st.valid() {
		st = Settings{Models: map[string]string{}, Workers: 1, Threads: 4}
	}
	return st
}

func saveSettings(path string, st Settings) error {
	b, _ := json.MarshalIndent(st, "", "  ")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
