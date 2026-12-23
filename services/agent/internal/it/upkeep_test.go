//go:build integration && upkeep

// The upkeep tests drive the Agent of a real installation: backup, restore, update online, offline import, a
// failing update that must roll back, and packages and versions that must be refused. scripts/upkeep-test.sh
// installs Riwaq on a disposable server, prepares the releases and runs these one at a time, in order, checking
// the database and the files on the server between them.
package it

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func key() string {
	b := make([]byte, 16)
	rand.Read(b)
	h := hex.EncodeToString(b)
	return fmt.Sprintf("%s-%s-4%s-8%s-%s", h[:8], h[8:12], h[13:16], h[17:20], h[20:32])
}

// start asks for an operation; a refusal comes back as its code with the operation empty.
func start(t *testing.T, kind, params string) (operation, string) {
	t.Helper()
	var raw json.RawMessage
	body := fmt.Sprintf(`{"kind":%q,"params":%s,"key":%q,%s}`, kind, params, key(), actor)
	code := call(t, "POST", "/v1/operations", body, &raw)
	if code == 202 {
		var o operation
		if err := json.Unmarshal(raw, &o); err != nil {
			t.Fatal(err)
		}
		return o, ""
	}
	var refusal struct{ Code, Detail string }
	if err := json.Unmarshal(raw, &refusal); err != nil || refusal.Code == "" {
		t.Fatalf("%s: status %d: %s", kind, code, raw)
	}
	t.Logf("%s refused: %s (%s)", kind, refusal.Code, refusal.Detail)
	return operation{}, refusal.Code
}

func healthy(t *testing.T, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		var bad []string
		for name, s := range services(t) {
			if s.State != "running" || (s.Health != "" && s.Health != "healthy") {
				bad = append(bad, name+"="+s.State+"/"+s.Health)
			}
		}
		if len(bad) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("not running and healthy after %s: %s", within, strings.Join(bad, ", "))
		}
		time.Sleep(2 * time.Second)
	}
}

func note(t *testing.T, name, value string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(os.Getenv("UPKEEP_OUT"), name), []byte(value), 0o644); err != nil {
		t.Fatal(err)
	}
}

func noted(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(os.Getenv("UPKEEP_OUT"), name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func done(t *testing.T, o operation, within time.Duration) operation {
	t.Helper()
	o = finish(t, o.ID, within)
	if o.State != "done" {
		t.Fatalf("%s failed: %+v; log: %+v", o.Kind, o.Failure, o.Log)
	}
	return o
}

func TestUpkeepBackup(t *testing.T) {
	o, refused := start(t, "backup.create", `{"scope":"everything","reason":"manual"}`)
	if refused != "" {
		t.Fatal(refused)
	}
	done(t, o, 10*time.Minute)
	var list struct {
		Backups []struct {
			ID, Scope, Reason string
			VerifiedAt        *time.Time
			Copies            map[string]struct{ State string }
			Rows              map[string]map[string]int64
			Files, Objects    int
		}
	}
	if code := call(t, "GET", "/v1/backups", "", &list); code != 200 || len(list.Backups) == 0 {
		t.Fatalf("backups: %d %+v", code, list)
	}
	b := list.Backups[0]
	if b.VerifiedAt == nil || b.Copies["local"].State != "done" || b.Scope != "everything" || b.Reason != "manual" {
		t.Fatalf("the backup is not verified and kept: %+v", b)
	}
	if b.Rows["riwaq_upkeep_probe"]["public.probe"] != 1 || len(b.Rows["riwaq_admin"]) == 0 {
		t.Fatalf("the backup does not hold the databases: %+v", b.Rows)
	}
	// Drive, installed by setup, holds the files scripts/upkeep-test.sh counted.
	if want := os.Getenv("UPKEEP_OBJECTS"); fmt.Sprint(b.Objects) != want {
		t.Fatalf("the backup holds %d stored files of Drive, not %s", b.Objects, want)
	}
	note(t, "backup", b.ID)
}

func TestUpkeepRestore(t *testing.T) {
	o, refused := start(t, "backup.restore", fmt.Sprintf(`{"id":%q,"scope":"everything"}`, noted(t, "backup")))
	if refused != "" {
		t.Fatal(refused)
	}
	o = done(t, o, 15*time.Minute)
	for _, s := range o.Steps {
		if s.State != "done" {
			t.Fatalf("step %s is %s", s.Name, s.State)
		}
	}
	healthy(t, 3*time.Minute)
}

func TestUpkeepRefusesOlder(t *testing.T) {
	if _, refused := start(t, "update.apply", fmt.Sprintf(`{"version":%q}`, os.Getenv("UPKEEP_FROM"))); refused != "same_version" {
		t.Fatalf("updating to the installed version: %q", refused)
	}
	if _, refused := start(t, "update.apply", `{"version":"0.0.1"}`); refused != "unknown_release" {
		t.Fatalf("updating to an unknown version: %q", refused)
	}
}

func TestUpkeepUpdate(t *testing.T) {
	o, refused := start(t, "update.apply", fmt.Sprintf(`{"version":%q}`, os.Getenv("UPKEEP_TO")))
	if refused != "" {
		t.Fatal(refused)
	}
	done(t, o, 20*time.Minute)
	healthy(t, 3*time.Minute)
	var st struct {
		Version string
		Release *struct{ Version string }
	}
	call(t, "GET", "/v1/status", "", &st)
	if st.Release == nil || st.Release.Version != os.Getenv("UPKEEP_TO") {
		t.Fatalf("installed after the update: %+v", st.Release)
	}
	// The Agent of the new release replaces this one a moment after the update (until then nothing else may
	// start, see TestAFinishedOperationCanKeepTheInstallationUntilTheAgentIsReplaced).
	for deadline := time.Now().Add(3 * time.Minute); st.Version != os.Getenv("UPKEEP_TO"); time.Sleep(2 * time.Second) {
		if time.Now().After(deadline) {
			t.Fatalf("the Agent was not replaced: still %s", st.Version)
		}
		call(t, "GET", "/v1/status", "", &st)
	}
	if _, refused := start(t, "update.apply", fmt.Sprintf(`{"version":%q}`, os.Getenv("UPKEEP_FROM"))); refused != "older_version" {
		t.Fatalf("going back to the older version: %q", refused)
	}
}

func TestUpkeepImportRefusesTampered(t *testing.T) {
	o, refused := start(t, "release.import", fmt.Sprintf(`{"package":%q}`, os.Getenv("UPKEEP_TAMPERED")))
	if refused != "" {
		t.Fatal(refused)
	}
	o = finish(t, o.ID, 5*time.Minute)
	if o.State != "failed" || o.Failure == nil || o.Failure.Code != "bad_signature" {
		t.Fatalf("a changed package was not refused: %+v", o)
	}
}

func TestUpkeepImport(t *testing.T) {
	o, refused := start(t, "release.import", fmt.Sprintf(`{"package":%q}`, os.Getenv("UPKEEP_PACKAGE")))
	if refused != "" {
		t.Fatal(refused)
	}
	done(t, o, 10*time.Minute)
}

func TestUpkeepFailedUpdateRollsBack(t *testing.T) {
	o, refused := start(t, "update.apply", fmt.Sprintf(`{"version":%q}`, os.Getenv("UPKEEP_BAD")))
	if refused != "" {
		t.Fatal(refused)
	}
	o = finish(t, o.ID, 30*time.Minute)
	if o.State != "failed" || o.Failure == nil || o.Failure.Code != "rolled_back" {
		t.Fatalf("the failing update did not roll back: %+v; log: %+v", o.Failure, o.Log)
	}
	healthy(t, 3*time.Minute)
	var st struct{ Release *struct{ Version string } }
	call(t, "GET", "/v1/status", "", &st)
	if st.Release == nil || st.Release.Version != os.Getenv("UPKEEP_TO") {
		t.Fatalf("installed after the rollback: %+v", st.Release)
	}
}
