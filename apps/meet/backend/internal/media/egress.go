package media

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
)

// Egress: LiveKit's recorder beside a media server. It joins a room as a hidden participant with a browser that
// lays out everyone (room composite: cameras, screen shares and the mixed sound) and writes an MP4 file.

// Egress states, as LiveKit names them.
const (
	EgressStarting     = "EGRESS_STARTING"
	EgressActive       = "EGRESS_ACTIVE"
	EgressEnding       = "EGRESS_ENDING"
	EgressComplete     = "EGRESS_COMPLETE"
	EgressFailed       = "EGRESS_FAILED"
	EgressAborted      = "EGRESS_ABORTED"
	EgressLimitReached = "EGRESS_LIMIT_REACHED"
)

var egressStates = []string{EgressStarting, EgressActive, EgressEnding, EgressComplete, EgressFailed, EgressAborted, EgressLimitReached}

// EgressInfo is what LiveKit tells of one recording.
type EgressInfo struct {
	ID     string       `json:"egress_id"`
	Room   string       `json:"room_name"`
	Status egressState  `json:"status"`
	Error  string       `json:"error"`
	Files  []EgressFile `json:"file_results"`
}

type EgressFile struct {
	Name     string  `json:"filename"`
	Size     flexInt `json:"size"`
	Duration flexInt `json:"duration"` // nanoseconds
}

// Ended reports whether the recording is over, whatever the outcome.
func (e EgressInfo) Ended() bool {
	switch string(e.Status) {
	case EgressComplete, EgressFailed, EgressAborted, EgressLimitReached:
		return true
	}
	return false
}

// egressState reads LiveKit's state by name or by number: its JSON has used both.
type egressState string

func (s *egressState) UnmarshalJSON(b []byte) error {
	var name string
	if json.Unmarshal(b, &name) == nil {
		*s = egressState(name)
		return nil
	}
	var n int
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	if n >= 0 && n < len(egressStates) {
		*s = egressState(egressStates[n])
	} else {
		*s = egressState("EGRESS_UNKNOWN_" + strconv.Itoa(n))
	}
	return nil
}

// flexInt reads a 64-bit number written as a number or, as protobuf's JSON does, as a string.
type flexInt int64

func (f *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		return nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	*f = flexInt(n)
	return err
}

// Record starts recording a room into a file at path, as the Egress beside this server sees its directory.
func (s *Server) Record(ctx context.Context, room, path string) (EgressInfo, error) {
	in := map[string]any{
		"room_name": room,
		// Speaker: the person speaking or a screen share large, the others beside it.
		"layout":       "speaker",
		"file_outputs": []map[string]any{{"file_type": "MP4", "filepath": path, "disable_manifest": true}},
	}
	var out EgressInfo
	err := s.Call(ctx, "Egress", "StartRoomCompositeEgress", VideoGrant{Room: room, RoomRecord: true}, in, &out)
	return out, err
}

// StopRecording ends a recording; Egress then finishes its file.
func (s *Server) StopRecording(ctx context.Context, id string) (EgressInfo, error) {
	var out EgressInfo
	err := s.Call(ctx, "Egress", "StopEgress", VideoGrant{RoomRecord: true}, map[string]string{"egress_id": id}, &out)
	return out, err
}

// Recording reads one recording's state; found is false when the server doesn't know it.
func (s *Server) Recording(ctx context.Context, id string) (info EgressInfo, found bool, err error) {
	var out struct {
		Items []EgressInfo `json:"items"`
	}
	if err := s.Call(ctx, "Egress", "ListEgress", VideoGrant{RoomRecord: true}, map[string]string{"egress_id": id}, &out); err != nil {
		return EgressInfo{}, false, err
	}
	for _, e := range out.Items {
		if e.ID == id {
			return e, true, nil
		}
	}
	return EgressInfo{}, false, nil
}
