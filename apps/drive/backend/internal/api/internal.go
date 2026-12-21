package api

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"riwaq/common/httpx"
	"riwaq/drive/internal/files"
)

// Internal serves Admin, and Meet when it is installed, on the private listener, which the public proxy never
// reaches. Admin proves itself with the secret Drive reads the directory with, and sees names, sizes and counts. Meet
// proves itself with its own secret (meetSecret; none: refused) and keeps recordings in people's spaces (products.go).
// Nothing here opens a file.
func Internal(svc *files.Service, secret, meetSecret string, ready func() bool) http.Handler {
	r := chi.NewRouter()
	r.Use(httpx.Base)
	r.NotFound(httpx.Handler(func(http.ResponseWriter, *http.Request) error { return httpx.ErrNotFound }))
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Get("/internal/v1/report", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		given, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !found || secret == "" || subtle.ConstantTimeCompare([]byte(given), []byte(secret)) != 1 {
			return httpx.E(http.StatusUnauthorized, "unauthorized", "Not allowed.")
		}
		report, err := svc.AdminReport(r.Context())
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "no-store")
		httpx.JSON(w, http.StatusOK, report)
		return nil
	}))
	meetRoutes(r, svc, meetSecret, ready)
	return r
}
