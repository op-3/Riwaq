// Package updates finds Riwaq's releases on GitHub, shows them, and asks the Agent to install one. Admin checks
// each manifest's signature to show only authentic releases; the Agent checks it again before it changes anything.
// Nothing about this installation is sent to GitHub: the requests carry no identifier, version or data.
package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"riwaq/admin/internal/agent"
	"riwaq/admin/internal/audit"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/agent/release"
	"riwaq/common/httpx"
)

var repoForm = regexp.MustCompile(`^[A-Za-z0-9-]{1,39}/[A-Za-z0-9._-]{1,100}$`)

type Config struct {
	Repository string // owner/name of the GitHub repository that publishes Riwaq; empty: not configured
	API        string // https://api.github.com
	Keys       []release.Key
	Upload     string // run/upload: where Admin leaves manifests and packages for the Agent
	Every      time.Duration
	Arch       string // the server's processor architecture, as Go names it; default: this binary's
}

type Service struct {
	pool  *pgxpool.Pool
	agent *agent.Client
	cfg   Config
	http  *http.Client
	now   func() time.Time
	parts sync.Mutex // one part of an offline package at a time, so two requests can't interleave their bytes
}

func New(pool *pgxpool.Pool, c *agent.Client, cfg Config) *Service {
	if cfg.API == "" {
		cfg.API = "https://api.github.com"
	}
	if cfg.Every == 0 {
		cfg.Every = 6 * time.Hour
	}
	if cfg.Arch == "" {
		cfg.Arch = runtime.GOARCH
	}
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		// Release files are served from GitHub's storage after a redirect; only HTTPS is followed.
		if len(via) > 5 || (req.URL.Scheme != "https" && via[0].URL.Scheme == "https") {
			return errors.New("refused redirect")
		}
		return nil
	}}
	return &Service{pool: pool, agent: c, cfg: cfg, http: client, now: time.Now}
}

// Configured says whether a release repository is set.
// at is the time of a check, by the service's clock, which the tests set.
func (s *Service) at() *time.Time { t := s.now().UTC(); return &t }

func (s *Service) Configured() bool { return repoForm.MatchString(s.cfg.Repository) }

type ghRelease struct {
	Tag        string    `json:"tag_name"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	Published  time.Time `json:"published_at"`
	Assets     []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
		Size int64  `json:"size"`
	} `json:"assets"`
}

// ErrThrottled is returned when a check was asked for too soon after the last one.
var ErrThrottled = httpx.E(http.StatusTooManyRequests, "too_soon", "Riwaq checked a moment ago. Try again in a minute.")

// Check asks GitHub for the releases. A conditional request costs nothing when nothing changed; a limit GitHub
// sets is respected until it lifts. Riwaq keeps working whatever happens here.
func (s *Service) Check(ctx context.Context) error {
	q := db.New(s.pool)
	st, err := q.UpdateSettings(ctx)
	if err != nil {
		return err
	}
	if !s.Configured() {
		return q.RecordCheck(ctx, db.RecordCheckParams{CheckedAt: s.at(), CheckState: "unconfigured", Etag: ""})
	}
	if !st.Look { // turned off: nothing leaves the server
		return q.RecordCheck(ctx, db.RecordCheckParams{CheckedAt: s.at(), CheckState: "off", Etag: st.Etag})
	}
	if st.RetryAfter != nil && s.now().Before(*st.RetryAfter) {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.API+"/repos/"+s.cfg.Repository+"/releases?per_page=30", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "riwaq-update-check")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if st.Etag != "" {
		req.Header.Set("If-None-Match", st.Etag)
	}
	res, err := s.http.Do(req)
	if err != nil {
		slog.InfoContext(ctx, "GitHub can't be reached for updates", "error", err)
		retry := s.now().Add(time.Hour)
		return q.RecordCheck(ctx, db.RecordCheckParams{CheckedAt: s.at(), CheckState: "offline", Etag: st.Etag, RetryAfter: &retry})
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotModified:
		return q.RecordCheck(ctx, db.RecordCheckParams{CheckedAt: s.at(), CheckState: "ok", Etag: st.Etag})
	case res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusTooManyRequests:
		retry := s.now().Add(time.Hour)
		if v, err := strconv.ParseInt(res.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil && res.Header.Get("X-RateLimit-Remaining") == "0" {
			retry = time.Unix(v, 0)
		} else if v, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil {
			retry = s.now().Add(time.Duration(v) * time.Second)
		}
		return q.RecordCheck(ctx, db.RecordCheckParams{CheckedAt: s.at(), CheckState: "rate_limited", Etag: st.Etag, RetryAfter: &retry})
	case res.StatusCode != http.StatusOK:
		slog.WarnContext(ctx, "GitHub answered the update check", "status", res.StatusCode)
		retry := s.now().Add(time.Hour)
		return q.RecordCheck(ctx, db.RecordCheckParams{CheckedAt: s.at(), CheckState: "failed", Etag: st.Etag, RetryAfter: &retry})
	}
	var list []ghRelease
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&list); err != nil {
		return q.RecordCheck(ctx, db.RecordCheckParams{CheckedAt: s.at(), CheckState: "failed", Etag: ""})
	}
	etag := res.Header.Get("ETag")
	for _, r := range list {
		if err := s.take(ctx, q, r); err != nil {
			slog.WarnContext(ctx, "a release could not be read", "tag", r.Tag, "error", err)
			etag = "" // GitHub would answer "not modified" next time, and this release would never be read
		}
	}
	return q.RecordCheck(ctx, db.RecordCheckParams{CheckedAt: s.at(), CheckState: "ok", Etag: etag})
}

// take downloads and checks the manifest of one release, once.
func (s *Service) take(ctx context.Context, q *db.Queries, r ghRelease) error {
	version := strings.TrimPrefix(r.Tag, "v")
	if r.Draft || !release.ValidVersion(version) || "v"+version != r.Tag {
		return nil
	}
	if done, err := q.HasRelease(ctx, version); err != nil || done {
		return err
	}
	channel := "stable"
	if r.Prerelease {
		channel = "candidate"
	}
	var manifestURL, sigURL string
	manifestName, sigName := release.Assets(s.cfg.Arch)
	for _, a := range r.Assets {
		switch a.Name {
		case manifestName:
			manifestURL = a.URL
		case sigName:
			sigURL = a.URL
		}
	}
	p := db.PutReleaseParams{Version: version, Tag: r.Tag, Channel: channel, Published: r.Published}
	if manifestURL == "" || sigURL == "" {
		p.Problem = "unsigned"
		return q.PutRelease(ctx, p)
	}
	body, err := s.download(ctx, manifestURL, release.MaxManifest)
	if err != nil {
		return err
	}
	sig, err := s.download(ctx, sigURL, 4096)
	if err != nil {
		return err
	}
	p.Manifest, p.Signature = body, sig
	m, err := release.Verify(body, sig, s.cfg.Keys, s.now())
	switch {
	case err != nil:
		p.Problem = "not_authentic"
		slog.WarnContext(ctx, "a release on GitHub is not authentic and is ignored", "tag", r.Tag, "error", err)
	case m.Version != version:
		p.Problem = "not_authentic"
	default:
		p.Verified, p.Channel, p.Published = true, m.Channel, m.Published
	}
	return q.PutRelease(ctx, p)
}

func (s *Service) download(ctx context.Context, raw string, limit int64) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return nil, errors.New("updates: refused asset address")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "riwaq-update-check")
	req.Header.Set("Accept", "application/octet-stream")
	res, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("updates: asset answered %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errors.New("updates: asset too large")
	}
	return b, nil
}

// Run checks for releases regularly and starts planned and automatic updates when their time comes.
func (s *Service) Run(ctx context.Context) {
	next := s.now()
	for {
		if !s.now().Before(next) {
			if err := s.Check(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "update check failed", "error", err)
			}
			// Spread over an hour so that installations do not all ask at once.
			next = s.now().Add(s.cfg.Every + time.Duration(rand.Int64N(int64(time.Hour))))
		}
		if err := s.due(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "a planned update could not start", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

// Release is one release as the Updates page shows it.
type Release struct {
	Version      string                    `json:"version"`
	Channel      string                    `json:"channel"`
	Published    time.Time                 `json:"published"`
	Verified     bool                      `json:"verified"`
	Problem      string                    `json:"problem,omitempty"` // unsigned, not_authentic, upgrade_path, older_version, same_version
	Notes        map[string][]release.Note `json:"notes,omitempty"`
	Changes      []Change                  `json:"changes,omitempty"`
	Download     int64                     `json:"download"` // bytes of images not yet on this server
	Requirements *release.Requirements     `json:"requirements,omitempty"`
	Recovery     string                    `json:"recovery,omitempty"`
	UpgradeFrom  string                    `json:"upgradeFrom,omitempty"`
	Migrations   bool                      `json:"migrations"`
}

// Change is a component that changes with a release.
type Change struct {
	Component string `json:"component"`
	From      string `json:"from"`
	To        string `json:"to"`
}

type View struct {
	Configured bool   `json:"configured"`
	Repository string `json:"repository,omitempty"`
	Check      struct {
		State      string     `json:"state"`
		At         *time.Time `json:"at"`
		RetryAfter *time.Time `json:"retryAfter"`
	} `json:"check"`
	Agent     agent.Connection `json:"agent"`
	Installed *agent.Installed `json:"installed"`
	Latest    *Release         `json:"latest"`
	Releases  []Release        `json:"releases"`
	Settings  Settings         `json:"settings"`
	Planned   *Planned         `json:"planned"`
	Running   *agent.Operation `json:"running"`
}

type Settings struct {
	Channel     string `json:"channel"`
	Automatic   bool   `json:"automatic"`
	WindowDay   int    `json:"windowDay"`
	WindowAt    string `json:"windowAt"`
	WindowHours int    `json:"windowHours"`
	// Look is whether Admin asks GitHub for new releases. Left out of a change, it stays as it is.
	Look *bool `json:"look,omitempty"`
}

type Planned struct {
	Version string    `json:"version"`
	At      time.Time `json:"at"`
}

func whole(a *authz.Actor, action authz.Action) error {
	if r, err := a.Can("updates", action); err != nil {
		return err
	} else if !r.All {
		return httpx.ErrForbidden
	}
	return nil
}

// View is the Updates section.
func (s *Service) View(ctx context.Context, a *authz.Actor) (View, error) {
	if err := whole(a, authz.View); err != nil {
		return View{}, err
	}
	return s.view(ctx)
}

// Newer is the newest verified release that this installation can move to, on its channel, or "" when there is
// none or the installed release is not known.
func (s *Service) Newer(ctx context.Context) (string, error) {
	v, err := s.view(ctx)
	if err != nil || v.Installed == nil || v.Latest == nil || release.Compare(v.Latest.Version, v.Installed.Version) <= 0 {
		return "", err
	}
	return v.Latest.Version, nil
}

func (s *Service) view(ctx context.Context) (View, error) {
	q := db.New(s.pool)
	st, err := q.UpdateSettings(ctx)
	if err != nil {
		return View{}, err
	}
	out := View{Configured: s.Configured(), Repository: s.cfg.Repository, Releases: []Release{}}
	out.Check.State, out.Check.At, out.Check.RetryAfter = st.CheckState, st.CheckedAt, st.RetryAfter
	out.Settings = Settings{st.Channel, st.Automatic, int(st.WindowDay), st.WindowAt, int(st.WindowHours), &st.Look}
	if st.PlannedVersion != nil && st.PlannedAt != nil {
		out.Planned = &Planned{*st.PlannedVersion, *st.PlannedAt}
	}
	status, err := s.agent.Status(ctx)
	switch {
	case errors.Is(err, agent.ErrAbsent):
		out.Agent.State = "absent"
	case err != nil:
		out.Agent.State = "unreachable"
	default:
		out.Agent = agent.Connection{State: "connected", Version: status.Version, Name: status.Name, StartedAt: &status.StartedAt}
		out.Installed, out.Running = status.Release, status.Running
	}
	list, err := q.ListReleases(ctx)
	if err != nil {
		return View{}, err
	}
	for _, r := range list {
		v := s.describe(r.Version, r.Channel, r.Published, r.Verified, r.Problem, r.Manifest, r.Signature, out.Installed)
		if v.Channel == "candidate" && st.Channel == "stable" {
			continue
		}
		out.Releases = append(out.Releases, v)
	}
	// Newest version first: a fix for an older line can be published after a newer release.
	slices.SortFunc(out.Releases, func(a, b Release) int { return release.Compare(b.Version, a.Version) })
	for _, v := range out.Releases {
		if v.Problem == "" {
			out.Latest = &v
			break
		}
	}
	return out, nil
}

func (s *Service) describe(version, channel string, published time.Time, verified bool, problem string, body, sig []byte, installed *agent.Installed) Release {
	v := Release{Version: version, Channel: channel, Published: published, Verified: verified, Problem: problem}
	if !verified {
		return v
	}
	m, err := release.Verify(body, sig, s.cfg.Keys, s.now())
	if err != nil {
		v.Verified, v.Problem = false, "not_authentic"
		return v
	}
	v.Notes, v.Requirements, v.Recovery, v.UpgradeFrom = m.Notes, &m.Requirements, m.Recovery, m.UpgradeFrom
	if installed == nil || !release.ValidVersion(installed.Version) {
		v.Problem = "installed_unknown"
		return v
	}
	var r *release.Refused
	if err := m.CanUpdate(installed.Version); errors.As(err, &r) {
		v.Problem = r.Code
	}
	for _, name := range slices.Sorted(mapKeys(m.Components)) {
		c := m.Components[name]
		cur, ok := installed.Components[name]
		if ok && cur.ID == c.ID {
			continue
		}
		if !ok && name != "admin" && name != "agent" && name != "keycloak" && name != "portal" {
			continue // a product not installed here
		}
		v.Changes = append(v.Changes, Change{Component: name, From: cur.Version, To: c.Version})
		v.Download += c.Size
		v.Migrations = v.Migrations || c.Migrations != nil
	}
	return v
}

func mapKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// CheckNow checks at once, at most once a minute.
func (s *Service) CheckNow(ctx context.Context, a *authz.Actor) error {
	if err := whole(a, authz.View); err != nil {
		return err
	}
	q := db.New(s.pool)
	st, err := q.UpdateSettings(ctx)
	if err != nil {
		return err
	}
	if st.CheckedAt != nil && s.now().Sub(*st.CheckedAt) < time.Minute {
		return ErrThrottled
	}
	if st.CheckState == "rate_limited" && st.RetryAfter != nil && s.now().Before(*st.RetryAfter) {
		return httpx.E(http.StatusTooManyRequests, "rate_limited", "GitHub limits how often this server may ask. Riwaq asks again when the limit lifts.")
	}
	// A check asked for by a person also retries after a connection failure.
	if st.CheckState == "offline" || st.CheckState == "failed" {
		if err := q.RecordCheck(ctx, db.RecordCheckParams{CheckedAt: s.at(), CheckState: st.CheckState, Etag: st.Etag}); err != nil {
			return err
		}
	}
	return s.Check(ctx)
}

// stage leaves a verified manifest where the Agent reads it.
func (s *Service) stage(r db.Release) error {
	dir := filepath.Join(s.cfg.Upload, "release")
	if err := os.MkdirAll(dir, 0o770); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, r.Version+".json"), r.Manifest, 0o640); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, r.Version+".json.sig"), r.Signature, 0o640)
}

func (s *Service) record(ctx context.Context, a *authz.Actor, action, version string, op agent.Operation, err error, extra map[string]any) error {
	e := audit.Event{Action: action, Type: "update", ResourceID: version, Resource: version, Context: map[string]any{}}
	for k, v := range extra {
		e.Context[k] = v
	}
	if op.ID != "" {
		e.Context["operation"] = op.ID
	}
	var refused *httpx.Error
	if errors.As(err, &refused) {
		e.Outcome, e.Context["reason"] = "failed", refused.Code
	} else if err != nil {
		e.Outcome = "failed"
	}
	if werr := audit.Write(ctx, db.New(s.pool), a, e); werr != nil {
		return werr
	}
	return err
}

// Apply asks the Agent to update to a release now.
func (s *Service) Apply(ctx context.Context, a *authz.Actor, version string, key uuid.UUID) (agent.Operation, error) {
	if err := whole(a, authz.Change); err != nil {
		return agent.Operation{}, err
	}
	if key == uuid.Nil {
		return agent.Operation{}, httpx.Invalid(map[string]string{"key": "required"})
	}
	op, err := s.start(ctx, version, key, agent.Actor{ID: a.ID.String(), Name: a.Name})
	return op, s.record(ctx, a, "update.apply", version, op, err, nil)
}

func (s *Service) start(ctx context.Context, version string, key uuid.UUID, by agent.Actor) (agent.Operation, error) {
	if !release.ValidVersion(version) {
		return agent.Operation{}, httpx.ErrNotFound
	}
	r, err := db.New(s.pool).GetRelease(ctx, version)
	if errors.Is(err, pgx.ErrNoRows) {
		// It may be a release imported from an offline package, which only the Agent knows.
		return s.agent.Start(ctx, "update.apply", map[string]string{"version": version}, key, by)
	} else if err != nil {
		return agent.Operation{}, err
	}
	if !r.Verified {
		return agent.Operation{}, httpx.E(http.StatusUnprocessableEntity, "not_authentic", "This release is not signed by a key this installation trusts.")
	}
	if err := s.stage(r); err != nil {
		return agent.Operation{}, err
	}
	return s.agent.Start(ctx, "update.apply", map[string]string{"version": version}, key, by)
}

// Plan sets an update for a later time; nil version cancels the plan.
func (s *Service) Plan(ctx context.Context, a *authz.Actor, version string, at time.Time) error {
	if err := whole(a, authz.Change); err != nil {
		return err
	}
	q := db.New(s.pool)
	if version == "" {
		return s.record(ctx, a, "update.plan.cancel", "", agent.Operation{}, q.PlanUpdate(ctx, db.PlanUpdateParams{}), nil)
	}
	if !release.ValidVersion(version) {
		return httpx.ErrNotFound
	}
	if at.Before(s.now().Add(-time.Minute)) || at.After(s.now().AddDate(0, 3, 0)) {
		return httpx.Invalid(map[string]string{"at": "range"})
	}
	key := uuid.New()
	err := q.PlanUpdate(ctx, db.PlanUpdateParams{PlannedVersion: &version, PlannedAt: &at, PlannedBy: &a.ID, PlannedKey: &key})
	return s.record(ctx, a, "update.plan", version, agent.Operation{}, err, map[string]any{"at": at})
}

// PutSettings changes the channel, automatic installation and the maintenance window.
func (s *Service) PutSettings(ctx context.Context, a *authz.Actor, in Settings) error {
	if err := whole(a, authz.Change); err != nil {
		return err
	}
	bad := map[string]string{}
	if in.Channel != "stable" && in.Channel != "candidate" {
		bad["channel"] = "invalid"
	}
	if in.WindowDay < 0 || in.WindowDay > 7 {
		bad["windowDay"] = "invalid"
	}
	if !regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`).MatchString(in.WindowAt) {
		bad["windowAt"] = "invalid"
	}
	if in.WindowHours < 1 || in.WindowHours > 12 {
		bad["windowHours"] = "invalid"
	}
	if len(bad) > 0 {
		return httpx.Invalid(bad)
	}
	err := db.New(s.pool).PutUpdateSettings(ctx, db.PutUpdateSettingsParams{Channel: in.Channel, Automatic: in.Automatic, WindowDay: int16(in.WindowDay), WindowAt: in.WindowAt, WindowHours: int16(in.WindowHours), Look: in.Look})
	extra := map[string]any{"channel": in.Channel, "automatic": in.Automatic}
	if in.Look != nil {
		extra["look"] = *in.Look
	}
	return s.record(ctx, a, "update.settings", "settings", agent.Operation{}, err, extra)
}

// due starts a planned update whose time has come, and, when automatic installation is on, the latest compatible
// release inside the maintenance window. Both go through the same checks in the Agent as a click on Update.
func (s *Service) due(ctx context.Context) error {
	q := db.New(s.pool)
	st, err := q.UpdateSettings(ctx)
	if err != nil {
		return err
	}
	if st.PlannedVersion != nil && st.PlannedAt != nil && st.PlannedKey != nil && !s.now().Before(*st.PlannedAt) {
		by := agent.Actor{ID: "schedule", Name: "Planned update"}
		if st.PlannedBy != nil {
			by.ID = st.PlannedBy.String()
		}
		op, err := s.start(ctx, *st.PlannedVersion, *st.PlannedKey, by)
		if err == nil || !isBusy(err) {
			_ = q.PlanUpdate(ctx, db.PlanUpdateParams{})
			_ = audit.Write(ctx, q, nil, audit.Event{Action: "update.apply", Type: "update", ResourceID: *st.PlannedVersion, Resource: *st.PlannedVersion,
				Outcome: outcome(err), Context: map[string]any{"operation": op.ID, "planned": true}})
		}
		return err
	}
	if !st.Automatic || !s.inWindow(st, s.zone(ctx)) {
		return nil
	}
	view, err := s.view(ctx)
	if err != nil || view.Latest == nil || view.Running != nil {
		return err
	}
	key := uuid.NewSHA1(uuid.NameSpaceURL, []byte("riwaq-automatic-update/"+view.Latest.Version))
	op, err := s.start(ctx, view.Latest.Version, key, agent.Actor{ID: "automatic", Name: "Automatic update"})
	if err != nil && isBusy(err) {
		return nil
	}
	if op.State == "waiting" || op.State == "running" {
		_ = audit.Write(ctx, q, nil, audit.Event{Action: "update.apply", Type: "update", ResourceID: view.Latest.Version, Resource: view.Latest.Version,
			Outcome: outcome(err), Context: map[string]any{"operation": op.ID, "automatic": true}})
	}
	return err
}

func outcome(err error) string {
	if err != nil {
		return "failed"
	}
	return "ok"
}

func isBusy(err error) bool {
	var e *httpx.Error
	return errors.As(err, &e) && e.Code == "agent_busy"
}

// zone is the organization's time zone, in which the maintenance window is set. UTC if it has none or it is unknown.
func (s *Service) zone(ctx context.Context) *time.Location {
	name, err := db.New(s.pool).OrganizationTimeZone(ctx)
	if err != nil {
		return time.UTC
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return loc
}

func (s *Service) inWindow(st db.UpdateSetting, loc *time.Location) bool {
	now := s.now().In(loc)
	var h, m int
	fmt.Sscanf(st.WindowAt, "%d:%d", &h, &m)
	for back := 0; back <= 1; back++ {
		day := now.AddDate(0, 0, -back)
		start := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, loc)
		if (st.WindowDay == 7 || int(start.Weekday()) == int(st.WindowDay)) && !now.Before(start) && now.Before(start.Add(time.Duration(st.WindowHours)*time.Hour)) {
			return true
		}
	}
	return false
}
