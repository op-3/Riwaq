// Package mailtest is a mail server for tests. It accepts everything and keeps the messages.
package mailtest

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"riwaq/common/testkit"
)

type Server struct {
	Port     int
	Messages chan string
}

// Start offers no encryption. With refuse set, it rejects every recipient.
func Start(t testing.TB, refuse bool) *Server {
	l, err := net.Listen("tcp", testkit.HostAddr()) // Keycloak sends from a container
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := &Server{l.Addr().(*net.TCPAddr).Port, make(chan string, 20)}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go s.talk(c, refuse)
		}
	}()
	return s
}

func (s *Server) talk(c net.Conn, refuse bool) {
	defer c.Close()
	r := bufio.NewReader(c)
	say := func(line string) { fmt.Fprint(c, line+"\r\n") }
	say("220 test")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		switch verb, _, _ := strings.Cut(strings.ToUpper(strings.TrimSpace(line)), " "); {
		case verb == "QUIT":
			say("221 bye")
			return
		case verb == "RCPT" && refuse:
			say("550 no such person")
		case verb == "DATA":
			say("354 go on")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			s.Messages <- b.String()
			say("250 kept")
		default:
			say("250 ok")
		}
	}
}

// Next waits for a message.
func (s *Server) Next(t testing.TB) string {
	t.Helper()
	select {
	case m := <-s.Messages:
		return m
	case <-time.After(30 * time.Second):
		t.Fatal("no message arrived")
		return ""
	}
}
