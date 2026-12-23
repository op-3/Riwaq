package media

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/url"
	"riwaq/common/trust"
	"strings"
	"sync"
	"time"
)

// RelayResult is one address of a relay, as this server reached it.
type RelayResult struct {
	URL   string `json:"url"`
	OK    bool   `json:"ok"`
	MS    int64  `json:"ms,omitempty"`
	Error string `json:"error,omitempty"` // unreachable, timeout, certificate, credentials_refused, server_error, invalid
}

// Test asks each address for what pages ask it for: a STUN address for this server's own address, a TURN address for a
// relayed one, with credentials made for the test and given back at once.
func (s RelayServer) Test(ctx context.Context) []RelayResult {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	out := make([]RelayResult, len(s.URLs))
	var user, pass string
	if s.Secret != "" {
		c := (&Relays{Servers: []RelayServer{s}, Life: time.Minute}).ICE("test")[0]
		user, pass = c.Username, c.Credential
	}
	var wg sync.WaitGroup
	for i, u := range s.URLs {
		wg.Go(func() {
			start := time.Now()
			err := askRelay(ctx, u, user, pass)
			out[i] = RelayResult{URL: u, OK: err == nil}
			if err != nil {
				out[i].Error = relayError(err)
				return
			}
			out[i].MS = max(1, time.Since(start).Milliseconds())
		})
	}
	wg.Wait()
	return out
}

var (
	errRelayURL     = errors.New("not a relay address")
	errRelayRefused = errors.New("the relay refused the credentials")
	errRelayAnswer  = errors.New("the relay gave an error")
)

// Trusted are the organization's own certificate authorities, beside the public ones. Nil: the public ones only.
var Trusted *trust.Store

// CertificateRefused reports whether a connection failed because the other end's certificate isn't trusted.
func CertificateRefused(err error) bool {
	var cert *tls.CertificateVerificationError
	var unknown x509.UnknownAuthorityError
	var host x509.HostnameError
	return errors.As(err, &cert) || errors.As(err, &unknown) || errors.As(err, &host)
}

func relayError(err error) string {
	var ne net.Error
	switch {
	case errors.Is(err, errRelayURL):
		return "invalid"
	case errors.Is(err, errRelayRefused):
		return "credentials_refused"
	case errors.Is(err, errRelayAnswer):
		return "server_error"
	case CertificateRefused(err):
		return "certificate"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return "timeout"
	}
	return "unreachable"
}

func askRelay(ctx context.Context, address, user, pass string) error {
	scheme, rest, _ := strings.Cut(address, ":")
	hostport, query, _ := strings.Cut(rest, "?")
	q, err := url.ParseQuery(query)
	if err != nil {
		return errRelayURL
	}
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		host, port = strings.Trim(hostport, "[]"), "3478"
		if scheme == "turns" {
			port = "5349"
		}
	}
	network := "udp"
	if scheme == "turns" || q.Get("transport") == "tcp" {
		network = "tcp"
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(host, port))
	if err != nil {
		return err
	}
	defer conn.Close()
	if t, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(t)
	}
	if scheme == "turns" {
		c := tls.Client(conn, Trusted.TLS(host))
		if err := c.HandshakeContext(ctx); err != nil {
			return err
		}
		conn = c
	}
	x := &stun{conn: conn, datagram: network == "udp"}
	if scheme == "stun" {
		a, err := x.ask(stunBinding, nil, nil)
		if err == nil && a.kind != stunBinding|stunOK {
			err = errRelayAnswer
		}
		return err
	}
	// The first request is refused with the realm and a nonce to sign the second one with.
	udp := []stunAttr{{0x0019, []byte{17, 0, 0, 0}}}
	a, err := x.ask(stunAllocate, udp, nil)
	if err != nil {
		return err
	}
	if a.kind == stunAllocate|stunOK {
		return nil // a relay open to anyone; it works
	}
	realm, nonce := a.attr(0x0014), a.attr(0x0015)
	if a.code() != 401 || realm == nil || nonce == nil {
		return errRelayAnswer
	}
	if user == "" {
		return errRelayRefused
	}
	key := md5.Sum([]byte(user + ":" + string(realm) + ":" + pass)) // the protocol's own, RFC 8489 9.2.2
	who := []stunAttr{{0x0006, []byte(user)}, {0x0014, realm}, {0x0015, nonce}}
	if a, err = x.ask(stunAllocate, append(udp, who...), key[:]); err != nil {
		return err
	}
	if a.kind != stunAllocate|stunOK {
		if a.code() == 401 {
			return errRelayRefused
		}
		return errRelayAnswer
	}
	_, _ = x.ask(stunRefresh, append([]stunAttr{{0x000D, []byte{0, 0, 0, 0}}}, who...), key[:])
	return nil
}

// The little of STUN (RFC 8489) and TURN (RFC 8656) that a test needs.
const (
	stunBinding, stunAllocate, stunRefresh = 0x0001, 0x0003, 0x0004
	stunOK, stunError                      = 0x0100, 0x0110
	stunCookie                             = 0x2112A442
)

type stunAttr struct {
	kind  uint16
	value []byte
}

type stunMessage struct {
	kind  uint16
	id    [12]byte
	attrs []stunAttr
}

func (m *stunMessage) attr(kind uint16) []byte {
	for _, a := range m.attrs {
		if a.kind == kind {
			return a.value
		}
	}
	return nil
}

func (m *stunMessage) code() int {
	if v := m.attr(0x0009); len(v) >= 4 {
		return int(v[2]&7)*100 + int(v[3])
	}
	return 0
}

// encode writes the message, signed when there is a key.
func (m *stunMessage) encode(key []byte) []byte {
	b := binary.BigEndian.AppendUint16(nil, m.kind)
	b = append(b, 0, 0)
	b = binary.BigEndian.AppendUint32(b, stunCookie)
	b = append(b, m.id[:]...)
	put := func(a stunAttr) {
		b = binary.BigEndian.AppendUint16(b, a.kind)
		b = binary.BigEndian.AppendUint16(b, uint16(len(a.value)))
		b = append(b, a.value...)
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
	}
	for _, a := range m.attrs {
		put(a)
	}
	if key != nil { // the length already counts the signature while it is made
		binary.BigEndian.PutUint16(b[2:], uint16(len(b)-20+24))
		mac := hmac.New(sha1.New, key)
		mac.Write(b)
		put(stunAttr{0x0008, mac.Sum(nil)})
	}
	binary.BigEndian.PutUint16(b[2:], uint16(len(b)-20))
	return b
}

func decodeSTUN(b []byte) (*stunMessage, bool) {
	if len(b) < 20 || b[0]&0xC0 != 0 || binary.BigEndian.Uint32(b[4:]) != stunCookie || int(binary.BigEndian.Uint16(b[2:])) != len(b)-20 {
		return nil, false
	}
	m := &stunMessage{kind: binary.BigEndian.Uint16(b)}
	copy(m.id[:], b[8:20])
	for b = b[20:]; len(b) >= 4; {
		kind, n := binary.BigEndian.Uint16(b), int(binary.BigEndian.Uint16(b[2:]))
		if len(b) < 4+n {
			return nil, false
		}
		m.attrs = append(m.attrs, stunAttr{kind, bytes.Clone(b[4 : 4+n])})
		b = b[min(len(b), 4+(n+3)/4*4):]
	}
	return m, true
}

type stun struct {
	conn     net.Conn
	datagram bool
}

// ask sends a request and waits for its answer, sending it again over UDP, where either may be lost.
func (x *stun) ask(kind uint16, attrs []stunAttr, key []byte) (*stunMessage, error) {
	m := &stunMessage{kind: kind, attrs: attrs}
	_, _ = rand.Read(m.id[:])
	b := m.encode(key)
	if !x.datagram {
		if _, err := x.conn.Write(b); err != nil {
			return nil, err
		}
		for {
			head := make([]byte, 20)
			if _, err := io.ReadFull(x.conn, head); err != nil {
				return nil, err
			}
			rest := make([]byte, binary.BigEndian.Uint16(head[2:]))
			if _, err := io.ReadFull(x.conn, rest); err != nil {
				return nil, err
			}
			a, ok := decodeSTUN(append(head, rest...))
			if !ok {
				return nil, errRelayAnswer
			}
			if a.id == m.id {
				return a, nil
			}
		}
	}
	buf := make([]byte, 1500)
	var last error = context.DeadlineExceeded
	for wait := 300 * time.Millisecond; wait < 3*time.Second; wait *= 2 {
		if _, err := x.conn.Write(b); err != nil {
			return nil, err
		}
		_ = x.conn.SetReadDeadline(time.Now().Add(wait))
		for {
			n, err := x.conn.Read(buf)
			if err != nil {
				last = err
				break
			}
			if a, ok := decodeSTUN(buf[:n]); ok && a.id == m.id {
				return a, nil
			}
		}
		var ne net.Error
		if !errors.As(last, &ne) || !ne.Timeout() {
			return nil, last
		}
	}
	return nil, last
}
