package testkit

import (
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
)

// HostAddr is where a test listens for containers that call it back at host.docker.internal. Docker Desktop forwards
// that name to the loopback. On Linux it is the bridge's gateway, so the test listens on every address there.
func HostAddr() string {
	if runtime.GOOS == "linux" {
		return ":0"
	}
	return "127.0.0.1:0"
}

// HostServer is httptest.NewServer listening at HostAddr. Its URL stays on the loopback for the test itself.
func HostServer(t testing.TB, h http.Handler) *httptest.Server {
	t.Helper()
	l, err := net.Listen("tcp", HostAddr())
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewUnstartedServer(h)
	s.Listener.Close()
	s.Listener = l
	s.Start()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	s.URL = "http://127.0.0.1:" + port
	return s
}
