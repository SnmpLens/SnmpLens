package syslog_test

import (
	"bufio"
	"context"
	"crypto/tls"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/pkg/finding"
	. "SnmpLens/pkg/syslog"
	"SnmpLens/pkg/syslog/syslogtest"
)

func codes(list []finding.Finding) string {
	var out []string
	for _, f := range list {
		out = append(out, f.Code)
	}
	return strings.Join(out, " ")
}

func run(t *testing.T, c Try) TryReport {
	t.Helper()
	if c.Lines == 0 {
		c.Lines = 1
	}
	r, err := c.Run(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// serves answers each connection to a port of its own.
func serves(t *testing.T, do func(net.Conn)) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				do(c)
			}()
		}
	}()
	return ln.Addr().String()
}

func TestACollectorIsSentLinesThatSayTheyAreATest(t *testing.T) {
	c := syslogtest.New(t, "udp")
	r := run(t, Try{To: c.Address, Lines: 3, Facility: 16, Severity: 5, Host: "sw1", App: "me"})
	if codes(r.Findings) != "sentUDP clear" || len(r.Sent) != 1 || r.Sent[0].Lines != 3 || r.From == "" || r.Mark == "" {
		t.Errorf("%+v", r)
	}
	lines := c.Lines()
	if len(lines) != 3 || !strings.HasPrefix(lines[2], "<133>1 ") || !strings.Contains(lines[2], " sw1 me - test - ") || !strings.Contains(lines[2], "TEST "+r.Mark+": line 3 of 3") {
		t.Errorf("%q", lines)
	}

	// Over a stream, one that takes both ways says nothing of either.
	both := serves(t, func(c net.Conn) { _, _ = io.Copy(io.Discard, c) })
	if r = run(t, Try{To: "tcp://" + both}); codes(r.Findings) != "taken framings clear" || len(r.Sent) != 2 {
		t.Errorf("%+v", r)
	}
}

// One that takes a single way ends the connection of the other.
func TestTheFramingACollectorTakesIsFound(t *testing.T) {
	takes := func(good func(byte) bool) string {
		return serves(t, func(c net.Conn) {
			r := bufio.NewReader(c)
			if b, err := r.ReadByte(); err == nil && good(b) {
				_, _ = io.Copy(io.Discard, r)
			}
		})
	}
	for want, good := range map[string]func(byte) bool{
		"counted clear": func(b byte) bool { return b != '<' },
		"newline clear": func(b byte) bool { return b == '<' },
		"ended clear":   func(byte) bool { return false },
	} {
		if r := run(t, Try{To: "tcp://" + takes(good)}); codes(r.Findings) != want {
			t.Errorf("%s: %+v", want, r)
		}
	}
}

func TestTheCertificateOfACollectorIsLookedAt(t *testing.T) {
	c := syslogtest.New(t, "tls")
	r := run(t, Try{To: c.Address})
	if !strings.Contains(codes(r.Findings), "untrusted") || r.TLS == nil || r.TLS.Refused == "" || r.TLS.Version != "TLS 1.3" {
		t.Errorf("%+v %+v", r, r.TLS)
	}
	if r = run(t, Try{To: c.Address, Authorities: c.Authority}); strings.Contains(codes(r.Findings), "untrusted") || r.TLS.Refused != "" || !strings.Contains(codes(r.Findings), "ends") {
		t.Errorf("%+v %+v", r, r.TLS)
	}
	// This one reads a count and nothing else.
	c.Wait(t, slices.Clone(c.Lines())...)
	if lines := strings.Join(c.Lines(), "\n"); !strings.Contains(lines, "TEST "+r.Mark) {
		t.Errorf("%q", lines)
	}
	if r = run(t, Try{To: c.Address, Authorities: "nothing"}); codes(r.Findings) != "given" {
		t.Errorf("%+v", r)
	}
}

func TestWhyNothingArrivesIsSaid(t *testing.T) {
	free, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := free.LocalAddr().String()
	free.Close()
	plain := serves(t, func(c net.Conn) {
		_, _ = c.Write([]byte("220 this is mail\r\n"))
		_, _ = io.Copy(io.Discard, c) // Windows drops what it had not read of one that was ended on it
	})
	for want, to := range map[string]string{
		"closedUDP clear": "udp://" + closed,
		"refused":         "tcp://" + closed,
		"notTLS":          "tls://" + plain,
		"name":            "udp://nowhere.invalid",
	} {
		if r := run(t, Try{To: to}); codes(r.Findings) != want {
			t.Errorf("%s: %+v", want, r)
		}
	}
	for _, bad := range []Try{{To: "udp://-h", Lines: 1}, {To: "sctp://a", Lines: 1}, {To: "a", Lines: 1},
		{To: "udp://" + closed, Lines: MaxLines + 1}, {To: "udp://" + closed, Lines: 1, Severity: 8},
		{To: "udp://" + closed, Lines: 1, Timeout: 365 * 24 * time.Hour}} {
		if _, err := bad.Run(t.Context(), nil); err == nil {
			t.Errorf("%+v is taken", bad)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r, err := (Try{To: "udp://" + closed, Lines: 1}).Run(ctx, nil); err != nil || !r.Stopped || len(r.Findings) != 0 {
		t.Errorf("%+v %v", r, err)
	}
}

// heard gathers what a listener tells.
type heard struct {
	mu   sync.Mutex
	list []Heard
	lost int
}

func (h *heard) tell(list []Heard, lost int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.list, h.lost = append(h.list, list...), h.lost+lost
}

func (h *heard) wait(t *testing.T, n int) []Heard {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		h.mu.Lock()
		list := slices.Clone(h.list)
		h.mu.Unlock()
		if len(list) >= n {
			h.mu.Lock()
			h.list = nil
			h.mu.Unlock()
			return list
		}
		if time.Now().After(end) {
			t.Fatalf("%d heard, not %d: %+v", len(list), n, list)
		}
	}
}

func listens(t *testing.T) (*heard, string) {
	l, err := Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	h := &heard{}
	over := make(chan struct{})
	go func() {
		defer close(over)
		l.Run(ctx, h.tell)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-over:
		case <-time.After(10 * time.Second):
			t.Error("it goes on")
		}
	})
	return h, net.JoinHostPort("127.0.0.1", strconv.Itoa(l.Port()))
}

// The test hears itself: each way, framed both ways.
func TestWhatIsSentHereIsHeard(t *testing.T) {
	h, at := listens(t)
	for protocol, n := range map[string]int{UDP: 2, TCP: 4, TLS: 4} {
		r := run(t, Try{To: protocol + "://" + at, Lines: 2, Severity: 6})
		list := h.wait(t, n)
		if len(list) != n {
			t.Errorf("%s: %+v", protocol, list)
		}
		framings := map[string]int{}
		for _, l := range list {
			framings[l.Framing]++
			if l.Protocol != protocol || !strings.Contains(l.Text, "TEST "+r.Mark) || l.Severity() != 6 || len(l.Findings) != 0 && codes(l.Findings) != "localhost" {
				t.Errorf("%s: %+v", protocol, l)
			}
		}
		if protocol != UDP && (framings[Counted] != 2 || framings[Ended] != 2) {
			t.Errorf("%s: %v", protocol, framings)
		}
	}
}

// A sender that refuses the certificate, one that stops half way and one that never ends its
// line are each said.
func TestASenderThatDoesNotEndIsSaid(t *testing.T) {
	h, at := listens(t)
	if _, err := tls.Dial("tcp", at, &tls.Config{ServerName: "logs.example"}); err == nil {
		t.Fatal("a certificate made for the moment is trusted")
	}
	if l := h.wait(t, 1)[0]; codes(l.Findings) != "refusedOurs" || l.Protocol != TLS {
		t.Errorf("%+v", l)
	}
	send := func(s string) {
		c, err := net.Dial("tcp", at)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = c.Write([]byte(s))
		_ = c.(*net.TCPConn).CloseWrite()
		_, _ = io.Copy(io.Discard, c)
		c.Close()
	}
	send("50 <13>1 - a b")
	if l := h.wait(t, 1)[0]; codes(l.Findings) != "cut" {
		t.Errorf("%+v", l)
	}
	send(strings.Repeat("x", 70_000))
	if l := h.wait(t, 1)[0]; codes(l.Findings) != "endless" {
		t.Errorf("%+v", l)
	}
	// A line with nothing after it is whole all the same.
	send("<13>Dec 27 01:02:03 a b: the last")
	if l := h.wait(t, 1)[0]; l.Text != "the last" {
		t.Errorf("%+v", l)
	}
}

func TestAPortThatIsTakenIsSaid(t *testing.T) {
	l, err := Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer func() { cancel(); l.Run(ctx, nil) }()
	if other, err := Listen(l.Port()); err == nil {
		other.Run(ctx, nil)
		t.Error("two listen on one port")
	}
}
