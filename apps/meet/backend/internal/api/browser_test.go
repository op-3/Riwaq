//go:build e2e

package api

// The built pages in real browsers, against this server. Captions also need a running caption service with its
// models enabled (see internal/captions/live_test.go). Opt in:
//
//	(in apps/meet/frontend) RIWAQ_BASE=/ npx react-router build
//	go test -tags e2e -run TestJoiningInBrowsers -v ./internal/api
//	CAPTIONS_URL=http://127.0.0.1:8095 CAPTIONS_SECRET=... CAPTIONS_WAV=speech.wav \
//	go test -tags e2e -run TestCaptionsInBrowsers -v ./internal/api

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"riwaq/common/httpx"
	"riwaq/meet/internal/media"
	"riwaq/meet/internal/meetings"
)

// builtPages makes the test server serve the pages, and returns the repository's folder.
func builtPages(t *testing.T) string {
	root, _ := filepath.Abs("../../../../..")
	var err error
	if testPages, err = httpx.Static(os.DirFS(filepath.Join(root, "apps/meet/frontend/build/client"))); err != nil {
		t.Fatal(err)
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
