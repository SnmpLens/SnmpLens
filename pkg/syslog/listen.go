package syslog

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"math/big"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"SnmpLens/pkg/finding"
)

// Heard is a line that was received, and what is wrong with it.
type Heard struct {
	Received time.Time `json:"received"`
	// From is who sent it, by the way Protocol names, and Framing how it was told from the
	// next on a stream.
	From     netip.AddrPort `json:"from"`
	Protocol string         `json:"protocol"`
	Framing  string         `json:"framing,omitempty"`
	Octets   int            `json:"octets"`
	Line
	Findings []finding.Finding `json:"findings,omitempty"`
}

// What a listener holds at most, whoever sends.
const (
	longest   = 64 << 10
	senders   = 200
	waiting   = 2000
	tellEvery = 100 * time.Millisecond
	idle      = 10 * time.Minute
	begins    = 10 * time.Second
	ownBuffer = 4 << 20
)

// Listener hears what is sent to a port of this computer, by UDP, TCP or TLS alike.
type Listener struct {
	udp net.PacketConn
	tcp net.Listener

	mu    sync.Mutex
	heard []Heard
	lost  int
	conns map[net.Conn]bool
	own   *tls.Certificate
}

// Listen opens a port, 0 for any that is free.
func Listen(port int) (*Listener, error) {
	// A port that is free for one may be taken for the other, which only matters when it was
	// not chosen. TCP's first: Windows keeps ranges of them for itself, a hundred in a row.
	for try := 0; ; try++ {
		tcp, err := net.Listen("tcp", net.JoinHostPort("", strconv.Itoa(port)))
		if err != nil {
			return nil, err
		}
		udp, err := net.ListenPacket("udp", net.JoinHostPort("", strconv.Itoa(tcp.Addr().(*net.TCPAddr).Port)))
		if err != nil {
			tcp.Close()
			if port == 0 && try < 10 {
				continue
			}
			return nil, err
		}
		if c, ok := udp.(*net.UDPConn); ok {
			_ = c.SetReadBuffer(ownBuffer) // as much as the system gives: a storm is what one listens for
		}
		return &Listener{udp: udp, tcp: tcp, conns: map[net.Conn]bool{}}, nil
	}
}

// Port is the one it is on.
func (l *Listener) Port() int { return l.udp.LocalAddr().(*net.UDPAddr).Port }

// Run tells what is heard until its context ends, a few at a time, with how many more were
// received than could be told.
func (l *Listener) Run(ctx context.Context, tell func(heard []Heard, lost int)) {
	var of sync.WaitGroup
	of.Go(l.datagrams)
	of.Go(func() { l.streams(&of) })
	every := time.NewTicker(tellEvery)
	defer every.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-every.C:
			if heard, lost := l.taken(); len(heard) > 0 {
				tell(heard, lost)
			}
		}
	}
	l.udp.Close()
	l.tcp.Close()
	l.mu.Lock()
	for c := range l.conns {
		c.Close()
	}
	l.conns = nil
	l.mu.Unlock()
	of.Wait()
}

func (l *Listener) taken() ([]Heard, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	heard, lost := l.heard, l.lost
	l.heard, l.lost = nil, 0
	return heard, lost
}

// take keeps a line until it is told.
func (l *Listener) take(raw []byte, from netip.AddrPort, protocol, framing string, more ...finding.Finding) {
	now := time.Now()
	l.mu.Lock()
	full := len(l.heard) >= waiting
	if full {
		l.lost++
	}
	l.mu.Unlock()
	if full {
		return
	}
	h := Heard{Received: now, From: netip.AddrPortFrom(from.Addr().Unmap(), from.Port()), Protocol: protocol, Framing: framing, Octets: len(raw)}
	if len(raw) > 0 {
		h.Line = Read(raw, now)
		h.Findings = Judge(raw, &h.Line, h.From.Addr(), now)
	}
	h.Findings = append(h.Findings, more...)
	l.mu.Lock()
	l.heard = append(l.heard, h)
	l.mu.Unlock()
}

func (l *Listener) datagrams() {
	buf := make([]byte, longest)
	for {
		n, from, err := l.udp.ReadFrom(buf)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			time.Sleep(time.Millisecond) // one that was refused, which Windows says here
			continue
		}
		if a, ok := from.(*net.UDPAddr); ok && n > 0 {
			l.take(buf[:n], a.AddrPort(), UDP, "")
		}
	}
}

func (l *Listener) streams(of *sync.WaitGroup) {
	for {
		c, err := l.tcp.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		l.mu.Lock()
		room := l.conns != nil && len(l.conns) < senders
		if room {
			l.conns[c] = true
		}
		l.mu.Unlock()
		if !room {
			c.Close()
			continue
		}
		of.Go(func() {
			l.stream(c)
			c.Close()
			l.mu.Lock()
			delete(l.conns, c)
			l.mu.Unlock()
		})
	}
}

// first is a connection whose first octets were looked at.
type first struct {
	net.Conn
	r *bufio.Reader
}

func (f first) Read(b []byte) (int, error) { return f.r.Read(b) }

// stream reads a connection's lines, whichever way they are framed, and does TLS with one
// that begins so.
func (l *Listener) stream(c net.Conn) {
	from := c.RemoteAddr().(*net.TCPAddr).AddrPort()
	say := func(protocol, code string, args ...any) {
		l.take(nil, from, protocol, "", finding.Finding{Grade: finding.Bad, Code: code, Args: args})
	}
	protocol := TCP
	r := bufio.NewReaderSize(c, 4096)
	_ = c.SetReadDeadline(time.Now().Add(idle))
	begin, err := r.Peek(1)
	if err != nil {
		return
	}
	const handshake = 22 // what a connection of TLS begins with, and no line
	if begin[0] == handshake {
		protocol = TLS
		own, err := l.certificate()
		if err != nil {
			return
		}
		s := tls.Server(first{c, r}, &tls.Config{Certificates: []tls.Certificate{*own}, MinVersion: tls.VersionTLS12})
		_ = c.SetDeadline(time.Now().Add(begins))
		if err := s.Handshake(); err != nil {
			say(protocol, "refusedOurs", "error", Escape(err.Error()))
			return
		}
		_ = c.SetDeadline(time.Time{})
		r = bufio.NewReaderSize(s, 4096)
	}
	for {
		_ = c.SetReadDeadline(time.Now().Add(idle))
		raw, framing, err := next(r)
		if len(raw) > 0 && (err == nil || framing == Ended) {
			l.take(raw, from, protocol, framing)
		}
		switch {
		case err == nil:
		case errors.Is(err, errLong):
			say(protocol, "endless", "most", longest)
			return
		case errors.Is(err, io.ErrUnexpectedEOF):
			say(protocol, "cut")
			return
		default:
			return
		}
	}
}

var errLong = errors.New("longer than a line may be")

// next is the next line of a stream: its length then a space before it, or a line feed after.
func next(r *bufio.Reader) (raw []byte, framing string, err error) {
	begin, err := r.Peek(1)
	for ; err == nil && (begin[0] == '\r' || begin[0] == '\n'); begin, err = r.Peek(1) {
		_, _ = r.Discard(1) // what is left of a line that had both a count and an end
	}
	if err != nil {
		return nil, "", err
	}
	if c := begin[0]; c >= '1' && c <= '9' {
		if n, ok := length(r); ok {
			if n > longest {
				return nil, Counted, errLong
			}
			raw = make([]byte, n)
			got, err := io.ReadFull(r, raw)
			if err != nil {
				return raw[:got], Counted, io.ErrUnexpectedEOF
			}
			return raw, Counted, nil
		}
	}
	for {
		part, err := r.ReadSlice('\n')
		raw = append(raw, part...)
		if len(raw) > longest {
			return nil, Ended, errLong
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return raw, Ended, err
	}
}

// length reads the count before a line, and nothing when what is there is no count.
func length(r *bufio.Reader) (int, bool) {
	for n := 2; n <= 7; n++ {
		head, err := r.Peek(n)
		if err != nil {
			return 0, false
		}
		switch c := head[n-1]; {
		case c == ' ':
			count, _ := strconv.Atoi(string(head[:n-1]))
			_, _ = r.Discard(n)
			return count, true
		case c < '0' || c > '9':
			return 0, false
		}
	}
	return 0, false
}

// certificate is one made for the moment. Whoever checks it refuses it, which is said.
func (l *Listener) certificate() (*tls.Certificate, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.own != nil {
		return l.own, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	x := &x509.Certificate{SerialNumber: big.NewInt(now.UnixNano()), Subject: pkix.Name{CommonName: "SnmpLens syslog test"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, x, x, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	l.own = &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	return l.own, nil
}
