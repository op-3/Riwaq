package meetings

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"riwaq/meet/internal/db"
	"riwaq/meet/internal/live"
	"riwaq/meet/internal/media"
)

// Recordings records meetings with Egress beside the media server and keeps each file in the organizer's Drive.
// The room decides who may record and tells everyone (live/recording.go); this runs the recorder, follows it, and
// moves the finished file into Drive, retrying while Drive is down or out of space.
//
// A recording part goes: starting (asked of Egress) → recording (Egress writes) → processing (the file is done and
// on its way to Drive) → completed (in Drive) or failed (with a reason). Deleted: by a person, or past the
// organization's time for recordings.
type Recordings struct {
	Service *Service
	Place   *media.Placement
	Drive   *Drive
	// Dir is the recordings directory as Meet sees it, EgressDir the same directory as Egress sees it.
	Dir, EgressDir string
	Log            *slog.Logger
	// GiveUp: how long a media server may not answer about a recording (default giveUpAfter).
	GiveUp time.Duration

	mu       sync.Mutex
	current  map[string]uuid.UUID // room → the part being recorded
	stopping map[uuid.UUID]string // parts asked to stop, with why
	// unanswered: since when a part's media server hasn't answered about it (follow's goroutine only)
	unanswered map[uuid.UUID]time.Time
}

// giveUpAfter is how long a media server may not answer about a recording before it is marked failed: its Egress
// may still finish the file, but Meet can no longer learn of it.
const giveUpAfter = 10 * time.Minute

// Ready reports whether meetings can be recorded at all: Drive to keep the files, a directory shared with Egress,
// and a media server that records.
func (rs *Recordings) Ready() bool {
	return rs != nil && rs.Drive != nil && rs.Dir != "" && rs.Place != nil && rs.Place.HasRecorder()
}

func (rs *Recordings) log() *slog.Logger {
	if rs.Log != nil {
		return rs.Log
	}
	return slog.Default()
}

// recorder records one meeting's room (live.Recorder).
type recorder struct {
	rs    *Recordings
	lr    *liveRoom
	owner uuid.UUID
}

func (rc *recorder) Start(room *live.Room, node live.Node, by live.Identity, part int) {
	rs, lr := rc.rs, rc.lr
	roomID := room.ID()
	now := rs.Service.now()
	var byID *uuid.UUID
	if id, err := uuid.Parse(by.User); err == nil {
		byID = &id
	}
	// Written by the room's work goroutine, where its session is known.
	lr.do(func(ctx context.Context) {
		var session *uuid.UUID
		if lr.session != nil {
			session = &lr.session.ID
		}
		row, err := rs.Service.q().AddRecording(ctx, db.AddRecordingParams{MeetingID: lr.meeting, SessionID: session, Part: int32(part),
			OwnerID: rc.owner, StartedBy: byID, Title: lr.title, ServerID: node.ID, Room: roomID, File: uuid.NewString() + ".mp4", StartedAt: now})
		if err != nil {
			rs.log().ErrorContext(ctx, "recording not started: the database refused it", "meeting", lr.meeting, "error", err)
			go room.Do(func(r *live.Room) { r.Recorded(part, "", "failed") })
			return
		}
		rs.mu.Lock()
		if rs.current == nil {
			rs.current, rs.stopping = map[string]uuid.UUID{}, map[uuid.UUID]string{}
		}
		rs.current[roomID] = row.ID
		rs.mu.Unlock()
		if part == 1 {
			_ = audit(ctx, rs.Service.q(), byID, "recording.started", &lr.meeting, lr.title, map[string]any{"recording": row.ID})
		}
		go rs.begin(row, room)
	})
}

func (rc *recorder) Stop(room *live.Room, why string) {
	rs := rc.rs
	rs.mu.Lock()
	id, ok := rs.current[room.ID()]
	if ok {
		delete(rs.current, room.ID())
		rs.stopping[id] = why
	}
	rs.mu.Unlock()
	if !ok {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		row, err := rs.Service.q().GetRecording(ctx, id)
		if err != nil || row.EgressID == "" {
			return // begin sees it is to stop, once Egress answers
		}
		rs.stop(ctx, row)
		_ = audit(ctx, rs.Service.q(), nil, "recording.stopped", &row.MeetingID, row.Title, map[string]any{"recording": row.ID, "why": why})
	}()
}

// begin asks Egress to record. The room's people may still be connecting to the media server, so a refusal is tried
// again for a little while.
func (rs *Recordings) begin(row db.Recording, room *live.Room) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	fail := func(reason string, err error) {
		rs.log().Warn("recording not started", "meeting", row.MeetingID, "reason", reason, "error", err)
		_, _ = rs.Service.q().SetRecordingState(context.Background(), db.SetRecordingStateParams{ID: row.ID, State: "failed", Reason: reason, EndedAt: ptrTime(rs.Service.now())})
		room.Do(func(r *live.Room) { r.Recorded(int(row.Part), "", reason) })
	}
	srv, records, ok := rs.Place.ServerByID(row.ServerID)
	if !ok || !records {
		fail("server_cant_record", nil)
		return
	}
	var info media.EgressInfo
	var err error
	for {
		if info, err = srv.Record(ctx, row.Room, path.Join(rs.EgressDir, row.File)); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			fail("recorder_unavailable", err)
			return
		case <-time.After(2 * time.Second):
		}
	}
	if err := rs.Service.q().RecordingStarted(context.Background(), db.RecordingStartedParams{ID: row.ID, EgressID: info.ID}); err != nil {
		rs.log().Error("recording started, not noted", "meeting", row.MeetingID, "error", err)
	}
	rs.mu.Lock()
	_, stop := rs.stopping[row.ID]
	rs.mu.Unlock()
	if stop {
		row.EgressID = info.ID
		rs.stop(context.Background(), row)
	}
}

func (rs *Recordings) stop(ctx context.Context, row db.Recording) {
	srv, _, ok := rs.Place.ServerByID(row.ServerID)
	if !ok {
		return
	}
	if _, err := srv.StopRecording(ctx, row.EgressID); err != nil {
		rs.log().WarnContext(ctx, "recording not stopped; Egress ends it with the room", "meeting", row.MeetingID, "error", err)
	}
}

// Run follows recordings and saves finished ones until ctx ends.
func (rs *Recordings) Run(ctx context.Context) {
	follow, save, upkeep := time.NewTicker(3*time.Second), time.NewTicker(5*time.Second), time.NewTicker(time.Hour)
	defer follow.Stop()
	defer save.Stop()
	defer upkeep.Stop()
	rs.upkeep(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-follow.C:
			rs.follow(ctx)
		case <-save.C:
			rs.saveAll(ctx)
		case <-upkeep.C:
			rs.upkeep(ctx)
		}
	}
}

// liveRoom is the meeting's room running now with this media room name, or nil.
func (rs *Recordings) liveRoom(meeting uuid.UUID, room string) *live.Room {
	r := rs.Service.Rooms
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if lr := r.m[meeting]; lr != nil && lr.room.ID() == room {
		return lr.room
	}
	return nil
}

// follow reads each recording's state from Egress. Parts whose meeting is no longer running (Meet restarted) are
// stopped, which finishes their files.
func (rs *Recordings) follow(ctx context.Context) {
	rows, err := rs.Service.q().ActiveRecordings(ctx)
	if err != nil {
		return
	}
	now := rs.Service.now()
	for _, row := range rows {
		room := rs.liveRoom(row.MeetingID, row.Room)
		tell := func(state, reason string) {
			if room != nil {
				go room.Do(func(r *live.Room) { r.Recorded(int(row.Part), state, reason) })
			}
		}
		end := func(state, reason string, file *media.EgressFile) {
			p := db.SetRecordingStateParams{ID: row.ID, State: state, Reason: reason, EndedAt: &now}
			if file != nil {
				size, ms := int64(file.Size), int64(file.Duration)/1e6
				p.Size, p.DurationMs = &size, &ms
			}
			if _, err := rs.Service.q().SetRecordingState(ctx, p); err != nil {
				return
			}
			rs.mu.Lock()
			_, asked := rs.stopping[row.ID]
			delete(rs.stopping, row.ID)
			if rs.current[row.Room] == row.ID {
				delete(rs.current, row.Room)
			}
			rs.mu.Unlock()
			if !asked {
				tell("", reason) // it ended by itself
			}
			if state == "failed" {
				_ = audit(ctx, rs.Service.q(), nil, "recording.failed", &row.MeetingID, row.Title, map[string]any{"recording": row.ID, "reason": reason})
			}
		}
		srv, _, ok := rs.Place.ServerByID(row.ServerID)
		switch {
		case !ok:
			end("failed", "server_gone", nil)
			continue
		case row.EgressID == "":
			if now.Sub(row.StartedAt) > 2*time.Minute {
				end("failed", "recorder_unavailable", nil)
			}
			continue
		}
		info, found, err := srv.Recording(ctx, row.EgressID)
		if rs.unanswered == nil {
			rs.unanswered = map[uuid.UUID]time.Time{}
		}
		if err == nil {
			delete(rs.unanswered, row.ID)
		}
		switch {
		case err != nil:
			since, ok := rs.unanswered[row.ID]
			if !ok {
				rs.unanswered[row.ID] = now
			} else if limit := cmp.Or(rs.GiveUp, giveUpAfter); now.Sub(since) > limit {
				delete(rs.unanswered, row.ID)
				end("failed", "server_gone", nil)
			}
			continue // the server's health is placement's business; try again
		case !found:
			end("failed", "interrupted", nil)
			continue
		}
		switch string(info.Status) {
		case media.EgressActive:
			if row.State == "starting" {
				if _, err := rs.Service.q().SetRecordingState(ctx, db.SetRecordingStateParams{ID: row.ID, State: "recording"}); err == nil {
					tell("recording", "")
				}
			}
			if room == nil {
				rs.stop(ctx, row) // the meeting is over (Meet restarted): finish the file
			}
		case media.EgressComplete, media.EgressLimitReached:
			reason := ""
			if string(info.Status) == media.EgressLimitReached {
				reason = "limit_reached"
			}
			if len(info.Files) == 0 || info.Files[0].Size == 0 {
				end("failed", "empty", nil)
			} else {
				end("processing", reason, &info.Files[0])
			}
		case media.EgressFailed, media.EgressAborted:
			// Egress's own words stay in Meet's log; people see a reason Meet chose.
			rs.log().WarnContext(ctx, "recording failed in Egress", "meeting", row.MeetingID, "egress", row.EgressID, "error", info.Error)
			if len(info.Files) > 0 && info.Files[0].Size > 0 {
				end("processing", "partial", &info.Files[0])
			} else {
				end("failed", "recorder_failed", nil)
			}
		}
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

// folderName is the Drive folder recordings go to, in the organizer's language.
func (rs *Recordings) folderName(owner uuid.UUID) string {
	if p, ok := rs.Service.Directory.Person(owner.String()); ok && p.Lang == "ar" {
		return "تسجيلات الاجتماعات"
	}
	return "Meet recordings"
}

// fileName is the title and the time it started, where the meeting is, made safe for a file name.
func fileName(title string, started time.Time, tz string, part int32) string {
	if loc, err := time.LoadLocation(tz); err == nil {
		started = started.In(loc)
	}
	clean := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || r < 32 {
			return ' '
		}
		return r
	}, title)
	clean = strings.Join(strings.Fields(clean), " ")
	if clean == "" {
		clean = "Meeting"
	}
	name := clean + " " + started.Format("2006-01-02 15.04")
	if part > 1 {
		name += fmt.Sprintf(" (%d)", part)
	}
	return name + ".mp4"
}

func (rs *Recordings) saveAll(ctx context.Context) {
	rows, err := rs.Service.q().RecordingsToSave(ctx)
	if err != nil {
		return
	}
	for _, row := range rows {
		if err := rs.save(ctx, row); err != nil {
			rs.retry(ctx, row, err)
		}
	}
}

// save moves a finished file into its owner's Drive, resuming an upload that was interrupted.
func (rs *Recordings) save(ctx context.Context, row db.Recording) error {
	f, err := os.Open(filepath.Join(rs.Dir, row.File))
	if err != nil {
		return &DriveError{Status: 410, Code: "file_missing"}
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	var up driveUpload
	if row.DriveUpload != nil {
		up, err = rs.Drive.Upload(ctx, row.OwnerID, *row.DriveUpload)
		if e := (*DriveError)(nil); errors.As(err, &e) && e.Status == 404 {
			row.DriveUpload, err = nil, nil // expired: start again
		} else if err != nil {
			return err
		}
	}
	if row.DriveUpload == nil {
		m, err := rs.Service.q().GetMeeting(ctx, row.MeetingID)
		tz := ""
		if err == nil {
			tz = m.TimeZone
		}
		if up, err = rs.Drive.Begin(ctx, row.OwnerID, rs.folderName(row.OwnerID), fileName(row.Title, row.StartedAt, tz, row.Part), st.Size()); err != nil {
			return err
		}
		if err := rs.Service.q().RecordingUpload(ctx, db.RecordingUploadParams{ID: row.ID, DriveUpload: &up.ID}); err != nil {
			return err
		}
	}
	have := map[int]bool{}
	for _, n := range up.Received {
		have[n] = true
	}
	buf := make([]byte, up.PartSize)
	for n := 1; n <= up.Parts; n++ {
		if have[n] {
			continue
		}
		k, err := f.ReadAt(buf, int64(n-1)*up.PartSize)
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if err := rs.Drive.Part(ctx, row.OwnerID, up.ID, n, buf[:k]); err != nil {
			return err
		}
	}
	item, err := rs.Drive.Complete(ctx, row.OwnerID, up.ID)
	if err != nil {
		return err
	}
	link, err := rs.share(ctx, row, item)
	if err != nil {
		// The file is safe in its owner's Drive; who else sees it can be given there.
		rs.log().WarnContext(ctx, "recording saved, not shared", "meeting", row.MeetingID, "error", err)
	}
	saved, err := rs.Service.q().RecordingSaved(ctx, db.RecordingSavedParams{ID: row.ID, DriveItem: &item, DriveLink: link})
	if err != nil {
		return err
	}
	f.Close()
	if err := os.Remove(filepath.Join(rs.Dir, row.File)); err == nil {
		_ = rs.Service.q().ForgetRecordingFile(ctx, row.ID)
	}
	_ = audit(ctx, rs.Service.q(), nil, "recording.saved", &row.MeetingID, row.Title, map[string]any{"recording": saved.ID, "size": saved.Size})
	return nil
}

// share gives the recording to whom the organization's rule says: the meeting's people, or everyone with its link.
func (rs *Recordings) share(ctx context.Context, row db.Recording, item uuid.UUID) (string, error) {
	pol, _, err := rs.Service.Rules(ctx)
	if err != nil {
		return "", err
	}
	switch pol.RecordingAccess {
	case "organization":
		return rs.Drive.Access(ctx, row.OwnerID, item, nil, true, pol.RecordingLinks)
	case "meeting":
		viewers, err := rs.Service.q().RecordingViewers(ctx, row.MeetingID)
		if err != nil {
			return "", err
		}
		return rs.Drive.Access(ctx, row.OwnerID, item, viewers, false, pol.RecordingLinks)
	}
	return rs.Drive.Access(ctx, row.OwnerID, item, nil, false, pol.RecordingLinks)
}

// retry waits longer after each try; a refusal that can't change, or three days of trying, fails the recording.
// Its file is kept for a week so that its owner can try again.
func (rs *Recordings) retry(ctx context.Context, row db.Recording, err error) {
	e := (*DriveError)(nil)
	final := errors.As(err, &e) && e.Final()
	reason := "waiting_for_drive"
	if e != nil {
		reason = e.Code
	}
	if final || rs.Service.now().Sub(row.StartedAt) > 72*time.Hour {
		rs.log().WarnContext(ctx, "recording not saved", "meeting", row.MeetingID, "reason", reason, "error", err)
		_, _ = rs.Service.q().SetRecordingState(ctx, db.SetRecordingStateParams{ID: row.ID, State: "failed", Reason: reason})
		_ = audit(ctx, rs.Service.q(), nil, "recording.failed", &row.MeetingID, row.Title, map[string]any{"recording": row.ID, "reason": reason})
		return
	}
	wait := min(time.Duration(1<<min(row.Tries, 10))*30*time.Second, time.Hour)
	_ = rs.Service.q().RecordingTried(ctx, db.RecordingTriedParams{ID: row.ID, NextTry: ptrTime(rs.Service.now().Add(wait)), Reason: reason})
}

// upkeep removes what the organization no longer keeps: recordings past its time (to their owner's trash), and
// files of failed recordings after a week.
func (rs *Recordings) upkeep(ctx context.Context) {
	pol, _, err := rs.Service.Rules(ctx)
	if err != nil {
		return
	}
	q := rs.Service.q()
	if pol.RecordingMonths > 0 {
		rows, err := q.RecordingsPastKeeping(ctx, rs.Service.now().AddDate(0, -pol.RecordingMonths, 0))
		if err == nil {
			for _, row := range rows {
				if err := rs.remove(ctx, row, nil, "retention"); err != nil {
					rs.log().WarnContext(ctx, "recording past keeping not removed", "meeting", row.MeetingID, "error", err)
				}
			}
		}
	}
	if rows, err := q.FailedFilesToForget(ctx, rs.Service.now().Add(-7*24*time.Hour)); err == nil {
		for _, row := range rows {
			if err := os.Remove(filepath.Join(rs.Dir, row.File)); err == nil || errors.Is(err, os.ErrNotExist) {
				_ = q.ForgetRecordingFile(ctx, row.ID)
			}
		}
	}
}

// remove deletes a recording: to its owner's Drive trash (restorable there for Drive's time), its kept file removed.
func (rs *Recordings) remove(ctx context.Context, row db.Recording, by *uuid.UUID, why string) error {
	if row.DriveItem != nil {
		if err := rs.Drive.Trash(ctx, row.OwnerID, *row.DriveItem); err != nil {
			return err
		}
	}
	if row.DriveUpload != nil && row.State != "completed" {
		_ = rs.Drive.Cancel(ctx, row.OwnerID, *row.DriveUpload)
	}
	if row.File != "" {
		if err := os.Remove(filepath.Join(rs.Dir, row.File)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if _, err := rs.Service.q().SetRecordingState(ctx, db.SetRecordingStateParams{ID: row.ID, State: "deleted", Reason: why}); err != nil {
		return err
	}
	_ = rs.Service.q().ForgetRecordingFile(ctx, row.ID)
	return audit(ctx, rs.Service.q(), by, "recording.deleted", &row.MeetingID, row.Title, map[string]any{"recording": row.ID, "why": why})
}
