package api

import (
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"time"

	"riwaq/agent/internal/backup"
)

type destination struct {
	ID     string        `json:"id"`
	Path   string        `json:"path"`
	Ready  bool          `json:"ready"`
	Reason string        `json:"reason,omitempty"` // not_configured, missing, same_disk, read_only, unreadable
	Space  *backup.Space `json:"space,omitempty"`
	Count  int           `json:"count"`
}

func (s *Server) backupRoutes(mux *http.ServeMux) {
	absent := func(w http.ResponseWriter) bool {
		if s.Schedule == nil {
			fail(w, http.StatusNotFound, "not_managed", "This Agent manages no installation directory.", "")
			return true
		}
		return false
	}
	mux.HandleFunc("GET /v1/backups", func(w http.ResponseWriter, r *http.Request) {
		if absent(w) {
			return
		}
		st := s.Schedule.Backups.Store
		list, err := st.List()
		if err != nil {
			failWith(w, r, err)
			return
		}
		set, err := s.Schedule.Settings()
		if err != nil {
			failWith(w, r, err)
			return
		}
		local := destination{ID: "local", Path: st.Dir, Ready: true, Count: len(list)}
		if sp, err := backup.SpaceOf(st.Dir); err == nil {
			local.Space = &sp
		}
		second := destination{ID: "second", Path: st.Second}
		second.Ready, second.Reason = st.SecondReady()
		if second.Ready {
			if sp, err := backup.SpaceOf(st.Second); err == nil {
				second.Space = &sp
			}
			for _, d := range list {
				if d.Copies["second"].State == "done" {
					second.Count++
				}
			}
		}
		key, keyErr := st.LoadKey(false)
		keyID := ""
		if keyErr == nil {
			id := backup.KeyID(key)
			keyID = hex.EncodeToString(id[:])
		}
		loc, err := time.LoadLocation(set.TimeZone)
		if err != nil {
			loc = time.UTC
		}
		type next struct {
			Schedule string    `json:"schedule"`
			Last     time.Time `json:"last"`
		}
		var due []next
		for _, sc := range set.Schedules {
			if sc.On {
				due = append(due, next{sc.ID, sc.Due(s.Schedule.Backups.Now(), loc)})
			}
		}
		set.Last = nil
		write(w, http.StatusOK, map[string]any{"backups": list, "settings": set, "destinations": []destination{local, second}, "keyId": keyID, "due": due})
	})
	mux.HandleFunc("PUT /v1/backups/settings", func(w http.ResponseWriter, r *http.Request) {
		if absent(w) {
			return
		}
		var in backup.Settings
		if !decode(w, r, &in) {
			return
		}
		if err := s.Schedule.Put(in); err != nil {
			failWith(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	// The recovery key: needed to read a backup on another server. Admin hands it only to an administrator who
	// may manage backups, records that it did, and never stores it.
	mux.HandleFunc("GET /v1/backups/key", func(w http.ResponseWriter, r *http.Request) {
		if absent(w) {
			return
		}
		key, err := s.Schedule.Backups.Store.LoadKey(true)
		if err != nil {
			failWith(w, r, err)
			return
		}
		id := backup.KeyID(key)
		write(w, http.StatusOK, map[string]string{"key": "riwaq-backup-key:" + base64.StdEncoding.EncodeToString(key), "keyId": hex.EncodeToString(id[:])})
	})
}
