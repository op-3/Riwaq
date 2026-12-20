package files

import (
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"riwaq/common/directory"
)

var (
	huda = uuid.MustParse("01900000-0000-7000-8000-000000000003")
	team = uuid.MustParse("01900000-0000-7000-8000-0000000000a1")
)

func (w *world) change(entity, id, data string) {
	w.t.Helper()
	if err := w.dir.Apply([]directory.Change{{Entity: entity, ID: id, Data: json.RawMessage(data)}}); err != nil {
		w.t.Fatal(err)
	}
}

// sharing gives the world a third person, a group with Omar in it, and Drive turned on for all three.
func (w *world) sharing() {
	w.directory(`{"id":"` + huda.String() + `","firstName":"Huda","status":"active"}`)
	w.change("group", team.String(), `{"id":"`+team.String()+`","name":"Finance","kind":"manual"}`)
	w.change("membership", team.String(), `{"groupId":"`+team.String()+`","members":[{"userId":"`+omar.String()+`"}]}`)
	w.change("app", "drive", `{"id":"drive","state":"on","core":false}`)
	w.change("access", "drive", `{"appId":"drive","groups":[],"people":[{"userId":"`+noura.String()+`","allow":true},{"userId":"`+omar.String()+`","allow":true},{"userId":"`+huda.String()+`","allow":true}]}`)
}

func (w *world) expect(want string, err error) {
	w.t.Helper()
	if got := code(err); got != want {
		w.t.Fatalf("got %q, want %q", got, want)
	}
}

func TestSharingWithPeopleAndGroups(t *testing.T) {
	w := start(t)
	w.sharing()
	plans := w.must(w.CreateFolder(w.ctx, noura, nil, nil, "Plans", "fail"))
	inner := w.must(w.CreateFolder(w.ctx, noura, &plans.ID, nil, "2027", "fail"))
	doc := w.must(w.send(noura, BeginParams{Folder: &inner.ID, Name: "budget.txt"}, []byte("the budget")))

	// Nobody else may see any of it, and asking does not reveal it.
	_, err := w.Get(w.ctx, omar, doc.ID)
	w.expect("not_found", err)
	w.expect("not_found", w.Share(w.ctx, omar, doc.ID, []Principal{{"person", huda}}, Viewer, nil))

	// Shared with the Finance group as viewers: Omar opens everything inside, changes nothing, shares nothing.
	if err := w.Share(w.ctx, noura, plans.ID, []Principal{{"group", team}}, Viewer, nil); err != nil {
		t.Fatal(err)
	}
	if got := string(w.read(omar, doc.ID, nil, "")); got != "the budget" {
		t.Fatalf("Omar read %q", got)
	}
	_, err = w.Rename(w.ctx, omar, doc.ID, "mine.txt")
	w.expect("forbidden", err)
	w.expect("forbidden", w.Share(w.ctx, omar, doc.ID, []Principal{{"person", huda}}, Viewer, nil))
	_, err = w.Get(w.ctx, huda, doc.ID)
	w.expect("not_found", err)

	// Omar's path starts at what was shared, and Noura's My Drive is not named to him.
	d, err := w.Get(w.ctx, omar, doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Path) != 2 || d.Path[0].ID != plans.ID || d.Whole || d.Role != "viewer" || d.Space.Kind != "personal" || d.Space.Name != "" {
		t.Fatalf("Omar's details: %+v", d)
	}
	shared, err := w.SharedWithMe(w.ctx, omar)
	if err != nil || len(shared) != 1 || shared[0].ID != plans.ID || shared[0].SharedBy.ID != noura {
		t.Fatalf("shared with Omar: %+v %v", shared, err)
	}

	// Who has access, as Omar sees it: Noura owns it, Finance views it from Plans.
	a, err := w.Access(w.ctx, omar, doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if a.Owner == nil || a.Owner.ID != noura || len(a.Grants) != 1 || !a.Grants[0].Inherited || a.Grants[0].From == nil ||
		a.Grants[0].From.ID != plans.ID || a.Grants[0].Members == nil || *a.Grants[0].Members != 1 || a.Link != nil {
		t.Fatalf("access: %+v", a)
	}

	// Huda as editor of the file alone, for a week: she renames it but does not see the folder.
	until := w.now.Add(7 * 24 * time.Hour)
	if err := w.Share(w.ctx, noura, doc.ID, []Principal{{"person", huda}}, Editor, &until); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Rename(w.ctx, huda, doc.ID, "budget 2027.txt"); err != nil {
		t.Fatal(err)
	}
	_, err = w.Get(w.ctx, huda, inner.ID)
	w.expect("not_found", err)
	a, _ = w.Access(w.ctx, huda, doc.ID)
	if len(a.Grants) != 2 || a.Grants[0].ID != huda || a.Grants[1].From != nil {
		t.Fatalf("access as Huda: %+v", a.Grants)
	}
	if d, _ := w.Get(w.ctx, huda, doc.ID); len(d.Path) != 0 {
		t.Fatalf("Huda's path: %+v", d.Path)
	}

	// The week passes and her access ends by itself.
	w.now = until.Add(time.Second)
	_, err = w.Get(w.ctx, huda, doc.ID)
	w.expect("not_found", err)

	// Searching and the recent list find shared items; taking the share back hides them again.
	found, err := w.Search(w.ctx, omar, SearchParams{Q: "budget"})
	if err != nil || len(found.Items) != 1 {
		t.Fatalf("Omar's search: %+v %v", found.Items, err)
	}
	if err := w.Unshare(w.ctx, noura, plans.ID, Principal{"group", team}); err != nil {
		t.Fatal(err)
	}
	_, err = w.Get(w.ctx, omar, doc.ID)
	w.expect("not_found", err)
	if found, _ := w.Search(w.ctx, omar, SearchParams{Q: "budget"}); len(found.Items) != 0 {
		t.Fatalf("still found: %+v", found.Items)
	}

	// A manager may share, but not give more than manager, nor share with someone the directory does not know.
	if err := w.Share(w.ctx, noura, plans.ID, []Principal{{"person", omar}}, Manager, nil); err != nil {
		t.Fatal(err)
	}
	if err := w.Share(w.ctx, omar, doc.ID, []Principal{{"person", huda}}, Viewer, nil); err != nil {
		t.Fatal(err)
	}
	w.expect("invalid", w.Share(w.ctx, omar, doc.ID, []Principal{{"person", huda}}, Owner, nil))
	w.expect("invalid", w.Share(w.ctx, omar, doc.ID, []Principal{{"person", uuid.New()}}, Viewer, nil))
	past := w.now.Add(-time.Hour)
	w.expect("invalid", w.Share(w.ctx, omar, doc.ID, []Principal{{"person", huda}}, Viewer, &past))
}

func TestAccessRequests(t *testing.T) {
	w := start(t)
	w.sharing()
	doc := w.must(w.send(noura, BeginParams{Name: "report.txt"}, []byte("report")))

	// A request is accepted whether or not the item exists, so asking reveals nothing.
	if err := w.RequestAccess(w.ctx, omar, uuid.New(), "please"); err != nil {
		t.Fatal(err)
	}
	if err := w.RequestAccess(w.ctx, omar, doc.ID, "I need it for the review"); err != nil {
		t.Fatal(err)
	}
	if err := w.RequestAccess(w.ctx, omar, doc.ID, "again"); err != nil { // one waiting request, its message replaced
		t.Fatal(err)
	}
	w.expect("has_access", w.RequestAccess(w.ctx, noura, doc.ID, ""))
	reqs, err := w.Requests(w.ctx, noura)
	if err != nil || len(reqs) != 1 || reqs[0].Requester.ID != omar || reqs[0].Message != "again" {
		t.Fatalf("requests: %+v %v", reqs, err)
	}
	if theirs, _ := w.Requests(w.ctx, omar); len(theirs) != 0 {
		t.Fatalf("Omar sees requests: %+v", theirs)
	}
	w.expect("not_found", w.Decide(w.ctx, omar, reqs[0].ID, true, Manager, nil))
	if err := w.Decide(w.ctx, noura, reqs[0].ID, true, Editor, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Rename(w.ctx, omar, doc.ID, "review.txt"); err != nil {
		t.Fatal(err)
	}
	w.expect("decided", w.Decide(w.ctx, noura, reqs[0].ID, false, None, nil))

	// Huda is denied and gets nothing.
	if err := w.RequestAccess(w.ctx, huda, doc.ID, ""); err != nil {
		t.Fatal(err)
	}
	reqs, _ = w.Requests(w.ctx, noura)
	if err := w.Decide(w.ctx, noura, reqs[0].ID, false, None, nil); err != nil {
		t.Fatal(err)
	}
	_, err = w.Get(w.ctx, huda, doc.ID)
	w.expect("not_found", err)
}

func (w *world) openLinked(token string, visitor *uuid.UUID, pass string) (string, error) {
	c, err := w.OpenLinked(w.ctx, token, visitor, pass, "")
	if err != nil {
		return "", err
	}
	defer c.Body.Close()
	b, _ := io.ReadAll(c.Body)
	return string(b), nil
}

func TestLinks(t *testing.T) {
	w := start(t)
	w.sharing()
	folder := w.must(w.CreateFolder(w.ctx, noura, nil, nil, "Plans", "fail"))
	doc := w.must(w.send(noura, BeginParams{Folder: &folder.ID, Name: "plan.txt"}, []byte("the plan")))
	_, err := w.SetLink(w.ctx, noura, folder.ID, LinkParams{Audience: "organization", Download: true})
	w.expect("files_only", err)
	_, err = w.SetLink(w.ctx, omar, doc.ID, LinkParams{Audience: "organization", Download: true})
	w.expect("not_found", err)

	// A link for the organization: people who signed in open it, nobody else.
	l, err := w.SetLink(w.ctx, noura, doc.ID, LinkParams{Audience: "organization", Download: true})
	if err != nil || len(l.Token) < 40 {
		t.Fatalf("link: %+v %v", l, err)
	}
	_, err = w.LinkInfo(w.ctx, l.Token, nil)
	w.expect("sign_in", err)
	if got, err := w.openLinked(l.Token, &huda, ""); err != nil || got != "the plan" {
		t.Fatalf("Huda by the link: %q %v", got, err)
	}
	_, err = w.LinkInfo(w.ctx, l.Token+"x", &huda)
	w.expect("not_found", err)
	// The link does not let Huda into Drive's own pages.
	_, err = w.Get(w.ctx, huda, doc.ID)
	w.expect("not_found", err)
	// Viewers see that there is a link, not its address.
	if err := w.Share(w.ctx, noura, doc.ID, []Principal{{"person", omar}}, Viewer, nil); err != nil {
		t.Fatal(err)
	}
	if a, _ := w.Access(w.ctx, omar, doc.ID); a.Link == nil || a.Link.Token != "" {
		t.Fatalf("Omar's view of the link: %+v", a.Link)
	}

	// For people outside, only when the organization allows it, for at most its number of days.
	pw := "a long password"
	_, err = w.SetLink(w.ctx, noura, doc.ID, LinkParams{Audience: "outside", Download: true, Password: &pw})
	w.expect("outside_links_off", err)
	w.organization(`{"driveOutsideLinks":true,"driveLinkDays":7}`)
	_, err = w.SetLink(w.ctx, noura, doc.ID, LinkParams{Audience: "outside", Download: true, Password: &pw})
	w.expect("invalid", err) // no end date, while links may run for at most seven days
	ends := w.now.Add(3 * 24 * time.Hour)
	out, err := w.SetLink(w.ctx, noura, doc.ID, LinkParams{Audience: "outside", Download: true, Password: &pw, ExpiresAt: &ends})
	if err != nil || out.Token != l.Token || !out.HasPassword {
		t.Fatalf("outside link: %+v %v", out, err)
	}
	info, err := w.LinkInfo(w.ctx, out.Token, nil)
	if err != nil || info.Name != "plan.txt" || !info.Password {
		t.Fatalf("info: %+v %v", info, err)
	}
	_, err = w.openLinked(out.Token, nil, "")
	w.expect("password_needed", err)
	_, err = w.openLinked(out.Token, nil, "forged")
	w.expect("password_needed", err)
	pass, err := w.Unlock(w.ctx, out.Token, nil, pw)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := w.openLinked(out.Token, nil, pass); err != nil || got != "the plan" {
		t.Fatalf("outside by the link: %q %v", got, err)
	}
	// The pass lasts an hour.
	w.now = w.now.Add(61 * time.Minute)
	_, err = w.openLinked(out.Token, nil, pass)
	w.expect("password_needed", err)

	// Ten wrong passwords lock the link, even with the right one, for a quarter of an hour.
	for range 10 {
		_, err := w.Unlock(w.ctx, out.Token, nil, "wrong")
		w.expect("wrong_password", err)
	}
	_, err = w.Unlock(w.ctx, out.Token, nil, pw)
	w.expect("link_locked", err)
	w.now = w.now.Add(16 * time.Minute)
	if _, err := w.Unlock(w.ctx, out.Token, nil, pw); err != nil {
		t.Fatal(err)
	}

	// Download turned off.
	none := ""
	if _, err := w.SetLink(w.ctx, noura, doc.ID, LinkParams{Audience: "outside", Download: false, Password: &none, ExpiresAt: &ends}); err != nil {
		t.Fatal(err)
	}
	_, err = w.openLinked(out.Token, nil, "")
	w.expect("download_off", err)
	if _, err := w.SetLink(w.ctx, noura, doc.ID, LinkParams{Audience: "outside", Download: true, ExpiresAt: &ends}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.openLinked(out.Token, nil, ""); err != nil {
		t.Fatal(err)
	}

	// The organization stops allowing outside links: the link stops working at once.
	w.organization(`{"driveOutsideLinks":false}`)
	_, err = w.LinkInfo(w.ctx, out.Token, nil)
	w.expect("not_found", err)
	w.organization(`{"driveOutsideLinks":true,"driveLinkDays":7}`)

	// Its maker loses Drive: the link stops working.
	w.change("access", "drive", `{"appId":"drive","groups":[],"people":[]}`)
	_, err = w.LinkInfo(w.ctx, out.Token, nil)
	w.expect("not_found", err)
	w.sharing()

	// In the trash, or past its date, it does not work either; removed, it is gone.
	if err := w.Trash(w.ctx, noura, doc.ID); err != nil {
		t.Fatal(err)
	}
	_, err = w.LinkInfo(w.ctx, out.Token, nil)
	w.expect("not_found", err)
	if _, err := w.Restore(w.ctx, noura, doc.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := w.LinkInfo(w.ctx, out.Token, nil); err != nil {
		t.Fatal(err)
	}
	w.now = ends.Add(time.Second)
	_, err = w.LinkInfo(w.ctx, out.Token, nil)
	w.expect("link_ended", err)
	if err := w.RemoveLink(w.ctx, noura, doc.ID); err != nil {
		t.Fatal(err)
	}
	_, err = w.LinkInfo(w.ctx, out.Token, nil)
	w.expect("not_found", err)
}

func TestSharedDrives(t *testing.T) {
	w := start(t)
	w.sharing()
	_, err := w.CreateDrive(w.ctx, noura, DriveParams{Name: " "})
	w.expect("invalid", err)
	d, err := w.CreateDrive(w.ctx, noura, DriveParams{Name: "Finance", Description: "Budgets and reports"})
	if err != nil || d.Role != "manager" || d.Members != 1 {
		t.Fatalf("drive: %+v %v", d, err)
	}
	_, err = w.GetDrive(w.ctx, omar, d.ID)
	w.expect("not_found", err)

	// The Finance group as contributors: Omar adds files and folders, but changes nobody's.
	if err := w.SetMembers(w.ctx, noura, d.ID, []Principal{{"group", team}}, Contributor); err != nil {
		t.Fatal(err)
	}
	report := w.must(w.send(omar, BeginParams{Space: &d.ID, Name: "report.txt"}, []byte("a report")))
	if report.SpaceID != d.ID {
		t.Fatalf("uploaded to %v", report.SpaceID)
	}
	folder := w.must(w.CreateFolder(w.ctx, omar, nil, &d.ID, "Q1", "fail"))
	page, err := w.List(w.ctx, noura, ListParams{Space: &d.ID})
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("the drive's top: %+v %v", page.Items, err)
	}
	if used, _ := w.space(d.ID); used != int64(len("a report")) {
		t.Fatalf("the drive uses %d", used)
	}
	w.expect("forbidden", w.SetMembers(w.ctx, omar, d.ID, []Principal{{"person", huda}}, Viewer))
	_, err = w.UpdateDrive(w.ctx, omar, d.ID, DriveParams{Name: "Mine"})
	w.expect("forbidden", err)
	_, err = w.Get(w.ctx, huda, report.ID)
	w.expect("not_found", err)
	_, err = w.send(huda, BeginParams{Space: &d.ID, Name: "x.txt"}, []byte("x"))
	w.expect("not_found", err)
	if lately, err := w.Lately(w.ctx, noura, nil); err != nil || len(lately) == 0 {
		t.Fatalf("Noura's activity: %+v %v", lately, err)
	}
	if recent, _ := w.Recent(w.ctx, noura); len(recent) != 1 || recent[0].ID != report.ID {
		t.Fatalf("Noura's recent: %+v", recent)
	}
	if drives, _ := w.Drives(w.ctx, omar); len(drives) != 1 || drives[0].Role != "contributor" {
		t.Fatalf("Omar's drives: %+v", drives)
	}

	// Members see the drive's name; the drive's details show Omar the path from its top.
	if det, err := w.Get(w.ctx, omar, folder.ID); err != nil || det.Space.Name != "Finance" || !det.Whole {
		t.Fatalf("details: %+v %v", det, err)
	}

	// The last person who manages it stays; another manager first, then Noura may leave.
	w.expect("last_manager", w.SetMembers(w.ctx, noura, d.ID, []Principal{{"person", noura}}, None))
	// A group that manages it does not count: people come and go from it.
	if err := w.SetMembers(w.ctx, noura, d.ID, []Principal{{"group", team}}, Manager); err != nil {
		t.Fatal(err)
	}
	w.expect("last_manager", w.SetMembers(w.ctx, noura, d.ID, []Principal{{"person", noura}}, None))
	if err := w.SetMembers(w.ctx, noura, d.ID, []Principal{{"group", team}}, Contributor); err != nil {
		t.Fatal(err)
	}
	if err := w.SetMembers(w.ctx, noura, d.ID, []Principal{{"person", huda}}, Manager); err != nil {
		t.Fatal(err)
	}
	if err := w.SetMembers(w.ctx, noura, d.ID, []Principal{{"person", noura}}, None); err != nil {
		t.Fatal(err)
	}
	_, err = w.GetDrive(w.ctx, noura, d.ID)
	w.expect("not_found", err)

	// Only an empty drive is deleted; its trash belongs to its managers.
	w.expect("not_empty", w.DeleteDrive(w.ctx, huda, d.ID))
	for _, id := range []uuid.UUID{report.ID, folder.ID} {
		if err := w.Trash(w.ctx, omar, id); err != nil {
			t.Fatal(err)
		}
	}
	_, err = w.EmptyTrash(w.ctx, omar, &d.ID)
	w.expect("forbidden", err)
	w.expect("not_empty", w.DeleteDrive(w.ctx, huda, d.ID))
	if n, err := w.EmptyTrash(w.ctx, huda, &d.ID); err != nil || n != 2 {
		t.Fatalf("emptied %d: %v", n, err)
	}
	if err := w.DeleteDrive(w.ctx, huda, d.ID); err != nil {
		t.Fatal(err)
	}
	if drives, _ := w.Drives(w.ctx, omar); len(drives) != 0 {
		t.Fatalf("still listed: %+v", drives)
	}
}

func TestGivingAway(t *testing.T) {
	w := start(t)
	w.sharing()
	folder := w.must(w.CreateFolder(w.ctx, noura, nil, nil, "Handover", "fail"))
	w.must(w.send(noura, BeginParams{Folder: &folder.ID, Name: "notes.txt"}, []byte("twelve bytes")))
	w.must(w.CreateFolder(w.ctx, omar, nil, nil, "Handover", "fail"))

	_, err := w.GiveAway(w.ctx, omar, folder.ID, omar)
	w.expect("invalid", err)
	_, err = w.GiveAway(w.ctx, omar, folder.ID, huda)
	w.expect("not_found", err)
	v, err := w.GiveAway(w.ctx, noura, folder.ID, omar)
	if err != nil {
		t.Fatal(err)
	}
	if v.Name == "Handover" || v.Role != "editor" { // Omar already has a Handover; the name is made free
		t.Fatalf("given: %+v", v)
	}
	if used, _ := w.space(noura); used != 0 {
		t.Fatalf("Noura still uses %d", used)
	}
	if used, _ := w.space(omar); used != 12 {
		t.Fatalf("Omar uses %d", used)
	}
	if d, err := w.Get(w.ctx, omar, folder.ID); err != nil || d.Role != "owner" || d.Space.ID != omar {
		t.Fatalf("Omar's: %+v %v", d, err)
	}
	// Noura keeps editing, and may no longer give it away or share it.
	_, err = w.GiveAway(w.ctx, noura, folder.ID, huda)
	w.expect("forbidden", err)
	w.expect("forbidden", w.Share(w.ctx, noura, folder.ID, []Principal{{"person", huda}}, Viewer, nil))

	// Over the receiver's quota, nothing moves.
	w.change("user", huda.String(), `{"id":"`+huda.String()+`","firstName":"Huda","status":"active","quotaBytes":5}`)
	_, err = w.GiveAway(w.ctx, omar, folder.ID, huda)
	w.expect("receiver_quota", err)
}

func TestSearchFilters(t *testing.T) {
	w := start(t)
	w.sharing()
	plans := w.must(w.CreateFolder(w.ctx, noura, nil, nil, "Plans", "fail"))
	inner := w.must(w.CreateFolder(w.ctx, noura, &plans.ID, nil, "2027", "fail"))
	w.must(w.send(noura, BeginParams{Folder: &inner.ID, Name: "budget.txt"}, []byte("the budget")))
	notes := w.must(w.send(noura, BeginParams{Name: "notes.pdf"}, []byte("%PDF-1.7 notes")))
	w.must(w.send(noura, BeginParams{Name: "photo.png"}, []byte("png")))
	old := w.must(w.send(noura, BeginParams{Name: "old.txt"}, []byte("old")))
	if err := w.Trash(w.ctx, noura, old.ID); err != nil {
		t.Fatal(err)
	}
	if err := w.Share(w.ctx, noura, plans.ID, []Principal{{"group", team}}, Viewer, nil); err != nil {
		t.Fatal(err)
	}
	day := w.Service.now().Add(24 * time.Hour)
	if _, err := w.SetLink(w.ctx, noura, notes.ID, LinkParams{Audience: "organization", Download: true, ExpiresAt: &day}); err != nil {
		t.Fatal(err)
	}
	// A Shared Drive that Noura manages and Omar only views, with a file in its trash.
	drive, err := w.CreateDrive(w.ctx, noura, DriveParams{Name: "Team"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.SetMembers(w.ctx, noura, drive.ID, []Principal{{"person", omar}}, Viewer); err != nil {
		t.Fatal(err)
	}
	w.must(w.send(noura, BeginParams{Space: &drive.ID, Name: "agenda.txt"}, []byte("agenda")))
	draft := w.must(w.send(noura, BeginParams{Space: &drive.ID, Name: "draft.txt"}, []byte("draft")))
	if err := w.Trash(w.ctx, noura, draft.ID); err != nil {
		t.Fatal(err)
	}

	find := func(actor uuid.UUID, p SearchParams) string {
		t.Helper()
		page, err := w.Search(w.ctx, actor, p)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, v := range page.Items {
			out = append(out, v.Name)
		}
		slices.Sort(out)
		return strings.Join(out, ",")
	}
	// Items take the database's time, which is the real one; the service's clock is fixed earlier than that.
	me, far := noura, time.Now().Add(time.Hour)
	for _, c := range []struct {
		who  uuid.UUID
		p    SearchParams
		want string
	}{
		{noura, SearchParams{Types: []string{"pdf", "folder"}}, "2027,Plans,notes.pdf"},
		{noura, SearchParams{Place: &plans.ID}, "2027,budget.txt"},
		{omar, SearchParams{Place: &plans.ID}, "2027,budget.txt"},
		{omar, SearchParams{Sharing: "with_me"}, "2027,Plans,budget.txt"},
		{noura, SearchParams{Sharing: "with_me"}, ""},
		{noura, SearchParams{Sharing: "by_me"}, "2027,Plans,budget.txt,notes.pdf"},
		{noura, SearchParams{Sharing: "not_shared", Drive: &me}, "photo.png"},
		{noura, SearchParams{Drive: &drive.ID}, "agenda.txt"},
		{omar, SearchParams{Drive: &drive.ID}, "agenda.txt"},
		// The trash: Noura's own and the drive she manages; Omar only views that drive, so not its trash.
		{noura, SearchParams{Q: "draft", Trash: true}, "draft.txt"},
		{noura, SearchParams{Q: "draft"}, ""},
		{noura, SearchParams{Q: "old", Trash: true}, "old.txt"},
		{noura, SearchParams{Q: "old"}, ""},
		{omar, SearchParams{Q: "draft", Trash: true}, ""},
		{noura, SearchParams{Owner: &noura, Types: []string{"image"}}, "photo.png"},
		{noura, SearchParams{Owner: &omar}, ""},
		{noura, SearchParams{Q: "budget", CreatedBefore: &far, ModifiedBefore: &far}, "budget.txt"},
		{noura, SearchParams{CreatedAfter: &far}, ""},
		{noura, SearchParams{ModifiedAfter: &far}, ""},
	} {
		if got := find(c.who, c.p); got != c.want {
			t.Errorf("%+v: %q, want %q", c.p, got, c.want)
		}
	}
	// A place or a drive the person may not see is not found; unknown filters are refused.
	_, err = w.Search(w.ctx, huda, SearchParams{Place: &plans.ID})
	w.expect("not_found", err)
	_, err = w.Search(w.ctx, omar, SearchParams{Drive: &me})
	w.expect("not_found", err)
	_, err = w.Search(w.ctx, noura, SearchParams{Sharing: "everyone"})
	w.expect("invalid", err)
	_, err = w.Search(w.ctx, noura, SearchParams{Types: []string{"script"}})
	w.expect("invalid", err)
}

// The rules an administrator sets in Admin's Drive pages reach Drive with the organization, and hold for links
// already made as well as new ones.
func TestOrganizationRules(t *testing.T) {
	w := start(t)
	w.sharing()
	doc := w.must(w.send(noura, BeginParams{Name: "plan.txt"}, []byte("the plan")))
	w.organization(`{"driveOutsideLinks":true,"driveLinkDays":0}`)
	open, err := w.SetLink(w.ctx, noura, doc.ID, LinkParams{Audience: "outside", Download: true})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := w.openLinked(open.Token, nil, ""); err != nil || got != "the plan" {
		t.Fatalf("before the rules: %q %v", got, err)
	}

	w.organization(`{"driveOutsideLinks":true,"driveLinkDays":0,"driveLinkPassword":true,"driveLinkDownload":false,"driveMaxFileBytes":5,
		"driveBlockedExtensions":["sh"],"driveTrashDays":7,"driveVersionsKept":3,"driveVersionDays":9}`)
	// A link for people outside made without a password stops working; a new one needs a password.
	_, err = w.LinkInfo(w.ctx, open.Token, nil)
	w.expect("not_found", err)
	_, err = w.SetLink(w.ctx, noura, doc.ID, LinkParams{Audience: "outside"})
	w.expect("invalid", err)
	// Downloads by link are off: none can be asked for, and a link that had them no longer gives the file.
	pw := "a long password"
	_, err = w.SetLink(w.ctx, noura, doc.ID, LinkParams{Audience: "outside", Download: true, Password: &pw})
	w.expect("invalid", err)
	l, err := w.SetLink(w.ctx, noura, doc.ID, LinkParams{Audience: "outside", Password: &pw})
	if err != nil {
		t.Fatal(err)
	}
	if info, err := w.LinkInfo(w.ctx, l.Token, nil); err != nil || info.Download {
		t.Fatalf("info: %+v %v", info, err)
	}
	if _, err := w.Pool.Exec(w.ctx, `UPDATE links SET download = true WHERE item_id = $1`, doc.ID); err != nil {
		t.Fatal(err)
	}
	pass, err := w.Unlock(w.ctx, l.Token, nil, pw)
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.openLinked(l.Token, nil, pass)
	w.expect("download_off", err)
	// Uploads: the smaller of the two limits, and the organization's blocked types on top of the server's.
	_, err = w.send(noura, BeginParams{Name: "big.txt"}, []byte("six b!"))
	w.expect("file_too_large", err)
	_, err = w.send(noura, BeginParams{Name: "run.SH"}, []byte("x"))
	w.expect("blocked_type", err)
	r := w.Rules()
	if r.TrashFor != 7*24*time.Hour || r.VersionsKept != 3 || r.VersionsFor != 9*24*time.Hour || r.MaxFileBytes != 5 {
		t.Fatalf("rules: %+v", r)
	}
	// A limit the server sets lower stays: the organization can only make it stricter.
	w.organization(`{"driveMaxFileBytes":1099511627776}`)
	if w.Rules().MaxFileBytes != w.Limits.MaxFileBytes {
		t.Fatalf("raised past the server's limit: %d", w.Rules().MaxFileBytes)
	}
}
