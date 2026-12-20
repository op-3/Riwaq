package files

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"riwaq/common/httpx"
	"riwaq/drive/internal/db"
)

// Malware scanning, when the organization requires it (Admin, Drive's Files rules).
//
// Required: every version that arrives waits as "pending" and nobody can download or preview it until the scanner
// has found it clean. When the scanner does not answer, files keep waiting: a required scan is never skipped. A file
// the scanner could not check (larger than it takes) stays locked too. This is the only behaviour offered: Drive
// fails closed, never open.
// Off: files arrive unscanned and open normally, and Drive does not contact the scanner at all.
// Either way, a file found to contain malware stays quarantined: no download, no preview, no link.

// Scanner checks contents for malware.
type Scanner interface {
	Scan(ctx context.Context, body io.Reader, size int64) (Verdict, error)
	// Version names the engine and its signatures, and answers whether the scanner is up.
	Version(ctx context.Context) (string, error)
}

// Verdict is what the scanner says about contents that it read.
type Verdict struct {
	Found    string // the malware's name, empty for clean
	TooLarge bool   // more than the scanner checks
}

var (
	errQuarantined = httpx.E(http.StatusLocked, "quarantined", "This file was found to contain malware. It is kept from everyone, and can only be deleted.")
	errScanPending = httpx.E(http.StatusLocked, "scan_pending", "This file is being checked for malware. It opens once the check is done.")
	errScanFailed  = httpx.E(http.StatusLocked, "scan_failed", "This file could not be checked for malware, so it can't be opened while checking is required.")
	errLockedInDir = httpx.E(http.StatusLocked, "locked_inside", "A file inside is being checked for malware, or was found to contain it, so the folder can't be downloaded now.")
)

// ScanRequired says whether the organization requires files to be scanned.
func (s *Service) ScanRequired() bool { return s.Directory.Organization().DriveScan == "required" }

// arrivingScan is the scan state of contents that arrive now.
func (s *Service) arrivingScan() string {
	if s.ScanRequired() {
		return "pending"
	}
	return "none"
}

// usable says whether a version's contents may be read: downloaded, previewed, converted or sent by link.
func (s *Service) usable(scan string) error {
	switch scan {
	case "infected":
		return errQuarantined
	case "pending":
		if s.ScanRequired() {
			return errScanPending
		}
	case "failed":
		if s.ScanRequired() {
			return errScanFailed
		}
	}
	return nil
}

// lockOf is the code of why contents in this scan state can't be opened, or "".
func (s *Service) lockOf(scan string) string {
	var he *httpx.Error
	if errors.As(s.usable(scan), &he) {
		return he.Code
	}
	return ""
}

// ScanOne checks one waiting version, if there is one and scanning is required.
func (s *Service) ScanOne(ctx context.Context) (bool, error) {
	if s.Scanner == nil || !s.ScanRequired() {
		return false, nil
	}
	q, now := s.q(), s.now()
	v, err := q.ClaimScan(ctx, db.ClaimScanParams{Now: now, Lease: now.Add(30 * time.Minute)})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	later := func(cause error) error {
		// Waits longer each time, up to an hour; the file stays locked meanwhile.
		tries, _ := q.ScanTries(context.WithoutCancel(ctx), v.ID)
		wait := min(time.Minute<<min(tries, 6), time.Hour)
		after := now.Add(wait)
		return errors.Join(cause, q.ScanLater(context.WithoutCancel(ctx), db.ScanLaterParams{ID: v.ID, After: &after}))
	}
	verdict := Verdict{TooLarge: s.Limits.ScanMaxBytes > 0 && v.Size > s.Limits.ScanMaxBytes}
	if !verdict.TooLarge {
		obj, err := s.Store.Get(ctx, v.ObjectKey, "")
		if err != nil {
			return true, later(err)
		}
		verdict, err = s.Scanner.Scan(ctx, obj.Body, v.Size)
		obj.Body.Close()
		if err != nil {
			return true, later(err)
		}
	}
	state, result, action := "clean", "", ""
	switch {
	case verdict.Found != "":
		state, result, action = "infected", verdict.Found, "malware_found"
	case verdict.TooLarge:
		state, result, action = "failed", "too_large", "scan_failed"
	}
	return true, s.tx(ctx, func(q *db.Queries) error {
		n, err := q.ScanDone(ctx, db.ScanDoneParams{ID: v.ID, Scan: state, ScanResult: result})
		if err != nil || n == 0 || action == "" {
			return err
		}
		it, err := q.GetItem(ctx, v.ItemID)
		if err != nil {
			return err
		}
		slog.WarnContext(ctx, "drive: a file was locked by the malware scan", "version", v.ID, "state", state, "result", result)
		return record(ctx, q, System, action, it, jsonOf(map[string]any{"versionId": v.ID, "result": result}))
	})
}

// Scan checks waiting files until ctx ends.
func (s *Service) Scan(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		for {
			did, err := s.ScanOne(ctx)
			if err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "drive: the malware scanner did not answer; files wait, locked", "error", err)
			}
			if !did || err != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Clamd talks to ClamAV's daemon over TCP (INSTREAM).
type Clamd struct {
	Addr    string // clamav:3310, on the scanner's private network
	Timeout time.Duration
}

func (c Clamd) dial(ctx context.Context) (net.Conn, error) {
	d := net.Dialer{Timeout: 10 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", c.Addr)
	if err != nil {
		return nil, err
	}
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 30 * time.Minute
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	return conn, nil
}

func reply(conn net.Conn) (string, error) {
	line, err := bufio.NewReader(conn).ReadString(0)
	if err != nil && !(errors.Is(err, io.EOF) && line != "") {
		return "", err
	}
	return strings.TrimSpace(strings.TrimRight(line, "\x00")), nil
}

func (c Clamd) Version(ctx context.Context) (string, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := conn.Write([]byte("zVERSION\x00")); err != nil {
		return "", err
	}
	return reply(conn)
}

func (c Clamd) Scan(ctx context.Context, body io.Reader, size int64) (Verdict, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return Verdict{}, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()
	w := bufio.NewWriterSize(conn, 1<<20)
	if _, err := w.WriteString("zINSTREAM\x00"); err != nil {
		return Verdict{}, err
	}
	buf := make([]byte, 1<<20)
	var sent int64
	for {
		n, rerr := body.Read(buf)
		if n > 0 {
			var head [4]byte
			binary.BigEndian.PutUint32(head[:], uint32(n))
			if _, err := w.Write(head[:]); err != nil {
				return Verdict{}, err
			}
			if _, err := w.Write(buf[:n]); err != nil {
				// clamd closes the stream when it is over its limit, and says so.
				if answer, aerr := reply(conn); aerr == nil && strings.Contains(answer, "size limit exceeded") {
					return Verdict{TooLarge: true}, nil
				}
				return Verdict{}, err
			}
			sent += int64(n)
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return Verdict{}, rerr
		}
	}
	if sent != size {
		return Verdict{}, fmt.Errorf("read %d bytes of %d", sent, size)
	}
	if _, err := w.Write([]byte{0, 0, 0, 0}); err != nil {
		return Verdict{}, err
	}
	if err := w.Flush(); err != nil {
		return Verdict{}, err
	}
	answer, err := reply(conn)
	if err != nil {
		return Verdict{}, err
	}
	return verdictOf(answer)
}

// verdictOf reads clamd's answer: "stream: OK", "stream: <name> FOUND", or an error.
func verdictOf(answer string) (Verdict, error) {
	switch {
	case answer == "stream: OK":
		return Verdict{}, nil
	case strings.Contains(answer, "size limit exceeded"):
		return Verdict{TooLarge: true}, nil
	case strings.HasPrefix(answer, "stream: ") && strings.HasSuffix(answer, " FOUND"):
		name := strings.TrimSuffix(strings.TrimPrefix(answer, "stream: "), " FOUND")
		// Files over the scanner's limits are reported this way when it is told to alert on them.
		if strings.HasPrefix(name, "Heuristics.Limits.Exceeded") {
			return Verdict{TooLarge: true}, nil
		}
		return Verdict{Found: name}, nil
	}
	return Verdict{}, fmt.Errorf("clamd: %s", answer)
}
