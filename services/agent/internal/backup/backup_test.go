package backup

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"strings"
	"testing"
)

func key(t *testing.T) []byte {
	k := make([]byte, 32)
	rand.Read(k)
	return k
}

func sample(t *testing.T, k []byte, sizes ...int) ([]byte, map[string][]byte) {
	var out bytes.Buffer
	w, err := NewWriter(&out, k)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]byte{}
	for i, n := range sizes {
		data := make([]byte, n)
		rand.Read(data)
		name := []string{"databases/riwaq_admin.pgdump", "files/config/riwaq.env", "storage/drive/ab/cd", "files/trust/x.pem"}[i%4]
		if _, err := w.Add(name, 0o600, bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
		want[name] = data
	}
	if _, err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes(), want
}

func TestRoundTrip(t *testing.T) {
	k := key(t)
	// Sizes around the chunk and frame boundaries, and an empty entry.
	file, want := sample(t, k, 0, chunkSize, 3*chunkSize+17, 1)
	r, err := NewReader(bytes.NewReader(file), k)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]byte{}
	for {
		e, data, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(data)
		if err != nil {
			t.Fatal(err)
		}
		got[e.Name] = b
	}
	for name, data := range want {
		if !bytes.Equal(got[name], data) {
			t.Errorf("%s differs", name)
		}
	}
	if len(r.Entries()) != 4 || r.Entries()[2].Size != 3*chunkSize+17 {
		t.Errorf("%+v", r.Entries())
	}
	// Nothing in the file is readable without the key.
	if bytes.Contains(file, want["files/config/riwaq.env"][:32]) {
		t.Error("plain data in the file")
	}
}

func TestDamage(t *testing.T) {
	k := key(t)
	file, _ := sample(t, k, 5*chunkSize, 100)
	check := func(name string, b []byte, want error) {
		t.Helper()
		if _, err := Check(bytes.NewReader(b), k); !errors.Is(err, want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	check("intact", file, nil)
	flipped := bytes.Clone(file)
	flipped[len(flipped)/2] ^= 1
	check("one changed bit", flipped, ErrDamaged)
	check("cut off at a chunk boundary", file[:headerLen+2*(chunkSize+16)], ErrDamaged)
	check("cut off anywhere", file[:len(file)-5], ErrDamaged)
	check("data appended", append(bytes.Clone(file), make([]byte, 40)...), ErrDamaged)
	swapped := bytes.Clone(file)
	c := chunkSize + 16
	copy(swapped[headerLen:], file[headerLen+c:headerLen+2*c])
	copy(swapped[headerLen+c:], file[headerLen:headerLen+c])
	check("two chunks swapped", swapped, ErrDamaged)
	if _, err := Check(bytes.NewReader(file), key(t)); !errors.Is(err, ErrWrongKey) {
		t.Errorf("another key: %v", err)
	}
	if _, err := Check(strings.NewReader("PK\x03\x04 not a backup at all"), k); !errors.Is(err, ErrNotBackup) {
		t.Errorf("not a backup: %v", err)
	}
	id, err := PeekKeyID(bytes.NewReader(file))
	if err != nil || id != KeyID(k) {
		t.Error("key ID")
	}
}

func TestNames(t *testing.T) {
	for _, ok := range []string{"databases/riwaq_admin.pgdump", "files/config/riwaq.env", "files/trust/0a.pem", "storage/drive/objects/ab/cdef"} {
		if !ValidName(ok) {
			t.Errorf("refused %s", ok)
		}
	}
	for _, bad := range []string{"", "/etc/passwd", "files/../../etc/passwd", "files/a/../../b", "databases/x.sql", "files//a", "other/x", "files/a b", "databases/../x.pgdump"} {
		if ValidName(bad) {
			t.Errorf("accepted %s", bad)
		}
	}
	var out bytes.Buffer
	w, _ := NewWriter(&out, key(t))
	if _, err := w.Add("files/../secrets", 0o600, strings.NewReader("x")); err == nil {
		t.Error("wrote a bad name")
	}
}
