package obs

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMetricsNeedTheToken(t *testing.T) {
	token := strings.Repeat("t", 48)
	h := MetricsHandler(token)
	for name, c := range map[string]struct {
		path, auth string
		want       int
	}{
		"no token":      {"/metrics", "", http.StatusNotFound},
		"wrong token":   {"/metrics", "Bearer " + strings.Repeat("x", 48), http.StatusNotFound},
		"basic":         {"/metrics", "Basic " + token, http.StatusNotFound},
		"another path":  {"/debug/pprof/", "Bearer " + token, http.StatusNotFound},
		"the right one": {"/metrics", "Bearer " + token, http.StatusOK},
	} {
		r := httptest.NewRequest(http.MethodGet, c.path, nil)
		if c.auth != "" {
			r.Header.Set("Authorization", c.auth)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s: %d", name, w.Code)
		}
		if c.want == http.StatusOK && !strings.Contains(w.Body.String(), "go_goroutines") {
			t.Errorf("%s: no metrics", name)
		}
	}
	if w := httptest.NewRecorder(); true {
		r := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		r.Header.Set("Authorization", "Bearer ")
		MetricsHandler("").ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Error("an empty token opened the metrics")
		}
	}
}
