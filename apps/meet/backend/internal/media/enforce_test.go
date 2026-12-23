package media

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path"
	"slices"
	"sync"
	"testing"
	"time"
)

// calls is a media server's API that writes down what it is asked, and fails the first request for a change.
type calls struct {
	mu     sync.Mutex
	failed bool
	seen   []string
}

func (c *calls) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Identity   string `json:"identity"`
		Permission struct {
			Sources []string `json:"can_publish_sources"`
		} `json:"permission"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	m := path.Base(r.URL.Path)
	c.mu.Lock()
	defer c.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if m == "UpdateParticipant" && !c.failed {
		c.failed = true
		http.Error(w, `{"code":"unavailable","msg":"later"}`, http.StatusServiceUnavailable)
		return
	}
	switch m {
	case "UpdateParticipant":
		c.seen = append(c.seen, "permit "+in.Identity+" "+in.Permission.Sources[len(in.Permission.Sources)-1])
	case "RemoveParticipant":
		c.seen = append(c.seen, "remove "+in.Identity)
	}
	_, _ = w.Write([]byte(`{"rooms":[]}`))
}

func (c *calls) list() []string { c.mu.Lock(); defer c.mu.Unlock(); return slices.Clone(c.seen) }

// Rights are applied even when the server fails at first; someone taken out is taken out again while an old token
// could still let them back in, and not after the meeting has ended.
func TestRightsReachTheServer(t *testing.T) {
	c := &calls{}
	srv := httptest.NewServer(c)
	defer srv.Close()
	p := NewPlacement()
	p.evictEvery, p.evictFor = 20*time.Millisecond, 3*time.Second
	p.Set([]NodeConfig{{Server: Server{ID: "a", URL: "wss://a", API: srv.URL, Key: key, Secret: secret}, Name: "A", MaxPeople: 50, State: Active}})
	p.check(t.Context())
	if _, ok := p.Assign("m"); !ok {
		t.Fatal("no server")
	}
	wait := func(what string, ok func([]string) bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			if ok(c.list()) {
				return
			}
		}
		t.Fatalf("%s: %v", what, c.list())
	}
	p.Permit("m", "ali", []string{"camera"})
	wait("the change after a failure", func(s []string) bool { return slices.Equal(s, []string{"permit ali CAMERA"}) })
	p.Evict("m", "ali")
	wait("removed more than once", func(s []string) bool { return len(s) > 3 && s[len(s)-1] == "remove ali" })
	p.Release("m")
	time.Sleep(100 * time.Millisecond)
	n := len(c.list())
	time.Sleep(100 * time.Millisecond)
	if len(c.list()) != n {
		t.Fatal("still removing someone from a meeting that has ended")
	}
}
