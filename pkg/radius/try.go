package radius

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"SnmpLens/pkg/authority"
	"SnmpLens/pkg/netaddr"
)

// How an account is tried.
const (
	PAP        = "pap"
	CHAP       = "chap"
	MSCHAP     = "mschapv2"
	PEAP       = "peap" // with MS-CHAPv2 inside
	TTLSPAP    = "ttls-pap"
	TTLSMSCHAP = "ttls-mschapv2"
	EAPTLS     = "eap-tls" // by a certificate
	Status     = "status"  // no account: whether the server is there (RFC 5997)
)

// Methods are all of them.
var Methods = []string{PAP, CHAP, MSCHAP, PEAP, TTLSPAP, TTLSMSCHAP, EAPTLS, Status}

var eapKinds = map[string]byte{PEAP: typePEAP, TTLSPAP: typeTTLS, TTLSMSCHAP: typeTTLS, EAPTLS: typeTLS}

// InTunnel says that a method opens TLS with the server, and shows its certificate.
func InTunnel(method string) bool { return eapKinds[method] != 0 }

// Request is an account to try, once. Nothing of it but what a report repeats is kept or said
// anywhere: neither the password, nor the secret, nor a key.
type Request struct {
	Server string `json:"server"`
	Port   int    `json:"port,omitempty"` // 1812 when it is 0, 2083 over TLS
	Method string `json:"method"`
	// Secret is the one the server shares with its client, "radsec" over TLS when it is empty
	// (RFC 6614, 2.3).
	Secret   string `json:"secret,omitempty"`
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
	// Answer is what to say to a server that asked for something else, and State what it gave
	// to go with it.
	Answer string `json:"answer,omitempty"`
	State  []byte `json:"state,omitempty"`
	// UserCertificate and UserKey are those of EAP-TLS, in PEM.
	UserCertificate string `json:"userCertificate,omitempty"`
	UserKey         string `json:"userKey,omitempty"`
	// Outer is the name given in clear, before the tunnel.
	Outer string `json:"outer,omitempty"`

	// TLS asks over RadSec, and Certificate and Key are this side's there.
	TLS         bool   `json:"tls,omitempty"`
	Certificate string `json:"certificate,omitempty"`
	Key         string `json:"key,omitempty"`

	// Name is the one the server's certificate must have, CA who signs it when it is not one
	// this computer trusts, and Accepted those a person has seen and goes on with, by their
	// fingerprint.
	Name     string   `json:"name,omitempty"`
	CA       string   `json:"ca,omitempty"`
	Accepted []string `json:"accepted,omitempty"`
	// OldTLS stays at TLS 1.2, as most telephones do inside EAP.
	OldTLS bool `json:"oldTLS,omitempty"`

	// What is said of whoever asks. NASAddress is this computer's own when it is empty.
	NASAddress string `json:"nasAddress,omitempty"`
	NASName    string `json:"nasName,omitempty"`
	PortType   int    `json:"portType,omitempty"`
	Service    int    `json:"service,omitempty"`
	Called     string `json:"called,omitempty"`
	Calling    string `json:"calling,omitempty"`
	MTU        int    `json:"mtu,omitempty"` // Framed-MTU

	// Timeout is how long each answer is waited for: the packet is sent again meanwhile, the
	// very same, which a server takes for one try (RFC 5080, 2.2.2).
	Timeout time.Duration `json:"timeout,omitempty"`
}

// What is taken when a request does not say, and what it is held to.
const (
	UsualWait = 9 * time.Second
	MaxWait   = 2 * time.Minute
	UsualMTU  = 1400
	MinMTU    = 256
	MaxMTU    = 9000
)

const (
	sends      = 3 // of one packet
	minWait    = 300 * time.Millisecond
	maxWhole   = 5 * time.Minute
	portWiFi   = 19
	maxSecret  = 1024
	maxPEM     = 256 << 10
	maxPhrase  = 128 // RFC 2865, 5.2
	usualTLS   = "radsec"
	maxAllowed = 16
)

// try is one under way.
type try struct {
	Request
	host   string
	conn   net.Conn
	person *tls.Certificate // whoever comes in by EAP-TLS
	client *tls.Certificate // this side, over RadSec
	roots  *x509.CertPool
	about  []attr // what is said of whoever asks
	id     byte
	state  []byte
	final  *packet  // what the server decided
	asked  [16]byte // the authenticator of what it answers
	keys   []byte   // that both sides made of the tunnel
	short  []byte   // the same, when no more than 64 octets of them are asked for
	report Report
	said   func(Report)
	now    func() time.Time
}

// ErrBrowser is what the browser demo answers.
var ErrBrowser = errors.New("a RADIUS server is asked over the network of the computer it runs on, which a web page has no access to: download SnmpLens to try yours")

// Try tries an account on a server, once. said is given the report each time there is more in
// it. One that is stopped ends with what it has and no error: an error is about the request.
func Try(ctx context.Context, q Request, said func(Report)) (Report, error) {
	t := &try{Request: q, said: said, now: time.Now}
	if err := t.check(); err != nil {
		return Report{}, err
	}
	ctx, stop := context.WithTimeout(ctx, maxWhole)
	defer stop()
	at, all, err := t.resolve(ctx)
	if err != nil {
		return Report{}, err
	}
	t.report = Report{Server: q.Server, Address: at.Addr().String(), Addresses: all, Port: int(at.Port()), TLS: q.TLS, Method: q.Method, At: t.now()}
	if q.Method != Status {
		t.report.User, t.report.Outer = t.User, q.Outer
	}
	started := time.Now()
	err = t.run(ctx, at)
	t.report.Took = time.Since(started)
	t.report.Done = ctx.Err() == nil || errors.Is(ctx.Err(), context.DeadlineExceeded)
	if t.report.Done || t.final != nil {
		t.concluded(err) // one that was stopped did not find that nothing answers
	}
	t.say()
	return t.report, nil
}

func (t *try) say() {
	t.report.Findings = t.report.judge(t.now())
	if t.said != nil {
		t.said(t.report)
	}
}

// check holds a request to what can be sent, and says what cannot without repeating it.
func (t *try) check() error {
	if !slices.Contains(Methods, t.Method) {
		return errors.New("this is not a way of trying an account that SnmpLens knows")
	}
	if t.Secret == "" && t.TLS {
		t.Secret = usualTLS
	}
	switch {
	case t.Secret == "":
		return errors.New("the secret this computer shares with the server is needed")
	case len(t.Secret) > maxSecret, len(t.Password) > maxPhrase, len(t.Answer) > maxPhrase, len(t.State) > maxValue:
		return errors.New("a password has 128 octets at most, and a shared secret 1024")
	case len(t.Accepted) > maxAllowed, len(t.UserCertificate) > maxPEM, len(t.UserKey) > maxPEM, len(t.Certificate) > maxPEM, len(t.Key) > maxPEM:
		return errors.New("this is larger than a certificate is")
	}
	for _, s := range []string{t.User, t.Outer, t.NASName, t.Called, t.Calling, t.Name} {
		if len(s) > maxValue {
			return errors.New("a name has 253 octets at most")
		}
	}
	var err error
	if t.roots, err = authority.Pool(t.CA); err != nil {
		return err
	}
	if t.TLS && (t.Certificate != "" || t.Key != "") {
		if t.client, err = pair(t.Certificate, t.Key); err != nil {
			return err
		}
	}
	if t.Method == EAPTLS {
		if t.person, err = pair(t.UserCertificate, t.UserKey); err != nil {
			return err
		}
		if t.User == "" {
			t.User = nameIn(t.person)
		}
	}
	if t.User == "" && t.Method != Status {
		return errors.New("the name of an account is needed")
	}
	if t.NASAddress != "" {
		a, err := netip.ParseAddr(strings.TrimSpace(t.NASAddress))
		if err != nil || a.Zone() != "" {
			return errors.New("the address of the network device is not an address")
		}
		t.about = append(t.about, addressOf(a))
	}
	if t.MTU == 0 {
		t.MTU = UsualMTU
	}
	if t.Timeout == 0 {
		t.Timeout = UsualWait
	}
	t.MTU, t.Timeout = min(max(t.MTU, MinMTU), MaxMTU), min(max(t.Timeout, minWait), MaxWait)
	return nil
}

// pair is a certificate with its key, and never says anything of the key.
func pair(certificate, key string) (*tls.Certificate, error) {
	if strings.TrimSpace(certificate) == "" || strings.TrimSpace(key) == "" {
		return nil, errors.New("a certificate goes with its key: both are needed, in PEM")
	}
	if b, _ := pem.Decode([]byte(key)); b != nil && (b.Type == "ENCRYPTED PRIVATE KEY" || strings.Contains(b.Headers["Proc-Type"], "ENCRYPTED")) {
		return nil, errors.New("the key is kept under a password: write it without one, with openssl pkey -in key.pem -out open.pem")
	}
	c, err := tls.X509KeyPair([]byte(certificate), []byte(key))
	if err != nil {
		return nil, errors.New("the certificate and its key cannot be used: " + strings.TrimPrefix(err.Error(), "tls: "))
	}
	return &c, nil
}

// nameIn is who a certificate says it is of, which is what a telephone gives.
func nameIn(c *tls.Certificate) string {
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		return ""
	}
	for _, list := range [][]string{leaf.EmailAddresses, leaf.DNSNames, {leaf.Subject.CommonName}} {
		if len(list) > 0 && len(list[0]) <= maxValue {
			return list[0]
		}
	}
	return ""
}

func addressOf(a netip.Addr) attr {
	if a = a.Unmap(); a.Is4() {
		return attr{attrNASAddress, a.AsSlice()}
	}
	return attr{attrNASIPv6, a.WithZone("").AsSlice()}
}

func (t *try) resolve(ctx context.Context) (netip.AddrPort, []string, error) {
	port := t.Port
	if port == 0 {
		port = Port
		if t.TLS {
			port = PortTLS
		}
	}
	t.host, port = netaddr.SplitTarget(t.Server, port)
	if err := netaddr.ValidTarget(t.host); err != nil {
		return netip.AddrPort{}, nil, err
	}
	if port < 1 || port > 65535 {
		return netip.AddrPort{}, nil, fmt.Errorf("%d is not a port", port)
	}
	if a, err := netip.ParseAddr(t.host); runtime.GOOS == "js" && (err != nil || !a.IsLoopback()) {
		return netip.AddrPort{}, nil, ErrBrowser
	}
	found, err := net.DefaultResolver.LookupNetIP(ctx, "ip", t.host)
	if err != nil {
		return netip.AddrPort{}, nil, err
	}
	var all []string
	for _, a := range found {
		if s := a.Unmap().String(); !slices.Contains(all, s) {
			all = append(all, s)
		}
	}
	if len(all) == 0 {
		return netip.AddrPort{}, nil, fmt.Errorf("%s has no address", t.host)
	}
	return netip.AddrPortFrom(found[0].Unmap(), uint16(port)), all, nil
}

func (t *try) newest() uint16 {
	if t.OldTLS {
		return tls.VersionTLS12
	}
	return tls.VersionTLS13
}

// judged is how a server's certificate is looked at: it has one of the names, those that are
// not empty.
func (t *try) judged(names ...string) judged {
	j := judged{roots: t.roots, given: t.roots != nil, accepted: t.Accepted, now: t.now()}
	for _, n := range names {
		if n != "" {
			j.names = append(j.names, n)
		}
	}
	return j
}

func (t *try) run(ctx context.Context, at netip.AddrPort) error {
	var err error
	if t.TLS {
		err = t.dialTLS(ctx, at)
	} else {
		t.conn, err = (&net.Dialer{}).DialContext(ctx, "udp", at.String())
	}
	if err != nil {
		return err
	}
	defer t.conn.Close()
	defer context.AfterFunc(ctx, func() { _ = t.conn.Close() })()
	if t.NASAddress == "" {
		if a, err := netip.ParseAddrPort(t.conn.LocalAddr().String()); err == nil {
			t.about = append(t.about, addressOf(a.Addr()))
		}
	}
	if t.NASName != "" {
		t.about = append(t.about, text(attrNASIdentifier, t.NASName))
	}
	if t.Method == Status {
		t.report.Sent = (&packet{attrs: t.about}).attributes()
		p := t.packet(statusServer)
		back, err := t.round(p, "")
		t.final = back
		return err
	}
	if t.PortType == 0 && InTunnel(t.Method) {
		t.PortType = portWiFi
	}
	if t.PortType != 0 {
		t.about = append(t.about, number(attrNASPortType, t.PortType))
	}
	if t.Service != 0 {
		t.about = append(t.about, number(attrServiceType, t.Service))
	}
	if t.Called != "" {
		t.about = append(t.about, text(attrCalled, t.Called))
	}
	if t.Calling != "" {
		t.about = append(t.about, text(attrCalling, t.Calling))
	}
	if kind := eapKinds[t.Method]; kind != 0 {
		t.about = append(t.about, number(attrFramedMTU, t.MTU))
		t.report.Sent = (&packet{attrs: t.about}).attributes()
		t.report.Phase, t.report.MTU = PhaseName, t.MTU
		return t.eap(kind)
	}
	t.report.Sent = (&packet{attrs: t.about}).attributes()
	return t.plain()
}

// dialTLS opens RadSec. Nothing of an account is sent before the certificate of the server is
// one to be trusted; whether it is there may be asked of any.
func (t *try) dialTLS(ctx context.Context, at netip.AddrPort) error {
	wait, stop := context.WithTimeout(ctx, t.Timeout)
	defer stop()
	raw, err := (&net.Dialer{}).DialContext(wait, "tcp", at.String())
	if err != nil {
		return err
	}
	shown := &Shown{}
	config := tlsConfig(t.newest())
	config.Time = t.now
	if config.ServerName = hostName(t.host); config.ServerName == "" {
		config.ServerName = t.Name
	}
	j := t.judged(hostName(t.host), t.Name)
	j.anyway = t.Method == Status
	showing(config, t.client, j, shown)
	c := tls.Client(raw, config)
	err = c.HandshakeContext(wait)
	if len(shown.Certificates) > 0 {
		t.report.Link = shown
	}
	if err != nil {
		raw.Close()
		if !errors.Is(err, errDistrusted) {
			err = &linkError{err}
		}
		return err
	}
	t.conn = c
	t.say()
	return nil
}

// linkError is RadSec that could not be opened: nothing of RADIUS was asked yet.
type linkError struct{ error }

func (e *linkError) Unwrap() error { return e.error }

// outer is the name given in clear.
func (t *try) outer() string {
	if t.Outer != "" {
		return t.Outer
	}
	return t.User
}

// packet is a request with an authenticator nobody can guess.
func (t *try) packet(code byte) *packet {
	t.id++
	p := &packet{code: code, id: t.id}
	_, _ = rand.Read(p.auth[:])
	if code == accessRequest {
		p.attrs = append(p.attrs, text(attrUserName, t.outer()))
	}
	p.attrs = append(p.attrs, t.about...)
	return p
}

// plain tries an account without EAP.
func (t *try) plain() error {
	name := t.Outer
	t.Outer = "" // there is no tunnel to say another in
	defer func() { t.Outer = name }()
	p := t.packet(accessRequest)
	var c *chap
	switch {
	case len(t.State) > 0:
		p.attrs = append(p.attrs, attr{attrState, t.State}, attr{attrUserPassword, hidden(t.Answer, t.Secret, p.auth)})
	case t.Method == PAP:
		p.attrs = append(p.attrs, attr{attrUserPassword, hidden(t.Password, t.Secret, p.auth)})
	case t.Method == CHAP:
		drawn := make([]byte, 17)
		_, _ = rand.Read(drawn)
		h := md5.New()
		h.Write(drawn[:1])
		h.Write([]byte(t.Password))
		h.Write(drawn[1:])
		p.attrs = append(p.attrs, attr{attrCHAPPassword, h.Sum(drawn[:1:1])}, attr{attrCHAPChallenge, drawn[1:]})
	default:
		server := make([]byte, 16)
		_, _ = rand.Read(server)
		c = t.chapWith(server)
		p.attrs = append(p.attrs, ofVendor(vendorMicrosoft, msCHAPChallenge, server), ofVendor(vendorMicrosoft, msCHAP2Response, chap2Response(p.id, c)))
	}
	back, err := t.round(p, "")
	if err != nil {
		return err
	}
	t.final, t.asked = back, p.auth
	if c != nil {
		if v := back.vendor(vendorMicrosoft, msCHAP2Success); len(v) > 1 {
			t.report.Proven = proves(string(v[1:]), c.proof())
		}
		if v := back.vendor(vendorMicrosoft, msCHAPError); len(v) > 1 {
			t.report.ChapError = chapError(string(v[1:]))
		}
		send, receive := chapKeys(c.hash, c.response)
		t.keys = append(append([]byte(nil), receive...), send...)
	}
	return nil
}

// eapRound says something in EAP and takes what the server says next, errEnded when it has
// decided.
func (t *try) eapRound(m message) (message, error) {
	p := t.packet(accessRequest)
	if t.state != nil {
		p.attrs = append(p.attrs, attr{attrState, t.state})
	}
	p.attrs = append(p.attrs, carrying(m.bytes())...)
	back, err := t.round(p, m.said())
	if err != nil {
		return message{}, err
	}
	if back.code != accessChallenge {
		t.final, t.asked = back, p.auth
		return message{}, errEnded
	}
	t.state = back.get(attrState)
	next, ok := readEAP(back.eap())
	if !ok || next.code != eapRequest {
		return message{}, errMixed
	}
	return next, nil
}

// round sends a packet and waits for what answers it.
func (t *try) round(p *packet, said string) (*packet, error) {
	if len(t.report.Rounds) == maxRounds {
		return nil, errEndless
	}
	b := p.sealed(t.Secret)
	r := Round{Sent: codeName(p.code), Said: said, Octets: len(b)}
	started := time.Now()
	back, err := t.wait(b, p.auth, &r)
	r.Took = time.Since(started)
	if back != nil {
		r.Answer, r.Received = codeName(back.code), len(back.raw)
		if m, ok := readEAP(back.eap()); ok {
			r.Back = m.said()
		}
		if !r.Signed && !t.TLS {
			t.report.Unsigned = true
		}
	} else {
		r.Why = whyNot(err)
		if r.Foreign > 0 {
			r.Why = Secret
		} else if r.Why == Silent && r.Unread > 0 {
			r.Why = Unreadable
		}
		err = &unanswered{r.Why, err}
	}
	t.report.Rounds = append(t.report.Rounds, r)
	t.say()
	return back, err
}

// unanswered is a packet that nothing to be believed answers.
type unanswered struct {
	why string
	error
}

func (e *unanswered) Unwrap() error { return e.error }

var expected = map[byte][]byte{accessRequest: {accessAccept, accessReject, accessChallenge}, statusServer: {accessAccept, accountingResponse}}

func (t *try) wait(b []byte, asked [16]byte, r *Round) (*packet, error) {
	until := time.Now().Add(t.Timeout)
	every := t.Timeout / sends
	if t.TLS {
		every = t.Timeout // TCP sees to the rest
	}
	buf := make([]byte, maxPacket+1)
	for {
		r.Tries++
		if _, err := t.conn.Write(b); err != nil {
			return nil, err
		}
		next := time.Now().Add(every)
		if next.After(until) || r.Tries == sends {
			next = until
		}
		if err := t.conn.SetReadDeadline(next); err != nil {
			return nil, err
		}
		for {
			got, err := t.receive(buf)
			if err != nil {
				if errors.Is(err, os.ErrDeadlineExceeded) && next.Before(until) && r.Foreign == 0 {
					break // the very same is sent again
				}
				return nil, err
			}
			back, err := read(got)
			if err != nil || !slices.Contains(expected[b[0]], back.code) {
				r.Unread++
				continue
			}
			if back.id != b[1] {
				continue // late, and about what is over
			}
			has, right := back.checked(asked, t.Secret)
			if !back.signed(asked, t.Secret) || has && !right {
				// Whoever sent it does not have this secret. The server may still answer, so
				// that nobody who sends one first has it taken for a wrong secret.
				if r.Foreign++; r.Foreign == 1 {
					next = until
					if soon := time.Now().Add(every); soon.Before(until) {
						_ = t.conn.SetReadDeadline(soon)
					}
				}
				continue
			}
			r.Signed = has
			return back, nil
		}
	}
}

// receive is the next packet, whole.
func (t *try) receive(buf []byte) ([]byte, error) {
	if !t.TLS {
		n, err := t.conn.Read(buf)
		return buf[:n], err
	}
	if _, err := io.ReadFull(t.conn, buf[:4]); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(buf[2:]))
	if n < headerSize || n > maxPacket {
		return nil, errPacket // what comes after cannot be told from it
	}
	_, err := io.ReadFull(t.conn, buf[4:n])
	return buf[:n], err
}

// wsaConnReset is what Windows says of a datagram that was refused.
const wsaConnReset = syscall.Errno(10054)

// whyNot is an error of a connection as the report says it.
func whyNot(err error) string {
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded), errors.Is(err, net.ErrClosed), errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return Silent
	case errors.Is(err, errPacket):
		return Unreadable
	case netaddr.Refused(err), errors.Is(err, wsaConnReset):
		return Refused
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), netaddr.Reset(err), errors.Is(err, syscall.EPIPE):
		return Closed
	}
	if code, _ := alertOf(err); code != 0 {
		return Closed
	}
	return Unreachable
}

// concluded writes what it all came to.
func (t *try) concluded(err error) {
	r := &t.report
	var link *linkError
	var none *unanswered
	switch {
	case t.final != nil:
		t.decided()
	case errors.Is(err, errDistrusted):
		r.Outcome = Distrusted
	case errors.As(err, &none):
		r.Outcome = none.why
		if code, words := alertOf(err); code != 0 {
			r.Alert, r.Detail = code, words
		}
	case errors.As(err, &link):
		if r.Outcome = whyNot(link.error); r.Outcome == Unreachable || r.Outcome == Closed || r.Outcome == Silent {
			r.Outcome = LinkFailed
		}
		if r.Alert, r.Detail = alertOf(err); r.Alert == 0 {
			r.Detail = Clean(err.Error())
		}
	case errors.Is(err, errMixed), errors.Is(err, errEndless):
		r.Outcome, r.Detail = Broken, err.Error()
	case err != nil:
		if r.Outcome = whyNot(err); r.Outcome == Unreachable {
			r.Detail = Clean(err.Error())
		}
	default:
		r.Outcome = Broken
	}
}

// decided reads what the server decided.
func (t *try) decided() {
	r, p := &t.report, t.final
	r.Attributes = p.attributes()
	if t.Method == Status {
		r.Outcome = Alive
		return
	}
	var said []string
	for _, a := range p.attrs {
		if a.kind == attrReplyMessage {
			said = append(said, readable(a.value))
		}
	}
	if len(said) > 0 {
		r.Message = strings.Join(said, " ")
	}
	switch p.code {
	case accessReject:
		r.Outcome = Rejected
		return
	case accessChallenge:
		r.Outcome, r.State = Challenged, p.get(attrState)
		return
	}
	r.Outcome = Accepted
	r.VLAN, r.Whole = p.vlanOf()
	if InTunnel(t.Method) {
		m, ok := readEAP(p.eap())
		r.NoSuccess = !ok || m.code != eapSuccess
	}
	r.Keys = t.compared()
}

// compared looks at the keys the server gives to whoever asked, for the radio or for the VPN:
// they are those that the account made with it, or nothing passes.
func (t *try) compared() string {
	send := revealed(t.final.vendor(vendorMicrosoft, msSendKey), t.Secret, t.asked)
	receive := revealed(t.final.vendor(vendorMicrosoft, msReceiveKey), t.Secret, t.asked)
	given := len(send) > 0 && len(receive) > 0
	if t.Method == MSCHAP {
		if !given || len(send) != 16 || len(receive) != 16 {
			return "" // only a VPN that encrypts by them wants any
		}
	} else if !InTunnel(t.Method) || t.report.Phase != PhaseInner {
		return ""
	}
	n := len(receive)
	switch {
	case !given:
		return KeysMissing
	case t.keys == nil:
		return KeysUnknown
	case n+len(send) > len(t.keys), string(t.keys[:n]) != string(receive), string(t.keys[n:n+len(send)]) != string(send):
		return KeysDifferent
	}
	return KeysGood
}

var codeNames = map[byte]string{accessRequest: "Access-Request", accessAccept: "Access-Accept", accessReject: "Access-Reject", accountingResponse: "Accounting-Response", accessChallenge: "Access-Challenge", statusServer: "Status-Server"}

func codeName(c byte) string {
	if n := codeNames[c]; n != "" {
		return n
	}
	return strconv.Itoa(int(c))
}
