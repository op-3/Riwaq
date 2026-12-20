// Command preview turns office documents into PDF for Drive's previews, with LibreOffice in headless mode.
//
// It runs in a container of its own, on a network Drive alone can reach and with no way out, without access to
// Drive's database, its store or any of its secrets but the one Drive authenticates with. Every document is
// treated as hostile: it is converted in a fresh directory and a fresh LibreOffice profile in which macros
// can't run, one at a time, under a time limit, and everything is removed afterwards.
package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"riwaq/common/env"
	"riwaq/common/httpx"
)

var version = "0.0.0-dev"

var errTimedOut = errors.New("timed out")

// Extensions converts the kinds of documents LibreOffice reads well; anything else is refused.
var extensions = map[string]bool{
	"doc": true, "docx": true, "odt": true, "rtf": true,
	"xls": true, "xlsx": true, "ods": true, "csv": true,
	"ppt": true, "pptx": true, "odp": true,
}

// profile is a LibreOffice user profile whose only setting is that macros never run. Each conversion starts
// from a copy of it.
const profile = `<?xml version="1.0" encoding="UTF-8"?>
<oor:items xmlns:oor="http://openoffice.org/2001/registry" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">
<item oor:path="/org.openoffice.Office.Common/Security/Scripting"><prop oor:name="MacroSecurityLevel" oor:op="fuse"><value>3</value></prop></item>
<item oor:path="/org.openoffice.Office.Common/Security/Scripting"><prop oor:name="DisableMacrosExecution" oor:op="fuse"><value>true</value></prop></item>
<item oor:path="/org.openoffice.Office.Common/Security/Scripting"><prop oor:name="BlockUntrustedRefererLinks" oor:op="fuse"><value>true</value></prop></item>
<item oor:path="/org.openoffice.Office.Common/Misc"><prop oor:name="UseLocking" oor:op="fuse"><value>false</value></prop></item>
</oor:items>
`

type converter struct {
	token    string
	maxIn    int64
	maxOut   int64
	timeout  time.Duration
	work     string
	soffice  string
	slots    chan struct{}
	waitSlot time.Duration
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)).With("app", "drive-preview"))
	e := &env.Reader{}
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	addr := e.String("LISTEN", ":8080")
	switch cmd {
	case "health":
		// For the container's health check: the server answers on its own address.
		port := addr[strings.LastIndex(addr, ":")+1:]
		resp, err := (&http.Client{Timeout: 3 * time.Second}).Get("http://127.0.0.1:" + port + "/healthz")
		if err != nil || resp.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		return
	case "serve":
	default:
		fmt.Fprintln(os.Stderr, "usage: preview serve|health")
		os.Exit(2)
	}
	c := &converter{
		token:    e.Required("PREVIEW_TOKEN"),
		maxIn:    int64(e.Int("MAX_INPUT_BYTES", 100<<20)),
		maxOut:   int64(e.Int("MAX_OUTPUT_BYTES", 200<<20)),
		timeout:  e.Duration("TIMEOUT", 90*time.Second),
		work:     e.String("WORK_DIR", os.TempDir()),
		soffice:  e.String("SOFFICE", "soffice"),
		slots:    make(chan struct{}, e.Int("CONVERSIONS", 1)),
		waitSlot: 2 * time.Minute,
	}
	if err := e.Err(); err != nil {
		slog.Error("settings", "error", err)
		os.Exit(1)
	}
	if len(c.token) < 32 {
		slog.Error("settings", "error", "PREVIEW_TOKEN: at least 32 characters")
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	slog.InfoContext(ctx, "serving", "address", addr, "version", version)
	if err := httpx.Serve(ctx, addr, c.handler()); err != nil {
		slog.Error("serve", "error", err)
		os.Exit(1)
	}
}

func (c *converter) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("POST /convert", c.convert)
	return mux
}

// convert reads one document and answers with it as PDF. The answer is 422 for a document that can't be
// converted, 413 for one too large, 503 when busy for too long.
func (c *converter) convert(w http.ResponseWriter, r *http.Request) {
	given := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if subtle.ConstantTimeCompare([]byte(given), []byte(c.token)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ext := strings.ToLower(r.URL.Query().Get("type"))
	if !extensions[ext] {
		http.Error(w, "unsupported type", http.StatusUnprocessableEntity)
		return
	}
	if r.ContentLength > c.maxIn {
		http.Error(w, "too large", http.StatusRequestEntityTooLarge)
		return
	}
	wait, cancel := context.WithTimeout(r.Context(), c.waitSlot)
	defer cancel()
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-wait.Done():
		http.Error(w, "busy", http.StatusServiceUnavailable)
		return
	}
	start := time.Now()
	pdf, cleanup, err := c.run(r.Context(), ext, http.MaxBytesReader(w, r.Body, c.maxIn))
	defer cleanup()
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		http.Error(w, "too large", http.StatusRequestEntityTooLarge)
		return
	case errors.Is(err, errTimedOut):
		slog.WarnContext(r.Context(), "conversion timed out", "type", ext, "ms", time.Since(start).Milliseconds())
		http.Error(w, "timed out", http.StatusGatewayTimeout)
		return
	case err != nil:
		// The reason is logged without anything from the document itself.
		slog.WarnContext(r.Context(), "conversion failed", "type", ext, "ms", time.Since(start).Milliseconds(), "reason", err.Error())
		http.Error(w, "conversion failed", http.StatusUnprocessableEntity)
		return
	}
	defer pdf.Close()
	st, err := pdf.Stat()
	if err != nil {
		http.Error(w, "conversion failed", http.StatusInternalServerError)
		return
	}
	if st.Size() > c.maxOut {
		http.Error(w, "result too large", http.StatusUnprocessableEntity)
		return
	}
	slog.InfoContext(r.Context(), "converted", "type", ext, "ms", time.Since(start).Milliseconds(), "bytes", st.Size())
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	_, _ = io.Copy(w, pdf)
}

// run converts the document in a directory of its own, removed by cleanup with everything LibreOffice left there.
func (c *converter) run(ctx context.Context, ext string, body io.Reader) (*os.File, func(), error) {
	dir, err := os.MkdirTemp(c.work, "convert-")
	if err != nil {
		return nil, func() {}, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	user := filepath.Join(dir, "profile", "user")
	if err := os.MkdirAll(user, 0o700); err != nil {
		return nil, cleanup, err
	}
	if err := os.WriteFile(filepath.Join(user, "registrymodifications.xcu"), []byte(profile), 0o600); err != nil {
		return nil, cleanup, err
	}
	in := filepath.Join(dir, "document."+ext)
	f, err := os.OpenFile(in, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, cleanup, err
	}
	if _, err := io.Copy(f, body); err != nil {
		f.Close()
		return nil, cleanup, err
	}
	if err := f.Close(); err != nil {
		return nil, cleanup, err
	}
	out := filepath.Join(dir, "out")
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.soffice, "--headless", "--invisible", "--norestore", "--nologo", "--nodefault", "--nolockcheck",
		"-env:UserInstallation=file://"+filepath.ToSlash(filepath.Join(dir, "profile")), "--convert-to", "pdf", "--outdir", out, in)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "TMPDIR=" + dir, "PATH=/usr/bin:/bin", "LANG=C.UTF-8", "SAL_USE_VCLPLUGIN=svp"}
	// LibreOffice starts helpers of its own: the whole process group goes when the time is up.
	cmd.SysProcAttr = processGroup()
	cmd.Cancel = func() error { return killGroup(cmd) }
	cmd.WaitDelay = 5 * time.Second
	if output, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return nil, cleanup, errTimedOut
		}
		return nil, cleanup, fmt.Errorf("soffice: %v (%d bytes of output)", err, len(output))
	}
	pdf, err := os.Open(filepath.Join(out, "document.pdf"))
	if err != nil {
		return nil, cleanup, errors.New("no PDF was written")
	}
	return pdf, cleanup, nil
}
