package ops

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"riwaq/agent/internal/engine"
)

func authorityPEM(t *testing.T, isCA bool, until time.Time) (string, []byte) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "Wahat CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: until, IsCA: isCA, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:]), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func TestTrust(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	upload := filepath.Join(dir, "run", "upload", "trust")
	stage := func(f string, text []byte) {
		os.MkdirAll(upload, 0o770)
		if err := os.WriteFile(filepath.Join(upload, f+".pem"), text, 0o640); err != nil {
			t.Fatal(err)
		}
	}
	d := &fakeDocker{state: map[string]engine.Service{"keycloak": {State: "running", Health: "healthy"}}}
	m, err := Open(ctx, filepath.Join(dir, "ops"), map[string]Kind{"trust.update": Trust{Dir: dir, Docker: d, Now: time.Now, Wait: time.Second}.Kind()})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	run := func(set string) Operation {
		t.Helper()
		n++
		o, err := m.Start(ctx, "trust.update", map[string]string{"set": set}, "aaaaaaaa-aaaa-4aaa-8aaa-"+strings.Repeat("0", 11)+string(rune('0'+n)), who, "")
		if err != nil {
			t.Fatal(err)
		}
		m.Wait()
		got, _ := m.Get(o.ID)
		return got
	}
	trusted := func() []string {
		e, _ := os.ReadDir(filepath.Join(dir, "trust"))
		var out []string
		for _, x := range e {
			out = append(out, x.Name())
		}
		return out
	}

	var refused *Refused
	for _, p := range []map[string]string{{}, {"set": "zz"}, {"set": "a", "x": "y"}, {"set": strings.Repeat("a", 64) + "," + strings.Repeat("a", 64)}, {"set": "../" + strings.Repeat("a", 61)}} {
		if _, err := m.Start(ctx, "trust.update", p, "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", who, ""); !errors.As(err, &refused) || refused.Code != "bad_params" {
			t.Fatalf("%v: %v", p, err)
		}
	}

	f1, p1 := authorityPEM(t, true, time.Now().Add(time.Hour))
	f2, p2 := authorityPEM(t, true, time.Now().Add(time.Hour))
	fLeaf, pLeaf := authorityPEM(t, false, time.Now().Add(time.Hour))
	fOld, pOld := authorityPEM(t, true, time.Now().Add(-time.Minute))

	// Not uploaded, not an authority, expired, named as another, two certificates in one file: nothing is written.
	if o := run(f1); o.State != Failed || o.Failure.Code != "no_certificate" {
		t.Fatalf("%+v", o.Failure)
	}
	for _, c := range []struct {
		f    string
		text []byte
	}{{fLeaf, pLeaf}, {fOld, pOld}, {f2, p1}, {f1, append(append([]byte{}, p1...), p2...)}} {
		stage(c.f, c.text)
		if o := run(c.f); o.State != Failed || o.Failure.Code != "bad_certificate" || len(trusted()) != 0 {
			t.Fatalf("%s: %+v %v", c.f[:8], o.Failure, trusted())
		}
		os.RemoveAll(upload)
	}
	// A link in the upload directory is not followed.
	os.MkdirAll(upload, 0o770)
	os.WriteFile(filepath.Join(dir, "elsewhere.pem"), p1, 0o644)
	if err := os.Symlink(filepath.Join(dir, "elsewhere.pem"), filepath.Join(upload, f1+".pem")); err == nil {
		if o := run(f1); o.State != Failed || o.Failure.Code != "bad_certificate" {
			t.Fatalf("link: %+v", o.Failure)
		}
	}
	os.RemoveAll(upload)

	// Two authorities: written, the upload used up, the sign-in service restarted.
	stage(f1, p1)
	stage(f2, p2)
	os.MkdirAll(filepath.Join(dir, "trust"), 0o755)
	os.WriteFile(filepath.Join(dir, "trust", "stray.pem"), p1, 0o644)
	if o := run(f1 + "," + f2); o.State != Done {
		t.Fatalf("%+v %v", o.Failure, o.Log)
	}
	want := []string{f1 + ".pem", f2 + ".pem"}
	slices.Sort(want)
	if got := trusted(); !slices.Equal(got, want) {
		t.Fatalf("trusted: %v", got)
	}
	if info, _ := os.Stat(filepath.Join(dir, "trust", f1+".pem")); info.Mode().Perm() != 0o644 && runtime.GOOS != "windows" {
		t.Fatal(info.Mode())
	}
	if _, err := os.Stat(upload); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the upload must be used up")
	}
	if !slices.Equal(d.calls, []string{"stop keycloak", "start keycloak"}) {
		t.Fatal(d.calls)
	}
	// Run again (repeatable), then drop one: the other stays without a new upload.
	if o := run(f1 + "," + f2); o.State != Done {
		t.Fatal(o.Failure)
	}
	if o := run(f2); o.State != Done || !slices.Equal(trusted(), []string{f2 + ".pem"}) {
		t.Fatalf("%+v %v", o.Failure, trusted())
	}
	// The sign-in service not running yet (during setup): nothing to restart.
	d.state["keycloak"] = engine.Service{State: "stopped"}
	d.calls = nil
	if o := run(""); o.State != Done || len(trusted()) != 0 || len(d.calls) != 0 {
		t.Fatalf("%+v %v %v", o.Failure, trusted(), d.calls)
	}
}
