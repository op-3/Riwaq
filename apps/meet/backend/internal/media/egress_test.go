package media

import (
	"encoding/json"
	"testing"
)

// LiveKit's JSON has written states by name and by number, and 64-bit numbers as strings: both are read.
func TestEgressInfoReadsBothForms(t *testing.T) {
	for _, raw := range []string{
		`{"egress_id":"EG_1","status":"EGRESS_COMPLETE","file_results":[{"filename":"/recordings/a.mp4","size":"1048576","duration":"61000000000"}]}`,
		`{"egress_id":"EG_1","status":3,"file_results":[{"filename":"/recordings/a.mp4","size":1048576,"duration":61000000000}]}`,
	} {
		var e EgressInfo
		if err := json.Unmarshal([]byte(raw), &e); err != nil {
			t.Fatal(err)
		}
		if e.Status != EgressComplete || !e.Ended() || len(e.Files) != 1 || e.Files[0].Size != 1048576 || e.Files[0].Duration != 61e9 {
			t.Fatalf("%s: %+v", raw, e)
		}
	}
	var e EgressInfo
	if err := json.Unmarshal([]byte(`{"status":"EGRESS_ACTIVE"}`), &e); err != nil || e.Ended() {
		t.Fatalf("active: %+v %v", e, err)
	}
}
