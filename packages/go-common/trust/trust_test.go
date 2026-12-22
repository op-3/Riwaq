package trust

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type kp struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

func issue(t *testing.T, tmpl *x509.Certificate, parent *kp) kp {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl.SerialNumber = big.NewInt(time.Now().UnixNano())
	pc, pk := tmpl, key
	if parent != nil {
		pc, pk = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, pc, &key.PublicKey, pk)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	return kp{c, key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

func ca(t *testing.T, name string, from, until time.Time) kp {
	return issue(t, &x509.Certificate{Subject: pkix.Name{CommonName: name, Organization: []string{"Wahat"}}, NotBefore: from, NotAfter: until,
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}, nil)
}

func TestParse(t *testing.T) {
	now := time.Now()
	root := ca(t, "Wahat Root", now.Add(-time.Hour), now.Add(time.Hour*24*400))
	other := ca(t, "Wahat Mail CA", now.Add(-time.Hour), now.Add(time.Hour*24*40))
	leaf := issue(t, &x509.Certificate{Subject: pkix.Name{CommonName: "ldap.wahat.example"}, DNSNames: []string{"ldap.wahat.example"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}, &root)

	got, err := Parse(append(append(root.pem, other.pem...), root.pem...), now)
	if err != nil || len(got) != 2 || !got[0].SelfSigned || !strings.Contains(got[0].Subject, "Wahat Root") || !Fingerprint.MatchString(got[1].Fingerprint) {
		t.Fatalf("two authorities, the repeated one once: %+v %v", got, err)
	}
	key := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte{1}})
	for name, c := range map[string]struct {
		text []byte
		code string
	}{
		"server certificate": {leaf.pem, "not_authority"},
		"key next to it":     {append(root.pem, key...), "not_certificate"},
		"not pem":            {[]byte("hello"), "not_pem"},
		"empty":              {nil, "not_pem"},
		"expired":            {ca(t, "Old", now.Add(-48*time.Hour), now.Add(-time.Hour)).pem, "expired"},
		"not yet":            {ca(t, "Soon", now.Add(time.Hour), now.Add(48*time.Hour)).pem, "not_yet_valid"},
		"too large":          {make([]byte, MaxPEM+1), "too_large"},
		"cannot sign":        {issue(t, &x509.Certificate{Subject: pkix.Name{CommonName: "X"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}, nil).pem, "not_authority"},
	} {
		_, err := Parse(c.text, now)
		p, ok := err.(*Problem)
		if !ok || p.Code != c.code {
			t.Errorf("%s: want %s, got %v", name, c.code, err)
		}
	}
}

// A server signed by the organization's authority is refused until the authority's file is in the directory, and
// a public site is still trusted afterwards (the system's roots stay).
func TestStore(t *testing.T) {
	now := time.Now()
	root := ca(t, "Wahat Root", now.Add(-time.Hour), now.Add(24*time.Hour))
	leaf := issue(t, &x509.Certificate{Subject: pkix.Name{CommonName: "hooks.wahat.example"}, DNSNames: []string{"hooks.wahat.example"},
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}, &root)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{leaf.cert.Raw}, PrivateKey: leaf.key}}}
	srv.StartTLS()
	defer srv.Close()

	dir := t.TempDir()
	s := &Store{Dir: dir}
	get := func(name string) error {
		c := &http.Client{Transport: &http.Transport{TLSClientConfig: s.TLS(name)}}
		res, err := c.Get(srv.URL)
		if err == nil {
			res.Body.Close()
		}
		return err
	}
	if err := get("hooks.wahat.example"); Reason(err) != "unknown_authority" {
		t.Fatalf("before the authority is trusted: %v (%s)", err, Reason(err))
	}
	// One client for a program's whole life: an authority added later counts for it too.
	kept := &http.Client{Transport: &http.Transport{DialTLSContext: s.DialTLS}}
	if _, err := kept.Get(srv.URL); Reason(err) != "unknown_authority" {
		t.Fatalf("DialTLS before: %v", err)
	}
	if l, _ := s.List(); len(l) != 0 {
		t.Fatal(l)
	}
	a, _ := Parse(root.pem, now)
	// Files that the Agent would never write are not read: a name that is not the fingerprint, a link.
	_ = os.WriteFile(filepath.Join(dir, strings.Repeat("0", 64)+".pem"), root.pem, 0o644)
	_ = os.WriteFile(filepath.Join(dir, "extra.pem"), root.pem, 0o644)
	s.checked = time.Time{}
	if err := get("hooks.wahat.example"); Reason(err) != "unknown_authority" {
		t.Fatalf("a misnamed file is not trusted: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, a[0].Fingerprint+".pem"), root.pem, 0o644); err != nil {
		t.Fatal(err)
	}
	s.checked = time.Time{}
	if err := get("hooks.wahat.example"); err != nil {
		t.Fatalf("after: %v", err)
	}
	if res, err := kept.Get(srv.URL); err != nil {
		t.Fatalf("DialTLS after: %v", err)
	} else {
		res.Body.Close()
	}
	if err := get("other.wahat.example"); Reason(err) != "wrong_name" {
		t.Fatalf("a name the certificate does not carry: %v (%s)", err, Reason(err))
	}
	if l, _ := s.List(); len(l) != 1 || l[0].Fingerprint != a[0].Fingerprint {
		t.Fatal(l)
	}
	//lint:ignore SA1019 counting only: the pool is built from SystemCertPool plus ours, so both counts leave the same system roots out.
	if sys, _ := x509.SystemCertPool(); sys != nil && len(sys.Subjects()) > 0 && len(s.Pool().Subjects()) != len(sys.Subjects())+1 {
		t.Fatal("the public authorities must stay trusted")
	}
	var nilStore *Store
	if nilStore.Pool() != nil {
		t.Fatal("no store means the system's roots")
	}
}

func TestReasonExpired(t *testing.T) {
	now := time.Now()
	root := ca(t, "R", now.Add(-48*time.Hour), now.Add(48*time.Hour))
	old := issue(t, &x509.Certificate{Subject: pkix.Name{CommonName: "x"}, DNSNames: []string{"x"}, NotBefore: now.Add(-48 * time.Hour), NotAfter: now.Add(-time.Hour)}, &root)
	pool := x509.NewCertPool()
	pool.AddCert(root.cert)
	_, err := old.cert.Verify(x509.VerifyOptions{Roots: pool, DNSName: "x"})
	if Reason(err) != "expired" {
		t.Fatalf("%v → %s", err, Reason(err))
	}
	if Reason(nil) != "" {
		t.Fatal("nil")
	}
}
