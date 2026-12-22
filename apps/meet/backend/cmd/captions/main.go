// Command captions is Riwaq Meet's optional live-caption service (see internal/captions). It is installed as its
// own app, meet-captions; Meet works without it.
//
//	captions serve | health
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"riwaq/common/env"
	"riwaq/common/obs"
	"riwaq/meet/internal/captions"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	e := &env.Reader{}
	obs.Logs("meet-captions", e.String("LOG_LEVEL", "info"))
	var err error
	switch cmd {
	case "serve":
		err = serve(ctx, e)
	case "health":
		err = health(ctx, e)
	default:
		fmt.Fprintln(os.Stderr, "usage: captions serve | health")
		os.Exit(2)
	}
	if err != nil {
		slog.Error("stopped", "command", cmd, "error", err)
		os.Exit(1)
	}
}

func serve(ctx context.Context, e *env.Reader) error {
	listen := e.String("LISTEN", ":8095")
	secret := e.Required("CAPTIONS_SECRET")
	data := e.String("DATA_DIR", "/data")
	svc := &captions.Service{
		Store: &captions.Store{Dir: e.String("MODELS_DIR", filepath.Join(data, "models")), HTTP: &http.Client{Timeout: 0}},
		Programs: captions.Programs{Whisper: e.String("WHISPER_SERVER", "/opt/whisper/whisper-server"),
			VAD: e.String("VAD_MODEL", "/opt/whisper/ggml-silero-v6.2.0.bin"), Llama: e.String("LLAMA_SERVER", "/opt/llama/llama-server")},
		DataDir:    data,
		Secret:     secret,
		MaxStreams: e.Int("MAX_STREAMS", 40),
	}
	if err := e.Err(); err != nil {
		return err
	}
	if len(secret) < 32 {
		return errors.New("CAPTIONS_SECRET must be at least 32 characters")
	}
	go svc.Run(ctx)
	srv := &http.Server{Addr: listen, Handler: svc.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sc, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(sc)
	}()
	slog.Info("listening", "addr", listen)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func health(ctx context.Context, e *env.Reader) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	addr := e.String("LISTEN", ":8095")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1"+addr[strings.LastIndexByte(addr, ':'):]+"/health", nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", res.StatusCode)
	}
	return nil
}
