package files

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
)

// Sharing, deleting and Shared Drive changes reach the organization's audit log through the outbox, in order,
// once each; creating and renaming stay in the file's own activity.
func TestAuditOutbox(t *testing.T) {
	w := start(t)
	w.sharing()
	doc := w.must(w.send(noura, BeginParams{Name: "minutes.txt"}, []byte("minutes")))
	w.must(w.Rename(w.ctx, noura, doc.ID, "minutes 2026.txt"))
	if err := w.Share(w.ctx, noura, doc.ID, []Principal{{"person", omar}}, Viewer, nil); err != nil {
		t.Fatal(err)
	}
	if err := w.Trash(w.ctx, noura, doc.ID); err != nil {
		t.Fatal(err)
	}
	d, err := w.CreateDrive(w.ctx, noura, DriveParams{Name: "Finance"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.SetMembers(w.ctx, noura, d.ID, []Principal{{"person", omar}}, Editor); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var got []auditEvent
	fail := true
	admin := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/v1/audit" || r.Header.Get("Authorization") != "Bearer the feed secret" {
			rw.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if fail {
			rw.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var in struct{ Events []auditEvent }
		if err := json.Unmarshal(b, &in); err != nil {
			t.Error(err)
		}
		got = append(got, in.Events...)
		rw.WriteHeader(http.StatusOK)
	}))
	defer admin.Close()
	sender := &AuditSender{URL: admin.URL, Secret: "the feed secret", Client: admin.Client()}

	// While Admin is away nothing is lost.
	if n, err := w.SendAudit(w.ctx, sender); err == nil || n != 0 {
		t.Fatalf("Admin away: %d %v", n, err)
	}
	mu.Lock()
	fail = false
	mu.Unlock()
	if n, err := w.SendAudit(w.ctx, sender); err != nil || n != 4 {
		t.Fatalf("sent %d: %v", n, err)
	}
	actions := []string{}
	for _, e := range got {
		actions = append(actions, e.Action)
		if e.ActorID == nil || *e.ActorID != noura {
			t.Errorf("%s: actor %v", e.Action, e.ActorID)
		}
	}
	if want := []string{"drive.shared", "drive.trash", "drive.shared_drive_created", "drive.members_changed"}; !slices.Equal(actions, want) {
		t.Fatalf("actions %v, want %v", actions, want)
	}
	if got[0].ResourceType != "file" || got[0].ResourceName != "minutes 2026.txt" || got[2].ResourceType != "shared_drive" {
		t.Fatalf("resources: %+v", got)
	}
	var data map[string]any
	_ = json.Unmarshal(got[3].Context, &data)
	if data["driveName"] != "Finance" {
		t.Fatalf("context: %s", got[3].Context)
	}
	// Sent once: the outbox is empty now.
	if n, err := w.SendAudit(w.ctx, sender); err != nil || n != 0 {
		t.Fatalf("again: %d %v", n, err)
	}
}

// Admin's figures: sizes and counts, by type, person and Shared Drive.
func TestAdminReport(t *testing.T) {
	w := start(t)
	w.sharing()
	w.must(w.send(noura, BeginParams{Name: "a.txt"}, []byte("12345")))
	w.must(w.send(noura, BeginParams{Name: "b.png"}, []byte("1234567890")))
	w.must(w.send(omar, BeginParams{Name: "c.pdf"}, []byte("123")))
	d, err := w.CreateDrive(w.ctx, noura, DriveParams{Name: "Finance"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.RecordUsage(w.ctx); err != nil {
		t.Fatal(err)
	}
	r, err := w.AdminReport(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if r.Files != 3 || r.CurrentBytes != 18 || r.SharedDrives != 1 || len(r.Drives) != 1 || r.Drives[0].ID != d.ID || r.Drives[0].Members != 1 ||
		len(r.Drives[0].Managers) != 1 || r.Drives[0].Managers[0].ID != noura {
		t.Fatalf("report: %+v", r)
	}
	if len(r.ByType) != 3 || r.ByType[0].Type != "image" || r.ByType[0].Bytes != 10 {
		t.Fatalf("by type: %+v", r.ByType)
	}
	if len(r.People) < 2 || r.People[0].ID != noura || r.People[0].UsedBytes != 15 {
		t.Fatalf("people: %+v", r.People)
	}
	if len(r.Growth) != 1 || r.Growth[0].Bytes != 18 || r.Growth[0].Files != 3 {
		t.Fatalf("growth: %+v", r.Growth)
	}
	if !r.Storage.Reachable || r.Storage.Bucket == "" {
		t.Fatalf("storage: %+v", r.Storage)
	}
}
