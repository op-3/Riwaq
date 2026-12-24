// Package directory keeps a product's own copy of Admin's directory: people, groups, departments, apps and who may
// open them. It reads Admin's change feed (GET /internal/v1/directory/changes), keeps what it read in
// the product's own database, and answers from memory. When Admin is down the product goes on deciding from its
// copy; a change made in Admin reaches it within seconds once Admin is back.
//
// The access rule is the one Admin's view app_people states, applied here: a person's own entry decides while its
// time has not run out; otherwise any allowing group that counts the person as a member lets them in. A group
// counts its chosen members, everybody (kind everyone) or a department's people (kind department), and the
// members of the groups inside it.
package directory

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"
)

type Person struct {
	ID           string `json:"id"`
	Email        string `json:"email"`
	FirstName    string `json:"firstName"`
	LastName     string `json:"lastName"`
	JobTitle     string `json:"jobTitle"`
	Status       string `json:"status"` // invited, active, suspended, deleted
	DepartmentID string `json:"departmentId"`
	Lang         string `json:"lang"`
	QuotaBytes   *int64 `json:"quotaBytes"`
	PhotoVersion int    `json:"photoVersion"`
}

// Name is how people are shown.
func (p Person) Name() string {
	switch {
	case p.FirstName != "" && p.LastName != "":
		return p.FirstName + " " + p.LastName
	case p.FirstName != "":
		return p.FirstName
	default:
		return p.LastName
	}
}

type Group struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Kind         string `json:"kind"` // manual, everyone, department
	ParentID     string `json:"parentId"`
	DepartmentID string `json:"departmentId"`
	QuotaBytes   *int64 `json:"quotaBytes"`
}

type Department struct {
	ID         string `json:"id"`
	NameEn     string `json:"nameEn"`
	NameAr     string `json:"nameAr"`
	ParentID   string `json:"parentId"`
	ManagerID  string `json:"managerId"`
	QuotaBytes *int64 `json:"quotaBytes"`
}

type App struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	State   string `json:"state"` // on, off, maintenance
	Core    bool   `json:"core"`
	URL     string `json:"url"`     // the path in the single-domain layout
	Address string `json:"address"` // the full address, when the installation knows it
}

// Link is where the app is opened: its own address in the subdomain layout, its path on the shared domain otherwise.
func (a App) Link() string {
	if a.Address != "" {
		return strings.TrimRight(a.Address, "/") + "/"
	}
	return a.URL
}

type Organization struct {
	NameEn      string `json:"nameEn"`
	NameAr      string `json:"nameAr"`
	DefaultLang string `json:"defaultLang"`
	TimeZone    string `json:"timeZone"`
	QuotaBytes  *int64 `json:"quotaBytes"`
	// Drive's link policies. Until the organization allows them, links for people outside are refused; the most
	// days a link may run, 0 for no limit.
	DriveOutsideLinks bool `json:"driveOutsideLinks"`
	DriveLinkDays     int  `json:"driveLinkDays"`
	// Drive's other rules, from Admin's Drive pages. Zero until Admin has sent them: Drive then keeps its own settings.
	DriveLinkPassword      bool     `json:"driveLinkPassword"` // links for people outside need a password
	DriveLinkDownload      *bool    `json:"driveLinkDownload"` // links may let visitors download; none: yes
	DriveMaxFileBytes      *int64   `json:"driveMaxFileBytes"`
	DriveBlockedExtensions []string `json:"driveBlockedExtensions"`
	DriveTrashDays         int      `json:"driveTrashDays"`
	DriveVersionsKept      int      `json:"driveVersionsKept"`
	DriveVersionDays       int      `json:"driveVersionDays"`
	DriveScan              string   `json:"driveScan"` // off, required
}

type access struct {
	AppID  string `json:"appId"`
	Groups []struct {
		GroupID string `json:"groupId"`
		Allow   bool   `json:"allow"`
	} `json:"groups"`
	People []struct {
		UserID string     `json:"userId"`
		Allow  bool       `json:"allow"`
		Until  *time.Time `json:"until"`
	} `json:"people"`
}

type membership struct {
	GroupID string `json:"groupId"`
	Members []struct {
		UserID string `json:"userId"`
	} `json:"members"`
}

// Change is one entry of the feed: the thing as it is now, or null when it is gone.
type Change struct {
	Seq    int64           `json:"seq"`
	Entity string          `json:"entity"`
	ID     string          `json:"id"`
	Data   json.RawMessage `json:"data"`
}

// Copy is the directory as far as the product has read it. It is safe for concurrent use.
type Copy struct {
	mu          sync.RWMutex
	people      map[string]Person
	groups      map[string]Group
	members     map[string][]string // group → chosen members
	departments map[string]Department
	apps        map[string]App
	access      map[string]access
	org         Organization
	effective   map[string]map[string]bool // group → everyone it counts; nil when it must be worked out again
}

func NewCopy() *Copy {
	return &Copy{people: map[string]Person{}, groups: map[string]Group{}, members: map[string][]string{},
		departments: map[string]Department{}, apps: map[string]App{}, access: map[string]access{}}
}

func isNull(raw json.RawMessage) bool { return len(raw) == 0 || string(raw) == "null" }

// Apply takes changes in. An entity this version does not know is skipped, so that Admin can add one first.
func (c *Copy) Apply(changes []Change) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.effective = nil
	for _, ch := range changes {
		gone := isNull(ch.Data)
		var err error
		switch ch.Entity {
		case "user":
			err = put(c.people, ch.ID, ch.Data, gone)
		case "group":
			err = put(c.groups, ch.ID, ch.Data, gone)
		case "membership":
			if gone {
				delete(c.members, ch.ID)
				continue
			}
			var m membership
			if err = json.Unmarshal(ch.Data, &m); err == nil {
				ids := make([]string, 0, len(m.Members))
				for _, x := range m.Members {
					ids = append(ids, x.UserID)
				}
				c.members[ch.ID] = ids
			}
		case "department":
			err = put(c.departments, ch.ID, ch.Data, gone)
		case "app":
			err = put(c.apps, ch.ID, ch.Data, gone)
		case "access":
			err = put(c.access, ch.ID, ch.Data, gone)
		case "organization":
			if !gone {
				err = json.Unmarshal(ch.Data, &c.org)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func put[T any](m map[string]T, id string, raw json.RawMessage, gone bool) error {
	if gone {
		delete(m, id)
		return nil
	}
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	m[id] = v
	return nil
}

// members works out everyone each group counts, once per change.
func (c *Copy) groupMembers() map[string]map[string]bool {
	if c.effective != nil {
		return c.effective
	}
	direct := map[string]map[string]bool{}
	for id, g := range c.groups {
		set := map[string]bool{}
		for _, u := range c.members[id] {
			if p, ok := c.people[u]; ok && p.Status != "deleted" {
				set[u] = true
			}
		}
		if g.Kind == "everyone" || g.Kind == "department" {
			for _, p := range c.people {
				if p.Status != "deleted" && (g.Kind == "everyone" || (g.DepartmentID != "" && p.DepartmentID == g.DepartmentID)) {
					set[p.ID] = true
				}
			}
		}
		direct[id] = set
	}
	// A group also counts the members of the groups inside it, at any depth. A cycle can't be made in Admin; the
	// walk stops at one anyway.
	out := map[string]map[string]bool{}
	for id := range c.groups {
		out[id] = map[string]bool{}
	}
	for id, set := range direct {
		seen := map[string]bool{}
		for g := id; g != "" && !seen[g]; g = c.groups[g].ParentID {
			seen[g] = true
			if out[g] == nil {
				break
			}
			for u := range set {
				out[g][u] = true
			}
		}
	}
	c.effective = out
	return out
}

// Decision is whether someone may open an app, and if not, why.
type Decision struct {
	Allowed bool
	Reason  string // unknown_app, app_off, maintenance, unknown_person, suspended, deleted, no_access
	// EndedAt is when the person's own access to the app ran out, for a refusal because it did.
	EndedAt *time.Time
}

// MayOpen applies the access rule. An app in maintenance is refused like one that is off, with its own reason.
func (c *Copy) MayOpen(appID, userID string, now time.Time) Decision {
	c.mu.Lock() // groupMembers may fill its cache
	defer c.mu.Unlock()
	a, ok := c.apps[appID]
	if !ok {
		return Decision{Reason: "unknown_app"}
	}
	if d := c.person(userID); !d.Allowed {
		return d
	}
	switch a.State {
	case "on":
	case "maintenance":
		return Decision{Reason: "maintenance"}
	default:
		return Decision{Reason: "app_off"}
	}
	if a.Core || c.granted(appID, userID, now) {
		return Decision{Allowed: true}
	}
	return Decision{Reason: "no_access", EndedAt: c.ended(appID, userID, now)}
}

// HasAccess is whether the person has access to the app, on or not: for what they were doing when it was turned off.
func (c *Copy) HasAccess(appID, userID string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, ok := c.apps[appID]
	return ok && c.person(userID).Allowed && (a.Core || c.granted(appID, userID, now))
}

func (c *Copy) person(userID string) Decision {
	p, ok := c.people[userID]
	switch {
	case !ok:
		return Decision{Reason: "unknown_person"}
	case p.Status == "suspended":
		return Decision{Reason: "suspended"}
	case p.Status == "deleted":
		return Decision{Reason: "deleted"}
	case p.Status != "active" && p.Status != "invited":
		return Decision{Reason: "unknown_person"}
	}
	return Decision{Allowed: true}
}

func (c *Copy) granted(appID, userID string, now time.Time) bool {
	acc := c.access[appID]
	for _, own := range acc.People {
		if own.UserID == userID && (own.Until == nil || own.Until.After(now)) {
			return own.Allow
		}
	}
	members := c.groupMembers()
	for _, g := range acc.Groups {
		if g.Allow && members[g.GroupID][userID] {
			return true
		}
	}
	return false
}

// ended is when the person's own allowing row ran out, if it has.
func (c *Copy) ended(appID, userID string, now time.Time) *time.Time {
	for _, own := range c.access[appID].People {
		if own.UserID == userID && own.Allow && own.Until != nil && !own.Until.After(now) {
			t := *own.Until
			return &t
		}
	}
	return nil
}

// Listed is an app as a launcher shows it to one person.
type Listed struct {
	App
	Maintenance bool
}

// AppsFor lists the products a person may open, and those in maintenance that they could open otherwise, sorted by
// ID. Apps that are off and core services are left out.
func (c *Copy) AppsFor(userID string, now time.Time) []Listed {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.person(userID).Allowed {
		return nil
	}
	var out []Listed
	for id, a := range c.apps {
		if a.Core || (a.State != "on" && a.State != "maintenance") || !c.granted(id, userID, now) {
			continue
		}
		out = append(out, Listed{App: a, Maintenance: a.State == "maintenance"})
	}
	slices.SortFunc(out, func(x, y Listed) int { return strings.Compare(x.ID, y.ID) })
	return out
}

// AppLink is another app in an app's own navigation.
type AppLink struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

// LinksFor lists the other products a person may open now, for the navigation of the app they are in. It is never nil.
func (c *Copy) LinksFor(userID, current string, now time.Time) []AppLink {
	out := []AppLink{}
	for _, a := range c.AppsFor(userID, now) {
		if a.ID != current && !a.Maintenance {
			out = append(out, AppLink{ID: a.ID, URL: a.Link()})
		}
	}
	return out
}

// Person returns one person as the copy knows them.
func (c *Copy) Person(id string) (Person, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	p, ok := c.people[id]
	return p, ok
}

// App returns one app as the copy knows it.
func (c *Copy) App(id string) (App, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	a, ok := c.apps[id]
	return a, ok
}

// GroupsOf lists the groups that count a person, directly or through a group inside them.
func (c *Copy) GroupsOf(userID string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for g, set := range c.groupMembers() {
		if set[userID] {
			out = append(out, g)
		}
	}
	slices.Sort(out)
	return out
}

// GroupSize is how many people a group counts, those of the groups inside it included.
func (c *Copy) GroupSize(id string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.groupMembers()[id])
}

// QuotaFor is the most a person may store, nil for no limit of their own: the person's own quota if one is set,
// else the largest of the quotas of the groups that count them (the most generous policy applies), else their
// department's. The organization's quota bounds everyone together, on top of this.
func (c *Copy) QuotaFor(userID string) *int64 {
	q, _ := c.QuotaRule(userID)
	return q
}

// QuotaRule is QuotaFor with where the quota comes from: "person", "group:<id>", "department" or "" for none.
func (c *Copy) QuotaRule(userID string) (*int64, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.people[userID]
	if !ok {
		return nil, ""
	}
	if p.QuotaBytes != nil {
		return p.QuotaBytes, "person"
	}
	var best *int64
	from := ""
	for g, set := range c.groupMembers() {
		if q := c.groups[g].QuotaBytes; set[userID] && q != nil && (best == nil || *q > *best || (*q == *best && g < from[6:])) {
			best, from = q, "group:"+g
		}
	}
	if best != nil {
		return best, from
	}
	if q := c.departments[p.DepartmentID].QuotaBytes; q != nil {
		return q, "department"
	}
	return nil, ""
}

// Group returns one group.
func (c *Copy) Group(id string) (Group, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	g, ok := c.groups[id]
	return g, ok
}

// Department returns one department.
func (c *Copy) Department(id string) (Department, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	d, ok := c.departments[id]
	return d, ok
}

// Organization returns the organization's settings.
func (c *Copy) Organization() Organization {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.org
}

// People lists everyone who is not deleted, for pickers such as sharing.
func (c *Copy) People() []Person {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]Person, 0, len(c.people))
	for _, p := range c.people {
		if p.Status != "deleted" {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b Person) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// Groups lists all groups.
func (c *Copy) Groups() []Group {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]Group, 0, len(c.groups))
	for _, g := range c.groups {
		out = append(out, g)
	}
	slices.SortFunc(out, func(a, b Group) int { return strings.Compare(a.ID, b.ID) })
	return out
}
