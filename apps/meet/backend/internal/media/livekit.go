// Package media connects Meet to its media servers (self-hosted LiveKit) and relays (TURN): placing meetings on
// servers, issuing short-lived tokens that allow one participant into one room, and the server API that moderation
// and recording use. LiveKit's API is Twirp: JSON over HTTP POST, authorized by a token signed with the server's
// API secret, so no LiveKit library is needed.
package media

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"riwaq/meet/internal/live"
)

// VideoGrant is LiveKit's "video" claim.
type VideoGrant struct {
	Room              string   `json:"room,omitempty"`
	RoomJoin          bool     `json:"roomJoin,omitempty"`
	RoomAdmin         bool     `json:"roomAdmin,omitempty"`
	RoomList          bool     `json:"roomList,omitempty"`
	RoomCreate        bool     `json:"roomCreate,omitempty"`
	RoomRecord        bool     `json:"roomRecord,omitempty"`
	CanPublish        *bool    `json:"canPublish,omitempty"`
	CanSubscribe      *bool    `json:"canSubscribe,omitempty"`
	CanPublishData    *bool    `json:"canPublishData,omitempty"`
	CanPublishSources []string `json:"canPublishSources,omitempty"`
	CanUpdateMetadata *bool    `json:"canUpdateOwnMetadata,omitempty"`
	Hidden            bool     `json:"hidden,omitempty"`
}

type claims struct {
	Issuer   string     `json:"iss"`
	Subject  string     `json:"sub,omitempty"`
	Name     string     `json:"name,omitempty"`
	NotAfter int64      `json:"exp"`
	NotBefor int64      `json:"nbf"`
	ID       string     `json:"jti,omitempty"`
	Video    VideoGrant `json:"video"`
}

// Sign makes a LiveKit access token (a JWT signed with HMAC-SHA256).
func Sign(key, secret string, c claims) (string, error) {
	if key == "" || len(secret) < 32 {
		return "", errors.New("media server key or secret missing (the secret needs at least 32 characters)")
	}
	head := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	c.Issuer = key
	body, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	msg := head + "." + base64.RawURLEncoding.EncodeToString(body)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(msg))
	return msg + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// Verify checks a token signed with secret and returns its claims: LiveKit's webhooks carry one.
func Verify(token, key, secret string, now time.Time) (claims, error) {
	var c claims
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return c, errors.New("not a token")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(parts[0] + "." + parts[1]))
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !hmac.Equal(sig, mac.Sum(nil)) {
		return c, errors.New("bad signature")
	}
	var head struct{ Alg string }
	if b, err := base64.RawURLEncoding.DecodeString(parts[0]); err != nil || json.Unmarshal(b, &head) != nil || head.Alg != "HS256" {
		return c, errors.New("bad header")
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || json.Unmarshal(b, &c) != nil {
		return c, errors.New("bad claims")
	}
	if c.Issuer != key || now.Unix() > c.NotAfter || now.Unix() < c.NotBefor-60 {
		return c, errors.New("expired or not ours")
	}
	return c, nil
}

func yes(v bool) *bool { return &v }

// Server is one media server as Meet reaches it.
type Server struct {
	ID     string
	URL    string // what pages connect to: wss://…
	API    string // what Meet calls: http(s)://…, on the private network for the local server
	Key    string
	Secret string
	HTTP   *http.Client
	Now    func() time.Time
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Token lets one participant join one room. It is short-lived: LiveKit's own refresh keeps a connected page in.
func (s *Server) Token(room string, g live.Grant) (string, error) {
	now := s.now()
	v := VideoGrant{Room: room, RoomJoin: true, CanSubscribe: yes(true), CanPublishData: yes(false), CanUpdateMetadata: yes(false),
		CanPublish: yes(len(g.Publish) > 0), CanPublishSources: g.Publish, Hidden: g.Hidden}
	return Sign(s.Key, s.Secret, claims{Subject: g.Identity, Name: g.Name, NotBefor: now.Unix(), NotAfter: now.Add(2 * time.Minute).Unix(), ID: g.Identity, Video: v})
}

// Call makes one Twirp request, e.g. Call(ctx, "RoomService", "RemoveParticipant", room, in, &out).
func (s *Server) Call(ctx context.Context, service, method string, grant VideoGrant, in, out any) error {
	now := s.now()
	tok, err := Sign(s.Key, s.Secret, claims{NotBefor: now.Unix(), NotAfter: now.Add(time.Minute).Unix(), Video: grant})
	if err != nil {
		return err
	}
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(s.API, "/")+"/twirp/livekit."+service+"/"+method, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	c := s.HTTP
	if c == nil {
		c = http.DefaultClient
	}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode != http.StatusOK {
		var e struct{ Code, Msg string }
		_ = json.Unmarshal(b, &e)
		return &APIError{Status: res.StatusCode, Code: e.Code, Msg: e.Msg}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

type APIError struct {
	Status    int
	Code, Msg string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("media server: %d %s %s", e.Status, e.Code, e.Msg)
}

// Ping checks that the server answers (LiveKit answers "OK" on its root).
func (s *Server) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(s.API, "/")+"/", nil)
	if err != nil {
		return err
	}
	c := s.HTTP
	if c == nil {
		c = http.DefaultClient
	}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("media server answered %d", res.StatusCode)
	}
	return nil
}

// Participant is LiveKit's view of someone in a room.
type Participant struct {
	Identity string  `json:"identity"`
	Tracks   []Track `json:"tracks"`
}

type Track struct {
	SID    string `json:"sid"`
	Source string `json:"source"` // CAMERA, MICROPHONE, SCREEN_SHARE, SCREEN_SHARE_AUDIO
	Muted  bool   `json:"muted"`
}

// Participants lists who is connected to a room on this server.
func (s *Server) Participants(ctx context.Context, room string) ([]Participant, error) {
	var out struct {
		Participants []Participant `json:"participants"`
	}
	err := s.Call(ctx, "RoomService", "ListParticipants", VideoGrant{Room: room, RoomAdmin: true}, map[string]string{"room": room}, &out)
	return out.Participants, err
}

// Remove disconnects a participant from the room's media.
func (s *Server) Remove(ctx context.Context, room, identity string) error {
	err := s.Call(ctx, "RoomService", "RemoveParticipant", VideoGrant{Room: room, RoomAdmin: true}, map[string]string{"room": room, "identity": identity}, nil)
	if e := (*APIError)(nil); errors.As(err, &e) && e.Code == "not_found" {
		return nil
	}
	return err
}

// Mute stops a participant's published track of the given source on the server. Turning a track back on is never
// done remotely: only the person can, from their own device.
func (s *Server) Mute(ctx context.Context, room, identity, source string) error {
	ps, err := s.Participants(ctx, room)
	if err != nil {
		return err
	}
	for _, p := range ps {
		if p.Identity != identity {
			continue
		}
		for _, t := range p.Tracks {
			if t.Source == source && !t.Muted {
				in := map[string]any{"room": room, "identity": identity, "track_sid": t.SID, "muted": true}
				if err := s.Call(ctx, "RoomService", "MutePublishedTrack", VideoGrant{Room: room, RoomAdmin: true}, in, nil); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Allow changes what a participant may publish (for instance no screen sharing), keeping everything else.
func (s *Server) Allow(ctx context.Context, room, identity string, sources []string) error {
	perm := map[string]any{"can_subscribe": true, "can_publish": len(sources) > 0, "can_publish_data": false, "can_publish_sources": upper(sources)}
	return s.Call(ctx, "RoomService", "UpdateParticipant", VideoGrant{Room: room, RoomAdmin: true},
		map[string]any{"room": room, "identity": identity, "permission": perm}, nil)
}

// End closes the room on the server, disconnecting everyone.
func (s *Server) End(ctx context.Context, room string) error {
	err := s.Call(ctx, "RoomService", "DeleteRoom", VideoGrant{Room: room, RoomCreate: true}, map[string]string{"room": room}, nil)
	if e := (*APIError)(nil); errors.As(err, &e) && e.Code == "not_found" {
		return nil
	}
	return err
}

// Rooms lists the rooms open on the server with their participant counts.
func (s *Server) Rooms(ctx context.Context) (map[string]int, error) {
	var out struct {
		Rooms []struct {
			Name         string `json:"name"`
			Participants int    `json:"num_participants"`
		} `json:"rooms"`
	}
	if err := s.Call(ctx, "RoomService", "ListRooms", VideoGrant{RoomList: true}, map[string]any{}, &out); err != nil {
		return nil, err
	}
	m := map[string]int{}
	for _, r := range out.Rooms {
		m[r.Name] = r.Participants
	}
	return m, nil
}

func upper(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = strings.ToUpper(s)
	}
	return out
}
