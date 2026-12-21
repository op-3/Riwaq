package media

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"riwaq/common/testkit"
	"riwaq/meet/internal/live"
)

const key, secret = "riwaq-test", "a-secret-of-at-least-thirty-two-characters"

func TestTokens(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := &Server{Key: key, Secret: secret, Now: func() time.Time { return now }}
	tok, err := s.Token("room-1", live.Grant{Identity: "p1", Name: "Aisha", Publish: []string{"camera", "microphone"}})
	if err != nil {
		t.Fatal(err)
	}
	c, err := Verify(tok, key, secret, now)
	if err != nil {
		t.Fatal(err)
	}
	if c.Subject != "p1" || c.Video.Room != "room-1" || !c.Video.RoomJoin || c.Video.RoomAdmin || *c.Video.CanPublishData || c.NotAfter-c.NotBefor != 120 {
		t.Fatalf("claims: %+v", c)
	}
	if _, err := Verify(tok, key, "another-secret-of-at-least-thirty-two-chars", now); err == nil {
		t.Fatal("a token checked with another secret must fail")
	}
	if _, err := Verify(tok, key, secret, now.Add(3*time.Minute)); err == nil {
		t.Fatal("an expired token must fail")
	}
	if _, err := Verify(tok[:len(tok)-2]+"AA", key, secret, now); err == nil {
		t.Fatal("a changed signature must fail")
	}
	if _, err := Sign(key, "short", claims{}); err == nil {
		t.Fatal("a short secret must be refused")
	}
}

func TestRelayCredentials(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	r := &Relays{Servers: []RelayServer{{URLs: []string{"stun:relay.example.om:3478"}}, {URLs: []string{"turn:relay.example.om:3478"}, Secret: "s3cret"}},
		Life: time.Hour, Now: func() time.Time { return now }}
	ice := r.ICE("p1")
	if len(ice) != 2 || ice[0].Username != "" || ice[1].Username != "1800003600:p1" {
		t.Fatalf("%+v", ice)
	}
	// coturn's use-auth-secret: base64(HMAC-SHA1(secret, username)), checked against a value computed by hand.
	if ice[1].Credential != "Vpo5QB0Mps8ochH/iGreoaIBJOc=" { // openssl dgst -sha1 -hmac s3cret -binary | base64
		t.Fatalf("credential %s", ice[1].Credential)
	}
}

// TestLiveKitAPI runs the server API against a real LiveKit server.
func TestLiveKitAPI(t *testing.T) {
	api := testkit.LiveKit(t, key, secret)
	ctx := context.Background()
	s := &Server{ID: "local", URL: "ws://unused", API: api, Key: key, Secret: secret}
	if err := s.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	if rooms, err := s.Rooms(ctx); err != nil || len(rooms) != 0 {
		t.Fatalf("rooms %v %v", rooms, err)
	}
	if err := s.Call(ctx, "RoomService", "CreateRoom", VideoGrant{RoomCreate: true}, map[string]any{"name": "r1", "empty_timeout": 60}, nil); err != nil {
		t.Fatal(err)
	}
	rooms, err := s.Rooms(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n, ok := rooms["r1"]; !ok || n != 0 {
		t.Fatalf("rooms %v", rooms)
	}
	if ps, err := s.Participants(ctx, "r1"); err != nil || len(ps) != 0 {
		t.Fatalf("participants %v %v", ps, err)
	}
	if err := s.Remove(ctx, "r1", "nobody"); err != nil {
		t.Fatalf("removing someone absent: %v", err)
	}
	if err := s.End(ctx, "r1"); err != nil {
		t.Fatal(err)
	}
	if rooms, _ := s.Rooms(ctx); len(rooms) != 0 {
		t.Fatalf("room still there: %v", rooms)
	}
	// A token for one room gives nothing in another, and a wrong secret nothing at all.
	err = s.Call(ctx, "RoomService", "ListParticipants", VideoGrant{Room: "r2", RoomAdmin: true}, map[string]string{"room": "r3"}, nil)
	if e := (*APIError)(nil); !errors.As(err, &e) || e.Status != 401 && e.Status != 403 {
		t.Fatalf("another room: %v", err)
	}
	bad := &Server{API: api, Key: key, Secret: strings.Repeat("x", 40)}
	if _, err := bad.Rooms(ctx); err == nil {
		t.Fatal("a wrong secret must be refused")
	}
}
