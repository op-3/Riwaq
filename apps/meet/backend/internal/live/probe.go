package live

import (
	"crypto/rand"
	"io"
	"net/http"
	"strconv"
	"time"
)

// ProbeMax is the most a connection check sends or receives in one request.
const ProbeMax = 8 << 20

// Probe measures the network between a page and Meet: a POST is read and discarded and the time it took is
// answered (upload); a GET answers ?bytes=n random bytes (download, timed by the page). The caller limits how often.
func Probe(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		n, _ := strconv.Atoi(r.URL.Query().Get("bytes"))
		n = min(max(n, 0), ProbeMax)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.Itoa(n))
		_, _ = io.CopyN(w, rand.Reader, int64(n))
		return
	}
	start := time.Now()
	n, err := io.Copy(io.Discard, http.MaxBytesReader(w, r.Body, ProbeMax))
	if err != nil {
		http.Error(w, `{"code":"too_large"}`, http.StatusRequestEntityTooLarge)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"bytes":` + strconv.FormatInt(n, 10) + `,"ms":` + strconv.FormatInt(time.Since(start).Milliseconds(), 10) + `}`))
}
