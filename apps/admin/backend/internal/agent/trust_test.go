package agent

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/testdb"
	"riwaq/common/trust"
)

func certPEM(t *testing.T, name string, ca bool) string {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(90 * 24 * time.Hour), IsCA: ca, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func TestAuthorities(t *testing.T) {
	ctx, pool, dir := context.Background(), testdb.New(t), t.TempDir()
	socket, tokenFile := filepath.Join(dir, "a.sock"), filepath.Join(dir, "token")
	if err := os.WriteFile(tokenFile, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Skipf("no Unix sockets here: %v", err)
	}
	agent := &fake{}
	srv := &http.Server{Handler: agent}
	go srv.Serve(l)
	defer srv.Close()
	actor := func(email, role string) *authz.Actor {
		return testdb.Actor(t, pool, authz.Actor{ID: testdb.Admin(t, pool, email, role, nil), Name: "Noura Al-Harbi", AuthTime: time.Now()})
	}
	root, nobody := actor("root@x.example", "super_admin"), actor("user@x.example", "user_admin")

	trustDir, upload := filepath.Join(dir, "trust"), filepath.Join(dir, "upload")
	s := NewService(pool, New(socket, tokenFile))
	key := uuid.MustParse("22222222-2222-4222-8222-222222222222")
	ca1, ca2, leaf := certPEM(t, "Wahat Root CA", true), certPEM(t, "Wahat Mail CA", true), certPEM(t, "ldap.wahat.example", false)

	// Without the directory (development) nothing can be added, and the list says it is not managed.
	if v, err := s.Authorities(ctx, root); err != nil || v.Managed || len(v.Authorities) != 0 {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := s.Trust(ctx, root, ca1, key); code(err) != "agent_absent" {
		t.Fatalf("without a trust directory: %v", err)
	}
	s.Store, s.Upload = &trust.Store{Dir: trustDir}, upload

	if _, err := s.Authorities(ctx, nobody); code(err) != "forbidden" {
		t.Errorf("read without the security permission: %v", err)
	}
	for _, try := range []func() error{
		func() error { _, err := s.Inspect(nobody, ca1); return err },
		func() error { _, err := s.Trust(ctx, nobody, ca1, key); return err },
		func() error { _, err := s.Distrust(ctx, nobody, strings.Repeat("a", 64), key); return err },
	} {
		if code(try()) != "forbidden" {
			t.Error("changed without the security permission")
		}
	}
	before := len(agent.asked)
	// What is not an authority never reaches the Agent and leaves nothing behind.
	if _, err := s.Inspect(root, leaf); code(err) != "authority_not_authority" {
		t.Errorf("inspect a server certificate: %v", err)
	}
	if _, err := s.Trust(ctx, root, ca1+leaf, key); code(err) != "authority_not_authority" {
		t.Errorf("trust with a server certificate inside: %v", err)
	}
	if _, err := s.Trust(ctx, root, ca1, uuid.Nil); code(err) != "invalid" {
		t.Errorf("without a key: %v", err)
	}
	if len(agent.asked) != before {
		t.Fatalf("asked the Agent: %v", agent.asked[before:])
	}
	if _, err := os.Stat(filepath.Join(upload, "trust")); err == nil {
		if e, _ := os.ReadDir(filepath.Join(upload, "trust")); len(e) != 0 {
			t.Fatal("a refused certificate was left for the Agent")
		}
	}

	got, err := s.Inspect(root, ca1+ca2)
	if err != nil || len(got) != 2 || !strings.Contains(got[0].Subject, "Wahat Root CA") {
		t.Fatalf("inspect: %+v %v", got, err)
	}
	// One is trusted already (as the Agent would have written it); the other is left for the Agent.
	os.MkdirAll(trustDir, 0o755)
	os.WriteFile(filepath.Join(trustDir, got[0].Fingerprint+".pem"), got[0].PEM, 0o644)
	if _, err := s.Trust(ctx, root, ca1, key); code(err) != "authority_known" {
		t.Errorf("trust again: %v", err)
	}
	op, err := s.Trust(ctx, root, ca1+ca2, key)
	if err != nil || op.ID == "" {
		t.Fatalf("trust: %v", err)
	}
	sent := agent.asked[len(agent.asked)-1]
	if !strings.Contains(sent, `"kind":"trust.update"`) || !strings.Contains(sent, `"set":"`+got[0].Fingerprint+","+got[1].Fingerprint+`"`) {
		t.Errorf("sent: %s", sent)
	}
	if staged, err := os.ReadFile(filepath.Join(upload, "trust", got[1].Fingerprint+".pem")); err != nil || string(staged) != string(got[1].PEM) {
		t.Errorf("staged: %v", err)
	}
	if _, err := os.Stat(filepath.Join(upload, "trust", got[0].Fingerprint+".pem")); err == nil {
		t.Error("an authority already trusted was staged again")
	}

	// Removing names only a trusted one, and sends the rest.
	if _, err := s.Distrust(ctx, root, got[1].Fingerprint, key); code(err) != "not_found" {
		t.Errorf("distrust what is not trusted: %v", err)
	}
	if _, err := s.Distrust(ctx, root, "../x", key); code(err) != "not_found" {
		t.Errorf("distrust a path: %v", err)
	}
	if _, err := s.Distrust(ctx, root, got[0].Fingerprint, key); err != nil {
		t.Fatal(err)
	}
	if sent := agent.asked[len(agent.asked)-1]; !strings.Contains(sent, `"set":""`) {
		t.Errorf("sent: %s", sent)
	}
	v, err := s.Authorities(ctx, root)
	if err != nil || !v.Managed || len(v.Authorities) != 1 || v.Agent.State != "connected" {
		t.Errorf("list: %+v %v", v, err)
	}
	var n int
	pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action IN ('authority.add', 'authority.remove') AND resource_type = 'authority'`).Scan(&n)
	if n != 2 {
		t.Errorf("audited %d", n)
	}
}
