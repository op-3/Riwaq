package meetings

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"riwaq/meet/internal/db"
	"riwaq/meet/internal/media"
)

// Balancing reads how a server is chosen, and the groups.
func Balancing(ctx context.Context, q *db.Queries) (string, []media.Group, error) {
	how := struct {
		How string `json:"how"`
	}{media.Closest}
	raw, err := q.GetSetting(ctx, "servers")
	if err == nil {
		err = json.Unmarshal(raw, &how)
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", nil, err
	}
	rows, err := q.ListGroups(ctx)
	if err != nil {
		return "", nil, err
	}
	groups := make([]media.Group, len(rows))
	for i, g := range rows {
		groups[i] = media.Group{Name: g.Name, Networks: g.Networks, Others: g.Others}
		if g.Fallback != nil {
			if j := slices.IndexFunc(rows, func(x db.ServerGroup) bool { return x.ID == *g.Fallback }); j >= 0 {
				groups[i].Fallback = rows[j].Name
			}
		}
	}
	return how.How, groups, nil
}

// BuiltinID is the media server installed with Meet.
const BuiltinID = "builtin"

// BuiltinServer is what an administrator set for the media server installed with Meet. MaxPeople 0: not set, the
// figure for this server's processors stands.
type BuiltinServer struct {
	Group     string `json:"group"`
	Priority  int    `json:"priority"`
	MaxPeople int    `json:"maxPeople"`
	State     string `json:"state"`
}

// Builtin reads it.
func Builtin(ctx context.Context, q *db.Queries) (BuiltinServer, error) {
	b := BuiltinServer{Priority: 100, State: media.Active}
	raw, err := q.GetSetting(ctx, BuiltinID)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &b)
	}
	return b, err
}

// Apply puts it onto the server as it was installed.
func (b BuiltinServer) Apply(c media.NodeConfig) media.NodeConfig {
	c.Group, c.Priority, c.State = b.Group, b.Priority, b.State
	if b.MaxPeople > 0 {
		c.MaxPeople = b.MaxPeople
	}
	return c
}

// ServerHistory writes what happens to media servers, and how busy each is once a minute.
type ServerHistory struct {
	s     *Service
	place *media.Placement
	told  chan media.Happened
}

func NewServerHistory(s *Service, p *media.Placement) *ServerHistory {
	return &ServerHistory{s: s, place: p, told: make(chan media.Happened, 256)}
}

// Tell never blocks: it is called while the placement is locked.
func (h *ServerHistory) Tell(e media.Happened) {
	select {
	case h.told <- e:
	default:
		slog.Warn("a media server's event was not recorded: the database is behind", "server", e.Name, "kind", e.Kind)
	}
}

func (h *ServerHistory) Run(ctx context.Context, every time.Duration) {
	t, clean := time.NewTicker(every), time.NewTicker(6*time.Hour)
	defer t.Stop()
	defer clean.Stop()
	fail := func(err error) {
		if err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "recording how the media servers do", "error", err)
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-h.told:
			fail(h.Write(ctx, e))
		case <-t.C:
			fail(h.Sample(ctx))
		case <-clean.C:
			fail(h.s.q().ForgetSamples(ctx))
			fail(h.s.q().ForgetServerEvents(ctx))
		}
	}
}

func (h *ServerHistory) Write(ctx context.Context, e media.Happened) error {
	data, _ := json.Marshal(map[string]int{"meetings": e.Meetings})
	return h.s.q().AddServerEvent(ctx, db.AddServerEventParams{ServerID: e.Server, ServerName: e.Name, Kind: e.Kind, Data: data})
}

func (h *ServerHistory) Sample(ctx context.Context) error {
	now := h.s.now().Truncate(time.Second)
	for _, n := range h.place.Snapshot() {
		if n.Config.State == media.Disabled || n.Health.Since.IsZero() { // not looked at yet
			continue
		}
		p := db.AddSampleParams{ServerID: n.Config.ID, At: now, Up: n.Health.Up, People: int32(n.Health.People), Meetings: int32(len(n.Rooms))}
		if u := n.Health.Usage; u != nil {
			p.CpuPct, p.MemoryBytes, p.InBps, p.OutBps = ptr(float32(u.CPUPct)), &u.MemoryBytes, &u.InBps, &u.OutBps
		}
		if err := h.s.q().AddSample(ctx, p); err != nil {
			return err
		}
	}
	return nil
}
