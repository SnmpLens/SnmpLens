//go:build !js

package dnscheck

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/miekg/dns"

	"SnmpLens/pkg/moment"
	"SnmpLens/pkg/netaddr"
)

// datagram is what EDNS says this side takes in one: the size that crosses any path without
// being cut (DNS flag day 2020).
const datagram = 1232

// reply is what became of a question.
type reply struct {
	msg    *dns.Msg // nil when there is none, and why then says so
	over   string
	octets int
	took   time.Duration
	why    string
	detail string
}

func (r reply) code() string {
	if r.msg == nil {
		return ""
	}
	return code(r.msg.Rcode)
}

func code(c int) string {
	if name, ok := dns.RcodeToString[c]; ok {
		return name
	}
	return "RCODE" + strconv.Itoa(c)
}

// asking is a question, and how it is put.
type asking struct {
	name string
	typ  uint16
	// alone asks for what the server has itself, signed for the signatures, and trusting for
	// what it would refuse because they are wrong.
	alone, signed, trusting bool
	cookie                  string
}

func (a asking) message() *dns.Msg {
	m := &dns.Msg{
		MsgHdr: dns.MsgHdr{Id: uint16(rand.Uint32()), RecursionDesired: !a.alone, CheckingDisabled: a.trusting,
			AuthenticatedData: !a.signed}, // "say whether you checked" (RFC 6840, 5.7)
		Question: []dns.Question{{Name: a.name, Qtype: a.typ, Qclass: dns.ClassINET}},
	}
	m.SetEdns0(datagram, a.signed)
	if a.cookie != "" {
		m.IsEdns0().Option = append(m.IsEdns0().Option, &dns.EDNS0_COOKIE{Code: dns.EDNS0COOKIE, Cookie: a.cookie})
	}
	return m
}

// plain is the same question for a server that knows nothing of EDNS.
func plain(m *dns.Msg) *dns.Msg {
	p := *m
	p.Id, p.Extra = uint16(rand.Uint32()), nil
	return &p
}

// ask asks a server over UDP: twice, since a datagram may be lost, without EDNS when it does
// not know it, and over TCP when the answer was cut.
func (c *check) ask(ctx context.Context, at netip.AddrPort, q asking) reply {
	m := q.message()
	var r reply
	for range 2 {
		if r = c.exchange(ctx, OverUDP, at, m); r.why != Silent || ctx.Err() != nil {
			break
		}
	}
	if r.msg != nil && r.msg.Rcode == dns.RcodeFormatError && r.msg.IsEdns0() == nil {
		m = plain(m)
		r = c.exchange(ctx, OverUDP, at, m)
	}
	if r.msg == nil || !r.msg.Truncated {
		return r
	}
	if whole := c.exchange(ctx, OverTCP, at, m); whole.msg != nil {
		whole.took += r.took
		return whole
	}
	return r
}

// exchange sends a question once.
func (c *check) exchange(ctx context.Context, over string, at netip.AddrPort, m *dns.Msg) reply {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	start := moment.Now()
	conn, err := new(net.Dialer).DialContext(ctx, over, at.String())
	if err != nil {
		return failed(over, start, err)
	}
	defer conn.Close()
	netaddr.HearRefusals(conn)
	return c.on(ctx, conn, over, start, m)
}

// on asks on a connection there is, which is closed when ctx ends: what is given up is given
// up at once.
func (c *check) on(ctx context.Context, conn net.Conn, over string, start time.Time, m *dns.Msg) reply {
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	_ = conn.SetDeadline(time.Now().Add(c.Timeout))
	if err := c.send(conn, over, m); err != nil {
		return failed(over, start, err)
	}
	for {
		buf, err := receive(conn, over)
		if err != nil {
			return failed(over, start, err)
		}
		if got, err := read(buf, m); got != nil || err != nil {
			r := reply{msg: got, over: over, octets: len(buf), took: moment.Since(start)}
			if err != nil {
				r.why, r.detail = Unreadable, err.Error()
			}
			return r
		}
		// Not the answer to this question: a late one, or a forged one. The next is waited
		// for, until the deadline.
	}
}

func (c *check) send(conn net.Conn, over string, m *dns.Msg) error {
	b, err := m.Pack()
	if err != nil {
		return err
	}
	if over != OverUDP {
		b = append(binary.BigEndian.AppendUint16(nil, uint16(len(b))), b...)
	}
	c.sent.Add(1)
	_, err = conn.Write(b)
	return err
}

func receive(conn net.Conn, over string) ([]byte, error) {
	if over == OverUDP {
		buf := make([]byte, 65535)
		n, err := conn.Read(buf)
		return buf[:max(n, 0)], err
	}
	var size [2]byte
	if _, err := io.ReadFull(conn, size[:]); err != nil {
		return nil, err
	}
	buf := make([]byte, binary.BigEndian.Uint16(size[:]))
	_, err := io.ReadFull(conn, buf)
	return buf, err
}

// read reads an answer, nil when it is to something else. A server that cannot read a question
// may leave it out of its answer.
func read(b []byte, asked *dns.Msg) (*dns.Msg, error) {
	m := new(dns.Msg)
	err := m.Unpack(b)
	if err == nil && len(b) >= 12 && int(binary.BigEndian.Uint16(b[6:])) != len(m.Answer) {
		err = errors.New("it has fewer records than it says")
	}
	if len(b) < 12 || m.Id != asked.Id || !m.Response || m.Opcode != dns.OpcodeQuery {
		return nil, nil
	}
	if len(m.Question) > 0 && len(asked.Question) > 0 {
		q, a := m.Question[0], asked.Question[0]
		if q.Qtype != a.Qtype || q.Qclass != a.Qclass || !strings.EqualFold(q.Name, a.Name) {
			return nil, nil
		}
	}
	if err != nil && !m.Truncated { // cut in the middle of a record: TCP is asked for the whole
		return nil, fmt.Errorf("the answer cannot be read: %w", err)
	}
	return m, nil
}

// failed says why nothing came.
func failed(over string, start time.Time, err error) reply {
	r := reply{over: over, took: moment.Since(start), detail: err.Error()}
	var ne net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled), errors.Is(err, os.ErrDeadlineExceeded),
		errors.Is(err, net.ErrClosed), errors.As(err, &ne) && ne.Timeout():
		r.why = Silent
	case netaddr.Refused(err), over == OverUDP && netaddr.Reset(err): // which is what Windows says of it
		r.why = Closed
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), netaddr.Reset(err), errors.Is(err, syscall.EPIPE):
		r.why = Dropped
	default:
		r.why = Unreachable
	}
	return r
}

// line is a server that is asked several questions: over UDP each goes by itself, and the
// others are asked on one connection, which nobody on the way can read.
type line struct {
	c       *check
	to      Server
	at      netip.AddrPort
	conn    net.Conn
	client  *http.Client
	first   chan net.Conn // the one client begins with, until it takes it
	secured *Secured
	last    reply // why there is no connection
}

// open finds the server and, when it is asked over TLS, connects to it.
func (c *check) open(ctx context.Context, to Server) *line {
	l := &line{c: c, to: to}
	a, err := c.address(ctx, to.Host)
	if err != nil {
		l.last = reply{over: to.Over, why: NoAddress, detail: err.Error()}
		return l
	}
	l.at = netip.AddrPortFrom(a, uint16(to.Port))
	switch to.Over {
	case OverTLS:
		if conn := l.dial(ctx, "dot"); conn != nil {
			l.conn = conn
		}
	case OverHTTPS:
		conn := l.dial(ctx, "h2", "http/1.1")
		if conn == nil {
			break
		}
		// The connection there is, and another when it was closed since. The client makes that
		// one on its own, and may still be at it once the question was given up: it touches
		// nothing of the line.
		l.first = make(chan net.Conn, 1)
		l.first <- conn
		l.client = &http.Client{
			Transport: &http.Transport{ForceAttemptHTTP2: true, MaxResponseHeaderBytes: 64 << 10, DialTLSContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				select {
				case conn := <-l.first:
					return conn, nil
				default:
				}
				again, _, _, err := l.connect(ctx, "h2", "http/1.1")
				if err != nil {
					return nil, err
				}
				return again, nil
			}},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	return l
}

func (l *line) close() {
	if l.conn != nil {
		l.conn.Close()
	}
	if l.client != nil {
		l.client.CloseIdleConnections()
		select {
		case conn := <-l.first:
			conn.Close()
		default:
		}
	}
}

// address is where a server named by its name is, which the system's resolver says.
func (c *check) address(ctx context.Context, host string) (netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return a, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*c.Timeout)
	defer cancel()
	found, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return netip.Addr{}, err
	}
	if len(found) == 0 {
		return netip.Addr{}, fmt.Errorf("%s has no address", host)
	}
	return found[0].Unmap(), nil
}

// connect connects over TLS. A certificate that is refused is said, and the connection made
// all the same: what is asked is no secret, and what is answered is shown with that beside it.
func (l *line) connect(ctx context.Context, protocols ...string) (*tls.Conn, *Secured, time.Duration, error) {
	s := &Secured{Server: l.to.String()}
	conn, took, err := l.handshake(ctx, false, protocols)
	if refused := (*tls.CertificateVerificationError)(nil); errors.As(err, &refused) {
		s.Refused, s.Detail = whyRefused(refused.Err), refused.Err.Error()
		conn, took, err = l.handshake(ctx, true, protocols)
	}
	return conn, s, took, err
}

// dial connects, and says of the line what came of it.
func (l *line) dial(ctx context.Context, protocols ...string) net.Conn {
	conn, s, took, err := l.connect(ctx, protocols...)
	if err != nil {
		l.last = failed(l.to.Over, moment.Now(), err)
		if l.last.took = took; errors.As(err, new(*untold)) {
			l.last.why = NoTLS
		}
		if s.Refused != "" {
			l.secured = s
		}
		return nil
	}
	state := conn.ConnectionState()
	s.Took, s.Version = took, tls.VersionName(state.Version)
	if len(state.PeerCertificates) > 0 {
		leaf := state.PeerCertificates[0]
		s.Certificate = &Certificate{Subject: printable(named(leaf)), Issuer: printable(leaf.Issuer.String()), Until: leaf.NotAfter}
	}
	if l.to.Over == OverHTTPS {
		s.HTTP = "HTTP/1.1"
		if state.NegotiatedProtocol == "h2" {
			s.HTTP = "HTTP/2"
		}
	}
	l.secured = s
	return conn
}

// named is who a certificate is for: many have no subject left, and names alone.
func named(c *x509.Certificate) string {
	if s := c.Subject.String(); s != "" {
		return s
	}
	names := c.DNSNames
	for _, a := range c.IPAddresses {
		names = append(names[:len(names):len(names)], a.String())
	}
	return strings.Join(names[:min(len(names), 4)], ", ")
}

func (l *line) handshake(ctx context.Context, anyway bool, protocols []string) (*tls.Conn, time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*l.c.Timeout)
	defer cancel()
	start := moment.Now()
	plain, err := new(net.Dialer).DialContext(ctx, "tcp", l.at.String())
	if err != nil {
		return nil, moment.Since(start), err
	}
	conn := tls.Client(plain, &tls.Config{ServerName: l.to.Host, RootCAs: l.c.signed, NextProtos: protocols, MinVersion: tls.VersionTLS12, InsecureSkipVerify: anyway})
	if err := conn.HandshakeContext(ctx); err != nil {
		plain.Close()
		return nil, moment.Since(start), &untold{err}
	}
	return conn, moment.Since(start), nil
}

// untold is a server that listens, and does not speak TLS there.
type untold struct{ error }

func (u *untold) Unwrap() error { return u.error }

func whyRefused(err error) string {
	var invalid x509.CertificateInvalidError
	switch {
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return CertExpired
	case errors.As(err, new(x509.HostnameError)):
		return CertName
	case errors.As(err, new(x509.UnknownAuthorityError)):
		return CertAuthority
	}
	return CertOther
}

// ask asks one question on the line.
func (l *line) ask(ctx context.Context, q asking) reply {
	if l.last.why != "" {
		return l.last
	}
	var r reply
	switch l.to.Over {
	case OverUDP:
		return l.c.ask(ctx, l.at, q)
	case OverTCP:
		return l.c.exchange(ctx, OverTCP, l.at, q.message())
	case OverTLS:
		if l.conn == nil {
			if l.conn = l.dial(ctx, "dot"); l.conn == nil {
				return l.last
			}
		}
		if r = l.c.on(ctx, l.conn, OverTLS, moment.Now(), q.message()); r.msg == nil {
			l.conn.Close() // what comes next on it would be the answer to this one
			l.conn = nil
		}
	case OverHTTPS:
		r = l.page(ctx, q)
	}
	return r
}

// page asks over HTTPS (RFC 8484).
func (l *line) page(ctx context.Context, q asking) reply {
	ctx, cancel := context.WithTimeout(ctx, l.c.Timeout)
	defer cancel()
	m := q.message()
	m.Id = 0 // so that what is kept on the way may serve again (4.1)
	b, err := m.Pack()
	start := moment.Now()
	if err != nil {
		return failed(OverHTTPS, start, err)
	}
	host := l.to.Host
	if l.to.Port != 443 || strings.Contains(host, ":") {
		host = net.JoinHostPort(host, strconv.Itoa(l.to.Port))
	}
	u, err := url.Parse("https://" + host + l.to.Path)
	if err != nil {
		return failed(OverHTTPS, start, err)
	}
	ask := (&http.Request{Method: http.MethodPost, URL: u, Host: u.Host, Body: io.NopCloser(bytes.NewReader(b)), ContentLength: int64(len(b)), Header: http.Header{
		"Content-Type": {"application/dns-message"}, "Accept": {"application/dns-message"}, "User-Agent": {""},
	}}).WithContext(ctx)
	l.c.sent.Add(1)
	resp, err := l.client.Do(ask)
	if err != nil {
		return failed(OverHTTPS, start, err)
	}
	defer resp.Body.Close()
	if kind := resp.Header.Get("Content-Type"); resp.StatusCode != http.StatusOK || !strings.HasPrefix(kind, "application/dns-message") {
		r := reply{over: OverHTTPS, took: moment.Since(start), why: NoPage, detail: "HTTP " + strconv.Itoa(resp.StatusCode)}
		if resp.StatusCode == http.StatusOK {
			r.detail = printable(kind[:min(len(kind), 100)])
		}
		return r
	}
	buf, err := io.ReadAll(io.LimitReader(resp.Body, 65535))
	if err != nil {
		return failed(OverHTTPS, start, err)
	}
	got, err := read(buf, m)
	r := reply{msg: got, over: OverHTTPS, octets: len(buf), took: moment.Since(start)}
	if got == nil {
		r.why = Unreadable
		if err != nil {
			r.detail = err.Error()
		}
	}
	return r
}
