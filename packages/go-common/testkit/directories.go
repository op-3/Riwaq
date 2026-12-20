package testkit

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
)

// SambaImage is a Samba Active Directory domain controller (Samba 4.23). Tests only.
const SambaImage = "instantlinux/samba-dc@sha256:178eb4add5e79bfb1bf8c509406dc5c1576209f6bfa821d0fd1d2d1017819bc6"

// SambaPassword belongs to CN=Administrator,CN=Users,DC=ad,DC=wahat,DC=example of the test domain.
const SambaPassword = "Passw0rd-for-AD-tests"

// Network returns the name of a private network, on which containers reach each other by alias. Certificates are issued
// for names, so encrypted connections can only be tested this way.
func Network(t testing.TB) string {
	t.Helper()
	n, err := network.New(context.Background(), network.WithLabels(map[string]string{"riwaq.env": "test"}))
	if err != nil {
		t.Fatal(err)
	}
	testcontainers.CleanupNetwork(t, n)
	return n.Name
}

// Authority is a private certificate authority that exists for one test.
type Authority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	PEM  []byte
}

func newKey(t testing.TB) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func serial(t testing.TB) *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func NewAuthority(t testing.TB, name string) *Authority {
	t.Helper()
	key := newKey(t)
	tpl := &x509.Certificate{SerialNumber: serial(t), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	return &Authority{cert, key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

// Issue returns a server certificate for the names, and its key.
func (a *Authority) Issue(t testing.TB, names ...string) (cert, key []byte) {
	t.Helper()
	k := newKey(t)
	tpl := &x509.Certificate{SerialNumber: serial(t), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, a.cert, &k.PublicKey, a.key)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})
}

func file(path string, content []byte, mode int64) testcontainers.ContainerFile {
	return testcontainers.ContainerFile{Reader: bytes.NewReader(content), ContainerFilePath: path, FileMode: mode}
}

func run(t testing.TB, req testcontainers.ContainerRequest, net string, names []string) testcontainers.Container {
	t.Helper()
	req.Labels = map[string]string{"riwaq.env": "test"}
	req.Networks, req.NetworkAliases = []string{net}, map[string][]string{net: names}
	c, err := testcontainers.GenericContainer(context.Background(), testcontainers.GenericContainerRequest{ContainerRequest: req, Started: true})
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatalf("start %s: %v", req.Image, err)
	}
	return c
}

// retry runs a command in the container until it succeeds. Directory servers answer a little after their port opens.
func retry(t testing.TB, c testcontainers.Container, cmd []string, seconds int) string {
	t.Helper()
	var out []byte
	var code int
	var err error
	for range seconds {
		var r io.Reader
		if code, r, err = c.Exec(context.Background(), cmd); err == nil {
			if out, _ = io.ReadAll(r); code == 0 {
				return string(out)
			}
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("%s: %d %s %v", cmd[0], code, out, err)
	return ""
}

// LDAPIn is LDAP on a private network, where it is reached by its names on port 389 (also with STARTTLS) and 636 (LDAPS).
// It presents the given certificate.
func LDAPIn(t testing.TB, net string, names []string, ca, cert, key []byte, ldif string) (change func(tool, ldif string)) {
	t.Helper()
	const dir = "/container/service/slapd/assets/certs/"
	c := run(t, testcontainers.ContainerRequest{Image: "osixia/openldap:1.5.0", Hostname: names[0],
		Env: map[string]string{"LDAP_ORGANISATION": "Wahat", "LDAP_DOMAIN": "wahat.example", "LDAP_ADMIN_PASSWORD": "dir-test", "LDAP_TLS": "true",
			"LDAP_TLS_CRT_FILENAME": "riwaq.crt", "LDAP_TLS_KEY_FILENAME": "riwaq.key", "LDAP_TLS_CA_CRT_FILENAME": "riwaq-ca.crt", "LDAP_TLS_VERIFY_CLIENT": "never"},
		Files:      []testcontainers.ContainerFile{file(dir+"riwaq.crt", cert, 0o644), file(dir+"riwaq.key", key, 0o644), file(dir+"riwaq-ca.crt", ca, 0o644)},
		WaitingFor: wait.ForLog("slapd starting").WithOccurrence(1).WithStartupTimeout(2 * time.Minute)}, net, names)
	change = func(tool, ldif string) {
		t.Helper()
		if err := c.CopyToContainer(context.Background(), []byte(ldif), "/tmp/change.ldif", 0o644); err != nil {
			t.Fatal(err)
		}
		retry(t, c, []string{tool, "-x", "-H", "ldap://localhost", "-D", "cn=admin,dc=wahat,dc=example", "-w", "dir-test", "-f", "/tmp/change.ldif"}, 40)
	}
	change("ldapadd", ldif)
	return change
}

// SambaAD is an Active Directory domain controller for the domain ad.wahat.example on a private network, reached by
// name on port 636 (LDAPS) and 389. tool runs samba-tool in it, for example tool("user", "create", ...).
// The container gets the capability SYS_ADMIN, which Samba needs to store Windows permissions on its own files.
func SambaAD(t testing.TB, net, name string, ca, cert, key []byte) (tool func(args ...string) string) {
	t.Helper()
	conf := "[global]\n\ttls enabled = yes\n\ttls keyfile = /etc/samba/tls/dc.key\n\ttls certfile = /etc/samba/tls/dc.crt\n\ttls cafile = /etc/samba/tls/ca.crt\n" +
		// A domain accepts the previous password for an hour after a change. Switched off, so that a test can tell
		// that rule from a password that Keycloak or Riwaq kept.
		"\told password allowed period = 0\n"
	host, _, _ := strings.Cut(name, ".")
	// The image keeps /etc/samba in a volume, and Docker Desktop hangs when a file is copied into the volume of a
	// container that has not started. So the container starts, waits for its files in /tmp, and puts them in place itself.
	const wait = "until [ -f /tmp/riwaq-ready ]; do sleep 0.2; done; mkdir -p /run/secrets /etc/samba/tls /etc/samba/conf.d && " +
		"cp /tmp/riwaq-pw /run/secrets/pw && cp /tmp/riwaq-dc.key /etc/samba/tls/dc.key && cp /tmp/riwaq-dc.crt /etc/samba/tls/dc.crt && cp /tmp/riwaq-ca.crt /etc/samba/tls/ca.crt && " +
		"cp /tmp/riwaq-tls.conf /etc/samba/conf.d/tls.conf && chmod 600 /run/secrets/pw /etc/samba/tls/dc.key && exec /usr/local/bin/entrypoint.sh"
	// The ports must be named. The image declares more than 16000 of them, the library publishes every declared port when
	// none is named, and Docker Desktop stops answering under that load.
	c := run(t, testcontainers.ContainerRequest{Image: SambaImage, Hostname: host, Entrypoint: []string{"sh", "-c", wait}, ExposedPorts: []string{"636/tcp", "389/tcp"},
		Env:                map[string]string{"REALM": "ad.wahat.example", "WORKGROUP": "WAHAT", "DOMAIN_ACTION": "provision", "ADMIN_PASSWORD_SECRET": "pw"},
		HostConfigModifier: func(h *container.HostConfig) { h.CapAdd = append(h.CapAdd, "SYS_ADMIN") }}, net, []string{name})
	for _, f := range []struct {
		name    string
		content []byte
	}{{"pw", []byte(SambaPassword + "\n")}, {"tls.conf", []byte(conf)}, {"dc.key", key}, {"dc.crt", cert}, {"ca.crt", ca}, {"ready", []byte("go\n")}} {
		if err := c.CopyToContainer(context.Background(), f.content, "/tmp/riwaq-"+f.name, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	retry(t, c, []string{"samba-tool", "user", "list"}, 240) // Setting up a new domain takes about half a minute.
	return func(args ...string) string {
		t.Helper()
		return retry(t, c, append([]string{"samba-tool"}, args...), 20)
	}
}
