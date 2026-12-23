//go:build e2e

package api

// The built pages in real browsers, against this server. Captions also need a running caption service with its
// models enabled (see internal/captions/live_test.go). Opt in:
//
//	(in apps/meet/frontend) RIWAQ_BASE=/ npx react-router build
//	go test -tags e2e -run TestJoiningInBrowsers -v ./internal/api
//	LIVEKIT_URL=ws://127.0.0.1:17880 LIVEKIT_KEY=... LIVEKIT_SECRET=... go test -tags e2e -run 'TestEncryptionInBrowsers|TestRoomInBrowsers' -v ./internal/api
//	CAPTIONS_URL=http://127.0.0.1:8095 CAPTIONS_SECRET=... CAPTIONS_WAV=speech.wav \
//	go test -tags e2e -run TestCaptionsInBrowsers -v ./internal/api

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"riwaq/common/httpx"
	"riwaq/meet/internal/media"
	"riwaq/meet/internal/meetings"
)

// builtPages makes the test server serve the pages, and returns the repository's folder.
func builtPages(t *testing.T) string {
	root, _ := filepath.Abs("../../../../..")
	testPages = func(connect func() []string) http.Handler {
		h, err := httpx.Static(os.DirFS(filepath.Join(root, "apps/meet/frontend/build/client")), connect)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	t.Cleanup(func() { testPages = nil })
	return root
}

func TestJoiningInBrowsers(t *testing.T) {
	root := builtPages(t)
	w := start(t)
	a := w.send(noura, "POST", "/api/v1/meetings", map[string]any{"kind": "instant", "title": "Joining", "access": "invited", "waitingRoom": "off",
		"invite": []map[string]any{{"userId": omar}}, "settings": map[string]any{"share": "everyone", "chat": "everyone"}})
	if a.status != 201 {
		t.Fatalf("create: %d %s", a.status, a.body)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", filepath.Join(root, "tests/e2e/meet-join.mjs"), w.url, a.json()["code"].(string), noura, omar).CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
}

func TestCaptionsInBrowsers(t *testing.T) {
	if os.Getenv("CAPTIONS_URL") == "" || os.Getenv("CAPTIONS_WAV") == "" {
		t.Skip("set CAPTIONS_URL, CAPTIONS_SECRET and CAPTIONS_WAV")
	}
	root := builtPages(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	c := &meetings.Captions{URL: os.Getenv("CAPTIONS_URL"), Secret: os.Getenv("CAPTIONS_SECRET")}
	go c.Run(ctx)
	for end := time.Now().Add(time.Minute); !c.Ready("ar"); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the caption service doesn't recognize Arabic")
		}
	}
	w := start(t, func(rooms *meetings.Rooms, _ *media.Placement) { rooms.Captions = c })
	for _, lang := range []string{"en", "ar"} {
		t.Run(lang, func(t *testing.T) { captionsInBrowsers(ctx, t, w, root, lang) })
	}
}

func captionsInBrowsers(ctx context.Context, t *testing.T, w *world, root, lang string) {
	a := w.send(noura, "POST", "/api/v1/meetings", map[string]any{"kind": "instant", "title": "Captions", "access": "invited", "waitingRoom": "off",
		"invite": []map[string]any{{"userId": omar}}, "settings": map[string]any{"share": "everyone", "chat": "everyone", "captions": true}})
	if a.status != 201 {
		t.Fatalf("create: %d %s", a.status, a.body)
	}
	cmd := exec.CommandContext(ctx, "node", filepath.Join(root, "tests/e2e/meet-captions.mjs"), w.url, a.json()["code"].(string), noura, omar, os.Getenv("CAPTIONS_WAV"), lang)
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
}

// Encrypted end to end, against a real media server whose administrator listens in.
func TestEncryptionInBrowsers(t *testing.T) {
	if os.Getenv("LIVEKIT_URL") == "" {
		t.Skip("set LIVEKIT_URL (ws://…), LIVEKIT_KEY and LIVEKIT_SECRET of a test media server")
	}
	root := builtPages(t)
	for _, secret := range []bool{true, false} {
		t.Run(map[bool]string{true: "encrypted", false: "ordinary"}[secret], func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			lk := media.Server{ID: "builtin", URL: os.Getenv("LIVEKIT_URL"), API: strings.Replace(os.Getenv("LIVEKIT_URL"), "ws", "http", 1),
				Key: os.Getenv("LIVEKIT_KEY"), Secret: os.Getenv("LIVEKIT_SECRET")}
			w := start(t, func(_ *meetings.Rooms, place *media.Placement) {
				place.Set([]media.NodeConfig{{Server: lk, Name: "Built in", MaxPeople: 50, State: media.Active}})
				go place.Watch(ctx, time.Second)
			})
			a := w.send(noura, "POST", "/api/v1/meetings", map[string]any{"kind": "instant", "title": "Encrypted", "access": "invited", "waitingRoom": "off", "e2ee": secret,
				"invite":   []map[string]any{{"userId": omar}, {"userId": salma}},
				"settings": map[string]any{"share": "everyone", "chat": "everyone"}})
			if a.status != 201 || a.json()["e2ee"] != secret {
				t.Fatalf("create: %d %s", a.status, a.body)
			}
			out, err := exec.CommandContext(ctx, "node", filepath.Join(root, "tests/e2e/meet-e2ee.mjs"), w.url, a.json()["code"].(string), strconv.FormatBool(secret), noura, omar, salma).CombinedOutput()
			t.Logf("%s", out)
			if err != nil {
				t.Fatal(err)
			}
			var kept int
			if err := w.pool.QueryRow(ctx, "SELECT count(*) FROM chat_messages").Scan(&kept); err != nil {
				t.Fatal(err)
			}
			if want := map[bool]int{true: 0, false: 1}[secret]; kept != want {
				t.Fatalf("%d chat messages kept, want %d", kept, want)
			}
		})
	}
}

// The room itself, with seven people: more than connect directly, so through the media server.
func TestRoomInBrowsers(t *testing.T) {
	if os.Getenv("LIVEKIT_URL") == "" {
		t.Skip("set LIVEKIT_URL (ws://…), LIVEKIT_KEY and LIVEKIT_SECRET of a test media server")
	}
	root := builtPages(t)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	lk := media.Server{ID: "builtin", URL: os.Getenv("LIVEKIT_URL"), API: strings.Replace(os.Getenv("LIVEKIT_URL"), "ws", "http", 1),
		Key: os.Getenv("LIVEKIT_KEY"), Secret: os.Getenv("LIVEKIT_SECRET")}
	w := start(t, func(_ *meetings.Rooms, place *media.Placement) {
		place.Set([]media.NodeConfig{{Server: lk, Name: "Built in", MaxPeople: 50, State: media.Active}})
		go place.Watch(ctx, time.Second)
	})
	people, members := []string{noura, omar, salma}, ""
	for i, name := range []string{"Layla Mansour", "Tariq Aziz", "Mariam Saleh", "Khalid Nasser"} {
		id := "01900000-0000-7000-8000-0000000001" + strconv.Itoa(10+i)
		first, last, _ := strings.Cut(name, " ")
		w.feed.add("user", id, `{"id":"`+id+`","firstName":"`+first+`","lastName":"`+last+`","email":"`+strings.ToLower(first)+`@org.example","status":"active","lang":"en"}`)
		people = append(people, id)
	}
	for _, id := range people {
		members += `,{"userId":"` + id + `"}`
	}
	w.feed.add("membership", team, `{"groupId":"`+team+`","members":[`+members[1:]+`]}`)
	for more := true; more; {
		var err error
		if more, err = w.reader.Step(ctx); err != nil {
			t.Fatal(err)
		}
	}
	a := w.send(noura, "POST", "/api/v1/meetings", map[string]any{"kind": "instant", "title": "Weekly planning review", "access": "organization", "waitingRoom": "off",
		"settings": map[string]any{"share": "everyone", "chat": "everyone", "reactions": true}})
	if a.status != 201 {
		t.Fatalf("create: %d %s", a.status, a.body)
	}
	out, err := exec.CommandContext(ctx, "node", append([]string{filepath.Join(root, "tests/e2e/meet-room.mjs"), w.url, a.json()["code"].(string)}, people...)...).CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
}
