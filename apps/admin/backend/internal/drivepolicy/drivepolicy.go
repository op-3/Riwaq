// Package drivepolicy keeps the rules Drive follows. Admin only records them; Drive receives them with the
// organization in the directory feed and enforces them on every request.
package drivepolicy

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/common/httpx"
)

type Service struct{ Pool *pgxpool.Pool }

// Input is what an administrator may change.
type Input struct {
	OutsideLinks      bool     `json:"outsideLinks"`
	LinkDays          int16    `json:"linkDays"`
	LinkPassword      bool     `json:"linkPassword"`
	LinkDownload      bool     `json:"linkDownload"`
	MaxFileBytes      *int64   `json:"maxFileBytes"`
	BlockedExtensions []string `json:"blockedExtensions"`
	TrashDays         int16    `json:"trashDays"`
	VersionsKept      int16    `json:"versionsKept"`
	VersionDays       int16    `json:"versionDays"`
	Scan              string   `json:"scan"`
}

// The largest file Drive can take at all: 10,000 parts of 8 MiB.
const largest = int64(8<<20) * 10_000

var ext = regexp.MustCompile(`^[a-z0-9]{1,16}$`)

func (s *Service) Get(ctx context.Context, a *authz.Actor) (db.DrivePolicy, error) {
	if r, err := a.Can("drive", authz.View); err != nil {
		return db.DrivePolicy{}, err
	} else if !r.All {
		return db.DrivePolicy{}, httpx.ErrForbidden
	}
	return db.New(s.Pool).DrivePolicy(ctx)
}

// Save replaces the rules. They concern the whole organization, so only someone who may change Drive everywhere may.
func (s *Service) Save(ctx context.Context, a *authz.Actor, in Input) (db.DrivePolicy, error) {
	var out db.DrivePolicy
	if r, err := a.Can("drive", authz.Change); err != nil {
		return out, err
	} else if !r.All {
		return out, httpx.ErrForbidden
	}
	bad := map[string]string{}
	if in.LinkDays < 0 || in.LinkDays > 365 {
		bad["linkDays"] = "range"
	}
	if in.MaxFileBytes != nil && (*in.MaxFileBytes < 1 || *in.MaxFileBytes > largest) {
		bad["maxFileBytes"] = "range"
	}
	// Extensions are kept lower case without the dot, once each.
	var exts []string
	for _, e := range in.BlockedExtensions {
		e = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(e), "."))
		if !ext.MatchString(e) {
			bad["blockedExtensions"] = "invalid"
			continue
		}
		if !slices.Contains(exts, e) {
			exts = append(exts, e)
		}
	}
	if len(exts) > 100 {
		bad["blockedExtensions"] = "too_many"
	}
	if in.TrashDays < 1 || in.TrashDays > 3650 {
		bad["trashDays"] = "range"
	}
	if in.VersionsKept < 1 || in.VersionsKept > 1000 {
		bad["versionsKept"] = "range"
	}
	if in.VersionDays < 1 || in.VersionDays > 3650 {
		bad["versionDays"] = "range"
	}
	if in.Scan != "off" && in.Scan != "required" {
		bad["scan"] = "unknown"
	}
	if len(bad) > 0 {
		return out, httpx.Invalid(bad)
	}
	if exts == nil {
		exts = []string{}
	}
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		before, err := q.DrivePolicy(ctx)
		if err != nil {
			return err
		}
		by := a.ID
		if out, err = q.SaveDrivePolicy(ctx, db.SaveDrivePolicyParams{OutsideLinks: in.OutsideLinks, LinkDays: in.LinkDays, LinkPassword: in.LinkPassword,
			LinkDownload: in.LinkDownload, MaxFileBytes: in.MaxFileBytes, BlockedExtensions: exts, TrashDays: in.TrashDays, VersionsKept: in.VersionsKept,
			VersionDays: in.VersionDays, Scan: in.Scan, UpdatedBy: &by}); err != nil {
			return err
		}
		return audit.Write(ctx, q, a, audit.Event{Action: "drive.policy", Type: "drive", Resource: "Drive", Before: before, After: out})
	})
	return out, err
}
