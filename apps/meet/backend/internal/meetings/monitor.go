package meetings

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"

	"riwaq/meet/internal/db"
	"riwaq/meet/internal/live"
)

// What a running meeting leaves for administrators: how its connections were, how it was connected, and what
// happened in it. All of it is written by the meeting's work goroutine, after the room has moved on.

// usage is how the meeting was connected and what was used in it.
type usage struct {
	mode     string
	since    time.Time
	modes    map[string]time.Duration
	features []string
	early    []db.AddSessionEventParams // from before the session was recorded
}

func (u *usage) moveTo(mode string, at time.Time) {
	if u.modes == nil {
		u.modes = map[string]time.Duration{}
	}
	if u.mode != "" {
		u.modes[u.mode] += at.Sub(u.since)
	}
	u.mode, u.since = mode, at
}

func (lr *liveRoom) Noted(kind, name string, data map[string]any) {
	at := lr.s.now()
	raw, err := json.Marshal(data)
	if err != nil || data == nil {
		raw = []byte("{}")
	}
	lr.do(func(ctx context.Context) {
		switch kind {
		case "mode":
			mode, _ := data["mode"].(string)
			if mode == "" {
				mode = "none"
			}
			lr.used.moveTo(mode, at)
		case "feature":
			if f, _ := data["feature"].(string); f != "" && !slices.Contains(lr.used.features, f) {
				lr.used.features = append(lr.used.features, f)
			}
		}
		e := db.AddSessionEventParams{At: at, Kind: kind, Name: name, Data: raw}
		if lr.session == nil {
			lr.used.early = append(lr.used.early, e)
			return
		}
		lr.addNote(ctx, e)
		if kind == "mode" || kind == "feature" {
			lr.saveUsage(ctx)
		}
		if kind == "watch_started" || kind == "watch_ended" {
			// Said by Meet itself, whatever Admin records of the request: who really watched, and for how long.
			var actor *uuid.UUID
			if u, _ := data["user"].(string); u != "" {
				if id, err := uuid.Parse(u); err == nil {
					actor = &id
				}
			}
			if err := audit(ctx, lr.s.q(), actor, kind, &lr.meeting, lr.title, data); err != nil {
				slog.ErrorContext(ctx, "auditing supervised viewing", "meeting", lr.meeting, "error", err)
			}
		}
	})
}

func (lr *liveRoom) addNote(ctx context.Context, e db.AddSessionEventParams) {
	e.SessionID = lr.session.ID
	if err := lr.s.q().AddSessionEvent(ctx, e); err != nil {
		slog.ErrorContext(ctx, "noting what happened in a meeting", "meeting", lr.meeting, "error", err)
	}
}

// flushNotes writes what happened before the session was recorded.
func (lr *liveRoom) flushNotes(ctx context.Context) {
	for _, e := range lr.used.early {
		lr.addNote(ctx, e)
	}
	lr.used.early = nil
}

func (lr *liveRoom) saveUsage(ctx context.Context) {
	if lr.used.mode != "" {
		lr.used.moveTo(lr.used.mode, lr.s.now())
	}
	s := map[string]int{}
	for m, d := range lr.used.modes {
		s[m] = int(d.Round(time.Second).Seconds())
	}
	raw, _ := json.Marshal(s)
	features := lr.used.features
	if features == nil {
		features = []string{}
	}
	if err := lr.s.q().SessionUsed(ctx, db.SessionUsedParams{ID: lr.session.ID, Modes: raw, Features: features}); err != nil {
		slog.ErrorContext(ctx, "recording how a meeting was connected", "meeting", lr.meeting, "error", err)
	}
}

func (lr *liveRoom) Measured(p *live.Peer) {
	m := p.Meter()
	if m == nil || m.Measured() == 0 && m.Reconnects == 0 && p.Who.Network == "" {
		return
	}
	// Read here, on the room's goroutine; the meter goes on changing.
	secs := func(d time.Duration) int32 { return int32(d.Round(time.Second).Seconds()) }
	causes := map[string]int32{}
	for c, d := range m.Causes {
		causes[c] = secs(d)
	}
	raw, _ := json.Marshal(causes)
	row := db.MeasuredParams{GoodS: secs(m.Good), FairS: secs(m.Fair), PoorS: secs(m.Poor), RelayedS: secs(m.Relayed), Causes: raw,
		Reconnects: int32(m.Reconnects), Network: p.Who.Network}
	if rtt, loss, ok := m.Averages(); ok {
		row.RttMs, row.LossPct = ptr(float32(rtt)), ptr(float32(loss))
	}
	visit := p.Visit()
	lr.do(func(ctx context.Context) {
		id, ok := lr.rows[visit]
		if !ok {
			return
		}
		row.ID = id
		if err := lr.s.q().Measured(ctx, row); err != nil {
			slog.ErrorContext(ctx, "recording a connection's quality", "meeting", lr.meeting, "error", err)
		}
	})
}
