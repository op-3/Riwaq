package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	agentapi "riwaq/admin/internal/agent"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/updates"
	"riwaq/common/httpx"
)

// Backup, updates and logs: each goes through the Agent, which alone changes the installation.

func (s *Server) upkeepRoutes(r interface {
	Get(string, http.HandlerFunc)
	Post(string, http.HandlerFunc)
	Put(string, http.HandlerFunc)
	Patch(string, http.HandlerFunc)
}) {
	r.Get("/backups", s.as(s.listBackups))
	r.Post("/backups", s.asPerson(s.createBackup))
	r.Put("/backups/settings", s.asPerson(s.putBackupSettings))
	r.Post("/backups/key", s.asPerson(s.recoveryKey))
	r.Post("/backups/{id}/restore", s.asPerson(s.restoreBackup))
	r.Post("/backups/{id}/delete", s.asPerson(s.deleteBackup))

	r.Get("/updates", s.as(s.updatesView))
	r.Post("/updates/check", s.asPerson(s.checkUpdates))
	r.Put("/updates/settings", s.asPerson(s.putUpdateSettings))
	r.Post("/updates/plan", s.asPerson(s.planUpdate))
	r.Post("/updates/{version}/apply", s.asPerson(s.applyUpdate))
	r.Post("/updates/packages", s.asPerson(s.newUpload))
	r.Get("/updates/packages/{id}", s.asPerson(s.uploadState))
	r.Patch("/updates/packages/{id}", s.asPerson(s.appendUpload))
	r.Post("/updates/packages/{id}/import", s.asPerson(s.importPackage))

	// The Application Center: installing a product goes through the Agent too.
	r.Get("/app-center", s.as(s.appCenter))
	r.Post("/app-center/{id}/install", s.asPerson(s.installApp))
	r.Post("/app-center/{id}/remove", s.asPerson(s.removeApp))

	r.Get("/monitoring/logs", s.as(s.logSources))
	r.Get("/monitoring/services/{name}/logs", s.as(s.serviceLogs))
}

func (s *Server) appCenter(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Agent.Catalog(r.Context(), a)
	return reply(w, ok, v, err)
}

func (s *Server) installApp(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in agentapi.AppInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Agent.InstallApp(r.Context(), a, chi.URLParam(r, "id"), in)
	return reply(w, http.StatusAccepted, v, err)
}

func (s *Server) removeApp(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in struct {
		DeleteData bool      `json:"deleteData"`
		Backup     bool      `json:"backup"`
		Key        uuid.UUID `json:"key"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Agent.RemoveApp(r.Context(), a, chi.URLParam(r, "id"), in.DeleteData, in.Backup, in.Key)
	return reply(w, http.StatusAccepted, v, err)
}

func (s *Server) listBackups(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Agent.Backups(r.Context(), a)
	return reply(w, ok, v, err)
}

func (s *Server) createBackup(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in struct {
		Scope string    `json:"scope"`
		Key   uuid.UUID `json:"key"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Agent.CreateBackup(r.Context(), a, in.Scope, in.Key)
	return reply(w, http.StatusAccepted, v, err)
}

func (s *Server) putBackupSettings(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in agentapi.BackupSettings
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := s.Agent.PutBackupSettings(r.Context(), a, in); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) recoveryKey(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	key, err := s.Agent.RecoveryKey(r.Context(), a)
	return reply(w, ok, map[string]string{"key": key}, err)
}

func (s *Server) restoreBackup(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in struct {
		Scope string    `json:"scope"`
		Key   uuid.UUID `json:"key"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Agent.RestoreBackup(r.Context(), a, chi.URLParam(r, "id"), in.Scope, in.Key)
	return reply(w, http.StatusAccepted, v, err)
}

func (s *Server) deleteBackup(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	key, err := keyed(w, r)
	if err != nil {
		return err
	}
	v, err := s.Agent.DeleteBackup(r.Context(), a, chi.URLParam(r, "id"), key)
	return reply(w, http.StatusAccepted, v, err)
}

func (s *Server) updatesView(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Updates.View(r.Context(), a)
	return reply(w, ok, v, err)
}

func (s *Server) checkUpdates(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	if err := s.Updates.CheckNow(r.Context(), a); err != nil {
		return err
	}
	v, err := s.Updates.View(r.Context(), a)
	return reply(w, ok, v, err)
}

func (s *Server) putUpdateSettings(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in updates.Settings
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := s.Updates.PutSettings(r.Context(), a, in); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) planUpdate(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in struct {
		Version string    `json:"version"`
		At      time.Time `json:"at"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := s.Updates.Plan(r.Context(), a, in.Version, in.At); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) applyUpdate(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	key, err := keyed(w, r)
	if err != nil {
		return err
	}
	v, err := s.Updates.Apply(r.Context(), a, chi.URLParam(r, "version"), key)
	return reply(w, http.StatusAccepted, v, err)
}

func (s *Server) newUpload(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in struct {
		Size int64 `json:"size"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	v, err := s.Updates.NewUpload(r.Context(), a, in.Size)
	return reply(w, http.StatusCreated, v, err)
}

func (s *Server) uploadState(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Updates.UploadState(r.Context(), a, chi.URLParam(r, "id"))
	return reply(w, ok, v, err)
}

// appendUpload takes the next part of a package as raw bytes; Upload-Offset says where it belongs.
func (s *Server) appendUpload(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	if r.Header.Get("Content-Type") != "application/octet-stream" {
		return httpx.E(http.StatusUnsupportedMediaType, "not_octets", "Send the part as application/octet-stream.")
	}
	offset, err := strconv.ParseInt(r.Header.Get("Upload-Offset"), 10, 64)
	if err != nil || offset < 0 {
		return httpx.Invalid(map[string]string{"Upload-Offset": "required"})
	}
	v, err := s.Updates.Append(r.Context(), a, chi.URLParam(r, "id"), offset, http.MaxBytesReader(w, r.Body, updates.MaxPart))
	return reply(w, ok, v, err)
}

func (s *Server) importPackage(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	key, err := keyed(w, r)
	if err != nil {
		return err
	}
	v, err := s.Updates.Import(r.Context(), a, chi.URLParam(r, "id"), key)
	return reply(w, http.StatusAccepted, v, err)
}

func (s *Server) logSources(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Agent.LogSources(r.Context(), a)
	return reply(w, ok, v, err)
}

func (s *Server) serviceLogs(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	q := r.URL.Query()
	tail, _ := strconv.Atoi(q.Get("tail"))
	var since time.Time
	if v := q.Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return httpx.Invalid(map[string]string{"since": "invalid"})
		}
		since = t
	}
	lines, err := s.Agent.Logs(r.Context(), a, chi.URLParam(r, "name"), since, tail)
	return reply(w, ok, map[string]any{"items": lines}, err)
}
