package api

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	agentapi "riwaq/admin/internal/agent"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/drivepolicy"
	"riwaq/common/httpx"
)

func (s *Server) drivePolicy(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := (&drivepolicy.Service{Pool: s.Pool}).Get(r.Context(), a)
	return reply(w, ok, v, err)
}

// savedPolicy is the policy saved and, when its scanning rule changed, how the Agent took the change: the
// operation that starts or removes the scanner, or why it could not be asked.
type savedPolicy struct {
	db.DrivePolicy
	Scanner      *agentapi.Operation `json:"scanner,omitempty"`
	ScannerError string              `json:"scannerError,omitempty"`
}

func (s *Server) saveDrivePolicy(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	var in struct {
		drivepolicy.Input
		Key uuid.UUID `json:"key"` // makes a repeated save one scanner operation
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	svc := &drivepolicy.Service{Pool: s.Pool}
	before, err := svc.Get(r.Context(), a)
	if err != nil {
		return err
	}
	v, err := svc.Save(r.Context(), a, in.Input)
	if err != nil {
		return err
	}
	out := savedPolicy{DrivePolicy: v}
	if before.Scan != v.Scan {
		// The rule is saved whatever the Agent answers: with scanning required and no scanner, files wait locked.
		op, err := s.Agent.Scanner(r.Context(), a, v.Scan == "required", in.Key)
		if err != nil {
			var he *httpx.Error
			if out.ScannerError = "agent_unreachable"; errors.As(err, &he) {
				out.ScannerError = he.Code
			}
		} else {
			out.Scanner = &op
		}
	}
	httpx.JSON(w, http.StatusOK, out)
	return nil
}

func (s *Server) driveReport(w http.ResponseWriter, r *http.Request, a *authz.Actor) error {
	v, err := s.Drive.Report(r.Context(), a)
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, v)
	return nil
}
