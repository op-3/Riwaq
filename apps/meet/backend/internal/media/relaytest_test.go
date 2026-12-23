package media

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The signed request of RFC 5769 (2.4): a real implementation's bytes, so that both ends of the test below can't
// share one mistake.
func TestSTUNSignature(t *testing.T) {
	want, _ := hex.DecodeString("000100602112a44278ad3433c6ad72c029da412e00060012e3839ee38388e383aae38383e382afe382b900000015001c662f2f3439396b39353464364f4c33346f4c394653547679363473410014000b6578616d706c652e6f72670000080014f67024656dd64a3e02b8e0712e85c9a28ca89666")
	m, ok := decodeSTUN(want)
	if !ok || len(m.attrs) != 4 {
		t.Fatalf("read %v", m)
	}
	user, realm := "\u30DE\u30C8\u30EA\u30C3\u30AF\u30B9", "example.org"
	if string(m.attr(0x0006)) != user || string(m.attr(0x0014)) != realm {
		t.Fatalf("%q in %q", m.attr(0x0006), m.attr(0x0014))
	}
	key := md5.Sum([]byte(user + ":" + realm + ":TheMatrIX"))
	m.attrs = m.attrs[:3]
	if got := m.encode(key[:]); !bytes.Equal(got, want) {
		t.Fatalf("\n%x\n%x", got, want)
	}
}

// fakeTURN answers as a relay with this shared secret does.
func fakeTURN(secret string, in []byte) []byte {
	m, ok := decodeSTUN(in)
	if !ok {
		return nil
	}
	if m.kind == stunBinding {
		return (&stunMessage{kind: stunBinding | stunOK, id: m.id}).encode(nil)
	}
	refuse := (&stunMessage{kind: m.kind | stunError, id: m.id, attrs: []stunAttr{{0x0009, []byte{0, 0, 4, 1}}, {0x0014, []byte("riwaq.test")}, {0x0015, []byte("nonce")}}}).encode(nil)
	user := m.attr(0x0006)
	if user == nil {
		return refuse
	}
	mac := hmac.New(sha1.New, []byte(secret))
	mac.Write(user)
	key := md5.Sum([]byte(string(user) + ":riwaq.test:" + base64.StdEncoding.EncodeToString(mac.Sum(nil))))
	signed := bytes.Clone(in[:len(in)-24])
	check := hmac.New(sha1.New, key[:])
	check.Write(signed)
	if !hmac.Equal(check.Sum(nil), m.attr(0x0008)) {
		return refuse
	}
	return (&stunMessage{kind: m.kind | stunOK, id: m.id, attrs: []stunAttr{{0x0016, make([]byte, 8)}}}).encode(key[:])
}

func TestRelayTest(t *testing.T) {
	const secret = "the-relay-secret"
	udp, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	go func() {
		buf, lost := make([]byte, 1500), false
		for {
			n, from, err := udp.ReadFrom(buf)
			if err != nil {
				return
			}
			if !lost { // the first packet is lost, as packets are
				lost = true
				continue
			}
			_, _ = udp.WriteTo(fakeTURN(secret, buf[:n]), from)
		}
	}()
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	go func() {
		for {
			c, err := tcp.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				for {
					head := make([]byte, 20)
					if _, err := io.ReadFull(c, head); err != nil {
						return
					}
					rest := make([]byte, binary.BigEndian.Uint16(head[2:]))
					if _, err := io.ReadFull(c, rest); err != nil {
						return
					}
					_, _ = c.Write(fakeTURN(secret, append(head, rest...)))
				}
			}()
		}
	}()
	closed, _ := net.Listen("tcp", "127.0.0.1:0")
	gone := closed.Addr().String()
	closed.Close()

	urls := []string{"stun:" + udp.LocalAddr().String(), "turn:" + udp.LocalAddr().String() + "?transport=udp", "turn:" + tcp.Addr().String() + "?transport=tcp", "turn:" + gone + "?transport=tcp"}
	got := RelayServer{URLs: urls, Secret: secret}.Test(context.Background())
	for i, want := range []string{"", "", "", "unreachable"} {
		if got[i].Error != want || got[i].OK != (want == "") || got[i].URL != urls[i] {
			t.Errorf("%s: %+v, want %q", urls[i], got[i], want)
		}
	}
	for _, r := range (RelayServer{URLs: urls[1:3], Secret: "another-secret-altogether"}).Test(context.Background()) {
		if r.OK || r.Error != "credentials_refused" {
			t.Errorf("a wrong secret: %+v", r)
		}
	}
}

// A private authority nobody trusts yet is named as the reason, for a media server as for a relay.
func TestAnUntrustedCertificateIsNamed(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	_, err := http.Get(srv.URL)
	if err == nil || !CertificateRefused(err) {
		t.Fatalf("got %v", err)
	}
	if CertificateRefused(context.DeadlineExceeded) {
		t.Fatal("a server that is slow is not a certificate problem")
	}
}
