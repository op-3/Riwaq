package httpx

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
)

var inlineScript = regexp.MustCompile(`(?s)<script([^>]*)>(.*?)</script>`)

// Static serves a single-page build. Fingerprinted files under assets/ may be kept by the browser for good,
// everything else is checked each time, and any other address gets the page itself, so that a nested address
// opens directly and survives a refresh.
//
// The page is sent with a content security policy that allows scripts, styles, fonts and pictures from the
// product's own address only. The few scripts written into the page by the build are allowed by their hash,
// so a script that is injected into the page some other way does not run.
func Static(files fs.FS) (http.Handler, error) {
	page, err := fs.ReadFile(files, "index.html")
	if err != nil {
		return nil, fmt.Errorf("static: %w", err)
	}
	scripts := "script-src 'self'"
	for _, m := range inlineScript.FindAllSubmatch(page, -1) {
		if !bytes.Contains(m[1], []byte("src=")) {
			h := sha256.Sum256(m[2])
			scripts += " 'sha256-" + base64.StdEncoding.EncodeToString(h[:]) + "'"
		}
	}
	policy := "default-src 'self'; " + scripts + "; style-src 'self'; img-src 'self' data: blob:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
	sum := sha256.Sum256(page)
	tag := `"` + hex.EncodeToString(sum[:8]) + `"`
	server := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			Fail(w, r, E(http.StatusMethodNotAllowed, "method_not_allowed", "This method is not supported here."))
			return
		}
		name, h := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/"), w.Header()
		asset := strings.HasPrefix(name, "assets/") || name == "assets" && strings.HasSuffix(r.URL.Path, "/")
		if name != "" && name != "index.html" {
			if info, err := fs.Stat(files, name); err == nil && !info.IsDir() {
				h.Set("Cache-Control", "no-cache")
				if asset {
					h.Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				server.ServeHTTP(w, r)
				return
			}
			if asset {
				Fail(w, r, ErrNotFound)
				return
			}
		}
		h.Set("Cache-Control", "no-cache")
		h.Set("Content-Security-Policy", policy)
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("ETag", tag)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(page))
	}), nil
}
