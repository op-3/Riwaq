package files

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"riwaq/drive/internal/db"
)

// Admin's view of Drive: what is stored and how it is shared, as names, sizes and counts. Never contents, and
// nothing that opens a file. Served only on the private listener, to Admin.

// Usage is a share of the storage.
type Usage struct {
	Type  string `json:"type"` // one of Types, folder excluded, or other
	Bytes int64  `json:"bytes"`
	Files int64  `json:"files"`
}

// PersonUsage is one person's own drive.
type PersonUsage struct {
	Person
	UsedBytes  int64  `json:"usedBytes"`
	QuotaBytes *int64 `json:"quotaBytes"` // nil: no limit of their own
	Rule       string `json:"rule"`       // where the quota comes from: person, group, department or "" for none
	RuleID     string `json:"ruleId"`     // the group's or the department's ID
	RuleName   string `json:"ruleName"`   // the group's name; Admin names departments in the reader's language
}

// DriveUsage is one Shared Drive.
type DriveUsage struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	QuotaBytes   *int64    `json:"quotaBytes"`
	UsedBytes    int64     `json:"usedBytes"`
	Members      int64     `json:"members"`
	Managers     []Person  `json:"managers"`
	OutsideLinks int64     `json:"outsideLinks"`
	CreatedAt    time.Time `json:"createdAt"`
}

// Day is how much was stored at the end of a day.
type Day struct {
	Day   string `json:"day"`
	Bytes int64  `json:"bytes"`
	Files int64  `json:"files"`
}

// StorageState is the object store as Drive reaches it.
type StorageState struct {
	Host      string `json:"host"` // the address without credentials or path
	Bucket    string `json:"bucket"`
	Reachable bool   `json:"reachable"`
	PingMs    int64  `json:"pingMs"`
}

// Report is everything Admin's Drive pages show.
type Report struct {
	At            time.Time     `json:"at"`
	Files         int64         `json:"files"`
	FilesAdded30  int64         `json:"filesAdded30"`
	CurrentBytes  int64         `json:"currentBytes"`
	TrashBytes    int64         `json:"trashBytes"`
	VersionBytes  int64         `json:"versionBytes"` // earlier versions kept
	PreviewBytes  int64         `json:"previewBytes"`
	UsedBytes     int64         `json:"usedBytes"` // what counts against quotas
	ReservedBytes int64         `json:"reservedBytes"`
	SharedDrives  int64         `json:"sharedDrives"`
	Links         int64         `json:"links"`
	OutsideLinks  int64         `json:"outsideLinks"`
	LinksNoEnd    int64         `json:"linksWithoutEnd"`
	Shares        int64         `json:"shares"`
	ByType        []Usage       `json:"byType"`
	People        []PersonUsage `json:"people"` // largest first
	Drives        []DriveUsage  `json:"drives"`
	Growth        []Day         `json:"growth"` // the last 90 days that were measured
	Storage       StorageState  `json:"storage"`
	AuditWaiting  int64         `json:"auditWaiting"` // events not yet in the organization's log
	Scan          ScanState     `json:"scan"`
	Locked        []LockedFile  `json:"locked"` // what the scanner found or could not check, newest first
}

// ScanState is the malware scanning as Drive sees it.
type ScanState struct {
	Required      bool       `json:"required"`   // the organization's rule
	Configured    bool       `json:"configured"` // this server has a scanner
	Reachable     bool       `json:"reachable"`
	Engine        string     `json:"engine"` // the engine and its signatures, as the scanner names them
	Pending       int64      `json:"pending"`
	Infected      int64      `json:"infected"`
	Failed        int64      `json:"failed"`
	Clean         int64      `json:"clean"`
	OldestPending *time.Time `json:"oldestPending"`
}

// LockedFile is a version the scanner found malware in, or could not check.
type LockedFile struct {
	ItemID  uuid.UUID  `json:"itemId"`
	Name    string     `json:"name"`
	Version int32      `json:"version"`
	Size    int64      `json:"size"`
	State   string     `json:"state"`  // infected, failed
	Result  string     `json:"result"` // the malware's name, or too_large
	At      *time.Time `json:"at"`
	Owner   Person     `json:"owner"`
	By      Person     `json:"by"`    // who added this version
	Drive   string     `json:"drive"` // the Shared Drive's name; empty in someone's own drive
	InTrash bool       `json:"inTrash"`
}

// typeOf names a media type's kind for the storage figures.
func typeOf(mime string) string {
	for _, k := range []string{"image", "video", "audio", "pdf", "document", "spreadsheet", "presentation", "archive", "text"} {
		for _, prefix := range Types[k] {
			if strings.HasPrefix(mime, prefix) {
				return k
			}
		}
	}
	return "other"
}

// AdminReport gathers the figures. It reads the database and asks the store whether it answers.
func (s *Service) AdminReport(ctx context.Context) (Report, error) {
	q, now := s.q(), s.now()
	t, err := q.AdminTotals(ctx, db.AdminTotalsParams{Since: now.AddDate(0, 0, -30), Now: now})
	if err != nil {
		return Report{}, err
	}
	r := Report{At: now, Files: t.Files, FilesAdded30: t.FilesAdded, CurrentBytes: t.CurrentBytes, TrashBytes: t.TrashBytes,
		VersionBytes: t.OldVersionBytes, PreviewBytes: t.PreviewBytes, UsedBytes: t.UsedBytes, ReservedBytes: t.ReservedBytes,
		SharedDrives: t.SharedDrives, Links: t.Links, OutsideLinks: t.OutsideLinks, LinksNoEnd: t.LinksWithoutEnd, Shares: t.Shares,
		ByType: []Usage{}, People: []PersonUsage{}, Drives: []DriveUsage{}, Growth: []Day{}}

	mimes, err := q.AdminByMime(ctx)
	if err != nil {
		return Report{}, err
	}
	by := map[string]*Usage{}
	for _, m := range mimes {
		k := typeOf(m.Mime)
		if by[k] == nil {
			by[k] = &Usage{Type: k}
		}
		by[k].Bytes += m.Bytes
		by[k].Files += m.Files
	}
	for _, u := range by {
		r.ByType = append(r.ByType, *u)
	}
	slices.SortFunc(r.ByType, func(a, b Usage) int {
		if a.Bytes != b.Bytes {
			return int(min(max(b.Bytes-a.Bytes, -1), 1))
		}
		return strings.Compare(a.Type, b.Type)
	})

	people, err := q.AdminPeople(ctx, 50)
	if err != nil {
		return Report{}, err
	}
	for _, p := range people {
		u := PersonUsage{Person: s.person(p.ID), UsedBytes: p.UsedBytes + p.ReservedBytes}
		u.QuotaBytes, u.Rule = s.Directory.QuotaRule(p.ID.String())
		if g, ok := strings.CutPrefix(u.Rule, "group:"); ok {
			u.Rule, u.RuleID = "group", g
			if group, found := s.Directory.Group(g); found {
				u.RuleName = group.Name
			}
		} else if who, found := s.Directory.Person(p.ID.String()); found && u.Rule == "department" {
			u.RuleID = who.DepartmentID
		}
		r.People = append(r.People, u)
	}
	drives, err := q.AdminDrives(ctx, now)
	if err != nil {
		return Report{}, err
	}
	for _, d := range drives {
		managers := make([]Person, len(d.Managers))
		for i, m := range d.Managers {
			managers[i] = s.person(m)
		}
		r.Drives = append(r.Drives, DriveUsage{ID: d.ID, Name: d.Name, QuotaBytes: d.QuotaBytes, UsedBytes: d.UsedBytes, Members: d.Members,
			Managers: managers, OutsideLinks: d.OutsideLinks, CreatedAt: d.CreatedAt})
	}
	days, err := q.UsageDays(ctx, pgtype.Date{Time: now.UTC().AddDate(0, 0, -90), Valid: true})
	if err != nil {
		return Report{}, err
	}
	for _, d := range days {
		r.Growth = append(r.Growth, Day{Day: d.Day.Time.Format(time.DateOnly), Bytes: d.Bytes, Files: d.Files})
	}
	waiting, err := q.AuditWaiting(ctx)
	if err != nil {
		return Report{}, err
	}
	r.AuditWaiting = waiting.N

	counts, err := q.ScanCounts(ctx)
	if err != nil {
		return Report{}, err
	}
	r.Scan = ScanState{Required: s.ScanRequired(), Configured: s.Scanner != nil, Pending: counts.Pending, Infected: counts.Infected, Failed: counts.Failed, Clean: counts.Clean}
	if counts.Pending > 0 {
		r.Scan.OldestPending = &counts.OldestPending
	}
	if s.Scanner != nil {
		asking, cancel := context.WithTimeout(ctx, 5*time.Second)
		if v, err := s.Scanner.Version(asking); err == nil {
			r.Scan.Reachable, r.Scan.Engine = true, v
		}
		cancel()
	}
	locked, err := q.Quarantined(ctx, 100)
	if err != nil {
		return Report{}, err
	}
	r.Locked = make([]LockedFile, len(locked))
	for i, l := range locked {
		f := LockedFile{ItemID: l.ItemID, Name: l.Name, Version: l.N, Size: l.Size, State: l.Scan, Result: l.ScanResult, At: l.ScannedAt,
			Owner: s.person(l.OwnerID), By: s.person(l.CreatedBy), InTrash: l.TrashedAt != nil}
		if l.SpaceKind == "shared" {
			f.Drive = l.SpaceName
		}
		r.Locked[i] = f
	}

	endpoint, bucket := s.Store.Where()
	if u, err := url.Parse(endpoint); err == nil {
		r.Storage.Host = u.Host
	}
	r.Storage.Bucket = bucket
	pinging, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	began := time.Now()
	if err := s.Store.Ping(pinging); err == nil {
		r.Storage.Reachable, r.Storage.PingMs = true, time.Since(began).Milliseconds()
	}
	return r, nil
}

// RecordUsage notes today's totals, for the growth Admin shows. Called by the daily upkeep.
func (s *Service) RecordUsage(ctx context.Context) error {
	q, now := s.q(), s.now()
	t, err := q.AdminTotals(ctx, db.AdminTotalsParams{Since: now, Now: now})
	if err != nil {
		return err
	}
	return q.RecordUsage(ctx, db.RecordUsageParams{Day: pgtype.Date{Time: now.UTC().Truncate(24 * time.Hour), Valid: true}, Bytes: t.CurrentBytes + t.TrashBytes + t.OldVersionBytes, Files: t.Files})
}
