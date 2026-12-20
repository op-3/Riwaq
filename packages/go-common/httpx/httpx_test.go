package httpx

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSameOrigin(t *testing.T) {
	h := SameOrigin("https://work.example/admin")(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	for _, c := range []struct {
		method, origin, header string
		want                   int
	}{
		{"GET", "", "", 204}, {"POST", "https://work.example", "1", 204}, {"POST", "https://evil.example", "1", 403},
		{"POST", "", "1", 403}, {"DELETE", "https://work.example", "", 403}, {"POST", "https://work.example.evil.example", "1", 403}, {"POST", "null", "1", 403},
	} {
		r := httptest.NewRequest(c.method, "/", nil)
		r.Header.Set("Origin", c.origin)
		r.Header.Set("X-Riwaq-Request", c.header)
		w := httptest.NewRecorder()
		if h.ServeHTTP(w, r); w.Code != c.want {
			t.Errorf("%+v: got %d", c, w.Code)
		}
	}
}

func TestFailHidesInternalErrorsAndPanics(t *testing.T) {
	for name, h := range map[string]http.Handler{
		"error": Handler(func(http.ResponseWriter, *http.Request) error { return errors.New("pq: password=hunter2") }),
		"panic": http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("hunter2") }),
	} {
		w := httptest.NewRecorder()
		Base(h).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != 500 || strings.Contains(w.Body.String(), "hunter2") || !strings.Contains(w.Body.String(), w.Header().Get("X-Request-Id")) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
}

type sqlState string

func (s sqlState) Error() string    { return "database says " + string(s) }
func (s sqlState) SQLState() string { return string(s) }

func TestADependencyRestartingIsUnavailable(t *testing.T) {
	for err, want := range map[error]int{
		fmt.Errorf("query: %w", sqlState("57P01")): 503, // terminating connection due to administrator command
		sqlState("57P03"):                          503, // the database system is starting up
		sqlState("08006"):                          503,
		&net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}: 503,
		fmt.Errorf("read: %w", io.ErrUnexpectedEOF):                                 503,
		sqlState("42P01"): 500, // a missing table is a fault, not a restart
		sqlState("23505"): 500,
		errors.New("x"):   500,
	} {
		w := httptest.NewRecorder()
		Base(Handler(func(http.ResponseWriter, *http.Request) error { return err })).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != want || strings.Contains(w.Body.String(), "database says") {
			t.Errorf("%v: %d %s", err, w.Code, w.Body)
		}
		if want == 503 && (w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), `"unavailable"`)) {
			t.Errorf("%v: %v %s", err, w.Header(), w.Body)
		}
	}
}

func TestDecode(t *testing.T) {
	for body, ok := range map[string]bool{`{"a":1}`: true, `{"a":1,"b":2}`: false, `{"a":1}{"a":2}`: false, `{`: false, `{"a":"` + strings.Repeat("x", 2<<20) + `"}`: false} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		var v struct{ A any }
		if err := Decode(httptest.NewRecorder(), r, &v); (err == nil) != ok {
			t.Errorf("%.20s: %v", body, err)
		}
	}
}
