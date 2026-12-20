package storage

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"testing"
	"time"

	"riwaq/common/testkit"
)

// TestExportImport moves every object from one bucket to another through the stream a backup keeps, as a restore
// does, against the release Riwaq runs.
func TestExportImport(t *testing.T) {
	ctx := context.Background()
	endpoint, access, secret := testkit.RustFS(t)
	from := New(Config{Endpoint: endpoint, AccessKey: access, SecretKey: secret, Bucket: "riwaq-export-from"})
	to := New(Config{Endpoint: endpoint, AccessKey: access, SecretKey: secret, Bucket: "riwaq-export-to"})
	start, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	for _, s := range []*Store{from, to} {
		if err := s.Ready(start); err != nil {
			t.Fatal(err)
		}
	}
	// An empty file, a small one, and one of more than one part.
	big := make([]byte, PartSize+1234)
	rand.Read(big)
	want := map[string][]byte{NewKey(): {}, NewKey(): []byte("a small file"), NewKey(): big}
	for k, b := range want {
		if err := from.putFrom(ctx, k, bytes.NewReader(b), int64(len(b)), make([]byte, PartSize)); err != nil {
			t.Fatal(err)
		}
	}
	if n, size, err := from.Total(ctx); err != nil || n != 3 || size != int64(len(big))+12 {
		t.Fatalf("total: %d %d %v", n, size, err)
	}
	var stream bytes.Buffer
	if n, size, err := from.Export(ctx, &stream); err != nil || n != 3 || size != int64(len(big))+12 {
		t.Fatalf("export: %d %d %v", n, size, err)
	}
	exported := stream.Bytes()
	if added, kept, err := to.Import(ctx, bytes.NewReader(exported)); err != nil || added != 3 || kept != 0 {
		t.Fatalf("import: %d %d %v", added, kept, err)
	}
	for k, b := range want {
		o, err := to.Get(ctx, k, "")
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(o.Body)
		o.Body.Close()
		if !bytes.Equal(got, b) {
			t.Errorf("%s: %d bytes back of %d", k, len(got), len(b))
		}
	}
	// Again: everything is there already.
	if added, kept, err := to.Import(ctx, bytes.NewReader(exported)); err != nil || added != 0 || kept != 3 {
		t.Errorf("second import: %d %d %v", added, kept, err)
	}

	// A name that is not one of Drive's keys is refused, whatever it holds.
	for _, name := range []string{"../objects/x", "objects/not-a-key", "settings/x"} {
		var bad bytes.Buffer
		tw := tar.NewWriter(&bad)
		tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Size: 1, Mode: 0o600})
		tw.Write([]byte("x"))
		tw.Close()
		if _, _, err := to.Import(ctx, &bad); err == nil {
			t.Errorf("%s was imported", name)
		}
	}
	// A stream cut short is an error, and the object it was writing is not left behind.
	cut := exported[:len(exported)-len(big)/2]
	other := New(Config{Endpoint: endpoint, AccessKey: access, SecretKey: secret, Bucket: "riwaq-export-cut"})
	if err := other.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := other.Import(ctx, bytes.NewReader(cut)); err == nil {
		t.Error("a stream cut short was imported")
	}
	if pending, err := other.Unfinished(ctx, time.Now().Add(time.Hour)); err != nil || len(pending) != 0 {
		t.Errorf("unfinished uploads left: %v %v", pending, err)
	}
}
