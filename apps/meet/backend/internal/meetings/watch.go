package meetings

import (
	"context"
	"time"

	"github.com/google/uuid"

	"riwaq/common/httpx"
	"riwaq/meet/internal/live"
)

// Watching a meeting as a supervisor. Admin decides who may and has a second person approve it; the live room tells
// everyone (live/watch.go).

// WatchMax is the longest anyone may watch at a time, whatever Admin asks for.
const WatchMax = 4 * time.Hour

// Supervise lets a supervisor into a running meeting, and returns the one-time ticket their page connects with.
func (rs *Rooms) Supervise(meeting uuid.UUID, user, name, approver string, d time.Duration) (string, error) {
	lr := rs.running(meeting)
	if lr == nil {
		return "", ErrNotFound
	}
	if d <= 0 || d > WatchMax {
		return "", httpx.Invalid(map[string]string{"seconds": "invalid"})
	}
	why := "ended"
	lr.room.Do(func(r *live.Room) { why = r.Watch(user, name, approver, d) })
	if why != "" {
		return "", httpx.E(409, why, "This meeting can't be watched now.")
	}
	return rs.Tickets.Issue(lr.room, watcherOf(user, name), false), nil
}

func watcherOf(user, name string) live.Identity {
	return live.Identity{User: user, Name: name, Role: live.RoleWatcher}
}

// WatchAgain gives the watcher's page a new ticket after its connection broke, for the code of its last welcome.
func (rs *Rooms) WatchAgain(_ context.Context, resume string) (string, error) {
	if len(resume) < 32 {
		return "", ErrNotFound
	}
	for _, lr := range rs.all() {
		var who live.Identity
		found := false
		lr.room.Do(func(r *live.Room) { who, found = r.WatcherBy(resume) })
		if found {
			return rs.Tickets.Issue(lr.room, who, false), nil
		}
	}
	return "", ErrNotFound
}

// StopWatching ends it: the supervisor stopped, or Admin took it back.
func (rs *Rooms) StopWatching(meeting uuid.UUID, user, why string) bool {
	lr := rs.running(meeting)
	if lr == nil {
		return false
	}
	stopped := false
	lr.room.Do(func(r *live.Room) {
		if r.WatchedBy(user) {
			r.StopWatch(why)
			stopped = true
		}
	})
	return stopped
}

func (rs *Rooms) running(id uuid.UUID) *liveRoom {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return rs.m[id]
}

func (rs *Rooms) all() []*liveRoom {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	out := make([]*liveRoom, 0, len(rs.m))
	for _, lr := range rs.m {
		out = append(out, lr)
	}
	return out
}
