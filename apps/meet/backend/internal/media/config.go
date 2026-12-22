package media

import (
	"sync/atomic"

	"riwaq/meet/internal/live"
)

// The contexts the secrets of media servers and relays are sealed under in Meet's database.
const (
	ServerSecret = "meet.media_server"
	RelaySecret  = "meet.relay"
)

// LiveRelays is the relay list as it is now; an administrator's change replaces it while meetings run.
type LiveRelays struct{ p atomic.Pointer[Relays] }

func (l *LiveRelays) Set(r *Relays) { l.p.Store(r) }

// Own is the relay installed with Meet, if there is one.
func (l *LiveRelays) Own() (RelayServer, bool) {
	if r := l.p.Load(); r != nil {
		for _, s := range r.Servers {
			if s.Own {
				return s, true
			}
		}
	}
	return RelayServer{}, false
}

func (l *LiveRelays) ICE(identity string) []live.ICEServer {
	if r := l.p.Load(); r != nil {
		return r.ICE(identity)
	}
	return nil
}
