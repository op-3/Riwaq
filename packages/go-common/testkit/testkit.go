// Package testkit starts disposable dependencies for integration tests. It is never imported by product code.
package testkit

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"github.com/valkey-io/valkey-go"
)

// The same versions as production.
const (
	ValkeyImage   = "valkey/valkey:9.2.2-alpine"
	PostgresImage = "postgres:18.7-alpine"
	RustFSImage   = "rustfs/rustfs:1.0.7"
	LiveKitImage  = "livekit/livekit-server:v1.14.1@sha256:d5156d09b1053fd51a11d4cb568031185813044ea6a93a19363705fa270b1b3c"
)

// LiveKit starts a media server that accepts the given key and secret, and returns its API address (http://…).
// Only its API is reachable: media ports are not published, which the API tests do not need.
func LiveKit(t testing.TB, key, secret string) string {
	t.Helper()
	conf := "port: 7880\nlog_level: warn\nrtc:\n  tcp_port: 7881\n  udp_port: 7882\n  use_external_ip: false\nkeys:\n  " + key + ": " + secret + "\n"
	return "http://" + start(t, testcontainers.ContainerRequest{Image: LiveKitImage, ExposedPorts: []string{"7880/tcp"},
		Env: map[string]string{"LIVEKIT_CONFIG": conf}, WaitingFor: wait.ForHTTP("/").WithPort("7880/tcp")}, "7880/tcp")
}

func start(t testing.TB, req testcontainers.ContainerRequest, port string) string {
	t.Helper()
	ctx := context.Background()
	req.Labels = map[string]string{"riwaq.env": "test"}
	c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{ContainerRequest: req, Started: true})
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatalf("start %s: %v", req.Image, err)
	}
	endpoint, err := c.PortEndpoint(ctx, port, "")
	if err != nil {
		t.Fatal(err)
	}
	return endpoint
}

func Valkey(t testing.TB) valkey.Client {
	t.Helper()
	addr := start(t, testcontainers.ContainerRequest{Image: ValkeyImage, ExposedPorts: []string{"6379/tcp"}, WaitingFor: wait.ForListeningPort("6379/tcp")}, "6379/tcp")
	kv, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{addr}, DisableCache: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(kv.Close)
	return kv
}

// Postgres returns the superuser URL of an empty server.
func Postgres(t testing.TB) string {
	t.Helper()
	addr := start(t, testcontainers.ContainerRequest{Image: PostgresImage, ExposedPorts: []string{"5432/tcp"},
		Env: map[string]string{"POSTGRES_PASSWORD": "test"}, Cmd: []string{"-c", "fsync=off"},
		WaitingFor: wait.ForLog("database system is ready to accept connections").WithOccurrence(2)}, "5432/tcp")
	return fmt.Sprintf("postgres://postgres:test@%s/postgres?sslmode=disable", addr)
}

// RustFS returns the address of an empty object store, and its keys. Its console is switched off, as in production.
func RustFS(t testing.TB) (endpoint, accessKey, secretKey string) {
	t.Helper()
	accessKey, secretKey = "riwaq-test", "riwaq-test-secret-key-0123456789"
	addr := start(t, testcontainers.ContainerRequest{Image: RustFSImage, ExposedPorts: []string{"9000/tcp"},
		Env:        map[string]string{"RUSTFS_ACCESS_KEY": accessKey, "RUSTFS_SECRET_KEY": secretKey, "RUSTFS_CONSOLE_ENABLE": "false"},
		WaitingFor: wait.ForHTTP("/health").WithPort("9000/tcp").WithStartupTimeout(2 * time.Minute)}, "9000/tcp")
	return "http://" + addr, accessKey, secretKey
}

// LDAP returns the port of a directory that containers reach as host.docker.internal. It starts with the given LDIF
// below dc=wahat,dc=example. The administrator is cn=admin,dc=wahat,dc=example with the password "dir-test".
func LDAP(t testing.TB, ldif string) (port int, change func(tool, ldif string)) {
	t.Helper()
	ctx := context.Background()
	c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{Started: true, ContainerRequest: testcontainers.ContainerRequest{
		Image: "osixia/openldap:1.5.0", ExposedPorts: []string{"389/tcp"}, Labels: map[string]string{"riwaq.env": "test"},
		Env:        map[string]string{"LDAP_ORGANISATION": "Wahat", "LDAP_DOMAIN": "wahat.example", "LDAP_ADMIN_PASSWORD": "dir-test", "LDAP_TLS": "false"},
		WaitingFor: wait.ForLog("slapd starting").WithOccurrence(1)}})
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatal(err)
	}
	change = func(tool, ldif string) {
		t.Helper()
		if err := c.CopyToContainer(ctx, []byte(ldif), "/tmp/change.ldif", 0o644); err != nil {
			t.Fatal(err)
		}
		var code int
		var out io.Reader
		for range 20 { // The server restarts once while it sets itself up.
			if code, out, err = c.Exec(ctx, []string{tool, "-x", "-H", "ldap://localhost", "-D", "cn=admin,dc=wahat,dc=example", "-w", "dir-test", "-f", "/tmp/change.ldif"}); err == nil && code == 0 {
				return
			}
			time.Sleep(500 * time.Millisecond)
		}
		msg, _ := io.ReadAll(out)
		t.Fatalf("%s: %d %s %v", tool, code, msg, err)
	}
	change("ldapadd", ldif)
	p, err := c.MappedPort(ctx, "389/tcp")
	if err != nil {
		t.Fatal(err)
	}
	return int(p.Num()), change
}

const KeycloakImage = "quay.io/keycloak/keycloak:26.8.4"

// commonPasswords is the list that the product image carries as well.
func commonPasswords() string {
	_, here, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(here), "../../../infrastructure/keycloak/password-blacklists/common.txt")
}

// Keycloak returns the base URL of a server with a bootstrap service account (id "boot", secret "boot-test").
func Keycloak(t testing.TB) string { return KeycloakIn(t, "", nil) }

// KeycloakIn also joins a private network and trusts the given certificate authorities (PEM), as an installation
// does with the authority of its organization.
func KeycloakIn(t testing.TB, net string, trusted []byte) string {
	t.Helper()
	req := testcontainers.ContainerRequest{Image: KeycloakImage, ExposedPorts: []string{"8080/tcp"}, Cmd: []string{"start-dev"},
		Env:                map[string]string{"KC_BOOTSTRAP_ADMIN_CLIENT_ID": "boot", "KC_BOOTSTRAP_ADMIN_CLIENT_SECRET": "boot-test"},
		Files:              []testcontainers.ContainerFile{{HostFilePath: commonPasswords(), ContainerFilePath: "/opt/keycloak/data/password-blacklists/riwaq-common.txt", FileMode: 0o644}},
		HostConfigModifier: func(h *container.HostConfig) { h.ExtraHosts = []string{"host.docker.internal:host-gateway"} },
		WaitingFor:         wait.ForHTTP("/realms/master").WithPort("8080/tcp").WithStartupTimeout(3 * time.Minute)}
	if net != "" {
		req.Networks = []string{net}
	}
	if trusted != nil {
		req.Files = append(req.Files, file("/opt/keycloak/conf/truststores/riwaq-test.pem", trusted, 0o644))
	}
	return "http://" + start(t, req, "8080/tcp")
}
