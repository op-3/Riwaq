package live

import (
	"slices"
	"sync/atomic"
)

// Live captions. Each person chooses to see captions; while anyone does, the room tells every page, and the pages
// of people whose microphone is on send their own speech (16 kHz audio) on their connection. The Captioner turns it
// into text, which goes to the people who see captions. Nothing is kept: no text, no audio.

// Captioner recognizes speech for rooms (meetings implements it with the caption service).
type Captioner interface {
	// Speech is 16 kHz mono 16-bit little-endian audio from one participant, in the language the room speaks.
	// Called from that participant's connection goroutine: it must not block.
	Speech(room *Room, from, lang string, pcm []byte)
	// Silent: the participant stopped speaking for captions (captions off, they left): end their stream.
	Silent(room *Room, from string)
	// Ready: the service recognizes this language now.
	Ready(lang string) bool
}

// CaptionsView is what a page knows of captions in the room.
type CaptionsView struct {
	Offered bool     `json:"offered"` // captions can be turned on in this meeting
	On      bool     `json:"on"`      // someone sees captions: pages with a microphone on send speech
	Mine    bool     `json:"mine"`    // this person sees them
	Lang    string   `json:"lang"`    // the language spoken, which the hosts choose: recognition, not translation
	Langs   []string `json:"langs"`
}

type captions struct {
	viewers map[string]bool // participant IDs that see captions
	lang    string
	// What connection goroutines read: whether speech is wanted, and in which language.
	on    atomic.Bool
	speak atomic.Pointer[string]
}

func (r *Room) captionsView(p *Peer) CaptionsView {
	v := CaptionsView{Offered: r.captionsOffered(), On: len(r.cap.viewers) > 0, Lang: r.cap.lang, Langs: r.captionLangs()}
	if p != nil {
		v.Mine = r.cap.viewers[p.ID]
		v.Offered = v.Offered && (r.cfg.MayCaption == nil || r.cfg.MayCaption(p.Who))
	}
	return v
}

func (r *Room) setCaptionLang(l string) {
	r.cap.lang = l
	r.cap.speak.Store(&l)
}

// captionsOffered: the room can caption at all. Not with end-to-end encryption, where the server must not hear
// anyone; not in breakout rooms.
func (r *Room) captionsOffered() bool {
	return r.cfg.Captioner != nil && !r.cfg.E2EE && r.cfg.Child == 0 && len(r.captionLangs()) > 0
}

// captionLangs: the organization's caption languages the service recognizes now.
func (r *Room) captionLangs() []string {
	out := []string{}
	for _, l := range r.cfg.CaptionLangs {
		if r.cfg.Captioner != nil && r.cfg.Captioner.Ready(l) {
			out = append(out, l)
		}
	}
	return out
}

// caption handles "captions" {on} from a page and "caption_lang" {value} from a host.
func (r *Room) caption(p *Peer, m *In) bool {
	switch m.T {
	case "captions":
		on := m.On != nil && *m.On
		refuse := func(why string) { r.send(p, out{T: "refused", Reason: why, ID: "captions"}) }
		switch {
		case !on:
			r.captionViewer(p.ID, false)
		case r.cfg.E2EE:
			refuse("e2ee")
		case !r.captionsOffered():
			refuse("captions_unavailable")
		case r.cfg.MayCaption != nil && !r.cfg.MayCaption(p.Who):
			refuse("not_allowed")
		default:
			if ls := r.captionLangs(); len(ls) > 0 && !slices.Contains(ls, r.cap.lang) {
				r.setCaptionLang(ls[0]) // the language chosen is not recognized here (any more)
			}
			r.captionViewer(p.ID, true)
			r.uses("captions")
		}
		return true
	case "caption_lang":
		switch {
		case !p.Who.Runs():
			r.send(p, out{T: "refused", Reason: "not_host", ID: "caption_lang"})
		case !slices.Contains(r.captionLangs(), m.Value):
			r.send(p, out{T: "refused", Reason: "invalid", ID: "caption_lang"})
		case m.Value != r.cap.lang:
			r.setCaptionLang(m.Value)
			if r.cfg.Captioner != nil {
				for _, o := range r.peers {
					r.cfg.Captioner.Silent(r, o.ID) // streams start again in the new language
				}
			}
			r.tellCaptions()
		}
		return true
	}
	return false
}

func (r *Room) captionViewer(id string, on bool) {
	if r.cap.viewers == nil {
		r.cap.viewers = map[string]bool{}
	}
	if r.cap.viewers[id] == on {
		return
	}
	if on {
		r.cap.viewers[id] = true
	} else {
		delete(r.cap.viewers, id)
	}
	r.cap.on.Store(len(r.cap.viewers) > 0)
	r.tellCaptions()
	if !r.cap.on.Load() && r.cfg.Captioner != nil {
		for _, p := range r.peers {
			r.cfg.Captioner.Silent(r, p.ID)
		}
	}
}

// tellCaptions tells every page: whether captions are on is something everyone in the meeting is told.
func (r *Room) tellCaptions() {
	for _, p := range r.peers {
		r.send(p, out{T: "captions", Extra: r.captionsView(p)})
	}
}

// CaptionsChanged: the service recognizes other languages than before, or none. Called on the room's goroutine.
func (r *Room) CaptionsChanged() {
	if r.cfg.Captioner != nil && !r.cfg.E2EE && r.cfg.Child == 0 {
		r.tellCaptions()
	}
}

// captionsGone: a participant left; they no longer see or send captions.
func (r *Room) captionsGone(id string) {
	if r.cfg.Captioner != nil {
		r.cfg.Captioner.Silent(r, id)
	}
	if r.cap.viewers[id] {
		r.captionViewer(id, false)
	}
}

// Speech is audio from a participant's connection. It is passed on only while captions are on; otherwise dropped.
// Called from the connection's goroutine.
func (r *Room) Speech(from string, pcm []byte) {
	if r.cfg.Captioner == nil || !r.cap.on.Load() {
		return
	}
	lang := r.cap.speak.Load()
	if lang == nil {
		return
	}
	r.cfg.Captioner.Speech(r, from, *lang, pcm)
}

// Captioned is text recognized from a participant's speech: it goes to the people who see captions, and nowhere
// else. Call it through Do.
func (r *Room) Captioned(from string, seq int, text string, final bool) {
	if !r.cap.on.Load() {
		return
	}
	for _, p := range r.peers {
		if r.cap.viewers[p.ID] {
			r.send(p, out{T: "caption", From: from, Extra: map[string]any{"seq": seq, "text": text, "final": final}})
		}
	}
}

// CaptionsProblem tells the people who see captions that some speech was not captioned: captions_behind (the
// service is busy) or captions_unavailable (it doesn't answer). Call it through Do.
func (r *Room) CaptionsProblem(why string) {
	for _, p := range r.peers {
		if r.cap.viewers[p.ID] {
			r.send(p, out{T: "notice", Reason: why})
		}
	}
}
