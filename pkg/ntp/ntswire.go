package ntp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"slices"
	"time"

	"SnmpLens/pkg/certificate"
	"SnmpLens/pkg/moment"
)

// NTSRequest is a test of NTS.
type NTSRequest struct {
	Server   string        `json:"server"`
	Port     int           `json:"port,omitempty"` // 4460 when it is 0
	Readings int           `json:"readings"`
	Every    time.Duration `json:"every,omitempty"`
	Timeout  time.Duration `json:"timeout,omitempty"`
	// CA is a certificate authority to trust beside the system's, in PEM, and Anyway goes on
	// with a certificate that is refused, which the report then says.
	CA     string `json:"ca,omitempty"`
	Anyway bool   `json:"anyway,omitempty"`
	// Follows says whether the time may be asked of another server that this one sends to, any
	// when it is nil.
	Follows func(server string) bool `json:"-"`
}

const (
	ntsProtocol = "ntske/1"
	ntsExporter = "EXPORTER-network-time-security"
	stayed      = "nts.stayed"
	// The most a server is read of its records: eight cookies are a kilobyte.
	maxRecords = 64 << 10
	maxCookies = 64
)

// ntsTest is one under way.
type ntsTest struct {
	NTSRequest
	host    string
	at      netip.AddrPort
	roots   *x509.CertPool
	report  NTSReport
	said    func(NTSReport)
	keys    *agreement
	cookies [][]byte
	pace    analysis // what spaces the questions of time
}

// agreement is what a key exchange gave.
type agreement struct {
	algorithm uint16
	cookies   [][]byte
	server    string
	port      int
	warnings  []int
	refused   int // the error it answered with, -1 when there is none
	ask, back *siv
}

// CheckNTS exchanges keys with a server, then asks it the time with them. As Analyse, it
// says what there is each time there is more.
func CheckNTS(ctx context.Context, q NTSRequest, said func(NTSReport)) (NTSReport, error) {
	at, all, err := resolve(ctx, q.Server, q.Port, KEPort)
	if err != nil {
		return NTSReport{}, err
	}
	host, _ := splitHost(q.Server)
	t := &ntsTest{NTSRequest: q, host: host, at: at, said: said,
		report: NTSReport{Server: q.Server, Address: at.Addr().String(), Addresses: all, Port: int(at.Port()), At: time.Now()}}
	if t.roots, err = certificate.Authorities(q.CA); err != nil {
		return NTSReport{}, err
	}
	t.Timeout = min(max(q.Timeout, 0), maxTimeout)
	if t.Timeout == 0 {
		t.Timeout = 3 * time.Second
	}
	t.Readings = min(max(q.Readings, 1), MaxReadings)
	t.run(ctx)
	t.report.Done = ctx.Err() == nil
	t.say()
	return t.report, nil
}

func (t *ntsTest) say() {
	t.report.Findings = t.report.judge(time.Now())
	if t.said != nil {
		t.said(t.report)
	}
}

func (t *ntsTest) run(ctx context.Context) {
	s, conn, err := t.secure(ctx)
	if ctx.Err() != nil {
		return
	}
	t.report.Secured = s
	if err != nil {
		if s == nil || s.Refused == "" {
			t.report.Failed, t.report.Detail = "nts.noTLS", err.Error()
			if errors.Is(err, errProtocol) {
				t.report.Failed = "nts.noProtocol"
			}
		}
		return
	}
	// What this package can seal with, the one that every server has first.
	t.keys, err = agree(ctx, conn, t.Timeout, SIV256, SIV512)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		t.report.Failed, t.report.Detail = "nts.noKeys", err.Error()
		return
	}
	k := t.keys
	a := Agreed{Algorithm: k.algorithm, Cookies: len(k.cookies), Server: k.server, Port: k.port, Warnings: k.warnings}
	if len(k.cookies) > 0 {
		a.Length = len(k.cookies[0])
	}
	t.report.Agreed, t.cookies = &a, k.cookies
	t.say()
	if len(t.cookies) == 0 {
		t.report.Failed = "nts.noCookies"
		return
	}
	t.times(ctx)
	if ctx.Err() == nil {
		t.others(ctx)
	}
}

var errProtocol = errors.New("the server does not have the protocol of NTS on that port")

func (t *ntsTest) config() *tls.Config {
	return &tls.Config{ServerName: t.host, RootCAs: t.roots, NextProtos: []string{ntsProtocol}, MinVersion: tls.VersionTLS13, InsecureSkipVerify: t.Anyway}
}

func (t *ntsTest) dial(ctx context.Context, c *tls.Config) (*tls.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, t.Timeout)
	defer cancel()
	conn, err := (&tls.Dialer{Config: c}).DialContext(ctx, "tcp", t.at.String())
	if err != nil {
		return nil, err
	}
	return conn.(*tls.Conn), nil
}

// secure connects, and says what the connection is worth.
func (t *ntsTest) secure(ctx context.Context) (*Secured, *tls.Conn, error) {
	start := moment.Now()
	conn, err := t.dial(ctx, t.config())
	s := &Secured{Took: moment.Since(start)}
	if refused := (*tls.CertificateVerificationError)(nil); errors.As(err, &refused) {
		t.describe(s, refused.UnverifiedCertificates, refused.Err)
		return s, nil, err
	}
	if err != nil {
		return nil, nil, err
	}
	state := conn.ConnectionState()
	s.Version, s.Cipher = tls.VersionName(state.Version), tls.CipherSuiteName(state.CipherSuite)
	// Gone on with whatever it is worth when that was asked, and said all the same.
	t.describe(s, state.PeerCertificates, nil)
	if state.NegotiatedProtocol != ntsProtocol {
		conn.Close()
		return s, nil, errProtocol
	}
	return s, conn, nil
}

// describe is what the certificates are worth. Go's word is taken over this package's when it
// refuses what looks good here: it is Go that holds the connection.
func (t *ntsTest) describe(s *Secured, sent []*x509.Certificate, refused error) {
	c := certificate.Describe(sent, t.host, t.roots, time.Now())
	s.Certificates, s.Detail = c.Certificates, c.Detail
	switch c.Refused {
	case "":
		if refused != nil {
			s.Refused, s.Detail = CertOther, refused.Error()
		}
	case certificate.Expired, certificate.Early:
		s.Refused = CertExpired
	case certificate.Name:
		s.Refused = CertName
	case certificate.Self, certificate.Incomplete, certificate.Authority:
		s.Refused = CertAuthority
	default:
		s.Refused = CertOther
	}
}

// agree asks for keys, and closes the connection: one is of no use after that, nor once ctx
// has ended.
func agree(ctx context.Context, conn *tls.Conn, timeout time.Duration, algorithms ...uint16) (*agreement, error) {
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := conn.Write(keyQuestion(algorithms...)); err != nil {
		return nil, err
	}
	k := &agreement{refused: -1}
	in, protocol := io.LimitReader(conn, maxRecords), false
	for {
		r, err := readRecord(in)
		if err != nil {
			return nil, fmt.Errorf("the key exchange ended before its end: %w", err)
		}
		n, whole := r.first()
		switch r.kind {
		case recordEnd:
			switch {
			case k.refused >= 0:
				return nil, fmt.Errorf("the server answered with the error %d", k.refused)
			case !protocol:
				return nil, errors.New("the server protects no NTPv4")
			case !slices.Contains(algorithms, k.algorithm):
				return nil, errors.New("the server has none of the algorithms it was asked for")
			}
			return k, k.derive(conn)
		case recordProtocol:
			protocol = whole && n == 0
		case recordError:
			k.refused = int(n)
		case recordWarning:
			k.warnings = append(k.warnings, int(n))
		case recordAEAD:
			k.algorithm = n
		case recordCookie:
			if len(k.cookies) < maxCookies && len(r.body) > 0 {
				k.cookies = append(k.cookies, r.body)
			}
		case recordServer:
			k.server = plain(string(r.body))
		case recordPort:
			k.port = int(n)
		default:
			if r.must {
				return nil, fmt.Errorf("the server asks for something unknown, the record %d", r.kind)
			}
		}
	}
}

func readRecord(in io.Reader) (record, error) {
	var head [4]byte
	if _, err := io.ReadFull(in, head[:]); err != nil {
		return record{}, err
	}
	kind := uint16(head[0])<<8 | uint16(head[1])
	r := record{kind: kind &^ critical, must: kind&critical != 0, body: make([]byte, int(head[2])<<8|int(head[3]))}
	_, err := io.ReadFull(in, r.body)
	return r, err
}

// derive takes the two keys out of the connection (RFC 8915, 5.1): nobody sent them.
func (k *agreement) derive(conn *tls.Conn) error {
	n := sealKey(k.algorithm)
	if n == 0 {
		return nil
	}
	state := conn.ConnectionState()
	for i, s := range []**siv{&k.ask, &k.back} {
		key, err := state.ExportKeyingMaterial(ntsExporter, []byte{0, 0, byte(k.algorithm >> 8), byte(k.algorithm), byte(i)}, n)
		if err != nil {
			return err
		}
		if *s, err = newSIV(key); err != nil {
			return err
		}
	}
	return nil
}

// timeServer is where the keys are to be used: where they were agreed, unless the server
// said otherwise.
func (t *ntsTest) timeServer(ctx context.Context, k *agreement) (netip.AddrPort, error) {
	port := Port
	if k.port > 0 {
		port = k.port
	}
	if k.server == "" {
		return netip.AddrPortFrom(t.at.Addr(), uint16(port)), nil
	}
	to, _, err := resolve(ctx, k.server, port, Port)
	return to, err
}

// times asks the time with the cookies, then as somebody who has none of the keys would.
func (t *ntsTest) times(ctx context.Context) {
	if to := t.keys.server; to != "" && t.Follows != nil && !t.Follows(to) {
		t.report.Failed = stayed
		return
	}
	to, err := t.timeServer(ctx, t.keys)
	if err != nil {
		t.report.Failed, t.report.Detail = "nts.noServer", err.Error()
		return
	}
	t.report.TimeServer = to.String()
	if t.pace.Every = t.Every; t.pace.Every == 0 {
		t.pace.Every = Often(to.Addr())
	}
	t.pace.Every = min(max(t.pace.Every, minEvery), maxEvery)
	for range t.Readings {
		if len(t.cookies) == 0 || !t.pace.wait(ctx) {
			break
		}
		cookie := t.cookies[0]
		t.cookies = t.cookies[1:]
		r, fresh := t.sealed(ctx, to, cookie, t.keys.ask, min(max(8-len(t.cookies)-1, 0), 7))
		if ctx.Err() != nil {
			return
		}
		t.cookies = append(t.cookies, fresh...)
		t.report.Readings = append(t.report.Readings, r)
		t.say()
	}
	if t.report.Best() == nil || len(t.cookies) == 0 {
		return
	}
	cookie := t.cookies[0]
	if t.pace.wait(ctx) {
		damaged := bytes.Clone(cookie)
		for i := range damaged {
			damaged[i] ^= 0x5a
		}
		if r, _ := t.sealed(ctx, to, damaged, t.keys.ask, 0); ctx.Err() == nil {
			t.report.Damaged = &r.Exchange
		}
	}
	if t.pace.wait(ctx) {
		key := make([]byte, 32)
		_, _ = rand.Read(key)
		other, err := newSIV(key)
		if err != nil {
			return
		}
		if r, _ := t.sealed(ctx, to, cookie, other, 0); ctx.Err() == nil {
			t.report.Forged = &r.Exchange
		}
	}
	if t.pace.wait(ctx) {
		p := Packet{Version: 4, Mode: ModeClient, Transmit: random()}
		if e, _ := exchange(ctx, to, p.Append(nil), &p, t.Timeout); ctx.Err() == nil {
			t.report.Plain = &e
		}
	}
	t.say()
}

// sealed asks the time with a cookie, and room for as many more as there are holes.
func (t *ntsTest) sealed(ctx context.Context, to netip.AddrPort, cookie []byte, with *siv, holes int) (SealedReading, [][]byte) {
	unique, nonce := make([]byte, 32), make([]byte, 16)
	_, _ = rand.Read(unique)
	_, _ = rand.Read(nonce)
	p := Packet{Version: 4, Mode: ModeClient, Transmit: random()}
	e, back := exchange(ctx, to, protect(p, with, unique, cookie, holes, nonce), &p, t.Timeout)
	t.pace.asked = time.Now()
	r := SealedReading{Exchange: e}
	if e.Answer == nil || back.raw == nil {
		return r, nil
	}
	whole, err := Read(back.raw)
	if err != nil {
		return r, nil
	}
	cookies, err := unseal(back.raw, &whole, t.keys.back)
	if id := whole.extension(fieldUnique); err != nil || id == nil || !bytes.Equal(id.Body, unique) {
		return r, nil
	}
	r.Sealed, r.Cookies = true, len(cookies)
	return r, cookies
}

// others tries each algorithm by itself, then a version of TLS that NTS forbids.
func (t *ntsTest) others(ctx context.Context) {
	for _, a := range Algorithms {
		o := Offer{ID: a.ID, Name: a.Name, Taken: a.ID == t.keys.algorithm}
		if !o.Taken {
			if conn, err := t.dial(ctx, t.config()); err == nil {
				_, err = agree(ctx, conn, t.Timeout, a.ID)
				o.Taken = err == nil
			}
		}
		if ctx.Err() != nil {
			return
		}
		t.report.Offers = append(t.report.Offers, o)
		t.say()
	}
	old := t.config()
	old.MinVersion, old.MaxVersion = tls.VersionTLS12, tls.VersionTLS12
	conn, err := t.dial(ctx, old)
	if err == nil {
		s := *t.report.Secured
		s.Old = conn.ConnectionState().NegotiatedProtocol == ntsProtocol
		t.report.Secured = &s
		conn.Close()
	}
}
