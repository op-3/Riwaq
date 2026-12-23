package httpx

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestStatic(t *testing.T) {
	const inline = `window.started = {"at":"/admin/"};`
	page := `<!DOCTYPE html><html><head><link rel="stylesheet" href="/admin/assets/root-1.css"/></head><body><script>` + inline +
		`</script><script type="module" src="/admin/assets/entry-1.js"></script></body></html>`
	files := fstest.MapFS{
		"index.html":        {Data: []byte(page)},
		"icon.svg":          {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)},
		"assets/entry-1.js": {Data: []byte(`console.log(1)`)},
	}
	static, err := Static(files)
	if err != nil {
		t.Fatal(err)
	}
	h := Base(static)
	get := func(method, path string, header ...string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		for i := 0; i+1 < len(header); i += 2 {
			r.Header.Set(header[i], header[i+1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	sum := sha256.Sum256([]byte(inline))
	want := "default-src 'self'; script-src 'self' 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'; style-src 'self'; img-src 'self' data: blob:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

	// The page answers at the root and at any nested address, so opening one directly or refreshing works.
	var tag string
	for _, path := range []string{"/", "/people", "/settings/email/templates/invitation", "/index.html", "/people/", "/a.b/c"} {
		w := get("GET", path)
		if w.Code != 200 || w.Body.String() != page {
			t.Fatalf("%s: %d %q", path, w.Code, w.Body.String())
		}
		if got := w.Header().Get("Content-Security-Policy"); got != want {
			t.Errorf("%s: policy\n got %s\nwant %s", path, got, want)
		}
		if w.Header().Get("Cache-Control") != "no-cache" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: headers %v", path, w.Header())
		}
		tag = w.Header().Get("ETag")
	}
	// An unchanged page is not sent again.
	if w := get("GET", "/people", "If-None-Match", tag); tag == "" || w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Errorf("unchanged page: %d, tag %q", w.Code, tag)
	}
	// Other addresses the page may connect to are asked for each time, and a page kept with an older policy is sent again.
	to := []string{"wss://media.example"}
	other, err := Static(files, func() []string { return to })
	if err != nil {
		t.Fatal(err)
	}
	ask := func(tag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("If-None-Match", tag)
		w := httptest.NewRecorder()
		other.ServeHTTP(w, r)
		return w
	}
	first := ask("")
	if got := first.Header().Get("Content-Security-Policy"); got != want+"; connect-src 'self' wss://media.example" {
		t.Errorf("policy with another address: %s", got)
	}
	to = nil
	if w := ask(first.Header().Get("ETag")); w.Code != 200 || w.Header().Get("Content-Security-Policy") != want {
		t.Errorf("after the address is gone: %d %s", w.Code, w.Header().Get("Content-Security-Policy"))
	}
	// A script with a src is not hashed: only what is written into the page is.
	if strings.Count(want, "sha256-") != 1 {
		t.Fatal("the test expects one inline script")
	}

	// Fingerprinted files are kept for good, other files are checked each time. Neither is a page of this origin.
	if w := get("GET", "/assets/entry-1.js"); w.Code != 200 || w.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		!strings.Contains(w.Header().Get("Content-Type"), "javascript") || w.Header().Get("Content-Security-Policy") != "default-src 'none'; frame-ancestors 'none'" {
		t.Errorf("script: %d %v", w.Code, w.Header())
	}
	if w := get("GET", "/icon.svg"); w.Code != 200 || w.Header().Get("Cache-Control") != "no-cache" || w.Header().Get("Content-Security-Policy") != "default-src 'none'; frame-ancestors 'none'" {
		t.Errorf("icon: %d %v", w.Code, w.Header())
	}
	if w := get("HEAD", "/assets/entry-1.js"); w.Code != 200 || w.Body.Len() != 0 {
		t.Errorf("HEAD: %d, %d bytes", w.Code, w.Body.Len())
	}

	// A missing file under assets/ is missing. Sending the page instead would hand a script tag some HTML.
	for _, path := range []string{"/assets/gone-2.js", "/assets/", "/assets"} {
		w := get("GET", path)
		if path == "/assets" { // a route of the app could be called that; only what is under assets/ is a file
			if w.Code != 200 {
				t.Errorf("%s: %d", path, w.Code)
			}
			continue
		}
		if w.Code != 404 || !strings.Contains(w.Header().Get("Content-Type"), "application/problem+json") {
			t.Errorf("%s: %d %s", path, w.Code, w.Header().Get("Content-Type"))
		}
	}
	// Nothing outside the build can be named.
	for _, path := range []string{"/../static.go", "/assets/../../static.go", "/%2e%2e/static.go", "/assets/..%2f..%2fstatic.go"} {
		if w := get("GET", path); strings.Contains(w.Body.String(), "package httpx") {
			t.Errorf("%s left the build", path)
		}
	}
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		if w := get(method, "/people"); w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: %d", method, w.Code)
		}
	}

	if _, err := Static(fstest.MapFS{}); err == nil {
		t.Error("a build without a page was accepted")
	}
}

// Only a build that brings a WebAssembly module may compile one, and text never becomes script.
func TestStaticWithWebAssembly(t *testing.T) {
	static, err := Static(fstest.MapFS{"index.html": {Data: []byte("<!DOCTYPE html>")}, "assets/model-1.wasm": {Data: []byte("\x00asm")}})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	static.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	policy := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(policy, "script-src 'self' 'wasm-unsafe-eval';") || strings.Contains(policy, "'unsafe-") {
		t.Error(policy)
	}
}
