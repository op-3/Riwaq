package federation

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"strconv"
	"time"

	"riwaq/common/trust"
)

// startTLS is the LDAP extended request 1.3.6.1.4.1.1466.20037 with message ID 1 (RFC 4511, 4.14.1).
var startTLS = append([]byte{0x30, 0x1d, 0x02, 0x01, 0x01, 0x77, 0x18, 0x80, 0x16}, "1.3.6.1.4.1.1466.20037"...)

// tlsReason connects to the directory as the sign-in service would and says why its certificate is refused:
// unknown_authority, wrong_name, expired, invalid_certificate, or "" when the certificate is accepted or the
// connection fails before it is seen. Keycloak only reports that the connection failed; this names the reason.
// roots are the public authorities and the organization's own, which the sign-in service trusts as well.
func tlsReason(ctx context.Context, host string, port int, useStartTLS bool, roots *x509.CertPool) string {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return ""
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	if useStartTLS {
		if _, err := conn.Write(startTLS); err != nil {
			return ""
		}
		if !startTLSAccepted(conn) {
			return ""
		}
	}
	err = tls.Client(conn, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, RootCAs: roots}).HandshakeContext(ctx)
	return trust.Reason(err)
}

// startTLSAccepted reads the extended response and reports whether its result code is success (0).
func startTLSAccepted(r io.Reader) bool {
	buf := make([]byte, 512)
	n, err := io.ReadAtLeast(r, buf, 2)
	if err != nil {
		return false
	}
	msg := buf[:n]
	// ExtendedResponse is [APPLICATION 24] (0x78); its first element is the ENUMERATED result code (0x0a 0x01 <code>).
	i := bytes.IndexByte(msg, 0x78)
	if i < 0 {
		return false
	}
	j := bytes.Index(msg[i:], []byte{0x0a, 0x01})
	return j >= 0 && i+j+2 < len(msg) && msg[i+j+2] == 0
}
