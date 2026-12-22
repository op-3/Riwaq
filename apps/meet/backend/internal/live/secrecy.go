package live

import (
	"encoding/base64"
	"encoding/json"
)

// Meetings encrypted end to end. The pages make and hold the keys (frontend media/secrecy.ts); this server passes on
// public keys, sealed messages it can't open, and nothing in clear that only the meeting's people should read: no
// chat text, polls or announcements. Recording and captions refuse such a meeting in their own files.

const (
	publicKeyBytes = 65       // an uncompressed P-256 point
	sealedMax      = 16 << 10 // a chat message of chatMaxRunes, encrypted and in base64
	sealedKeyMax   = 1 << 10
)

// publicKey reports whether k looks like a page's public key. Whether it is a point on the curve, and whose, the
// other pages check themselves: they don't trust this server with it.
func publicKey(k string) bool {
	b, err := base64.StdEncoding.DecodeString(k)
	return err == nil && len(b) == publicKeyBytes && b[0] == 4
}

// passKeys gives each person the key sealed for them by p.
func (r *Room) passKeys(p *Peer, keys map[string]json.RawMessage) {
	if !r.cfg.E2EE {
		return
	}
	for id, k := range keys {
		if to := r.peers[id]; to != nil && to != p && len(k) <= sealedKeyMax {
			r.send(to, out{T: "key", From: p.ID, Data: k})
		}
	}
}

// saySealed passes on a chat message this server can't read; it is not kept, so people who come later don't have it.
func (r *Room) saySealed(p *Peer, sealed json.RawMessage) {
	if len(sealed) == 0 || len(sealed) > sealedMax {
		r.send(p, out{T: "refused", Reason: "invalid", ID: "chat"})
		return
	}
	r.chatSeq++
	r.broadcast("", out{T: "chat", Extra: ChatView{ID: r.chatSeq, From: p.ID, Name: p.Who.Name, Sealed: sealed, At: r.cfg.Now().UnixMilli()}})
}
