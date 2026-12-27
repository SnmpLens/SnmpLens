package syslog

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"

	"SnmpLens/pkg/finding"
	"SnmpLens/pkg/moment"
	"SnmpLens/pkg/netaddr"
)

// The ways a line is told from the next on a stream (RFC 6587).
const (
	// Counted has its length before it, which RFC 5425 asks for over TLS.
	Counted = "count"
	// Ended has a line feed after it.
	Ended = "newline"
)

// What a test sends at most: a hundred lines a press, a hundred a second.
const (
	MaxLines  = 100
	MaxOctets = 60_000
	pace      = 10 * time.Millisecond
	// hears is how long what a collector does of a line is waited for.
	hears = time.Second
	// maxWait is as long as a collector that says nothing may hold a test, and with it a
	// place on a server several people share.
	maxWait = 30 * time.Second
	// maxNames is how many names of a collector's certificate are kept.
	maxNames = 100
)

// Try is a test of a collector: lines that say what they are, and what becomes of them.
type Try struct {
	// To is the collector, as Parse reads it. Authorities are the certificates its own is
	// signed by, and Name the one that is for, as a Collector's are.
	To          string `json:"to"`
	Authorities string `json:"authorities,omitempty"`
	Name        string `json:"name,omitempty"`
	// Old writes the lines as RFC 3164 does.
	Old      bool `json:"old,omitempty"`
	Facility int  `json:"facility"`
	Severity int  `json:"severity"`
	// Host and App are what they say they come from: this computer and SnmpLens for "".
	Host string `json:"host,omitempty"`
	App  string `json:"app,omitempty"`
	// Lines is how many each way, and Octets how long they are, 0 for as short as they come.
	Lines   int           `json:"lines"`
	Octets  int           `json:"octets,omitempty"`
	Timeout time.Duration `json:"timeout,omitempty"`

	at Collector
}

// TryReport is what came of it. Nothing in a syslog collector answers, so what is here is what
// can be known from this end, and Mark is what to look for at the other.
type TryReport struct {
	Collector string    `json:"collector"`
	At        time.Time `json:"at"`
	// Mark is in every line sent.
	Mark string `json:"mark"`
	// Addresses are what the collector's name stands for, From and To the two ends of what was
	// sent, and Took how long opening it was.
	Addresses []string      `json:"addresses,omitempty"`
	From      string        `json:"from,omitempty"`
	To        string        `json:"to,omitempty"`
	Took      time.Duration `json:"took,omitempty"`
	TLS       *TryTLS       `json:"tls,omitempty"`
	Sent      []Sent        `json:"sent,omitempty"`

	Findings []finding.Finding `json:"findings,omitempty"`
	Stopped  bool              `json:"stopped,omitempty"`
}

// TryTLS is what a collector showed of itself.
type TryTLS struct {
	Version string `json:"version"`
	Cipher  string `json:"cipher"`
	// Names are those of its certificate, Issuer whoever signed it, and Until when it ends.
	Names  []string  `json:"names,omitempty"`
	Issuer string    `json:"issuer,omitempty"`
	Until  time.Time `json:"until,omitzero"`
	// Refused is why this computer does not trust it, "" when it does.
	Refused string `json:"refused,omitempty"`
}

// Sent is one of the ways the lines went.
type Sent struct {
	// Framing is a stream's, "" for datagrams.
	Framing string `json:"framing,omitempty"`
	// Line is the first of them, Lines how many left and Octets how long one is.
	Line   string `json:"line"`
	Lines  int    `json:"lines"`
	Octets int    `json:"octets"`
	// Closed says that the collector ended the connection after them, or that nothing listens
	// on its port, and Error is what the network said.
	Closed bool   `json:"closed,omitempty"`
	Error  string `json:"error,omitempty"`
}

var errTry = errors.New("a test takes 1 to 100 lines of 60 000 octets at most, a facility from 0 to 23 and a severity from 0 to 7, and waits for 30 seconds")

// Run sends them, each way on a connection of its own, and gives what it has so far whenever
// there is more.
func (t Try) Run(ctx context.Context, said func(TryReport)) (TryReport, error) {
	to, err := Parse(t.To)
	if err != nil {
		return TryReport{}, err
	}
	to.Authorities, to.Name = t.Authorities, t.Name
	t.at = to
	host, _, err := net.SplitHostPort(to.At())
	if err != nil {
		return TryReport{}, err
	}
	if err := netaddr.ValidTarget(host); err != nil {
		return TryReport{}, err
	}
	if t.Lines < 1 || t.Lines > MaxLines || t.Octets < 0 || t.Octets > MaxOctets || t.Facility < 0 || t.Facility > 23 || t.Severity < 0 || t.Severity > 7 || t.Timeout > maxWait {
		return TryReport{}, errTry
	}
	if t.Timeout <= 0 {
		t.Timeout = 5 * time.Second
	}
	mark := make([]byte, 4)
	_, _ = rand.Read(mark)
	r := TryReport{Collector: to.String(), At: time.Now(), Mark: strings.ToUpper(hex.EncodeToString(mark))}
	say := func() {
		if said != nil {
			said(r)
		}
	}
	say()
	if _, err := netip.ParseAddr(host); err != nil {
		look, cancel := context.WithTimeout(ctx, t.Timeout)
		r.Addresses, err = net.DefaultResolver.LookupHost(look, host)
		cancel()
		if err != nil {
			r.Stopped = ctx.Err() != nil
			if !r.Stopped {
				r.add(finding.Bad, "name", "name", host)
			}
			return r, nil
		}
		say()
	}
	framings := []string{""}
	if t.at.Protocol != UDP {
		framings = []string{Counted, Ended}
	}
	for _, f := range framings {
		if !t.send(ctx, &r, f) {
			break
		}
		say()
	}
	r.Stopped = ctx.Err() != nil
	if !r.Stopped {
		r.judge(t)
	}
	return r, nil
}

func (r *TryReport) add(grade finding.Grade, code string, args ...any) {
	r.Findings = append(r.Findings, finding.Finding{Grade: grade, Code: code, Args: args})
}

// line is the nth of those sent one way.
func (t Try) line(r *TryReport, framing string, n int) string {
	host, app := t.Host, t.App
	if host == "" {
		host, _ = os.Hostname()
	}
	if app == "" {
		app = "SnmpLens"
	}
	way := map[string]string{Counted: ", framed by its length", Ended: ", framed by a line feed"}[framing]
	text := fmt.Sprintf("TEST %s: line %d of %d%s, to see whether it arrives", r.Mark, n, t.Lines, way)
	write := func(text string) string {
		if t.Old {
			return fmt.Sprintf("<%d>%s %s %s: %s", t.Facility*8+t.Severity, time.Now().Format(time.Stamp), word(host, 255), word(app, 32), Escape(text))
		}
		return Message{Facility: t.Facility, Severity: t.Severity, At: time.Now(), Host: host, App: app, ID: "test", Text: text}.String()
	}
	line := write(text)
	if more := t.Octets - len(line); more > 0 {
		// Its end is told from its middle, so that a line that was cut is seen to be.
		line = write(text + " " + strings.Repeat(".", max(more-5, 0)) + " END")
	}
	return line
}

// send has the lines go one way, and says whether another is worth trying.
func (t Try) send(ctx context.Context, r *TryReport, framing string) bool {
	began := moment.Now()
	conn, err := t.open(ctx, r)
	if err != nil {
		if ctx.Err() == nil {
			r.reached(t, err)
		}
		return false
	}
	defer conn.Close()
	netaddr.HearRefusals(conn)
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	if r.Took == 0 {
		r.Took = moment.Since(began)
	}
	r.From, r.To = conn.LocalAddr().String(), conn.RemoteAddr().String()

	s := Sent{Framing: framing}
	ended := make(chan error, 1)
	go func() {
		buf := make([]byte, 512)
		for {
			if _, err := conn.Read(buf); err != nil {
				ended <- err
				return
			}
		}
	}()
	next := time.NewTicker(pace)
	defer next.Stop()
	for n := 1; n <= t.Lines && ctx.Err() == nil; n++ {
		line := t.line(r, framing, n)
		if n == 1 {
			s.Line, s.Octets = line, len(line)
		} else {
			<-next.C
		}
		switch framing {
		case Counted:
			line = Framed(line)
		case Ended:
			line += "\n"
		}
		_ = conn.SetWriteDeadline(time.Now().Add(t.Timeout))
		if _, err = conn.Write([]byte(line)); err != nil {
			break
		}
		s.Lines++
	}
	// What a collector does of them is all it says: over TCP it may end the connection, and
	// over UDP its system says that nobody listens.
	wait := time.NewTimer(hears)
	defer wait.Stop()
	select {
	case over := <-ended:
		// Of a datagram, a host that cannot be reached is an error as well.
		s.Closed = t.at.Protocol != UDP || netaddr.Refused(over) || netaddr.Reset(over)
		if err == nil || !errors.Is(over, net.ErrClosed) {
			err = over
		}
	case <-wait.C:
	case <-ctx.Done():
	}
	if err != nil && ctx.Err() == nil {
		s.Error = plain(err)
	}
	r.Sent = append(r.Sent, s)
	return ctx.Err() == nil
}

// plain is an error without the two addresses the report has already.
func plain(err error) string {
	var op *net.OpError
	if errors.As(err, &op) && op.Err != nil {
		return op.Err.Error()
	}
	return err.Error()
}

// open is the way to the collector. Its certificate is looked at and never stops a test: what is
// sent is nothing, and why it is not trusted is what the person wants to know.
func (t Try) open(ctx context.Context, r *TryReport) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, t.Timeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, map[bool]string{true: "udp", false: "tcp"}[t.at.Protocol == UDP], t.at.At())
	if err != nil || t.at.Protocol != TLS {
		return conn, err
	}
	config, err := t.at.TLS()
	if err != nil {
		conn.Close()
		return nil, configError{err}
	}
	name, roots := config.ServerName, config.RootCAs
	config.InsecureSkipVerify = true // #nosec G402 -- checked just below, and nothing but a test is sent
	c := tls.Client(conn, config)
	if err := c.HandshakeContext(ctx); err != nil {
		conn.Close()
		return nil, handshakeError{err}
	}
	state := c.ConnectionState()
	leaf := state.PeerCertificates[0]
	seen := TryTLS{Version: tls.VersionName(state.Version), Cipher: tls.CipherSuiteName(state.CipherSuite), Issuer: Escape(leaf.Issuer.CommonName), Until: leaf.NotAfter}
	// No more of them than are read: a certificate may hold tens of thousands.
	for _, n := range leaf.DNSNames[:min(len(leaf.DNSNames), maxNames)] {
		seen.Names = append(seen.Names, Escape(n))
	}
	for _, ip := range leaf.IPAddresses[:min(len(leaf.IPAddresses), maxNames-len(seen.Names))] {
		seen.Names = append(seen.Names, ip.String())
	}
	if len(seen.Names) == 0 && leaf.Subject.CommonName != "" {
		seen.Names = []string{Escape(leaf.Subject.CommonName)}
	}
	between := x509.NewCertPool()
	for _, x := range state.PeerCertificates[1:] {
		between.AddCert(x)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{DNSName: name, Roots: roots, Intermediates: between}); err != nil {
		seen.Refused = Escape(err.Error())
	}
	r.TLS = &seen
	return c, nil
}

// configError is what this side was given that is no certificate, and handshakeError what
// came of TLS.
type (
	configError    struct{ error }
	handshakeError struct{ error }
)

// reached says why nothing could be sent.
func (r *TryReport) reached(t Try, err error) {
	var given configError
	var shaken handshakeError
	var record tls.RecordHeaderError
	var timeout net.Error
	text := plain(err)
	switch {
	case errors.As(err, &given):
		r.add(finding.Bad, "given", "error", text)
	case errors.As(err, &shaken) && (errors.As(shaken.error, &record) || errors.Is(shaken.error, context.DeadlineExceeded)):
		// One that takes lines in clear waits for the end of the first, and says nothing.
		r.add(finding.Bad, "notTLS")
	case errors.As(err, &shaken):
		r.add(finding.Bad, "handshake", "error", plain(shaken.error))
	case netaddr.Refused(err):
		r.add(finding.Bad, "refused", "at", t.at.At())
	case errors.As(err, &timeout) && timeout.Timeout():
		r.add(finding.Bad, "silent", "at", t.at.At())
	default:
		r.add(finding.Bad, "unreached", "error", text)
	}
}

// judge says what can be concluded from this end.
func (r *TryReport) judge(t Try) {
	if len(r.Sent) == 0 {
		return
	}
	first := r.Sent[0]
	if t.at.Protocol == UDP {
		switch {
		case first.Closed:
			r.add(finding.Bad, "closedUDP", "at", t.at.At())
		case first.Error != "":
			r.add(finding.Bad, "unreached", "error", first.Error)
		default:
			r.add(finding.Note, "sentUDP", "count", first.Lines, "mark", r.Mark)
		}
		if first.Error == "" && first.Octets > oneDatagram {
			r.add(finding.Warn, "pieces", "octets", first.Octets)
		}
	} else {
		var taken, not []string
		for _, s := range r.Sent {
			if s.Closed || s.Error != "" {
				not = append(not, s.Framing)
			} else {
				taken = append(taken, s.Framing)
			}
		}
		switch {
		case len(not) == 0 && len(taken) == 2:
			r.add(finding.Good, "taken", "count", first.Lines*2, "mark", r.Mark)
			r.add(finding.Note, "framings", "mark", r.Mark)
		case strings.Contains(first.Error, "certificate required"):
			r.add(finding.Bad, "wantsOurs")
		case len(taken) == 0 && t.at.Protocol == TLS:
			r.add(finding.Bad, "endedTLS", "error", first.Error)
		case len(taken) == 0:
			r.add(finding.Bad, "ended", "error", first.Error)
		case taken[0] == Counted:
			r.add(finding.Good, "counted", "mark", r.Mark)
		default:
			r.add(finding.Warn, "newline", "mark", r.Mark)
		}
	}
	if t.Old && first.Octets > oldLong {
		r.add(finding.Warn, "longOld", "octets", first.Octets, "most", oldLong)
	} else if !t.Old && first.Octets > newLong {
		r.add(finding.Note, "longNew", "octets", first.Octets, "most", newLong)
	}
	if t.at.Protocol != TLS {
		r.add(finding.Note, "clear")
		return
	}
	if r.TLS.Refused != "" {
		r.add(finding.Bad, "untrusted", "error", r.TLS.Refused)
	}
	if left := time.Until(r.TLS.Until); left > 0 && left < 30*24*time.Hour {
		r.add(finding.Warn, "ends", "count", int(left.Hours()/24))
	}
}

// oneDatagram is what goes in one on an ordinary network: past that it travels in pieces, and
// is lost with any of them.
const oneDatagram = 1472
