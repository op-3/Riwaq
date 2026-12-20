package api

import (
	"net/http"
	"runtime"
	"time"

	"riwaq/admin/internal/authz"
	"riwaq/common/httpx"
)

var started = time.Now()

// System is what this installation is made of, as far as Admin itself can see. The server's name, memory and disks
// are the Agent's to report.
type System struct {
	Version    string    `json:"version"`
	License    string    `json:"license"`
	Database   string    `json:"database"`   // PostgreSQL's own version
	Runtime    string    `json:"runtime"`    // the Go version Admin was built with
	Platform   string    `json:"platform"`   // operating system and processor type of Admin's container
	Processors int       `json:"processors"` // processors Admin may use
	StartedAt  time.Time `json:"startedAt"`
}

func (s *Server) getSystem(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	if reach, err := a.Can("settings", authz.View); err != nil {
		return err
	} else if !reach.All {
		return httpx.ErrForbidden
	}
	out := System{Version: s.Version, License: "AGPL-3.0", Runtime: runtime.Version(), Platform: runtime.GOOS + "/" + runtime.GOARCH, Processors: runtime.NumCPU(), StartedAt: started}
	if err := s.Pool.QueryRow(r.Context(), "SHOW server_version").Scan(&out.Database); err != nil {
		return err
	}
	return reply(w, ok, out, nil)
}
