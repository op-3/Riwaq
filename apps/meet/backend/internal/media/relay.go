package media

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"strconv"
	"time"

	"riwaq/meet/internal/live"
)

// RelayServer is a STUN/TURN server: Riwaq's own (coturn, installed with Meet) or one the organization runs.
type RelayServer struct {
	URLs   []string // stun:host:3478, turn:host:3478?transport=udp, turn:host:3478?transport=tcp, turns:host:5349?transport=tcp
	Secret string   // the shared secret for time-limited credentials (coturn's use-auth-secret); empty for STUN only
	Own    bool     // installed with Meet, not one an administrator added
}

// Relays issues credentials that work for a limited time, so a credential copied out of a page stops working
// soon after the meeting: the TURN REST convention (username "<expiry>:<id>", password HMAC-SHA1 of it).
type Relays struct {
	Servers []RelayServer
	Life    time.Duration
	Now     func() time.Time
}

func (r *Relays) ICE(identity string) []live.ICEServer {
	now := time.Now
	if r.Now != nil {
		now = r.Now
	}
	life := r.Life
	if life == 0 {
		life = 12 * time.Hour // a long meeting must not lose its relay midway; a restarted page gets new ones
	}
	user := strconv.FormatInt(now().Add(life).Unix(), 10) + ":" + identity
	out := make([]live.ICEServer, 0, len(r.Servers))
	for _, s := range r.Servers {
		if s.Secret == "" {
			out = append(out, live.ICEServer{URLs: s.URLs})
			continue
		}
		mac := hmac.New(sha1.New, []byte(s.Secret))
		mac.Write([]byte(user))
		out = append(out, live.ICEServer{URLs: s.URLs, Username: user, Credential: base64.StdEncoding.EncodeToString(mac.Sum(nil))})
	}
	return out
}
