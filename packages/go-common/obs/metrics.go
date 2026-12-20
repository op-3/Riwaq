package obs

import (
	"context"
	"crypto/subtle"
	"log/slog"
	"net/http"
	"strings"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"riwaq/common/httpx"
)

// MetricsHandler serves the process's metrics to whoever sends the installation's metrics token: Prometheus, on
// the private metrics network. Anything else is refused without a hint of what is there.
func MetricsHandler(token string) http.Handler {
	metrics := promhttp.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if r.URL.Path != "/metrics" || token == "" || !ok || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			http.NotFound(w, r)
			return
		}
		metrics.ServeHTTP(w, r)
	})
}

// ServeMetrics serves MetricsHandler at addr until ctx ends. Without an address or a token there are no metrics
// to serve, and it says so once.
func ServeMetrics(ctx context.Context, addr, token string) error {
	if addr == "" || len(token) < 32 {
		slog.InfoContext(ctx, "metrics are not served: METRICS_LISTEN or a METRICS_TOKEN of at least 32 characters is missing")
		<-ctx.Done()
		return nil
	}
	return httpx.Serve(ctx, addr, MetricsHandler(token))
}
