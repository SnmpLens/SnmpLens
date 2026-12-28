// Package tlscheck looks at what a server offers in TLS: its certificate, every version and
// every cipher that it takes, and what is wrong with them. It connects as an ordinary client
// once or twice, then says hello in ways that no library offers any more, and hangs up at the
// answer: no key is made, nothing is tried but what the server accepts.
package tlscheck

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/textproto"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ocsp"

	"SnmpLens/pkg/certificate"
	"SnmpLens/pkg/netaddr"
)

// MaxConnections is how many times a server is called at the most, atOnce of them together.
const (
	MaxConnections = 100
	atOnce         = 4
)

const (
	usualTimeout = 5 * time.Second
	maxTimeout   = 30 * time.Second
	// often is the least between two reports of what is found meanwhile.
	often = 250 * time.Millisecond
	// maxOthers is how many certificates are described beside the first.
	maxOthers = 3
)

// ErrBrowser is what the browser demo answers.
var ErrBrowser = errors.New("a server is asked over the network of the computer it runs on, which a web page has no access to: download SnmpLens to look at yours")

// check is one under way.
type check struct {
	timeout  time.Duration
	name     string // the one the certificate is held to, and asked for unless it is an address
	protocol string
	port     int
	at       netip.AddrPort
	roots    *x509.CertPool
	said     func(Report)
	slots    chan struct{}

	mu     sync.Mutex
	report Report
	last   time.Time
	seen   map[[32]byte]bool
	// sure is a hello that was accepted: sent again, it tells a server that refuses from one
	// that stopped answering.
	sure *hello
	// alerts says that it has refused something in an alert, as it should.
	alerts bool
}

// schemes are what comes before the server when an address is pasted, and the port it stands
// for.
var schemes = map[string]int{"https": 443, "wss": 443, "ldap": 389, "ldaps": 636, "imap": 143, "imaps": 993, "pop3": 110, "pop3s": 995, "smtp": 25,
	"smtps": 465, "submission": 587, "ftp": 21, "ftps": 990, "postgres": 5432, "postgresql": 5432, "rdp": 3389, "mqtts": 8883, "amqps": 5671, "sips": 5061}

// Target is where a request goes: the host, the port and the protocol, which follow from each
// other when one is not given.
func (q Request) Target() (host string, port int, protocol string) {
	server, port := strings.TrimSpace(q.Server), q.Port
	if scheme, rest, ok := strings.Cut(server, "://"); ok {
		server = rest
		if i := strings.IndexAny(rest, "/?#"); i >= 0 {
			server = rest[:i]
		}
		if port == 0 {
			port = schemes[strings.ToLower(scheme)]
		}
	}
	server = server[strings.LastIndex(server, "@")+1:] // nobody's password goes any further
	host, named := netaddr.SplitTarget(server, 0)
	if named != 0 {
		port = named
	}
	protocol = q.Protocol
	switch {
	case port == 0:
		port = portOf(protocol)
	case protocol == "":
		protocol = ByPort(port)
	}
	if protocol == "" {
		protocol = Direct
	}
	return host, port, protocol
}

// Check looks at a server until there is no more to find. said, which may be nil, is given
// what there is each time there is more, the certificate at once.
func Check(ctx context.Context, q Request, said func(Report)) (Report, error) {
	host, port, protocol := q.Target()
	if err := netaddr.ValidTarget(host); err != nil {
		return Report{}, err
	}
	if port < 1 || port > 65535 {
		return Report{}, fmt.Errorf("%d is not a port", port)
	}
	if !speaks(protocol) {
		return Report{}, fmt.Errorf("%q is not a protocol that is known here", protocol)
	}
	name := host
	if q.Name = strings.TrimSpace(q.Name); q.Name != "" {
		if err := netaddr.ValidTarget(q.Name); err != nil {
			return Report{}, err
		}
		name = q.Name
	}
	if a, err := netip.ParseAddr(host); runtime.GOOS == "js" && (err != nil || !a.IsLoopback()) {
		return Report{}, ErrBrowser
	}
	roots, err := certificate.Authorities(q.CA)
	if err != nil {
		return Report{}, err
	}
	found, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return Report{}, err
	}
	if len(found) == 0 {
		return Report{}, fmt.Errorf("%s has no address", host)
	}
	c := &check{timeout: min(max(q.Timeout, 0), maxTimeout), name: strings.TrimSuffix(name, "."), protocol: protocol, port: port, roots: roots, said: said,
		slots: make(chan struct{}, atOnce), seen: map[[32]byte]bool{}}
	if c.timeout == 0 {
		c.timeout = usualTimeout
	}
	c.report = Report{Server: host, Name: c.name, Port: port, Protocol: protocol, At: time.Now()}
	for _, a := range found {
		if s := a.Unmap().String(); !slices.Contains(c.report.Addresses, s) {
			c.report.Addresses = append(c.report.Addresses, s)
		}
	}
	c.run(ctx, found)
	c.tell(true, func(r *Report) { r.Done = ctx.Err() == nil })
	return c.report, nil
}

// tell changes the report, and says it: at once when it is worth it, or when some time went by.
func (c *check) tell(now bool, change func(*Report)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	change(&c.report)
	if !now && time.Since(c.last) < often {
		return
	}
	c.last = time.Now()
	c.report.Findings = c.report.judge()
	if c.said != nil {
		c.said(c.report)
	}
}

// wire is a connection that ends with the context, and with its time.
type wire struct {
	net.Conn
	stop func() bool
}

func (w *wire) Close() error {
	w.stop()
	return w.Conn.Close()
}

// errSpent is that no more connections are made, and errCut that the server takes no more.
var (
	errSpent = errors.New("as many connections were made as are allowed")
	errCut   = errors.New("the server stopped answering")
)

// dial connects, and says what comes before TLS in the protocol.
func (c *check) dial(ctx context.Context) (net.Conn, error) {
	c.mu.Lock()
	if c.report.Cut || c.report.Asked >= MaxConnections {
		defer c.mu.Unlock()
		if c.report.Cut {
			return nil, errCut
		}
		return nil, errSpent
	}
	c.report.Asked++
	c.mu.Unlock()
	conn, err := (&net.Dialer{Timeout: c.timeout}).DialContext(ctx, "tcp", c.at.String())
	if err != nil {
		return nil, notAsked{err}
	}
	w := &wire{conn, context.AfterFunc(ctx, func() { conn.Close() })}
	_ = conn.SetDeadline(time.Now().Add(c.timeout))
	if err := start(conn, c.protocol); err != nil {
		w.Close()
		return nil, notAsked{err}
	}
	return w, nil
}

// notAsked is a connection that ended before TLS began: whatever was to be asked on it, it
// says nothing of that.
type notAsked struct{ error }

func (e notAsked) Unwrap() error { return e.error }

func (c *check) run(ctx context.Context, found []netip.Addr) {
	var met bool
	var err error
	for _, a := range found {
		// The first address that answers is the one that is looked at to the end.
		c.at = netip.AddrPortFrom(a.Unmap(), uint16(c.port))
		c.mu.Lock()
		c.report.Address = a.Unmap().String()
		c.mu.Unlock()
		if met, err = c.meet(ctx); !unreachable(err) || ctx.Err() != nil {
			break
		}
	}
	if ctx.Err() != nil {
		return
	}
	if code, said := failure(err); code != "" {
		c.tell(true, func(r *Report) { r.Failed, r.Detail = code, said })
		return
	}
	c.probe(ctx, met, err)
}

// unreachable is a connection that was never made.
func unreachable(err error) bool {
	op := (*net.OpError)(nil)
	return errors.As(err, &op) && op.Op == "dial"
}

// failure is why there is nothing to look at, "" when there may be all the same.
func failure(err error) (code, said string) {
	var none noStart
	var words wrongWords
	header := tls.RecordHeaderError{}
	switch {
	case err == nil:
	case errors.As(err, &none):
		return "noStart", none.said
	case errors.As(err, &words):
		return "wrongWords", words.said
	case errors.As(err, &header):
		return "notTLS", certificate.Clean(string(header.RecordHeader[:]))
	case !unreachable(err):
	case netaddr.Refused(err):
		return "closed", ""
	case timedOut(err):
		return "silent", ""
	default:
		return "unreachable", certificate.Clean(err.Error())
	}
	return "", ""
}

func timedOut(err error) bool {
	var t interface{ Timeout() bool }
	return errors.As(err, &t) && t.Timeout()
}

// webPorts are where a web server is asked for a page when it does not say itself, by ALPN,
// that it is one.
var webPorts = []int{443, 4443, 8443, 9443, 10443}

// meet connects as an ordinary client does, which gives the certificate first, then what is
// hidden from a hello alone.
func (c *check) meet(ctx context.Context) (bool, error) {
	var alpn []string
	if c.protocol == Direct && !otherPorts[c.port] {
		alpn = []string{"http/1.1"}
	}
	err := c.connect(ctx, alpn, true)
	if err != nil && len(alpn) > 0 && remote(err) && strings.Contains(err.Error(), "no application protocol") {
		alpn = nil
		err = c.connect(ctx, nil, true)
	}
	if err != nil || len(alpn) == 0 {
		return err == nil, err
	}
	// Whether it has the second version of HTTP takes another connection: this one spoke the
	// first, to be read.
	_ = c.connect(ctx, []string{"h2"}, false)
	return true, nil
}

// otherPorts begin with TLS and are not the web's: nothing is asked of them that would be
// strange there.
var otherPorts = map[int]bool{465: true, 636: true, 853: true, 989: true, 990: true, 992: true, 993: true, 994: true, 995: true, 2083: true, 3269: true,
	5061: true, 5671: true, 6514: true, 6697: true, 8883: true}

func (c *check) connect(ctx context.Context, alpn []string, first bool) error {
	conn, err := c.dial(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	begun := time.Now()
	var client *Client
	config := &tls.Config{ServerName: c.name, NextProtos: alpn,
		// Looked at by pkg/certificate, which says all that is wrong with it: refused here,
		// there would be nothing to say of the rest. Nothing is sent but a question for the
		// first page of a web server.
		InsecureSkipVerify: true, // #nosec G402 -- see above
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			c.show(raw)
			return nil
		},
		GetClientCertificate: func(q *tls.CertificateRequestInfo) (*tls.Certificate, error) {
			client = &Client{Authorities: authorityNames(q.AcceptableCAs)}
			return &tls.Certificate{}, nil
		}}
	secure := tls.Client(conn, config)
	err = secure.HandshakeContext(ctx)
	if client != nil {
		client.Required = err != nil && remote(err)
	}
	if err != nil {
		if client != nil {
			c.tell(true, func(r *Report) { r.Client = client })
			if client.Required {
				err = nil // it is there, and works for whoever has a certificate
			}
		}
		return err
	}
	state := secure.ConnectionState()
	if !first {
		if p := state.NegotiatedProtocol; p != "" {
			c.tell(true, func(r *Report) {
				one := *r.Connection
				one.ALPN = append(slices.Clone(one.ALPN), p)
				r.Connection = &one
			})
		}
		return nil
	}
	met := &Connection{Version: tls.VersionName(state.Version), Suite: tls.CipherSuiteName(state.CipherSuite), Took: time.Since(begun)}
	if g, ok := groupOf(uint16(state.CurveID)); ok {
		met.Group = g.Name
	}
	if state.NegotiatedProtocol != "" {
		met.ALPN = []string{state.NegotiatedProtocol}
	}
	c.tell(true, func(r *Report) {
		r.Connection, r.Staple = met, readStaple(state.OCSPResponse, state.PeerCertificates)
		if r.Client = client; client != nil && state.Version < tls13 {
			client.Required = false
		}
	})
	var said []byte
	if client != nil && state.Version == tls13 {
		// In TLS 1.3 a client learns that a certificate was required after the handshake. It
		// is waited for before anything is asked: a server that hangs up over a question it
		// has not read may take its refusal with it, as it does on Windows.
		said = make([]byte, 1)
		_ = secure.SetReadDeadline(time.Now().Add(min(c.timeout, time.Second)))
		n, err := secure.Read(said)
		if said = said[:n]; c.wantsOne(client, err) {
			return nil
		}
		_ = secure.SetDeadline(time.Now().Add(c.timeout))
	} else {
		client = nil // it has said already what it had to say of that
	}
	if state.NegotiatedProtocol == "http/1.1" || len(alpn) > 0 && slices.Contains(webPorts, c.port) {
		c.page(secure, said, client)
	}
	return nil
}

// wantsOne says that a server which asked for a certificate hung up for want of one: it
// says so, or it cuts the connection without a word. One that ends it properly, or that
// waits, does not.
func (c *check) wantsOne(client *Client, err error) bool {
	if client == nil || err == nil || timedOut(err) || errors.Is(err, io.EOF) {
		return false
	}
	c.tell(true, func(r *Report) { r.Client = &Client{true, client.Authorities} })
	return true
}

// remote says that the other end refused, in the words of TLS.
func remote(err error) bool {
	op := (*net.OpError)(nil)
	return errors.As(err, &op) && op.Op == "remote error"
}

// page asks a web server for its first page and reads what comes before it; said is what
// was read of it already.
func (c *check) page(conn net.Conn, said []byte, client *Client) {
	host := c.name
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if c.port != 443 {
		host += ":" + strconv.Itoa(c.port)
	}
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: "+host+"\r\nUser-Agent: Mozilla/5.0 (compatible)\r\nAccept: */*\r\nConnection: close\r\n\r\n"); err != nil {
		c.wantsOne(client, err)
		return
	}
	in := bufio.NewReader(io.LimitReader(io.MultiReader(bytes.NewReader(said), conn), 32<<10))
	first, err := in.ReadString('\n')
	if first == "" {
		c.wantsOne(client, err)
	}
	if err != nil || !strings.HasPrefix(first, "HTTP/") {
		return
	}
	w := &Web{}
	if parts := strings.Fields(first); len(parts) > 1 {
		w.Status, _ = strconv.Atoi(parts[1])
	}
	// What was read before a line that is not one is kept: it is a header that is looked for.
	head, _ := textproto.NewReader(in).ReadMIMEHeader()
	w.HSTS = certificate.Clean(http.Header(head).Get("Strict-Transport-Security"))
	w.HSTSDays = maxAge(w.HSTS)
	c.tell(true, func(r *Report) {
		r.Web = w
		// nginx goes through with the connection and refuses the page.
		if client != nil && w.Status == http.StatusBadRequest {
			r.Client = &Client{true, client.Authorities}
		}
	})
}

// maxAge is how many days Strict-Transport-Security says (RFC 6797).
func maxAge(header string) int {
	for part := range strings.SplitSeq(header, ";") {
		name, value, _ := strings.Cut(part, "=")
		if strings.EqualFold(strings.TrimSpace(name), "max-age") {
			n, err := strconv.ParseInt(strings.Trim(strings.TrimSpace(value), `"`), 10, 64)
			if err != nil || n < 0 {
				return 0
			}
			return int(min(n, 1<<40) / 86400)
		}
	}
	return 0
}

func readStaple(raw []byte, chain []*x509.Certificate) *Staple {
	if len(raw) == 0 || len(chain) == 0 {
		return nil
	}
	var issuer *x509.Certificate
	if len(chain) > 1 {
		issuer = chain[1]
	}
	a, err := ocsp.ParseResponseForCert(raw, chain[0], issuer)
	if err != nil && issuer != nil {
		// An authority that signs its answers itself may put its own certificate in them, which
		// the package takes only from those that the authority has issued.
		if a, err = ocsp.ParseResponseForCert(raw, chain[0], nil); err == nil && !issuer.Equal(a.Certificate) {
			err = errBroken
		}
	}
	if err != nil {
		return &Staple{Status: "unread"}
	}
	s := &Staple{Status: "unknown", At: a.ThisUpdate, Until: a.NextUpdate}
	switch a.Status {
	case ocsp.Good:
		s.Status = "good"
	case ocsp.Revoked:
		s.Status = "revoked"
	}
	return s
}

// show describes the certificates that a server sent, the first time it sends them.
func (c *check) show(raw [][]byte) {
	if len(raw) == 0 {
		return
	}
	c.mu.Lock()
	sum := sha256.Sum256(raw[0])
	if c.seen[sum] || len(c.seen) > maxOthers {
		c.mu.Unlock()
		return
	}
	c.seen[sum] = true
	c.mu.Unlock()
	var chain []*x509.Certificate
	for _, one := range raw {
		cert, err := x509.ParseCertificate(one)
		if err != nil {
			break
		}
		chain = append(chain, cert)
	}
	if len(chain) == 0 {
		return
	}
	d := certificate.Describe(chain, c.name, c.roots, time.Now())
	c.tell(true, func(r *Report) {
		if r.Certificate == nil {
			r.Certificate = &d
		} else {
			r.Others = append(slices.Clone(r.Others), d)
		}
	})
}
