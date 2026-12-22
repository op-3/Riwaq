// Package trust holds the certificate authorities an organization adds for its own servers (directory, mail,
// identity providers, webhook receivers). They are trusted next to the public authorities, never instead of them,
// and nothing here can switch certificate validation off.
//
// The Riwaq Agent alone writes the files, one PEM file per authority named by its SHA-256 fingerprint, into the
// installation's trust directory; Keycloak and the Riwaq services read the same directory.
package trust

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	MaxAuthorities = 50
	MaxPEM         = 64 * 1024 // one upload, possibly several certificates
)

// Fingerprint is the lower-case hex SHA-256 of the certificate's DER encoding, which also names its file.
var Fingerprint = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Authority is one trusted certificate authority as an administrator sees it before and after trusting it.
type Authority struct {
	Fingerprint string    `json:"fingerprint"`
	Subject     string    `json:"subject"`
	Issuer      string    `json:"issuer"`
	NotBefore   time.Time `json:"notBefore"`
	NotAfter    time.Time `json:"notAfter"`
	SelfSigned  bool      `json:"selfSigned"`
	PEM         []byte    `json:"-"`
	cert        *x509.Certificate
}

// Problem is a refusal an administrator can act on. Code is stable; Detail is English for logs and tests.
type Problem struct{ Code, Detail string }

func (p *Problem) Error() string { return p.Code + ": " + p.Detail }

// Parse reads one or more PEM certificates and accepts them only if every one is a certificate authority that is
// valid at now. A private key or anything else in the text is refused rather than skipped: it was pasted by mistake
// and must not be stored.
func Parse(text []byte, now time.Time) ([]Authority, error) {
	if len(text) > MaxPEM {
		return nil, &Problem{"too_large", "The text is larger than 64 KB."}
	}
	var out []Authority
	rest := bytes.TrimSpace(text)
	for len(rest) > 0 {
		block, after := pem.Decode(rest)
		if block == nil {
			return nil, &Problem{"not_pem", "The text is not a PEM certificate (-----BEGIN CERTIFICATE-----)."}
		}
		if block.Type != "CERTIFICATE" {
			return nil, &Problem{"not_certificate", "The text holds a " + strings.ToLower(block.Type) + ", not only certificates. Paste the authority's certificate alone."}
		}
		a, err := authority(block.Bytes)
		if err == nil {
			err = valid(a.cert, now)
		}
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(out, func(b Authority) bool { return b.Fingerprint == a.Fingerprint }) {
			out = append(out, a)
		}
		rest = bytes.TrimSpace(after)
	}
	if len(out) == 0 {
		return nil, &Problem{"not_pem", "No certificate was found."}
	}
	if len(out) > MaxAuthorities {
		return nil, &Problem{"too_many", "At most 50 authorities can be trusted."}
	}
	return out, nil
}

func authority(der []byte) (Authority, error) {
	c, err := x509.ParseCertificate(der)
	if err != nil {
		return Authority{}, &Problem{"unreadable", "The certificate can't be read."}
	}
	if !c.BasicConstraintsValid || !c.IsCA {
		return Authority{}, &Problem{"not_authority", "This is not a certificate authority's certificate: " + c.Subject.String() + " is a server or person certificate. Add the authority that signed it."}
	}
	if c.KeyUsage != 0 && c.KeyUsage&x509.KeyUsageCertSign == 0 {
		return Authority{}, &Problem{"not_authority", "This authority's certificate may not sign certificates."}
	}
	sum := sha256.Sum256(der)
	return Authority{Fingerprint: hex.EncodeToString(sum[:]), Subject: c.Subject.String(), Issuer: c.Issuer.String(),
		NotBefore: c.NotBefore.UTC(), NotAfter: c.NotAfter.UTC(), SelfSigned: bytes.Equal(c.RawSubject, c.RawIssuer),
		PEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), cert: c}, nil
}

func valid(c *x509.Certificate, now time.Time) error {
	if now.Before(c.NotBefore) {
		return &Problem{"not_yet_valid", "This authority's certificate is valid only from " + c.NotBefore.UTC().Format(time.DateOnly) + "."}
	}
	if now.After(c.NotAfter) {
		return &Problem{"expired", "This authority's certificate expired on " + c.NotAfter.UTC().Format(time.DateOnly) + "."}
	}
	return nil
}

// Store reads the trust directory. A nil or empty Store trusts the public authorities only.
type Store struct {
	Dir string

	mu      sync.Mutex
	checked time.Time
	stamp   string
	list    []Authority
	pool    *x509.CertPool
}

// List returns the trusted authorities, soonest to expire first. Files that are not exactly what the Agent writes
// are ignored, as Keycloak would read them anyway; the Agent never writes any other kind.
func (s *Store) List() ([]Authority, error) {
	if err := s.load(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.list), nil
}

// Pool is the public authorities and the organization's own ones. It is re-read when the directory changes, at
// most every five seconds.
func (s *Store) Pool() *x509.CertPool {
	if s == nil || s.Dir == "" {
		return nil // the system's
	}
	_ = s.load() // on error the last pool stays; an unreadable directory never widens trust
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pool
}

// TLS is a client configuration that verifies against Pool.
func (s *Store) TLS(serverName string) *tls.Config {
	return &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12, RootCAs: s.Pool()}
}

// DialTLS connects as an http.Transport's DialTLSContext does, verifying against the authorities trusted at that
// moment: one added in Admin counts without a restart.
func (s *Store) DialTLS(ctx context.Context, network, addr string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	return (&tls.Dialer{NetDialer: &net.Dialer{Timeout: 10 * time.Second}, Config: s.TLS(host)}).DialContext(ctx, network, addr)
}

func (s *Store) load() error {
	if s == nil || s.Dir == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pool != nil && time.Since(s.checked) < 5*time.Second {
		return nil
	}
	s.checked = time.Now()
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		entries, err = nil, nil
	}
	if err != nil {
		return err
	}
	var stamp strings.Builder
	for _, e := range entries {
		if info, err := e.Info(); err == nil {
			stamp.WriteString(e.Name() + info.ModTime().String() + ";")
		}
	}
	if s.pool != nil && stamp.String() == s.stamp {
		return nil
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	var list []Authority
	for _, e := range entries {
		fp, ok := strings.CutSuffix(e.Name(), ".pem")
		if !ok || !Fingerprint.MatchString(fp) || !e.Type().IsRegular() {
			continue
		}
		text, err := os.ReadFile(filepath.Join(s.Dir, e.Name()))
		if err != nil {
			continue
		}
		block, _ := pem.Decode(text)
		if block == nil || block.Type != "CERTIFICATE" {
			continue
		}
		// Not checked for dates: an expired authority stays listed so that it can be seen and removed, and
		// verification refuses what it signed anyway.
		a, err := authority(block.Bytes)
		if err != nil || a.Fingerprint != fp {
			continue
		}
		pool.AddCert(a.cert)
		list = append(list, a)
	}
	slices.SortFunc(list, func(a, b Authority) int { return a.NotAfter.Compare(b.NotAfter) })
	s.pool, s.list, s.stamp = pool, list, stamp.String()
	return nil
}

// Reason names why a TLS connection was refused, for an administrator: unknown_authority, wrong_name, expired,
// or "" when the error is not about the certificate.
func Reason(err error) string {
	var unknown x509.UnknownAuthorityError
	var host x509.HostnameError
	var invalid x509.CertificateInvalidError
	switch {
	case errors.As(err, &host):
		return "wrong_name"
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return "expired"
	case errors.As(err, &unknown):
		return "unknown_authority"
	case errors.As(err, &invalid):
		return "invalid_certificate"
	}
	var verify *tls.CertificateVerificationError
	if errors.As(err, &verify) {
		return "invalid_certificate"
	}
	return ""
}
