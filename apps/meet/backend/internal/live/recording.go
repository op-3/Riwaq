package live

// Recording: the room decides who may record and keeps everyone told; the Recorder (Egress beside the media server,
// meetings.Recorder) records. A recording needs the room on the media server, and is never made of an encrypted
// meeting or of a breakout room.

// Recorder records rooms on their media server. Its methods are called from the room's goroutine and must not
// block; it reports back through Room.Recorded, called through Do.
type Recorder interface {
	// Start records the room on this server from now. by is who asked (the first part's), part counts from 1.
	Start(room *Room, node Node, by Identity, part int)
	// Stop ends the room's recording: someone stopped it, or the meeting ended.
	Stop(room *Room, why string)
}

// RecordingView is what everyone in the meeting sees: whether it is being recorded, since when, by whom.
type RecordingView struct {
	State string `json:"state"` // "", starting, recording, interrupted
	By    string `json:"by,omitempty"`
	Since int64  `json:"since,omitempty"` // ms
}

type recording struct {
	view RecordingView
	by   Identity
	node string // the server the current part is on
	part int
}

// record handles "record" {on}. It reports whether the message was one.
func (r *Room) record(p *Peer, m *In) bool {
	if m.T != "record" {
		return false
	}
	on := m.On != nil && *m.On
	refuse := func(why string) { r.send(p, out{T: "refused", Reason: why, ID: "record"}) }
	switch {
	case r.cfg.MayRecord == nil || !r.cfg.MayRecord(p.Who):
		refuse("not_allowed")
	case !on:
		if r.rec.view.State != "" {
			r.stopRecording("stopped")
		}
	case r.rec.view.State != "":
	case r.cfg.E2EE:
		refuse("e2ee")
	case r.cfg.Child > 0 || r.cfg.Recorder == nil:
		refuse("recording_unavailable")
	default:
		// A placement that knows which servers record puts the meeting on one of them.
		if f, ok := r.cfg.Media.(interface{ ForRecording(room string) }); ok && r.node == nil {
			f.ForRecording(r.cfg.ID)
		}
		r.needs.Recording = true
		r.reconsider("recording")
		if r.mode.Mode != Server || r.node == nil {
			r.needs.Recording = false
			r.reconsider("recording_refused")
			refuse("server_unavailable")
			return true
		}
		r.rec = recording{view: RecordingView{State: "starting", By: p.Who.Name, Since: r.cfg.Now().UnixMilli()}, by: p.Who}
		r.recordOn(*r.node)
	}
	return true
}

func (r *Room) recordOn(node Node) {
	r.rec.node = node.ID
	r.rec.part++
	r.rec.view.State = "starting"
	r.uses("recording")
	r.broadcast("", out{T: "recording", Extra: r.rec.view})
	r.cfg.Recorder.Start(r, node, r.rec.by, r.rec.part)
}

func (r *Room) stopRecording(why string) {
	r.cfg.Recorder.Stop(r, why)
	r.rec = recording{}
	r.broadcast("", out{T: "recording", Extra: r.rec.view, Reason: why})
	if r.needs.Recording && !r.ended {
		r.needs.Recording = false
		r.reconsider("recording_stopped")
	}
}

// Recorded is the recorder's news about the current part. "recording": it runs. "": it ended by itself (failed,
// limit reached). A part that ended because the meeting moved is followed by another (followRecording); one that
// failed where the meeting still is stops the recording. Call it through Do.
func (r *Room) Recorded(part int, state, reason string) {
	if r.rec.view.State == "" || part != r.rec.part {
		return // stopped already, or about an earlier part
	}
	switch state {
	case "recording":
		r.rec.view.State = "recording"
		r.broadcast("", out{T: "recording", Extra: r.rec.view})
	default:
		if r.rec.view.State == "interrupted" {
			return // the meeting lost its server; it records again when it has one
		}
		r.cfg.Log.Warn("recording ended by itself", "room", r.cfg.ID, "part", part, "reason", reason)
		r.stopRecording(reason)
	}
}

// followRecording keeps recording when the meeting moves: a new part on the new server, or interrupted while it has
// none. Called after the mode changed.
func (r *Room) followRecording() {
	if r.rec.view.State == "" || r.cfg.Recorder == nil {
		return
	}
	switch {
	case r.mode.Mode == Server && r.node != nil && r.node.ID != r.rec.node:
		r.recordOn(*r.node)
	case r.mode.Mode != Server && r.rec.view.State != "interrupted":
		r.rec.view.State, r.rec.node = "interrupted", ""
		r.broadcast("", out{T: "recording", Extra: r.rec.view})
	}
}

// Recording is the room's recording as everyone sees it.
func (r *Room) Recording() RecordingView { return r.rec.view }
