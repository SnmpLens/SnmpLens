//go:build !js

package dnscheck

import (
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"
)

// A server asked over HTTPS answers once, ends the connection and takes its time over the
// next: the question is given up while a connection is still being made for it, which the
// race detector sees when that one says of the line what came of it. None is left open.
func TestAConnectionThatComesTooLateIsNobodys(t *testing.T) {
	var made, open atomic.Int32
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		m, answer := new(dns.Msg), new(dns.Msg)
		if m.Unpack(b) != nil {
			return
		}
		b, _ = answer.SetReply(m).Pack()
		w.Header().Set("Content-Type", "application/dns-message")
		w.Header().Set("Connection", "close")
		_, _ = w.Write(b)
	}))
	s.TLS = &tls.Config{NextProtos: []string{"http/1.1"}, GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
		if made.Add(1) > 2 { // the first is refused, being signed by nobody
			time.Sleep(300 * time.Millisecond)
		}
		return nil, nil
	}}
	s.Config.ConnState = func(_ net.Conn, is http.ConnState) {
		switch is {
		case http.StateNew:
			open.Add(1)
		case http.StateClosed:
			open.Add(-1)
		}
	}
	s.StartTLS()
	defer s.Close()
	to, err := ParseServer("https://" + s.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c := &check{Request: Request{Timeout: 30 * time.Second}}
	l := c.open(t.Context(), to)
	q := asking{name: "a.example.", typ: dns.TypeA}
	if r := l.ask(t.Context(), q); r.msg == nil {
		t.Fatalf("%+v", r)
	}
	c.Timeout = 200 * time.Millisecond
	for range 3 {
		if r := l.ask(t.Context(), q); r.msg != nil || r.why != Silent {
			t.Errorf("%+v", r)
		}
	}
	l.close()
	for end := time.Now().Add(30 * time.Second); open.Load() > 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d connections are still open", open.Load())
		}
	}
}
