package agent

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"riwaq/admin/internal/testdb"
)

func TestReconcileRestores(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	dir := t.TempDir()
	socket, tokenFile := filepath.Join(dir, "a.sock"), filepath.Join(dir, "token")
	if err := os.WriteFile(tokenFile, []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Skipf("no Unix sockets here: %v", err)
	}
	ended := "2026-12-20T09:00:00Z"
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/operations":
			json.NewEncoder(w).Encode(map[string]any{"operations": []map[string]any{
				{"id": "op-restore", "kind": "backup.restore", "state": "done", "params": map[string]string{"id": "bk-1", "scope": "databases"},
					"actor": map[string]string{"id": "0193d5a7-f2c1-7000-8000-000000000001", "name": "Noura"}, "endedAt": ended},
				{"id": "op-kept", "kind": "backup.restore", "state": "done", "params": map[string]string{"id": "bk-2"}, "endedAt": ended},
				{"id": "op-running", "kind": "backup.restore", "state": "running", "params": map[string]string{"id": "bk-3"}},
				{"id": "op-backup", "kind": "backup.create", "state": "done", "params": map[string]string{"scope": "full"}, "endedAt": ended},
			}})
		case "/v1/backups":
			json.NewEncoder(w).Encode(map[string]any{"backups": []map[string]any{{"id": "bk-safety", "reason": "restore", "operation": "op-restore"}}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})}
	go srv.Serve(l)
	defer srv.Close()

	// The request for op-kept is still in the log (a restore of a backup made after it): nothing to reconcile.
	if _, err := pool.Exec(ctx, `INSERT INTO audit_events (app, actor_name, action, resource_type, resource_id, outcome, context)
		VALUES ('admin', 'Noura', 'backup.restore', 'backup', 'bk-2', 'ok', '{"operation": "op-kept"}')`); err != nil {
		t.Fatal(err)
	}
	s := NewService(pool, New(socket, tokenFile))
	for range 2 { // written once
		if err := s.ReconcileRestores(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	var actor, resource, outcome string
	var c map[string]any
	if err := pool.QueryRow(ctx, `SELECT count(*) OVER (), actor_name, resource_id, outcome, context FROM audit_events WHERE action = 'backup.restored'`).Scan(&n, &actor, &resource, &outcome, &c); err != nil {
		t.Fatal(err)
	}
	by, _ := c["requestedBy"].(map[string]any)
	if n != 1 || resource != "bk-1" || outcome != "ok" || c["operation"] != "op-restore" || c["safetyBackup"] != "bk-safety" || c["scope"] != "databases" || by["name"] != "Noura" || c["endedAt"] != ended {
		t.Fatalf("reconciled: %d %s %s %s %v", n, actor, resource, outcome, c)
	}
	if actor == "Noura" {
		t.Error("the entry is written by Riwaq, naming who asked; it must not look as if they wrote it")
	}
}
