package tlscheck

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/cryptobyte"
)

// The servers of the tests: Go's own, which speaks TLS as it is today, and one that only
// answers hellos, as wrongly as it is told.

// authority signs the certificates of the tests.
type authority struct {
	cert *x509.Certificate
	key  crypto.Signer
}

func (a *authority) pem() string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: a.cert.Raw}))
}

func newAuthority(t testing.TB) *authority {
	c := &x509.Certificate{Subject: pkix.Name{CommonName: "Test Root"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	a := &authority{}
	pair := a.sign(t, c, newKey(t))
	a.cert, a.key = pair.Leaf, pair.PrivateKey.(crypto.Signer)
	return a
}

func newKey(t testing.TB) crypto.Signer {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func (a *authority) sign(t testing.TB, c *x509.Certificate, key crypto.Signer) tls.Certificate {
	t.Helper()
	c.SerialNumber = big.NewInt(time.Now().UnixNano())
	if c.NotBefore.IsZero() {
		c.NotBefore = time.Now().Add(-time.Hour)
	}
	if c.NotAfter.IsZero() {
		c.NotAfter = time.Now().Add(90 * 24 * time.Hour)
	}
	parent, by := c, key
	if a.cert != nil {
		parent, by = a.cert, a.key
	}
	der, err := x509.CreateCertificate(rand.Reader, c, parent, key.Public(), by)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}

// server gives a certificate for 127.0.0.1 and names, with a key of either kind.
func (a *authority) server(t testing.TB, key crypto.Signer) tls.Certificate {
	return a.sign(t, &x509.Certificate{Subject: pkix.Name{CommonName: "server.test"}, DNSNames: []string{"server.test"},
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}, key)
}

func rsaKey(t testing.TB) crypto.Signer {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// listen serves connections until the end of the test, each by do.
func listen(t testing.TB, do func(net.Conn)) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var all sync.WaitGroup
	t.Cleanup(func() { l.Close(); all.Wait() })
	all.Go(func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			all.Go(func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
				do(conn)
			})
		}
	})
	return l.Addr().(*net.TCPAddr).Port
}

// web is Go's own server of pages.
func web(t testing.TB, config *tls.Config, header http.Header) int {
	config.NextProtos = []string{"h2", "http/1.1"}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		for k, v := range header {
			w.Header()[k] = v
		}
		_, _ = io.WriteString(w, "hello")
	}), ReadHeaderTimeout: 5 * time.Second, ErrorLog: quiet}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = server.Serve(tls.NewListener(l, config)) }()
	t.Cleanup(func() { server.Close() })
	return l.Addr().(*net.TCPAddr).Port
}

// asks is a hello as a server reads it.
type asks struct {
	version  uint16
	suites   []uint16
	groups   []uint16
	name     string
	shared   bool
	deflate  bool
	complete bool
}

// hear reads a hello, strictly: it is what holds the ones that are sent to their form.
func hear(in io.Reader) (*asks, error) {
	var head [5]byte
	if _, err := io.ReadFull(in, head[:]); err != nil {
		return nil, err
	}
	raw := make([]byte, int(head[3])<<8|int(head[4]))
	if _, err := io.ReadFull(in, raw); err != nil {
		return nil, err
	}
	bad := errors.New("the hello has not the form of one")
	s := cryptobyte.String(raw)
	var kind uint8
	var body, session, suites, compression, extensions, random cryptobyte.String
	a := &asks{}
	if head[0] != 22 || head[1] != 3 || !s.ReadUint8(&kind) || kind != 1 || !s.ReadUint24LengthPrefixed(&body) || !s.Empty() ||
		!body.ReadUint16(&a.version) || !body.ReadBytes((*[]byte)(&random), 32) || !body.ReadUint8LengthPrefixed(&session) ||
		!body.ReadUint16LengthPrefixed(&suites) || !body.ReadUint8LengthPrefixed(&compression) {
		return nil, bad
	}
	for !suites.Empty() {
		var one uint16
		if !suites.ReadUint16(&one) {
			return nil, bad
		}
		a.suites = append(a.suites, one)
	}
	if len(a.suites) > maxSuites+1 {
		return nil, errors.New("some servers would hang up at that many ciphers")
	}
	a.deflate = slices.Contains(compression, 1)
	if n := len(raw) - 4; n >= 256 && n < 512 && a.version > ssl30 {
		return nil, errors.New("some balancers would not answer that length")
	}
	if a.version == ssl30 {
		a.complete = body.Empty()
		return a, nil
	}
	if !body.ReadUint16LengthPrefixed(&extensions) || !body.Empty() {
		return nil, bad
	}
	for !extensions.Empty() {
		var kind uint16
		var one, list cryptobyte.String
		if !extensions.ReadUint16(&kind) || !extensions.ReadUint16LengthPrefixed(&one) {
			return nil, bad
		}
		switch kind {
		case extName:
			var form uint8
			var name cryptobyte.String
			if !one.ReadUint16LengthPrefixed(&list) || !list.ReadUint8(&form) || !list.ReadUint16LengthPrefixed(&name) {
				return nil, bad
			}
			a.name = string(name)
		case extGroups:
			if !one.ReadUint16LengthPrefixed(&list) {
				return nil, bad
			}
			for !list.Empty() {
				var g uint16
				list.ReadUint16(&g)
				a.groups = append(a.groups, g)
			}
		case extVersions:
			if !one.ReadUint8LengthPrefixed(&list) || !list.ReadUint16(&a.version) {
				return nil, bad
			}
		case extShare:
			if !one.ReadUint16LengthPrefixed(&list) {
				return nil, bad
			}
			a.shared = !list.Empty()
		}
	}
	a.complete = true
	return a, nil
}

// old is a server that answers hellos and goes no further.
type old struct {
	// takes are the ciphers of each version, in the order it prefers them.
	takes map[uint16][]uint16
	// byClient has it follow the client's order.
	byClient bool
	cert     [][]byte
	// curves are what it makes keys on, the first it has in common with the client, and prime
	// the length of its Diffie-Hellman.
	curves []uint16
	prime  int
	// unsafe has it know nothing of RFC 5746, and deflate compress when it can.
	unsafe, deflate bool
	// how it refuses: an alert, "close" or "silence".
	how string
	// most is how many connections it takes before it takes no more, 0 for no end.
	most int
	// drops are the connections it ends without a word, the first of them and the last.
	drops [2]int
	// stutters has it hang up at whatever it hears for the first time, once it is known.
	stutters bool
	// asks has it ask for a certificate of the client.
	asks bool
	// strange has it choose what was not offered.
	strange bool

	mu    sync.Mutex
	count int
	heard []*asks
	bad   []error
}

func (o *old) serve(conn net.Conn) {
	o.mu.Lock()
	o.count++
	gone := o.most > 0 && o.count > o.most || o.count >= o.drops[0] && o.count <= o.drops[1]
	o.mu.Unlock()
	if gone {
		return
	}
	a, err := hear(conn)
	o.mu.Lock()
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
		o.bad = append(o.bad, err)
	}
	first := err == nil && !slices.ContainsFunc(o.heard, func(b *asks) bool {
		return b != nil && b.version == a.version && slices.Equal(b.suites, a.suites) && slices.Equal(b.groups, a.groups)
	})
	o.heard = append(o.heard, a)
	gone = o.stutters && first && o.count > 7
	o.mu.Unlock()
	if err != nil || gone {
		return
	}
	version, suite, ok := o.choose(a)
	if !ok {
		switch o.how {
		case "close":
		case "silence":
			_, _ = io.Copy(io.Discard, conn)
		default:
			_, _ = conn.Write([]byte{21, 3, 1, 0, 2, 2, 40})
			_, _ = io.Copy(io.Discard, conn)
		}
		return
	}
	_, _ = conn.Write(o.answer(a, version, suite))
	_, _ = io.Copy(io.Discard, conn)
}

// choose takes the version asked for, or the newest below it that it has.
func (o *old) choose(a *asks) (version, suite uint16, ok bool) {
	for version = a.version; version >= ssl30; version-- {
		if len(o.takes[version]) > 0 {
			break
		}
	}
	if o.strange {
		return version, 0x1234, true
	}
	mine, theirs := o.takes[version], a.suites
	if o.byClient {
		mine, theirs = theirs, mine
	}
	for _, s := range mine {
		if slices.Contains(theirs, s) && (!ephemeral(known[s].Name, "ECDH") || version == ssl30 || o.curve(a) > 0) {
			return version, s, true
		}
	}
	return 0, 0, false
}

func (o *old) curve(a *asks) uint16 {
	for _, c := range o.curves {
		if slices.Contains(a.groups, c) {
			return c
		}
	}
	return 0
}

func (o *old) answer(a *asks, version, suite uint16) []byte {
	name := known[suite].Name
	var out []byte
	message := func(kind uint8, inside func(*cryptobyte.Builder)) {
		b := cryptobyte.NewBuilder(nil)
		b.AddUint8(kind)
		b.AddUint24LengthPrefixed(inside)
		out = append(out, b.BytesOrPanic()...)
	}
	message(helloServer, func(b *cryptobyte.Builder) {
		b.AddUint16(min(version, tls12))
		if version == tls13 && !a.shared {
			b.AddBytes(retryRandom[:])
		} else {
			b.AddBytes(make([]byte, 32))
		}
		b.AddUint8(0)
		b.AddUint16(suite)
		if o.deflate && a.deflate {
			b.AddUint8(1)
		} else {
			b.AddUint8(0)
		}
		if version == ssl30 && o.unsafe {
			return
		}
		b.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) {
			if version == tls13 {
				b.AddUint16(extVersions)
				b.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) { b.AddUint16(tls13) })
				b.AddUint16(extShare)
				b.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) { b.AddUint16(o.curve(a)) })
			} else if !o.unsafe {
				b.AddUint16(extRenegotiate)
				b.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) { b.AddUint8(0) })
			}
		})
	})
	if version < tls13 {
		if !strings.Contains(name, "anon") {
			message(certificateIs, func(b *cryptobyte.Builder) {
				b.AddUint24LengthPrefixed(func(b *cryptobyte.Builder) {
					for _, c := range o.cert {
						b.AddUint24LengthPrefixed(func(b *cryptobyte.Builder) { b.AddBytes(c) })
					}
				})
			})
		}
		if ephemeral(name, "ECDH") {
			message(keyExchange, func(b *cryptobyte.Builder) {
				b.AddUint8(3)
				b.AddUint16(o.curve(a))
				b.AddUint8LengthPrefixed(func(b *cryptobyte.Builder) { b.AddBytes(make([]byte, 65)) })
			})
		} else if ephemeral(name, "DH") {
			message(keyExchange, func(b *cryptobyte.Builder) {
				n := o.prime
				if n == 0 {
					n = 2048
				}
				p := make([]byte, n/8+1) // with an octet of zeros before, as some have
				p[1] = 0x80
				b.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) { b.AddBytes(p) })
				b.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) { b.AddUint8(2) })
			})
		}
		if o.asks {
			message(certificateAsks, func(b *cryptobyte.Builder) {
				b.AddUint8LengthPrefixed(func(b *cryptobyte.Builder) { b.AddUint8(1) })
				if version == tls12 {
					b.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) { b.AddUint16(0x0401) })
				}
				b.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) {
					b.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) {
						c, _ := x509.ParseCertificate(o.cert[len(o.cert)-1])
						b.AddBytes(c.RawIssuer)
					})
				})
			})
		}
		message(helloDone, func(*cryptobyte.Builder) {})
	}
	// In records that cut the messages anywhere, as they may.
	var wire []byte
	for len(out) > 0 {
		n := min(len(out), 700)
		wire = append(wire, 22, 3, byte(min(version, tls12)), byte(n>>8), byte(n))
		wire, out = append(wire, out[:n]...), out[n:]
	}
	return wire
}
