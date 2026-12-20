package security

import (
	"context"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/signin"
)

// What Riwaq recommends. Each is a fact about this installation, not a score someone made up.
const (
	minSuperAdmins, maxSuperAdmins = 2, 4
	minKeepDays                    = 365
)

// Changes lists the audited actions that change how the installation is protected.
var Changes = []string{
	"signin.settings", "network.add", "network.update", "network.remove", "role.create", "role.update", "role.delete",
	"provider.create", "provider.update", "provider.delete", "directory.create", "directory.update", "directory.delete",
	"app.create", "app.update", "app.delete", "app.secret", "installed.state", "installed.access", "installed.access_remove", "audit.keep",
	"authority.add", "authority.remove",
}

type Check struct {
	ID  string `json:"id"` // two_step, super_admins, review, records
	Met bool   `json:"met"`
}

type Overview struct {
	Checks           []Check `json:"checks"`
	TwoStepFor       string  `json:"twoStepFor"`
	People           int64   `json:"people"`
	WithTwoStep      int64   `json:"withTwoStep"`
	SuperAdmins      int64   `json:"superAdmins"`
	FailedSignIns    int64   `json:"failedSignIns"` // last 24 hours
	Refused          int64   `json:"refused"`       // actions in Admin that were refused, last 24 hours
	BlockedAddresses int64   `json:"blockedAddresses"`
	ReviewOpen       bool    `json:"reviewOpen"`
	KeepDays         int     `json:"keepDays"` // 0: records are never removed
}

func (s *Service) Overview(ctx context.Context, a *authz.Actor) (Overview, error) {
	var out Overview
	if err := whole(a, authz.View); err != nil {
		return out, err
	}
	f, err := s.q.SecurityFigures(ctx)
	if err != nil {
		return out, err
	}
	e, err := signin.LoadEnforcement(ctx, s.q)
	if err != nil {
		return out, err
	}
	keep, err := audit.Kept(ctx, s.q)
	if err != nil {
		return out, err
	}
	out = Overview{TwoStepFor: e.TwoStepFor, People: f.People, WithTwoStep: f.WithTwoStep, SuperAdmins: f.SuperAdmins, FailedSignIns: f.FailedSignIns,
		Refused: f.Refused, BlockedAddresses: f.BlockedAddresses, ReviewOpen: f.ReviewOpen, KeepDays: keep.Days}
	out.Checks = []Check{
		{"two_step", e.TwoStepFor != "no_one"},
		{"super_admins", f.SuperAdmins >= minSuperAdmins && f.SuperAdmins <= maxSuperAdmins},
		{"review", f.ReviewOpen || f.ReviewedLately},
		{"records", keep.Days == 0 || keep.Days >= minKeepDays},
	}
	return out, nil
}
