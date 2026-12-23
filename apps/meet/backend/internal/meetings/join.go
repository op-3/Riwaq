package meetings

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"riwaq/common/httpx"
	"riwaq/meet/internal/db"
	"riwaq/meet/internal/live"
	"riwaq/meet/internal/policy"
)

// GuestLife is how long a guest pass works. It lets its holder into one meeting and nothing else.
const GuestLife = 12 * time.Hour

// Visitor is who is at a meeting's door: someone signed in to Riwaq, a guest with a pass for this meeting, or
// nobody known yet.
type Visitor struct {
	UserID  *uuid.UUID
	Session string // the session they are signed in with
	Addr    netip.Addr
	Guest   *db.Guest
}

// Door is what the pre-join page needs to know about a meeting, for one visitor.
type Door struct {
	Code          string     `json:"code"`
	MeetingID     string     `json:"meetingId,omitempty"`
	Title         string     `json:"title,omitempty"`
	OrganizerName string     `json:"organizerName,omitempty"`
	StartsAt      *time.Time `json:"startsAt,omitempty"`
	Minutes       int        `json:"minutes,omitempty"`
	TimeZone      string     `json:"timeZone,omitempty"`
	E2EE          bool       `json:"e2ee"`
	// Who the visitor is here: organizer, cohost, member, guest; signed_out when nobody is known.
	As   string `json:"as"`
	Name string `json:"name,omitempty"`
	// State: open (can join now), waiting_room (will wait to be admitted), waiting_host (will wait for a host),
	// sign_in (must sign in, or come as a guest when Guests is set), or refused (Reason says why).
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"` // not_found, cancelled, ended, guests_not_allowed, invited_only, no_access, locked, full, removed
	Guests bool   `json:"guests"`           // a signed-out visitor may come as a guest
	People int    `json:"people"`           // in the meeting now
	// Present names the first people in the meeting, for someone who comes straight in (never a guest, and never
	// someone who has to wait: they don't learn who is inside before they are let in).
	Present []string `json:"present,omitempty"`
	// What people may do in it, for the pre-join page (joining muted, recording possible).
	Settings Settings `json:"settings"`
	// Recording, when this meeting can be recorded at all (the room decides again when someone asks).
	Recording *DoorRecording `json:"recording,omitempty"`
	// Captions: live captions can be turned on in this meeting now (the room decides again when someone asks).
	Captions bool `json:"captions"`
	// Media: the organization's limits on what each page sends, which the page keeps to.
	Media *DoorMedia `json:"media,omitempty"`
}

// DoorMedia is the part of the media policy that is carried out on each person's own device.
type DoorMedia struct {
	CameraHeight  int  `json:"cameraHeight"`
	ScreenHeight  int  `json:"screenHeight"`
	ScreenFPS     int  `json:"screenFps"`
	Simulcast     bool `json:"simulcast"`
	AudioFirst    bool `json:"audioFirst"`
	MaxUploadKbps int  `json:"maxUploadKbps"`
	Noise         bool `json:"noise"`
	Backgrounds   bool `json:"backgrounds"`
}

// DoorRecording is what the room's pages need to offer recording: who may start it, and what the organization's
// rules say about the file.
type DoorRecording struct {
	Hosts  bool   `json:"hosts"`  // hosts and co-hosts may record
	Me     bool   `json:"me"`     // this person may, through a group the organization chose
	Access string `json:"access"` // who can open it: meeting, organizer, organization
	Months int    `json:"months"` // kept for; 0: until deleted
}

// admission is the server's decision for one visitor.
type admission struct {
	who    live.Identity
	wait   bool
	reason string
	state  string
}

func (s *Service) admit(pol policy.Policy, m db.Meeting, invitees []db.Invitee, cohosts []uuid.UUID, v Visitor) admission {
	if m.CancelledAt != nil {
		return admission{reason: "cancelled", state: "refused"}
	}
	switch {
	case v.UserID != nil:
		uid := v.UserID.String()
		if d := s.Directory.MayOpen(App, uid, s.now()); !d.Allowed {
			return admission{reason: "no_access", state: "refused"}
		}
		you, _ := role(m, invitees, *v.UserID)
		p, _ := s.Directory.Person(uid)
		a := admission{who: live.Identity{User: uid, Name: p.Name(), Role: live.RoleMember, Session: v.Session}}
		switch {
		case you == "organizer":
			a.who.Role = live.RoleHost
		case you == "cohost" || containsID(cohosts, *v.UserID):
			a.who.Role = live.RoleCohost
		case you == "none" && m.Access == "invited":
			return admission{reason: "invited_only", state: "refused"}
		}
		// The waiting room applies to people in the organization when the meeting or the policy says so.
		if a.who.Role == live.RoleMember {
			a.wait = pol.OrgWaitingRoom == "always" || pol.OrgWaitingRoom != "never" && m.WaitingRoom == "everyone"
		}
		return a
	case v.Guest != nil && v.Guest.MeetingID == m.ID:
		if m.Access != "invited_and_guests" || !pol.Guests {
			return admission{reason: "guests_not_allowed", state: "refused"}
		}
		return admission{who: live.Identity{GuestID: v.Guest.ID.String(), Name: v.Guest.Name, Role: live.RoleGuest, Guest: true},
			wait: pol.GuestsWait || m.WaitingRoom != "off"}
	default:
		return admission{state: "sign_in"}
	}
}

func containsID(ids []uuid.UUID, id uuid.UUID) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

func (s *Service) byCode(ctx context.Context, q *db.Queries, code string) (db.Meeting, error) {
	c := CleanCode(code)
	if c == "" {
		return db.Meeting{}, ErrNotFound
	}
	m, err := q.GetMeetingByCode(ctx, c)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, ErrNotFound
	}
	return m, err
}

// Door says what happens if the visitor joins the meeting with this code now.
func (s *Service) Door(ctx context.Context, code string, v Visitor) (Door, error) {
	pol, media, err := s.Rules(ctx)
	if err != nil {
		return Door{}, err
	}
	q := s.q()
	m, err := s.byCode(ctx, q, code)
	if errors.Is(err, ErrNotFound) {
		return Door{Code: code, State: "refused", Reason: "not_found"}, nil
	}
	if err != nil {
		return Door{}, err
	}
	invitees, err := q.ListInvitees(ctx, m.ID)
	if err != nil {
		return Door{}, err
	}
	var cohosts []uuid.UUID
	if ses, err := q.LiveSession(ctx, m.ID); err == nil {
		cohosts = ses.Cohosts
	}
	a := s.admit(pol, m, invitees, cohosts, v)
	d := Door{Code: m.Code, State: a.state, Reason: a.reason, Guests: m.Access == "invited_and_guests" && pol.Guests, As: "signed_out"}
	if a.reason == "not_found" || a.reason == "invited_only" && v.UserID == nil {
		return Door{Code: code, State: "refused", Reason: "not_found"}, nil
	}
	// The meeting's name, time and organizer are shown to whoever may come in, or may ask to as a guest: not to
	// someone refused, nor to a visitor who has to sign in first, who may have guessed the code.
	if a.state == "refused" || a.state == "sign_in" && !d.Guests {
		d.E2EE = m.E2ee && a.state == "sign_in" // the page says at once when a browser can't join
		return d, nil
	}
	d.MeetingID, d.Title, d.StartsAt, d.TimeZone, d.E2EE, d.Settings = m.ID.String(), m.Title, m.StartsAt, m.TimeZone, m.E2ee, settingsOf(m.Settings)
	if m.Minutes != nil {
		d.Minutes = int(*m.Minutes)
	}
	if p, ok := s.Directory.Person(m.OrganizerID.String()); ok {
		d.OrganizerName = p.Name()
	}
	d.Media = &DoorMedia{CameraHeight: media.CameraHeight, ScreenHeight: media.ScreenHeight, ScreenFPS: media.ScreenFPS, Simulcast: media.Simulcast,
		AudioFirst: media.AudioFirst, MaxUploadKbps: media.MaxUploadKbps, Noise: media.NoiseReduction, Backgrounds: media.BackgroundsBlur}
	if a.state != "" {
		return d, nil
	}
	d.Name = a.who.Name
	if st := settingsOf(m.Settings); st.Record && pol.Recording && !m.E2ee && s.Rooms != nil && s.Rooms.Recordings.Ready() {
		d.Recording = &DoorRecording{Hosts: pol.Recorders != "groups", Me: pol.MayRecord(s.groups, a.who.User, false),
			Access: pol.RecordingAccess, Months: pol.RecordingMonths}
	}
	d.Captions = settingsOf(m.Settings).Captions && pol.Captions && !m.E2ee && s.Rooms != nil && slices.ContainsFunc(policy.CleanLangs(pol.CaptionLangs), s.Rooms.Captions.Ready) &&
		(pol.CaptionPeople != "members" || !a.who.Guest)
	d.As = map[live.Role]string{live.RoleHost: "organizer", live.RoleCohost: "cohost", live.RoleMember: "member", live.RoleGuest: "guest"}[a.who.Role]
	d.State = "open"
	if a.wait {
		d.State = "waiting_room"
	}
	if s.Rooms != nil {
		if st, ok := s.Rooms.state(m.ID); ok {
			d.People = st.people
			switch {
			case st.ended:
				d.State, d.Reason = "refused", "ended"
			case st.locked && !a.who.Runs():
				d.State, d.Reason = "refused", "locked"
			case pol.MaxPeople > 0 && st.people >= pol.MaxPeople && !a.who.Runs():
				d.State, d.Reason = "refused", "full"
			case !a.wait && !a.who.Runs() && !pol.StartWithoutHost && !st.host:
				d.State = "waiting_host"
			}
			if d.State == "open" && !a.who.Guest {
				d.Present = st.names
			}
		} else if !a.wait && !a.who.Runs() && !pol.StartWithoutHost {
			d.State = "waiting_host"
		}
	}
	return d, nil
}

func hashPass(pass string) []byte {
	h := sha256.Sum256([]byte(pass))
	return h[:]
}

// GuestPass makes a guest pass for one meeting, when its rules let guests in. The pass itself is returned once,
// for the guest's cookie; only its hash is kept.
func (s *Service) GuestPass(ctx context.Context, code, name string) (string, db.Guest, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || len([]rune(name)) > 80 {
		return "", db.Guest{}, httpx.Invalid(map[string]string{"name": "required"})
	}
	pol, _, err := s.Rules(ctx)
	if err != nil {
		return "", db.Guest{}, err
	}
	q := s.q()
	m, err := s.byCode(ctx, q, code)
	if err != nil {
		return "", db.Guest{}, err
	}
	if m.CancelledAt != nil {
		return "", db.Guest{}, errCancelled
	}
	if m.Access != "invited_and_guests" || !pol.Guests {
		return "", db.Guest{}, httpx.E(403, "guests_not_allowed", "This meeting doesn't let guests in.")
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	pass := base64.RawURLEncoding.EncodeToString(b)
	var g db.Guest
	err = s.tx(ctx, func(q *db.Queries) error {
		var err error
		g, err = q.CreateGuest(ctx, db.CreateGuestParams{MeetingID: m.ID, Name: name, PassHash: hashPass(pass), ExpiresAt: s.now().Add(GuestLife)})
		if err != nil {
			return err
		}
		return audit(ctx, q, nil, "guest_pass", &m.ID, m.Title, map[string]any{"guest": name})
	})
	return pass, g, err
}

// GuestFor is the guest a pass belongs to, while it works.
func (s *Service) GuestFor(ctx context.Context, pass string) (*db.Guest, error) {
	if pass == "" || len(pass) > 100 {
		return nil, nil
	}
	g, err := s.q().GuestByPass(ctx, hashPass(pass))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &g, nil
}

// Ticket lets the visitor open the meeting's live connection, after the same decision the door showed. breakout
// asks for one of the meeting's breakout rooms instead, which the meeting's room allows or not.
func (s *Service) Ticket(ctx context.Context, code string, v Visitor, breakout int) (string, error) {
	if s.Rooms == nil {
		return "", httpx.E(503, "unavailable", "Meetings are not available right now.")
	}
	pol, media, err := s.Rules(ctx)
	if err != nil {
		return "", err
	}
	q := s.q()
	m, err := s.byCode(ctx, q, code)
	if err != nil {
		return "", err
	}
	invitees, err := q.ListInvitees(ctx, m.ID)
	if err != nil {
		return "", err
	}
	var cohosts []uuid.UUID
	if ses, err := q.LiveSession(ctx, m.ID); err == nil {
		cohosts = ses.Cohosts
	}
	a := s.admit(pol, m, invitees, cohosts, v)
	switch {
	case a.state == "sign_in":
		return "", httpx.E(401, "sign_in", "Sign in or join as a guest.")
	case a.reason == "invited_only":
		return "", ErrNotFound
	case a.reason != "":
		return "", httpx.E(403, a.reason, "You can't join this meeting.")
	}
	if s.Rooms.GroupOf != nil && v.Addr.IsValid() {
		a.who.Network = s.Rooms.GroupOf(v.Addr, a.who.Guest)
	}
	room := s.Rooms.room(m, pol, media)
	if breakout > 0 {
		child, why := room.Breakout(a.who, breakout)
		if why != "" {
			return "", httpx.E(409, why, "That breakout room isn't open to you.")
		}
		return s.Rooms.Tickets.Issue(child, a.who, false), nil
	}
	return s.Rooms.Tickets.Issue(room, a.who, a.wait), nil
}

// Rooms keeps the live room of every meeting running now, and records their sessions and attendance.
type Rooms struct {
	Service *Service
	Media   live.Media
	Relay   live.Relay
	Tickets *live.Tickets
	Log     *slog.Logger
	// Recordings records meetings; nil or not Ready: recording is not offered.
	Recordings *Recordings
	// Captions is the optional caption service; nil when it is not installed.
	Captions *Captions
	// GroupOf is the media server group an address belongs to (media.Placement).
	GroupOf func(addr netip.Addr, guest bool) string

	mu sync.Mutex
	m  map[uuid.UUID]*liveRoom

	closesAt time.Time // when Meet is off: the end of the notice; only CheckAccess uses it
}

type liveRoom struct {
	s       *Service
	room    *live.Room
	meeting uuid.UUID
	title   string
	e2ee    bool
	// The room's events are written to the database in order by one goroutine, so the room never waits for it.
	work    chan func(context.Context)
	session *db.Session
	rows    map[string]uuid.UUID // participant → attendance row
	people  int
	names   []string        // in the order people came in, by participant: "id\x00name"
	hosts   map[string]bool // the participants who came in as organizer or co-host
	locked  bool
	ended   bool
	smu     sync.Mutex
	used    usage // work goroutine only (monitor.go)
}

type roomState struct {
	people              int
	names               []string
	host, locked, ended bool
}

func (rs *Rooms) state(id uuid.UUID) (roomState, bool) {
	rs.mu.Lock()
	lr := rs.m[id]
	rs.mu.Unlock()
	if lr == nil {
		return roomState{}, false
	}
	lr.smu.Lock()
	defer lr.smu.Unlock()
	names := make([]string, 0, 2)
	for _, n := range lr.names {
		if len(names) == 2 {
			break
		}
		names = append(names, n[strings.IndexByte(n, 0)+1:])
	}
	return roomState{people: lr.people, names: names, host: len(lr.hosts) > 0, locked: lr.locked, ended: lr.ended}, true
}

// ServerLost moves the meetings whose media server stopped answering (media.Placement's Moved).
func (rs *Rooms) ServerLost(rooms []string) {
	rs.mu.Lock()
	type lost struct {
		room  *live.Room
		child string // a breakout room's name, or "" for the meeting's own room
	}
	var hit []lost
	for _, lr := range rs.m {
		for _, name := range rooms {
			if lr.room.ID() == name {
				hit = append(hit, lost{room: lr.room})
			} else if strings.HasPrefix(name, lr.room.ID()+"-b") {
				hit = append(hit, lost{room: lr.room, child: name})
			}
		}
	}
	rs.mu.Unlock()
	for _, h := range hit {
		if h.child == "" {
			h.room.Do(func(r *live.Room) { r.ServerLost() })
		} else {
			h.room.Do(func(r *live.Room) { r.ChildServerLost(h.child) })
		}
	}
}

// End ends a meeting running now for everyone: an administrator ended it, or it was cancelled.
func (rs *Rooms) End(meeting uuid.UUID, why string) bool {
	rs.mu.Lock()
	lr := rs.m[meeting]
	rs.mu.Unlock()
	if lr == nil {
		return false
	}
	lr.room.Do(func(r *live.Room) { r.End("", why) })
	return true
}

// expel closes the connections, in every meeting running now, of people who may no longer be in one.
func (rs *Rooms) expel(why func(live.Identity) string) {
	rs.Tickets.Forget(func(who live.Identity) bool { return why(who) != "" })
	rs.each(func(r *live.Room) { r.Expel(why) })
}

// CaptionsChanged tells the people in open meetings whether captions can be turned on now.
func (rs *Rooms) CaptionsChanged() { rs.each((*live.Room).CaptionsChanged) }

// each does something in every running meeting.
func (rs *Rooms) each(f func(*live.Room)) {
	rs.mu.Lock()
	rooms := make([]*live.Room, 0, len(rs.m))
	for _, lr := range rs.m {
		rooms = append(rooms, lr.room)
	}
	rs.mu.Unlock()
	for _, r := range rooms {
		r.Do(f)
	}
}

// Notice is how long running meetings have left once Meet is turned off or put into maintenance.
const Notice = 5 * time.Minute

// closing warns the running meetings when Meet was turned off, and ends them when the notice is over. Nobody new
// comes in meanwhile: the door is closed at once.
func (rs *Rooms) closing(now time.Time) {
	a, ok := rs.Service.Directory.App(App)
	if !ok || a.State == "on" {
		if !rs.closesAt.IsZero() {
			rs.closesAt = time.Time{}
			rs.each(func(r *live.Room) { r.Closing(time.Time{}) })
		}
		return
	}
	switch {
	case rs.closesAt.IsZero():
		rs.closesAt = now.Add(Notice)
		at := rs.closesAt
		rs.each(func(r *live.Room) { r.Closing(at) })
	case !now.Before(rs.closesAt):
		rs.each(func(r *live.Room) { r.End("", "ended_by_admin") })
	}
}

// SessionsEnded takes the people who came with these sign-in sessions out of their meetings: they signed out, or an
// administrator ended the session. A session that only ran out during a long meeting ends nobody's meeting.
func (rs *Rooms) SessionsEnded(keys []string) {
	rs.expel(func(who live.Identity) string {
		if who.Session != "" && slices.Contains(keys, who.Session) {
			return "signed_out"
		}
		return ""
	})
}

// CheckAccess takes out of running meetings whoever may no longer use Meet (suspended, deleted, access removed), and
// guests once the organization no longer lets guests in. The door already refuses them; this is for who is inside.
func (rs *Rooms) CheckAccess(ctx context.Context) error {
	pol, _, err := rs.Service.Rules(ctx)
	if err != nil {
		return err
	}
	now := rs.Service.now()
	rs.closing(now)
	rs.expel(func(who live.Identity) string {
		if who.Role == live.RoleWatcher {
			// Admin decided about them, and they need no access to Meet of their own; they must still be active.
			if p, ok := rs.Service.Directory.Person(who.User); ok && p.Status == "active" {
				return ""
			}
			return "no_access"
		}
		if who.Guest && pol.Guests || !who.Guest && rs.Service.Directory.HasAccess(App, who.User, now) {
			return ""
		}
		return "no_access"
	})
	return nil
}

// Watch checks access every so often until ctx ends.
func (rs *Rooms) Watch(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := rs.CheckAccess(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "checking who may stay in meetings", "error", err)
			}
		}
	}
}

// Running is every meeting running now, for administrators.
type Running struct {
	MeetingID string    `json:"meetingId"`
	Title     string    `json:"title"`
	Since     time.Time `json:"since"`
	People    int       `json:"people"`
	Waiting   int       `json:"waiting"`
	Locked    bool      `json:"locked"`
	E2EE      bool      `json:"e2ee"`
	Mode      string    `json:"mode"`
	// Who organizes it, and what it uses. Measured, Good and Poor count the people whose page has reported.
	Organizer   string `json:"organizer"`
	OrganizerID string `json:"organizerId"`
	Department  string `json:"departmentId,omitempty"`
	Guests      int    `json:"guests"`
	Server      string `json:"server,omitempty"`
	Recording   bool   `json:"recording"`
	Watched     bool   `json:"watched"`
	Measured    int    `json:"measured"`
	Good        int    `json:"good"`
	Poor        int    `json:"poor"`
	Kbps        int    `json:"kbps"` // what its people send
}

// open is whether the meeting has a room now, from the moment someone may enter it: before its session is recorded.
func (rs *Rooms) open(id uuid.UUID) bool {
	st, ok := rs.state(id)
	return ok && !st.ended
}

// Live is a meeting running now, for lists.
func (rs *Rooms) Live(id uuid.UUID) *LiveView {
	rs.mu.Lock()
	lr := rs.m[id]
	rs.mu.Unlock()
	if lr == nil {
		return nil
	}
	lr.smu.Lock()
	defer lr.smu.Unlock()
	if lr.session == nil {
		return nil
	}
	return &LiveView{Since: lr.session.StartedAt, People: lr.people, Locked: lr.locked}
}

// room is the meeting's live room, made when the first person arrives.
func (rs *Rooms) room(m db.Meeting, pol policy.Policy, media policy.Media) *live.Room {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if rs.m == nil {
		rs.m = map[uuid.UUID]*liveRoom{}
	}
	if lr := rs.m[m.ID]; lr != nil {
		return lr.room
	}
	lr := &liveRoom{s: rs.Service, meeting: m.ID, title: m.Title, e2ee: m.E2ee, work: make(chan func(context.Context), 1024), rows: map[string]uuid.UUID{}, hosts: map[string]bool{}}
	mp, hp := media.Live(settingsOf(m.Settings).Mode)
	set := settingsOf(m.Settings)
	cfg := live.Config{ID: uuid.NewString(), Meeting: m.ID.String(), Organizer: m.OrganizerID.String(), Chosen: mp.Default, E2EE: m.E2ee, Policy: mp, Host: hp,
		GuestsNoChat: !pol.GuestChat, GuestsNoShare: !pol.GuestShare,
		Rules: live.Rules{Share: set.Share, Chat: set.Chat, Reactions: set.Reactions, Unmute: true},
		Media: rs.Media, Relay: rs.Relay, Grace: 30 * time.Second, MaxPeople: pol.MaxPeople,
		MaxDuration: time.Duration(pol.MaxMinutes) * time.Minute, StartWithoutHost: pol.StartWithoutHost, Events: lr, Log: rs.Log}
	if set.Record && pol.Recording && !m.E2ee && rs.Recordings.Ready() {
		cfg.Recorder = &recorder{rs: rs.Recordings, lr: lr, owner: m.OrganizerID}
		groups := rs.Service.groups
		cfg.MayRecord = func(who live.Identity) bool { return pol.MayRecord(groups, who.User, who.Runs()) }
	}
	if set.Captions && pol.Captions && !m.E2ee && rs.Captions != nil {
		cfg.Captioner, cfg.CaptionLangs = rs.Captions, policy.CleanLangs(pol.CaptionLangs)
		if pol.CaptionPeople == "members" {
			cfg.MayCaption = func(who live.Identity) bool { return !who.Guest }
		}
	}
	cfg.Closed = func() {
		lr.do(func(ctx context.Context) { rs.Service.endSession(ctx, lr, nil, "empty") })
		close(lr.work)
		rs.mu.Lock()
		if rs.m[m.ID] == lr {
			delete(rs.m, m.ID)
		}
		rs.mu.Unlock()
	}
	lr.room = live.NewRoom(cfg)
	rs.m[m.ID] = lr
	go lr.run()
	return lr.room
}

func (lr *liveRoom) do(f func(context.Context)) {
	select {
	case lr.work <- f:
	default:
		// Never block the room: a database that is that far behind loses this attendance detail, and says so.
		slog.Warn("attendance not recorded: the database is behind", "meeting", lr.meeting)
	}
}

func (lr *liveRoom) run() {
	for f := range lr.work {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		f(ctx)
		cancel()
	}
}

// The room's events (live.Events), called from the room's goroutine.

func (lr *liveRoom) Joined(p *live.Peer) {
	lr.smu.Lock()
	lr.people++
	lr.names = append(lr.names, p.Visit()+"\x00"+p.Who.Name)
	if p.Who.Runs() {
		lr.hosts[p.Visit()] = true
	}
	n := lr.people
	lr.smu.Unlock()
	who := p.Who
	id := p.Visit()
	lr.do(func(ctx context.Context) {
		s := lr.s
		if err := s.startSession(ctx, lr); err != nil {
			slog.ErrorContext(ctx, "starting a session", "meeting", lr.meeting, "error", err)
			return
		}
		q := s.q()
		p := db.JoinParams{SessionID: lr.session.ID, Name: who.Name, Role: string(who.Role)}
		if who.User != "" {
			p.UserID = ptr(uuid.MustParse(who.User))
		}
		if who.GuestID != "" {
			p.GuestID = ptr(uuid.MustParse(who.GuestID))
		}
		row, err := q.Join(ctx, p)
		if err != nil {
			slog.ErrorContext(ctx, "recording attendance", "meeting", lr.meeting, "error", err)
			return
		}
		lr.rows[id] = row
		_ = q.SetPeak(ctx, db.SetPeakParams{ID: lr.session.ID, Peak: int32(n)})
	})
}

func (lr *liveRoom) Left(p *live.Peer, reason string) {
	lr.smu.Lock()
	lr.people--
	lr.names = slices.DeleteFunc(lr.names, func(n string) bool { return strings.HasPrefix(n, p.Visit()+"\x00") })
	delete(lr.hosts, p.Visit())
	lr.smu.Unlock()
	id := p.Visit()
	lr.do(func(ctx context.Context) {
		s := lr.s
		if row, ok := lr.rows[id]; ok {
			delete(lr.rows, id)
			if err := s.q().Leave(ctx, db.LeaveParams{ID: row, LeftReason: &reason}); err != nil {
				slog.ErrorContext(ctx, "recording attendance", "meeting", lr.meeting, "error", err)
			}
		}
	})
}

func (lr *liveRoom) Locked(on bool) {
	lr.smu.Lock()
	lr.locked = on
	lr.smu.Unlock()
	lr.do(func(ctx context.Context) {
		if s := lr.s; lr.session != nil {
			_ = s.q().SetLocked(ctx, db.SetLockedParams{ID: lr.session.ID, Locked: on})
			_ = audit(ctx, s.q(), nil, map[bool]string{true: "meeting_locked", false: "meeting_unlocked"}[on], &lr.meeting, lr.title, nil)
		}
	})
}

func (lr *liveRoom) Cohosts(users []string) {
	lr.do(func(ctx context.Context) {
		if s := lr.s; lr.session != nil {
			ids := make([]uuid.UUID, 0, len(users))
			for _, u := range users {
				if id, err := uuid.Parse(u); err == nil {
					ids = append(ids, id)
				}
			}
			_ = s.q().SetCohosts(ctx, db.SetCohostsParams{ID: lr.session.ID, Cohosts: ids})
		}
	})
}

func (lr *liveRoom) Said(p *live.Peer, text string, at time.Time) {
	who := p.Who
	lr.do(func(ctx context.Context) {
		if lr.session == nil {
			return
		}
		row := db.AddChatParams{SessionID: lr.session.ID, Name: who.Name, Text: text, SentAt: at}
		if id, err := uuid.Parse(who.User); err == nil {
			row.UserID = &id
		}
		if id, err := uuid.Parse(who.GuestID); err == nil {
			row.GuestID = &id
		}
		if err := lr.s.q().AddChat(ctx, row); err != nil {
			slog.ErrorContext(ctx, "keeping a chat message", "meeting", lr.meeting, "error", err)
		}
	})
}

func (lr *liveRoom) Ended(by, why string) {
	lr.smu.Lock()
	lr.ended = true
	lr.smu.Unlock()
	lr.do(func(ctx context.Context) {
		if s := lr.s; true {
			var actor *uuid.UUID
			if id, err := uuid.Parse(by); err == nil {
				actor = &id
			}
			s.endSession(ctx, lr, actor, why)
		}
	})
}

func (s *Service) startSession(ctx context.Context, lr *liveRoom) error {
	if lr.session != nil {
		return nil
	}
	q := s.q()
	ses, err := q.StartSession(ctx, db.StartSessionParams{MeetingID: lr.meeting, E2ee: lr.e2ee})
	if errors.Is(err, pgx.ErrNoRows) {
		ses, err = q.LiveSession(ctx, lr.meeting) // an open one from before: carry on with it
	}
	if err != nil {
		return err
	}
	lr.smu.Lock()
	lr.session = &ses
	lr.smu.Unlock()
	lr.flushNotes(ctx)
	return audit(ctx, q, nil, "meeting_started", &lr.meeting, lr.title, map[string]any{"session": ses.ID, "e2ee": lr.e2ee})
}

func (s *Service) endSession(ctx context.Context, lr *liveRoom, by *uuid.UUID, why string) {
	if lr.session == nil || lr.session.EndedAt != nil {
		return
	}
	q := s.q()
	lr.saveUsage(ctx)
	if err := q.EndSession(ctx, db.EndSessionParams{ID: lr.session.ID, EndedBy: by, EndedReason: &why}); err != nil {
		slog.ErrorContext(ctx, "ending a session", "meeting", lr.meeting, "error", err)
		return
	}
	now := s.now()
	lr.session.EndedAt = &now
	_ = audit(ctx, q, by, "meeting_ended", &lr.meeting, lr.title, map[string]any{"session": lr.session.ID, "reason": why})
}

// Recover closes what a restart left open: nobody is in any meeting after one.
func (s *Service) Recover(ctx context.Context) error {
	q := s.q()
	n, err := q.EndOpenSessions(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		slog.InfoContext(ctx, "meetings that were running when Meet stopped have ended", "sessions", n)
	}
	return q.CloseOpenAttendance(ctx)
}
