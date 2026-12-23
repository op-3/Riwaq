package meetings

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// What the service recognizes is asked again and again, and a change is reported once.
func TestCaptionLanguagesChange(t *testing.T) {
	var body atomic.Value
	body.Store(`{"languages":[]}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body.Load().(string))) }))
	defer srv.Close()
	changed := make(chan bool, 8)
	c := &Captions{URL: srv.URL, every: 5 * time.Millisecond}
	c.Changed = func() { changed <- c.Ready("en") }
	go c.Run(t.Context())
	time.Sleep(50 * time.Millisecond)
	body.Store(`{"languages":["en"]}`)
	if !<-changed {
		t.Fatal("English is recognized, and is not ready")
	}
	time.Sleep(50 * time.Millisecond)
	srv.Close()
	if <-changed {
		t.Fatal("the service is gone, and English is still ready")
	}
	if len(changed) != 0 {
		t.Fatal("a change was reported twice")
	}
}
