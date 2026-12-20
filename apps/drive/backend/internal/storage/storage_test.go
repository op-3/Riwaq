package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"riwaq/common/testkit"
)

func sum(b []byte) []byte { s := sha256.Sum256(b); return s[:] }

// TestRustFS checks, against the release Riwaq runs, each S3 operation Drive relies on.
func TestRustFS(t *testing.T) {
	ctx := context.Background()
	endpoint, access, secret := testkit.RustFS(t)
	s := New(Config{Endpoint: endpoint, AccessKey: access, SecretKey: secret, Bucket: "riwaq-drive"})
	start, cancel := context.WithTimeout(ctx, 2*time.Minute) // the store may still be starting
	defer cancel()
	if err := s.Ready(start); err != nil {
		t.Fatal(err)
	}
	if err := s.Ready(ctx); err != nil { // again: the bucket is there
		t.Fatal(err)
	}

	// The bucket is private: without keys nothing is listed or read.
	key := NewKey()
	small := []byte("contents of a small file")
	if err := s.Put(ctx, key, stream(small), int64(len(small)), sum(small)); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/riwaq-drive/" + key, "/riwaq-drive/", "/"} {
		res, err := http.Get(endpoint + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusForbidden || bytes.Contains(body, small) || strings.Contains(string(body), key) {
			t.Errorf("anonymous %s: %d %s", path, res.StatusCode, body)
		}
	}

	// A body that does not match its checksum is refused and nothing is kept.
	bad := NewKey()
	if err := s.Put(ctx, bad, stream([]byte("other contents")), 14, sum(small)); !Refused(err) {
		t.Errorf("a body that does not match its checksum: %v", err)
	}
	if _, err := s.Size(ctx, bad); !errors.Is(err, ErrNotFound) {
		t.Errorf("after a refused body: %v", err)
	}

	// An upload in parts, with a repeated part (a lost connection), a range and a copy.
	data := make([]byte, 2*PartSize+12345)
	rand.Read(data)
	big := NewKey()
	upload, err := s.Begin(ctx, big)
	if err != nil {
		t.Fatal(err)
	}
	var parts []Part
	for i, off := int32(1), 0; off < len(data); i, off = i+1, off+PartSize {
		chunk := data[off:min(off+PartSize, len(data))]
		if _, err := s.Part(ctx, big, upload, i, stream(chunk[:len(chunk)/2]), int64(len(chunk)), sum(chunk)); err == nil {
			t.Fatal("a part shorter than its length was kept")
		}
		changed := append([]byte{}, chunk...)
		changed[0] ^= 1
		if _, err := s.Part(ctx, big, upload, i, stream(changed), int64(len(chunk)), sum(chunk)); !Refused(err) {
			t.Fatalf("a part that does not match its checksum: %v", err)
		}
		tag, err := s.Part(ctx, big, upload, i, stream(chunk), int64(len(chunk)), sum(chunk))
		if err != nil {
			t.Fatal(err)
		}
		parts = append(parts, Part{N: i, ETag: tag, Sum: sum(chunk)})
	}
	if err := s.Complete(ctx, big, upload, parts, int64(len(data))+1); err == nil {
		t.Error("a size other than the one stored was accepted")
	}
	if _, err := s.Size(ctx, big); !errors.Is(err, ErrNotFound) {
		t.Errorf("the object of a wrong size was kept: %v", err)
	}
	upload, _ = s.Begin(ctx, big)
	parts = parts[:0]
	for i, off := int32(1), 0; off < len(data); i, off = i+1, off+PartSize {
		chunk := data[off:min(off+PartSize, len(data))]
		tag, err := s.Part(ctx, big, upload, i, stream(chunk), int64(len(chunk)), sum(chunk))
		if err != nil {
			t.Fatal(err)
		}
		parts = append(parts, Part{N: i, ETag: tag, Sum: sum(chunk)})
	}
	if err := s.Complete(ctx, big, upload, parts, int64(len(data))); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, big, "bytes=99999999-"); !Unsatisfiable(err) {
		t.Errorf("a range past the end: %v", err)
	}
	obj, err := s.Get(ctx, big, "bytes=8388600-8388615")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(obj.Body)
	obj.Body.Close()
	if !bytes.Equal(got, data[8388600:8388616]) || obj.Length != 16 || obj.Range != "bytes 8388600-8388615/"+strconv.Itoa(len(data)) {
		t.Errorf("range: %d bytes, %q", len(got), obj.Range)
	}
	copied := NewKey()
	if err := s.Copy(ctx, big, copied, int64(len(data))); err != nil {
		t.Fatal(err)
	}
	if err := s.copyThrough(ctx, big, NewKey(), int64(len(data))); err != nil { // the fallback, used where the store can't copy
		t.Fatal(err)
	}
	obj, _ = s.Get(ctx, copied, "")
	got, _ = io.ReadAll(obj.Body)
	obj.Body.Close()
	if !bytes.Equal(got, data) {
		t.Error("the copy differs")
	}

	// An upload left unfinished is listed, and thrown away with its parts.
	left := NewKey()
	id, _ := s.Begin(ctx, left)
	if _, err := s.Part(ctx, left, id, 1, stream(small), int64(len(small)), sum(small)); err != nil {
		t.Fatal(err)
	}
	pending, err := s.Unfinished(ctx, time.Now().Add(time.Minute))
	if err != nil || len(pending) != 1 || pending[0].Key != left || pending[0].Upload != id {
		t.Fatalf("unfinished: %+v %v", pending, err)
	}
	if err := s.Abort(ctx, left, id); err != nil {
		t.Fatal(err)
	}
	if pending, _ := s.Unfinished(ctx, time.Now().Add(time.Minute)); len(pending) != 0 {
		t.Errorf("after abort: %+v", pending)
	}

	// Every key is listed for reconciliation; a deleted one is gone, and deleting it again is not an error.
	var keys []string
	if err := s.Keys(ctx, func(k string, _ int64, _ time.Time) error { keys = append(keys, k); return nil }); err != nil || len(keys) != 4 {
		t.Errorf("keys: %v %v", keys, err)
	}
	if err := s.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, key); err != nil {
		t.Error(err)
	}
	if _, err := s.Get(ctx, key, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted: %v", err)
	}
}

// stream hides that the body could be read again, as a request body can't.
func stream(b []byte) io.Reader { return struct{ io.Reader }{bytes.NewReader(b)} }
