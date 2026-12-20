package federation

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net"
	"testing"
	"time"
)

// A directory whose certificate comes from the organization's own authority: the probe names why it is refused,
// over LDAPS and over STARTTLS, and accepts it once the authority is trusted.
func TestTLSReason(t *testing.T) {
	now := time.Now()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Wahat CA"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, _ := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	ca, _ := x509.ParseCertificate(caDER)
	leaf := func(name string, until time.Time) tls.Certificate {
		key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
			NotBefore: now.Add(-2 * time.Hour), NotAfter: until, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		der, _ := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
		return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	}
	serve := func(cert tls.Certificate, upgrade bool) int {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				go func() {
					defer c.Close()
					if upgrade {
						req := make([]byte, len(startTLS))
						if _, err := io.ReadFull(c, req); err != nil || !bytes.Equal(req, startTLS) {
							return
						}
						c.Write([]byte{0x30, 0x0c, 0x02, 0x01, 0x01, 0x78, 0x07, 0x0a, 0x01, 0x00, 0x04, 0x00, 0x04, 0x00})
					}
					s := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}})
					_ = s.Handshake()
					s.Close()
				}()
			}
		}()
		return l.Addr().(*net.TCPAddr).Port
	}
	trusted := x509.NewCertPool()
	trusted.AddCert(ca)
	ctx := context.Background()
	for _, upgrade := range []bool{false, true} {
		good := serve(leaf("localhost", now.Add(time.Hour)), upgrade)
		old := serve(leaf("localhost", now.Add(-time.Hour)), upgrade)
		for name, c := range map[string]struct {
			port  int
			host  string
			roots *x509.CertPool
			want  string
		}{
			"authority not trusted": {good, "localhost", nil, "unknown_authority"},
			"trusted":               {good, "localhost", trusted, ""},
			"another name":          {good, "127.0.0.1", trusted, "wrong_name"},
			"expired":               {old, "localhost", trusted, "expired"},
			"nothing listens":       {1, "localhost", trusted, ""},
		} {
			if got := tlsReason(ctx, c.host, c.port, upgrade, c.roots); got != c.want {
				t.Errorf("starttls=%v %s: got %q, want %q", upgrade, name, got, c.want)
			}
		}
	}
	// A server that refuses STARTTLS is not a certificate problem.
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err == nil {
			io.ReadFull(c, make([]byte, len(startTLS)))
			c.Write([]byte{0x30, 0x0c, 0x02, 0x01, 0x01, 0x78, 0x07, 0x0a, 0x01, 0x02, 0x04, 0x00, 0x04, 0x00})
			c.Close()
		}
	}()
	if got := tlsReason(ctx, "localhost", l.Addr().(*net.TCPAddr).Port, true, trusted); got != "" {
		t.Errorf("refused STARTTLS: %q", got)
	}
}
