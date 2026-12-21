package live

import (
	"context"
	"strconv"
	"testing"
	"time"
)

func kicked(t *testing.T, m *member) string {
	t.Helper()
	select {
	case why := <-m.out.Kick:
		return why
	case <-time.After(3 * time.Second):
		t.Fatal("not closed")
		return ""
	}
}

// first takes the first message of a type.
func first(map[string]any) bool { return true }

// goTo is what a page does to go to a breakout room: a connection to it first, then leaving the main room.
func goTo(t *testing.T, main *Room, m *member, who Identity, n int) *member {
	t.Helper()
	child, why := main.Breakout(who, n)
	if why != "" {
		t.Fatalf("breakout %d for %s: %s", n, who.Name, why)
	}
	o, ok := child.Join(context.Background(), who, Caps{}, "", false)
	if !ok {
		t.Fatalf("breakout room refused %s: %s", who.Name, o.Refused)
	}
	in := &member{t: t, out: o}
	in.next("welcome")
	main.Receive(m.out.Peer, &In{T: "move", Value: strconv.Itoa(n)})
	if why := kicked(t, m); why != "moved" {
		t.Fatalf("main connection: %s", why)
	}
	return in
}

func rooms(v map[string]any) []map[string]any {
	var out []map[string]any
	for _, r := range v["x"].(map[string]any)["rooms"].([]any) {
		out = append(out, r.(map[string]any))
	}
	return out
}

func TestBreakoutRooms(t *testing.T) {
	c := &clock{}
	r, ev := room(t, Config{StartWithoutHost: true, Organizer: "h", Now: c.now})
	h, _ := enter(t, r, host("h"), false)
	h.next("welcome")
	a, _ := enter(t, r, user("a"), false)
	a.next("welcome")
	b, _ := enter(t, r, user("b"), false)
	b.next("welcome")

	r.Receive(a.out.Peer, &In{T: "breakout_open", Breakout: &BreakoutPlan{Rooms: []BreakoutIn{{Name: "One"}}}})
	if ref := a.next("refused"); ref["reason"] != "not_host" {
		t.Fatalf("a member opened breakout rooms: %v", ref)
	}
	// Someone in two rooms: refused.
	r.Receive(h.out.Peer, &In{T: "breakout_open", Breakout: &BreakoutPlan{Rooms: []BreakoutIn{
		{People: []string{a.out.Peer.ID}}, {People: []string{a.out.Peer.ID}}}}})
	h.next("refused")
	r.Receive(h.out.Peer, &In{T: "breakout_open", Breakout: &BreakoutPlan{Minutes: 10, Rooms: []BreakoutIn{
		{Name: "One", People: []string{a.out.Peer.ID}}, {People: []string{b.out.Peer.ID}}}}})
	if x := a.until("breakout", first)["x"].(map[string]any); x["room"] != float64(1) || x["go"] != true {
		t.Fatalf("a's room: %v", x)
	}
	if v := rooms(h.next("breakouts")); len(v) != 2 || v[0]["name"] != "One" || v[1]["name"] != "" {
		t.Fatalf("the rooms: %v", v)
	}
	if _, why := r.Breakout(user("a"), 2); why != "not_yours" {
		t.Fatalf("someone else's room: %q", why)
	}
	// Someone not in the meeting (waiting, removed, never let in) gets no room.
	if _, why := r.Breakout(user("z"), 1); why != "not_here" {
		t.Fatalf("a stranger's room: %q", why)
	}

	// a goes: out of the main room without leaving the meeting.
	ina := goTo(t, r, a, user("a"), 1)
	if l := h.until("leave", func(v map[string]any) bool { return v["id"] == a.out.Peer.ID }); l["reason"] != "breakout" {
		t.Fatalf("leave: %v", l)
	}
	if v := rooms(h.until("breakouts", func(v map[string]any) bool { return len(rooms(v)[0]["here"].([]any)) == 1 })); v[0]["here"].([]any)[0] != "a" {
		t.Fatalf("who is in room one: %v", v)
	}
	r.Do(func(*Room) {})
	if left := ev.snapshot().left; len(left) != 0 {
		t.Fatalf("going to a breakout room counted as leaving: %v", left)
	}
	// Chat in a breakout room is kept with the meeting.
	child, _ := r.Breakout(host("h"), 1)
	child.Receive(ina.out.Peer, &In{T: "chat", Text: "in room one"})
	ina.until("chat", first)
	// a asks for help: the hosts see it, until one of them goes there.
	child.Receive(ina.out.Peer, &In{T: "help"})
	ina.until("help", first)
	h.until("breakouts", func(v map[string]any) bool { return rooms(v)[0]["help"] == true })
	r.Breakout(host("h"), 1)
	h.until("breakouts", func(v map[string]any) bool { return rooms(v)[0]["help"] == false })
	// A host's message reaches every room, or the one it is for.
	r.Receive(h.out.Peer, &In{T: "breakout_say", Text: "Five minutes left"})
	if x := ina.until("announce", first)["x"].(map[string]any); x["text"] != "Five minutes left" || x["name"] != "h" {
		t.Fatalf("announcement: %v", x)
	}
	r.Receive(h.out.Peer, &In{T: "breakout_say", Text: "Room two only", Value: "2"})
	r.Receive(h.out.Peer, &In{T: "breakout_say", Text: "Room one only", Value: "1"})
	if x := ina.until("announce", first)["x"].(map[string]any); x["text"] != "Room one only" {
		t.Fatalf("a message for another room reached room one: %v", x)
	}
	// More time: everyone, breakout rooms included, sees when the rooms close now.
	r.Receive(h.out.Peer, &In{T: "breakout_time", Value: "5"})
	want := float64(c.now().Add(15 * time.Minute).UnixMilli())
	if v := ina.until("breakouts", func(v map[string]any) bool {
		x, _ := v["x"].(map[string]any)["closes"].(float64)
		return x > want-2000
	}); v == nil {
		t.Fatal("no new closing time")
	}

	// The host didn't let people come back early: a reloaded page comes in, and is sent back to its room.
	back, why := enter(t, r, user("a"), false)
	if why != "" {
		t.Fatalf("coming back: %q", why)
	}
	back.next("welcome")
	if x := back.until("breakout", first)["x"].(map[string]any); x["room"] != float64(1) || x["go"] != true {
		t.Fatalf("sent back: %v", x)
	}
	ina = goTo(t, r, back, user("a"), 1)

	// Time is up: the rooms close and their people come back, as the same visit to the meeting.
	c.skip(16 * time.Minute)
	if why := kicked(t, ina); why != "breakout_closed" {
		t.Fatalf("breakout room: %s", why)
	}
	again, why := enter(t, r, user("a"), false)
	if why != "" {
		t.Fatalf("coming back: %q", why)
	}
	again.next("welcome")
	r.Do(func(*Room) {})
	got := ev.snapshot()
	if len(got.joined) != 3 || len(got.left) != 0 {
		t.Fatalf("attendance after a breakout: %+v", got)
	}
	if s := ev.saidSoFar(); len(s) != 1 || s[0] != "a:in room one" {
		t.Fatalf("breakout chat: %v", s)
	}
}

func TestBreakoutChooseAndStragglers(t *testing.T) {
	c := &clock{}
	r, ev := room(t, Config{StartWithoutHost: true, Organizer: "h", Now: c.now})
	h, _ := enter(t, r, host("h"), false)
	h.next("welcome")
	a, _ := enter(t, r, user("a"), false)
	a.next("welcome")
	r.Receive(h.out.Peer, &In{T: "breakout_open", Breakout: &BreakoutPlan{Choose: true, CanReturn: true, Rooms: []BreakoutIn{{}, {}}}})
	a.until("breakouts", first)
	// People choose any room, and may come back while the rooms are open: then they stay.
	goTo(t, r, a, user("a"), 2)
	back, why := enter(t, r, user("a"), false)
	if why != "" {
		t.Fatalf("coming back while open: %q", why)
	}
	back.next("welcome")
	if x := back.until("breakout", first)["x"].(map[string]any); x["room"] != float64(2) || x["go"] != false {
		t.Fatalf("came back on purpose, yet sent away: %v", x)
	}
	// Then goes again and never comes back: once the rooms close, they count as gone.
	goTo(t, r, back, user("a"), 1)
	r.Receive(h.out.Peer, &In{T: "breakout_close"})
	h.until("breakouts", func(v map[string]any) bool { return v["x"].(map[string]any)["open"] == false })
	c.skip(5 * time.Second) // two graces of the test's 2 s
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && len(ev.snapshot().left) == 0 {
		time.Sleep(50 * time.Millisecond)
	}
	if left := ev.snapshot().left; len(left) != 1 || left[0] != "a:left" {
		t.Fatalf("a straggler: %v", left)
	}
	// The host leaving now ends the room: nobody is away any more.
	r.Receive(h.out.Peer, &In{T: "leave"})
	select {
	case <-r.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("the room stayed open")
	}
}

// A meeting whose people are all in breakout rooms goes on, and ending it ends the rooms.
func TestBreakoutEndsWithTheMeeting(t *testing.T) {
	r, _ := room(t, Config{StartWithoutHost: true, Organizer: "h"})
	h, _ := enter(t, r, host("h"), false)
	h.next("welcome")
	r.Receive(h.out.Peer, &In{T: "breakout_open", Breakout: &BreakoutPlan{Rooms: []BreakoutIn{{}}}})
	h.until("breakouts", first)
	in := goTo(t, r, h, host("h"), 1)
	time.Sleep(1200 * time.Millisecond) // a tick of the main room with nobody in it
	select {
	case <-r.Done():
		t.Fatal("the meeting closed while its host was in a breakout room")
	default:
	}
	if child, _ := r.Breakout(user("z"), 1); child != nil {
		t.Fatal("a breakout room for someone never in the meeting")
	}
	r.Do(func(r *Room) { r.End("", "ended_by_admin") })
	if why := kicked(t, in); why != "ended_by_admin" {
		t.Fatalf("breakout room: %s", why)
	}
}

// Leaving the meeting from a breakout room counts then; going back to the main room doesn't count at all; someone a
// host removes in a breakout room is out of the meeting.
func TestLeavingFromABreakoutRoom(t *testing.T) {
	r, ev := room(t, Config{StartWithoutHost: true, Organizer: "h"})
	h, _ := enter(t, r, host("h"), false)
	h.next("welcome")
	a, _ := enter(t, r, user("a"), false)
	a.next("welcome")
	b, _ := enter(t, r, user("b"), false)
	b.next("welcome")
	c, _ := enter(t, r, user("c"), false)
	c.next("welcome")
	r.Receive(h.out.Peer, &In{T: "breakout_open", Breakout: &BreakoutPlan{Choose: true, CanReturn: true, Rooms: []BreakoutIn{{}}}})
	h.until("breakouts", first)
	ina := goTo(t, r, a, user("a"), 1)
	inb := goTo(t, r, b, user("b"), 1)
	inc := goTo(t, r, c, user("c"), 1)
	// A page in a breakout room that reconnects gets a ticket again.
	if _, why := r.Breakout(user("a"), 1); why != "" {
		t.Fatalf("reconnecting: %q", why)
	}
	child, _ := r.Breakout(user("a"), 1)

	child.Receive(inc.out.Peer, &In{T: "back"})
	child.Receive(ina.out.Peer, &In{T: "leave"})
	hc := goTo(t, r, h, host("h"), 1)
	child.Receive(hc.out.Peer, &In{T: "remove", ID: inb.out.Peer.ID})
	if why := kicked(t, inb); why != "removed" {
		t.Fatalf("b: %s", why)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && len(ev.snapshot().left) < 2 {
		time.Sleep(20 * time.Millisecond)
	}
	got := ev.snapshot().left
	if len(got) != 2 || !(got[0] == "a:left" && got[1] == "b:removed" || got[0] == "b:removed" && got[1] == "a:left") {
		t.Fatalf("left: %v", got)
	}
	if _, why := enter(t, r, user("b"), false); why != "removed" {
		t.Fatalf("b came back after being removed: %q", why)
	}
	// c went back to the main room: the same visit.
	back, why := enter(t, r, user("c"), false)
	if why != "" {
		t.Fatalf("c: %q", why)
	}
	back.next("welcome")
	r.Do(func(*Room) {})
	if j := ev.snapshot().joined; len(j) != 4 {
		t.Fatalf("joined: %v", j)
	}
}
