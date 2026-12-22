package captions

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
)

// A speaker's stream: 16 kHz mono 16-bit audio in, captions out. Speech is cut into utterances by an energy
// detector that follows the room's noise; an utterance ends after a pause or at MaxSegment. While one goes on, its
// text so far is shown when a worker is free; when it ends, its final text.

const (
	rate         = 16000
	frame        = rate / 50 // 20 ms
	preRoll      = 10        // frames kept before speech starts (200 ms)
	startRun     = 3         // speech frames in a row that start an utterance
	endPause     = 30        // quiet frames that end one (600 ms)
	minSpeech    = 15        // speech frames an utterance needs to be recognized (300 ms)
	interimEvery = 2 * time.Second
	finalWait    = 6 * time.Second // how long a final waits for a worker before it is dropped
)

// Caption is one piece of text for a speaker: Final false while the utterance goes on.
type Caption struct {
	Seq   int    `json:"seq"`
	Text  string `json:"text"`
	Final bool   `json:"final"`
}

// Recognizer is what a stream needs of the engine.
type Recognizer interface {
	Transcribe(ctx context.Context, pcm []int16, lang string, wait time.Duration) (string, error)
}

// Stream cuts one speaker's audio into utterances and recognizes them. Feed it from one goroutine.
type Stream struct {
	Lang   string
	Eng    Recognizer
	Out    func(Caption)
	Behind func()              // a final was dropped because every worker was busy
	Took   func(time.Duration) // from the end of an utterance to its final text
	giveUp context.CancelFunc  // the latest interim

	ctx     context.Context
	buf     []int16 // samples not yet a whole frame
	pre     [][]int16
	run     int
	quiet   int
	speech  int
	cur     []int16
	on      bool
	seq     int
	floor   float64
	interim time.Time
	pending chan struct{} // one recognition at a time per stream, in order
	now     func() time.Time
}

// NewStream starts a stream; its recognitions stop with ctx.
func NewStream(ctx context.Context, lang string, eng Recognizer, out func(Caption)) *Stream {
	return &Stream{ctx: ctx, Lang: lang, Eng: eng, Out: out, floor: -60, pending: make(chan struct{}, 1), now: time.Now}
}

// Write adds audio.
func (s *Stream) Write(pcm []int16) {
	s.buf = append(s.buf, pcm...)
	for len(s.buf) >= frame {
		f := append([]int16(nil), s.buf[:frame]...)
		s.buf = s.buf[frame:]
		s.frame(f)
	}
}

// Close recognizes what is left, and waits (up to wait) for the stream's last recognition to finish.
func (s *Stream) Close(wait time.Duration) {
	if s.on {
		s.end()
	}
	select {
	case s.pending <- struct{}{}:
		<-s.pending
	case <-time.After(wait):
	case <-s.ctx.Done():
	}
}

func level(f []int16) float64 {
	var sum float64
	for _, v := range f {
		x := float64(v) / 32768
		sum += x * x
	}
	rms := math.Sqrt(sum / float64(len(f)))
	if rms < 1e-6 {
		return -120
	}
	return 20 * math.Log10(rms)
}

func (s *Stream) frame(f []int16) {
	db := level(f)
	// The noise floor follows quiet quickly and loud slowly, so speech doesn't become the floor.
	if db < s.floor {
		s.floor += (db - s.floor) * 0.2
	} else {
		s.floor += (db - s.floor) * 0.002
	}
	loud := db > s.floor+12 && db > -50
	if !s.on {
		s.pre = append(s.pre, f)
		if len(s.pre) > preRoll {
			s.pre = s.pre[1:]
		}
		if loud {
			s.run++
		} else {
			s.run = 0
		}
		if s.run >= startRun {
			s.on, s.quiet, s.speech, s.interim = true, 0, s.run, s.now()
			for _, p := range s.pre {
				s.cur = append(s.cur, p...)
			}
			s.pre = nil
		}
		return
	}
	s.cur = append(s.cur, f...)
	if loud {
		s.quiet = 0
		s.speech++
	} else {
		s.quiet++
	}
	switch {
	case s.quiet >= endPause, len(s.cur) >= int(MaxSegment/time.Second)*rate:
		s.end()
	case s.now().Sub(s.interim) >= interimEvery && s.speech >= minSpeech:
		s.interim = s.now()
		s.recognize(append([]int16(nil), s.cur...), false)
	}
}

func (s *Stream) end() {
	if s.speech >= minSpeech {
		s.recognize(s.cur, true)
		s.seq++
	}
	s.on, s.cur, s.run, s.speech, s.quiet = false, nil, 0, 0, 0
}

// recognize runs one recognition at a time, in order. An interim runs only if a worker is free now, and is given up
// as soon as its utterance's final is due: the final says more, and shouldn't wait for it.
func (s *Stream) recognize(pcm []int16, final bool) {
	seq, start := s.seq, time.Now()
	ctx, cancel := context.WithCancel(s.ctx)
	if !final {
		select {
		case s.pending <- struct{}{}:
			s.giveUp = cancel
		default:
			cancel()
			return // the previous one is still running: skip this interim
		}
	} else {
		if s.giveUp != nil {
			s.giveUp()
		}
		select {
		case s.pending <- struct{}{}:
		case <-s.ctx.Done():
			cancel()
			return
		}
	}
	go func() {
		defer func() { cancel(); <-s.pending }()
		wait := time.Duration(0)
		if final {
			wait = finalWait
		}
		text, err := s.Eng.Transcribe(ctx, pcm, s.Lang, wait)
		if err == nil && final && s.Took != nil {
			s.Took(time.Since(start))
		}
		if err != nil {
			if final && errors.Is(err, ErrBusy) && s.Behind != nil {
				s.Behind()
			}
			return
		}
		if text = clean(text); text != "" || final {
			s.Out(Caption{Seq: seq, Text: text, Final: final})
		}
	}()
}

// phantoms are phrases Whisper writes for silence or noise, learned from its training on subtitles; the benchmark
// produced the first on a Saudi clip with no such words.
var phantoms = []string{
	"اشتركوا في القناة", "اشترك في القناة", "ترجمة نانسي قنقر", "شكرا للمشاهدة", "شكرا على المشاهدة", "نراكم في الحلقة القادمة",
	"thank you for watching", "thanks for watching", "please subscribe", "subtitles by", "amara.org",
}

// clean drops a phantom or text with no letters, and trims bracketed sound notes ("[Music]").
func clean(text string) string {
	t := strings.TrimSpace(text)
	for _, b := range [][2]string{{"[", "]"}, {"(", ")"}, {"*", "*"}} {
		for {
			i := strings.Index(t, b[0])
			j := strings.Index(t[i+1:], b[1])
			if i < 0 || j < 0 {
				break
			}
			t = strings.TrimSpace(t[:i] + t[i+1+j+1:])
		}
	}
	low := strings.ToLower(t)
	for _, p := range phantoms {
		if strings.Contains(low, p) {
			return ""
		}
	}
	if strings.IndexFunc(t, unicode.IsLetter) < 0 {
		return ""
	}
	return unloop(t)
}

// unloop shortens a phrase of up to 6 words said more than 3 times in a row to one: a model that gets stuck on
// unclear speech repeats itself to its length limit (every model benchmarked did). People do say a word 3 times.
func unloop(t string) string {
	in := strings.Fields(t)
	var out []string
	for i := 0; i < len(in); {
		step := 1
		for n := 1; n <= 6; n++ {
			k := 1
			for i+(k+1)*n <= len(in) && slices.Equal(in[i:i+n], in[i+k*n:i+(k+1)*n]) {
				k++
			}
			if k > 3 {
				out = append(out, in[i:i+n]...)
				i, step = i+k*n, 0
				break
			}
		}
		if step == 1 {
			out = append(out, in[i])
			i++
		}
	}
	return strings.Join(out, " ")
}
