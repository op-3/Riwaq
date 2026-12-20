package files

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

// fakeClamd speaks clamd's INSTREAM and VERSION. Contents with "EICAR" in them are malware.
type fakeClamd struct {
	addr  string
	scans atomic.Int32
}

func newClamd(t *testing.T) *fakeClamd {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	f := &fakeClamd{addr: l.Addr().String()}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				cmd := make([]byte, 0, 16)
				one := make([]byte, 1)
				for {
					if _, err := io.ReadFull(c, one); err != nil {
						return
					}
					if one[0] == 0 {
						break
					}
					cmd = append(cmd, one[0])
				}
				switch string(cmd) {
				case "zVERSION":
					c.Write([]byte("ClamAV 1.5.5/28210/Sun Dec 13 06:26:32 2026\x00"))
				case "zINSTREAM":
					f.scans.Add(1)
					var got bytes.Buffer
					for {
						var head [4]byte
						if _, err := io.ReadFull(c, head[:]); err != nil {
							return
						}
						n := binary.BigEndian.Uint32(head[:])
						if n == 0 {
							break
						}
						if _, err := io.CopyN(&got, c, int64(n)); err != nil {
							return
						}
					}
					if strings.Contains(got.String(), "EICAR") {
						c.Write([]byte("stream: Eicar-Test-Signature FOUND\x00"))
					} else {
						c.Write([]byte("stream: OK\x00"))
					}
				}
			}()
		}
	}()
	return f
}

func TestMalwareScan(t *testing.T) {
	w := start(t)
	clamd := newClamd(t)
	w.Scanner = Clamd{Addr: clamd.addr}
	w.organization(`{"driveScan":"required"}`)
	folder := w.must(w.CreateFolder(w.ctx, noura, nil, nil, "Inbox", ""))

	// While scanning is required, a new file waits, locked: no download, no preview, no folder download.
	doc := w.must(w.send(noura, BeginParams{Name: "report.txt", Folder: &folder.ID}, []byte("the report")))
	if doc.Locked != "scan_pending" {
		t.Fatalf("locked: %q", doc.Locked)
	}
	_, err := w.Open(w.ctx, noura, doc.ID, nil, "")
	w.expect("scan_pending", err)
	if p, err := w.Preview(w.ctx, noura, doc.ID, nil); err != nil || p.State != "locked" || p.Reason != "scan_pending" {
		t.Fatalf("preview while waiting: %+v %v", p, err)
	}
	_, err = w.Show(w.ctx, noura, doc.ID, nil, "")
	w.expect("scan_pending", err)
	_, err = w.Archive(w.ctx, noura, []uuid.UUID{folder.ID})
	w.expect("locked_inside", err)

	// Clean: it opens.
	if did, err := w.ScanOne(w.ctx); !did || err != nil {
		t.Fatalf("scan: %v %v", did, err)
	}
	if got := w.read(noura, doc.ID, nil, ""); string(got) != "the report" {
		t.Fatalf("after the scan: %q", got)
	}

	// Malware: quarantined, recorded for the organization's log without a person, and kept even with scanning off.
	bad := w.must(w.send(noura, BeginParams{Name: "invoice.pdf", Folder: &folder.ID}, []byte("X5O!P%@AP EICAR test")))
	if did, err := w.ScanOne(w.ctx); !did || err != nil {
		t.Fatalf("scan: %v %v", did, err)
	}
	_, err = w.Open(w.ctx, noura, bad.ID, nil, "")
	w.expect("quarantined", err)
	page, err := w.List(w.ctx, noura, ListParams{Folder: &folder.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range page.Items {
		if want := map[string]string{"report.txt": "", "invoice.pdf": "quarantined"}[v.Name]; v.Locked != want {
			t.Fatalf("%s listed as %q", v.Name, v.Locked)
		}
	}
	var actor *uuid.UUID
	var data []byte
	if err := w.Pool.QueryRow(w.ctx, `SELECT actor_id, data FROM audit_outbox WHERE action = 'drive.malware_found' AND item_id = $1`, bad.ID).Scan(&actor, &data); err != nil || actor != nil {
		t.Fatalf("audit: %v %v", actor, err)
	}
	var found map[string]any
	_ = json.Unmarshal(data, &found)
	if found["result"] != "Eicar-Test-Signature" {
		t.Fatalf("audit data: %s", data)
	}
	_, err = w.SetLink(w.ctx, noura, bad.ID, LinkParams{Audience: "organization"})
	w.expect("quarantined", err)
	// A copy is the same contents: quarantined too.
	cp := w.must(w.Copy(w.ctx, noura, bad.ID, nil, nil))
	_, err = w.Open(w.ctx, noura, cp.ID, nil, "")
	w.expect("quarantined", err)

	// The scanner does not answer: the file keeps waiting, locked, and is tried again later.
	w.Scanner = Clamd{Addr: "127.0.0.1:1"}
	waiting := w.must(w.send(noura, BeginParams{Name: "later.txt", Folder: &folder.ID}, []byte("later")))
	if did, err := w.ScanOne(w.ctx); !did || err == nil {
		t.Fatalf("scanner down: %v %v", did, err)
	}
	_, err = w.Open(w.ctx, noura, waiting.ID, nil, "")
	w.expect("scan_pending", err)
	if did, _ := w.ScanOne(w.ctx); did {
		t.Fatal("tried again at once")
	}
	w.Scanner = Clamd{Addr: clamd.addr}
	w.now = w.now.Add(2 * time.Minute)
	if did, err := w.ScanOne(w.ctx); !did || err != nil {
		t.Fatalf("scanner back: %v %v", did, err)
	}
	w.read(noura, waiting.ID, nil, "")

	// More than the scanner checks: locked while scanning is required.
	w.Limits.ScanMaxBytes = 4
	big := w.must(w.send(noura, BeginParams{Name: "big.txt", Folder: &folder.ID}, []byte("too big")))
	before := clamd.scans.Load()
	if did, err := w.ScanOne(w.ctx); !did || err != nil {
		t.Fatalf("scan: %v %v", did, err)
	}
	if clamd.scans.Load() != before {
		t.Fatal("a file over the limit was sent")
	}
	_, err = w.Open(w.ctx, noura, big.ID, nil, "")
	w.expect("scan_failed", err)

	// Scanning off: new files open at once, the scanner is not contacted, files not checked open; malware stays locked.
	w.organization(`{"driveScan":"off"}`)
	before = clamd.scans.Load()
	free := w.must(w.send(noura, BeginParams{Name: "free.txt", Folder: &folder.ID}, []byte("free")))
	w.read(noura, free.ID, nil, "")
	if did, _ := w.ScanOne(w.ctx); did || clamd.scans.Load() != before {
		t.Fatal("the scanner was used with scanning off")
	}
	w.read(noura, big.ID, nil, "")
	_, err = w.Open(w.ctx, noura, bad.ID, nil, "")
	w.expect("quarantined", err)

	if v, err := (Clamd{Addr: clamd.addr}).Version(w.ctx); err != nil || !strings.HasPrefix(v, "ClamAV 1.5.5/") {
		t.Fatalf("version: %q %v", v, err)
	}
}

func TestVerdicts(t *testing.T) {
	for answer, want := range map[string]Verdict{
		"stream: OK":                         {},
		"stream: Win.Test.EICAR_HDB-1 FOUND": {Found: "Win.Test.EICAR_HDB-1"},
		"stream: Heuristics.Limits.Exceeded.MaxFileSize FOUND": {TooLarge: true},
		"INSTREAM size limit exceeded. ERROR":                  {TooLarge: true},
	} {
		if got, err := verdictOf(answer); err != nil || got != want {
			t.Errorf("%q: %+v %v", answer, got, err)
		}
	}
	if _, err := verdictOf("Can't allocate memory ERROR"); err == nil {
		t.Error("an error was taken for a verdict")
	}
}
