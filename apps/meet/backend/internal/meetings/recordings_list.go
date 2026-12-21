package meetings

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"riwaq/common/httpx"
	"riwaq/meet/internal/db"
)

// RecordingView is a recording as a person sees it in Meet. The file itself is opened in Drive, which decides again.
type RecordingView struct {
	ID         uuid.UUID  `json:"id"`
	MeetingID  uuid.UUID  `json:"meetingId"`
	SessionID  *uuid.UUID `json:"sessionId,omitempty"`
	Title      string     `json:"title"`
	Part       int        `json:"part"`
	State      string     `json:"state"` // starting, recording, processing, completed, failed, unavailable
	Reason     string     `json:"reason,omitempty"`
	StartedAt  time.Time  `json:"startedAt"`
	EndedAt    *time.Time `json:"endedAt,omitempty"`
	DurationMs *int64     `json:"durationMs,omitempty"`
	Size       *int64     `json:"size,omitempty"`
	StartedBy  string     `json:"startedBy,omitempty"`
	Owner      string     `json:"owner"`
	Mine       bool       `json:"mine"`
	// Open is where to watch or download it in Drive, once it is there.
	Open string `json:"open,omitempty"`
	// Retry: it failed and its file is still kept, so its owner can try again.
	Retry bool `json:"retry,omitempty"`
}

var errNoRecordings = httpx.E(503, "recordings_unavailable", "Recordings are not available.")

// RecordingsFor lists the recordings a person may see under the organization's rule, of one meeting or all.
func (s *Service) RecordingsFor(ctx context.Context, user uuid.UUID, meeting *uuid.UUID) ([]RecordingView, error) {
	pol, _, err := s.Rules(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q().RecordingsFor(ctx, db.RecordingsForParams{OnlyMeeting: meeting, UserID: user, Access: pol.RecordingAccess})
	if err != nil {
		return nil, err
	}
	out := make([]RecordingView, len(rows))
	var wg sync.WaitGroup
	gate := make(chan struct{}, 8)
	for i, r := range rows {
		out[i] = s.recordingView(r, user)
		if r.State != "completed" || r.DriveItem == nil || s.Rooms == nil || s.Rooms.Recordings == nil || s.Rooms.Recordings.Drive == nil {
			continue
		}
		// Completed: still in Drive? Its owner may have deleted it there.
		wg.Add(1)
		go func(i int, r db.Recording) {
			defer wg.Done()
			gate <- struct{}{}
			defer func() { <-gate }()
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			found, trashed, err := s.Rooms.Recordings.Drive.Item(c, r.OwnerID, *r.DriveItem)
			if err == nil && (!found || trashed) {
				out[i].State, out[i].Open, out[i].Reason = "unavailable", "", "removed_from_drive"
			}
		}(i, r)
	}
	wg.Wait()
	return out, nil
}

func (s *Service) recordingView(r db.Recording, user uuid.UUID) RecordingView {
	v := RecordingView{ID: r.ID, MeetingID: r.MeetingID, SessionID: r.SessionID, Title: r.Title, Part: int(r.Part), State: r.State, Reason: r.Reason,
		StartedAt: r.StartedAt, EndedAt: r.EndedAt, DurationMs: r.DurationMs, Size: r.Size, Mine: r.OwnerID == user,
		Retry: r.State == "failed" && r.OwnerID == user && s.keptFile(r.File)}
	if p, ok := s.Directory.Person(r.OwnerID.String()); ok {
		v.Owner = p.Name()
	}
	if r.StartedBy != nil {
		if p, ok := s.Directory.Person(r.StartedBy.String()); ok {
			v.StartedBy = p.Name()
		}
	}
	if r.State == "completed" && r.DriveItem != nil {
		if base := s.driveAddress(); base != "" {
			if r.DriveLink != "" && r.OwnerID != user {
				v.Open = base + "l/" + r.DriveLink
			} else {
				v.Open = base + "?open=" + r.DriveItem.String()
			}
		}
	}
	return v
}

// keptFile reports whether a recording's file is still in Meet's directory, to be tried again.
func (s *Service) keptFile(name string) bool {
	if name == "" || s.Rooms == nil || s.Rooms.Recordings == nil || s.Rooms.Recordings.Dir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(s.Rooms.Recordings.Dir, name))
	return err == nil
}

// driveAddress is where Drive's pages are, ending in "/", or "" when it is not installed.
func (s *Service) driveAddress() string {
	a, ok := s.Directory.App("drive")
	if !ok || a.State == "off" {
		return ""
	}
	base := a.URL
	if a.Address != "" {
		base = a.Address
	}
	return strings.TrimRight(base, "/") + "/"
}

// RecordingSpace is the organizer's Drive space, for the dialog that starts a recording. Hours is about how long
// can still be recorded, from the size of this installation's saved recordings; nil before there are any.
type RecordingSpace struct {
	Used    int64    `json:"used"`
	Quota   *int64   `json:"quota"`
	OrgFull bool     `json:"organizationFull"`
	Hours   *float64 `json:"hours"`
}

// SpaceForRecording answers the organizer of a meeting only: the space is theirs.
func (s *Service) SpaceForRecording(ctx context.Context, user, meeting uuid.UUID) (RecordingSpace, error) {
	m, err := s.q().GetMeeting(ctx, meeting)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && m.OrganizerID != user {
		return RecordingSpace{}, ErrNotFound
	}
	if err != nil {
		return RecordingSpace{}, err
	}
	if s.Rooms == nil || s.Rooms.Recordings == nil || s.Rooms.Recordings.Drive == nil {
		return RecordingSpace{}, errNoRecordings
	}
	var v RecordingSpace
	if v.Used, v.Quota, v.OrgFull, err = s.Rooms.Recordings.Drive.Storage(ctx, user); err != nil {
		return RecordingSpace{}, errNoRecordings
	}
	if rate, err := s.q().RecordingRate(ctx); err == nil && rate.Bytes > 0 && rate.Ms > 0 && v.Quota != nil {
		left := max(*v.Quota-v.Used, 0)
		h := float64(left) / (float64(rate.Bytes) / float64(rate.Ms) * 1000) / 3600
		v.Hours = &h
	}
	return v, nil
}

// ownRecording is a recording of the person's own meeting; anyone else's is not found.
func (s *Service) ownRecording(ctx context.Context, user, id uuid.UUID) (db.Recording, error) {
	// Deleting or trying again needs Drive and the directory, not a media server that records now.
	if s.Rooms == nil || s.Rooms.Recordings == nil || s.Rooms.Recordings.Drive == nil || s.Rooms.Recordings.Dir == "" {
		return db.Recording{}, errNoRecordings
	}
	r, err := s.q().GetRecording(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (r.OwnerID != user || r.State == "deleted") {
		return r, ErrNotFound
	}
	return r, err
}

// DeleteRecording removes a recording of the person's own meeting: to their Drive trash when it is there.
func (s *Service) DeleteRecording(ctx context.Context, user, id uuid.UUID) error {
	r, err := s.ownRecording(ctx, user, id)
	if err != nil {
		return err
	}
	if r.State == "starting" || r.State == "recording" {
		return httpx.E(409, "recording", "Stop the recording first.")
	}
	return s.Rooms.Recordings.remove(ctx, r, &user, "deleted")
}

// RetryRecording tries again to save a failed recording whose file is still kept.
func (s *Service) RetryRecording(ctx context.Context, user, id uuid.UUID) (RecordingView, error) {
	r, err := s.ownRecording(ctx, user, id)
	if err != nil {
		return RecordingView{}, err
	}
	if r.State != "failed" || !s.keptFile(r.File) {
		return RecordingView{}, httpx.E(409, "not_failed", "There is nothing to try again.")
	}
	r, err = s.q().SetRecordingState(ctx, db.SetRecordingStateParams{ID: r.ID, State: "processing"})
	if err != nil {
		return RecordingView{}, err
	}
	return s.recordingView(r, user), nil
}
