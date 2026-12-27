package team

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"math/big"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/remote"
	"SnmpLens/internal/team/distance"
	"SnmpLens/pkg/openid"
	"SnmpLens/pkg/testport"
)

// certificate is one a server makes for itself.
func certificate(t *testing.T, until time.Time, names ...string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	x := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "test"}, DNSNames: names,
		NotBefore: until.Add(-48 * time.Hour), NotAfter: until, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, x, x, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

type echoer struct{}

func (echoer) Echo(s string) string { return s }

// gate is a server that knows alice by "her password" and by the tokens it gave.
type gate struct {
	at      string
	certs   atomic.Pointer[tls.Certificate]
	number  int
	version string

	mu     sync.Mutex
	logins []Login
	refuse error
	srv    *remote.Server
	l      net.Listener
}

func (g *gate) open(t *testing.T) {
	t.Helper()
	l, err := net.Listen("tcp", g.at)
	if err != nil {
		t.Fatal(err)
	}
	g.at, g.l = l.Addr().String(), l
	g.srv = remote.NewGuarded(remote.Door{Beat: time.Second, Silence: time.Minute, Enter: func(raw json.RawMessage, _ string, _ net.Conn) (remote.Guest, error) {
		var who Login
		if err := json.Unmarshal(raw, &who); err != nil {
			return remote.Guest{}, err
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		g.logins = append(g.logins, who)
		switch {
		case g.refuse != nil:
			return remote.Guest{}, g.refuse
		case who.Token != "" && !strings.HasPrefix(who.Token, "token"):
			return remote.Guest{}, SignedOut
		case who.Browser:
			return remote.Guest{}, &Held{Refusal: OneMore, More: More{Ask: &Ask{Ticket: "ticket", For: AsksBrowser, Browser: "https://sso.example/auth"}}}
		case who.Answer.Back != nil && who.Answer.Back.Code == "the-code":
		case who.Token == "" && who.Password != "her password":
			return remote.Guest{}, Refused
		}
		return remote.Guest{Serves: echoer{}, Greeting: Welcome{Team: g.number, Server: "HQ", Token: "token-1",
			Person: Person{Name: "alice", Role: accounts.Operator}}}, nil
	}}, g.version)
	tl := tls.NewListener(l, &tls.Config{MinVersion: tls.VersionTLS13, NextProtos: []string{Protocol},
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return g.certs.Load(), nil }})
	srv := g.srv
	go func() { _ = srv.Serve(tl) }()
	t.Cleanup(srv.Close)
}

func (g *gate) last() Login {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.logins[len(g.logins)-1]
}

func (g *gate) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.logins)
}

func opened(t *testing.T) (*gate, Server) {
	t.Helper()
	c := certificate(t, time.Now().Add(time.Hour), "snmplens-server")
	g := &gate{at: "127.0.0.1:0", number: Number, version: "v2.0.0"}
	g.certs.Store(&c)
	g.open(t)
	return g, Server{Address: g.at, Trust: c.Certificate[0], User: "alice", Password: "her password", From: "test"}
}

// Nothing is said to a server before it is known to be the one: not to one nobody
// has vouched for, nor to one that shows another certificate than it did, nor to
// one whose certificate is worth nothing.
func TestNothingIsSaidToAServerNobodyKnows(t *testing.T) {
	g, at := opened(t)
	come := func(s Server) error {
		c, _, err := s.Come(t.Context(), "v1", nil, nil)
		if err == nil {
			c.Close()
		}
		return err
	}
	unknown := at
	unknown.Trust = nil
	var u *Untrusted
	if err := come(unknown); !errors.As(err, &u) || u.Changed || u.Why != nil || string(u.Trust()) != string(at.Trust) {
		t.Fatalf("an unknown server: %v", err)
	}
	if print := Fingerprint(u.Shown); len(print) != 95 || print != strings.ToUpper(print) || strings.Count(print, ":") != 31 {
		t.Errorf("a fingerprint reads %q", print)
	}
	if n := g.count(); n != 0 {
		t.Fatalf("it was told who is there %d times", n)
	}
	unknown.Trust = u.Trust()
	if err := come(unknown); err != nil {
		t.Errorf("then vouched for: %v", err)
	}
	was := g.count()
	other := certificate(t, time.Now().Add(time.Hour), "snmplens-server")
	g.certs.Store(&other)
	if err := come(at); !errors.As(err, &u) || !u.Changed || u.Vouched || u.Why != nil || string(u.Trust()) != string(other.Certificate[0]) {
		t.Errorf("a server that shows another certificate: %v", err)
	}
	over := certificate(t, time.Now().Add(-time.Hour), "snmplens-server")
	g.certs.Store(&over)
	unknown.Trust = nil
	if err := come(unknown); !errors.As(err, &u) || u.Why == nil || u.Changed {
		t.Errorf("a certificate that is over: %v", err)
	}
	if err := come(at); !errors.As(err, &u) || u.Why == nil || !u.Changed {
		t.Errorf("another one, that is over: %v", err)
	}
	unknown.Trust = over.Certificate[0]
	if err := come(unknown); !errors.As(err, &u) || u.Why == nil || u.Changed {
		t.Errorf("the one it is known by, once it is over: %v", err)
	}
	unknown.Trust = nil
	nameless := certificate(t, time.Now().Add(time.Hour))
	g.certs.Store(&nameless)
	if err := come(unknown); !errors.As(err, &u) || u.Why == nil {
		t.Errorf("a certificate that names nobody: %v", err)
	}
	if n := g.count(); n != was {
		t.Error("one of them was told who is there")
	}
	// What is no SnmpLens is not spoken to.
	conn, err := tls.Dial("tcp", g.at, &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}})
	if err == nil {
		conn.Close()
		t.Error("a browser is let as far as the login")
	}
}

// An address that is not the right one is said to be wrong in the way it is, and what
// answers there is told nothing: a web server an authority vouches for would be given
// the password otherwise.
func TestWhyThereIsNoConnection(t *testing.T) {
	t.Parallel()
	heard := make(chan string, 10)
	listen := func(serve func(net.Conn)) string {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				go func() { defer c.Close(); serve(c) }()
			}
		}()
		return l.Addr().String()
	}
	c := certificate(t, time.Now().Add(time.Hour), "snmplens-server")
	web := listen(func(c1 net.Conn) {
		s := tls.Server(c1, &tls.Config{Certificates: []tls.Certificate{c}})
		s.SetReadDeadline(time.Now().Add(5 * time.Second))
		said := make([]byte, 200)
		if n, _ := s.Read(said); n > 0 {
			heard <- string(said[:n])
		}
	})
	ssh := listen(func(c net.Conn) { c.Write([]byte("SSH-2.0-OpenSSH_9.6\r\n")); time.Sleep(50 * time.Millisecond) })
	mute := listen(func(net.Conn) { time.Sleep(2 * time.Second) })
	full := listen(func(net.Conn) {})
	failing := func(err error) func(context.Context, string) (net.Conn, error) {
		return func(context.Context, string) (net.Conn, error) {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: err}
		}
	}
	for what, of := range map[string]struct {
		at   string
		dial func(context.Context, string) (net.Conn, error)
		want error
	}{
		"a web server":        {at: web, want: NotServer},
		"another protocol":    {at: ssh, want: NotServer},
		"one that is mute":    {at: mute, want: Silent},
		"one that hangs up":   {at: full, want: Away},
		"nothing listening":   {at: testport.Closed(t, "tcp"), want: NotListening},
		"a name nobody has":   {at: "nowhere:1", dial: failing(&net.DNSError{Err: "no such host", Name: "nowhere", IsNotFound: true}), want: NoName},
		"no server for names": {at: "nowhere:1", dial: failing(&net.DNSError{Err: "server misbehaving", Name: "nowhere", IsTemporary: true}), want: Away},
		"no way there":        {at: "10.0.0.1:1", dial: failing(errors.New("network is unreachable")), want: Away},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			most := 30 * time.Second
			if of.want == Silent {
				most = time.Second
			}
			ctx, cancel := context.WithTimeout(t.Context(), most)
			defer cancel()
			_, _, err := Server{Address: of.at, Dial: of.dial, Trust: c.Certificate[0], User: "alice", Password: "her password"}.Come(ctx, "v1", nil, nil)
			if !errors.Is(err, of.want) || blocks(err) {
				t.Errorf("%v", err)
			}
		})
	}
	t.Cleanup(func() {
		select {
		case said := <-heard:
			t.Errorf("a web server is told %q", said)
		default:
		}
	})
	given, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := (Server{Address: mute}).Come(given, "v1", nil, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("given up: %v", err)
	}
}

// A server given a certificate from an authority is asked about once: from then on the
// authority answers for the next ones, which take its place in some weeks. And one that
// an authority answered for is not taken for a new one when it shows its own.
func TestAnAuthorityVouchesForAServer(t *testing.T) {
	g, at := opened(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "an authority"}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	issue := func(x, by *x509.Certificate, pub any) *x509.Certificate {
		der, err := x509.CreateCertificate(rand.Reader, x, by, pub, key)
		if err != nil {
			t.Fatal(err)
		}
		c, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	ca = issue(ca, ca, &key.PublicKey)
	fromIt := func(serial int64) *tls.Certificate {
		c := issue(&x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: "nms"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}, ca, &key.PublicKey)
		return &tls.Certificate{Certificate: [][]byte{c.Raw}, PrivateKey: key}
	}
	at.authorities, at.Known = x509.NewCertPool(), true
	at.authorities.AddCert(ca)
	come := func() *Untrusted {
		c, _, err := at.Come(t.Context(), "v1", nil, nil)
		if err == nil {
			c.Close()
			return nil
		}
		var u *Untrusted
		if !errors.As(err, &u) {
			t.Fatal(err)
		}
		return u
	}

	own := g.certs.Load()
	g.certs.Store(fromIt(2))
	u := come()
	if u == nil || !u.Changed || !u.Vouched || u.Why != nil || u.Trust() != nil {
		t.Fatalf("a server that has a certificate from an authority now: %+v", u)
	}
	at.Trust = u.Trust()
	for serial := range int64(2) {
		g.certs.Store(fromIt(3 + serial))
		if u := come(); u != nil {
			t.Fatalf("the certificate after it: %v", u)
		}
	}
	g.certs.Store(own)
	if u := come(); u == nil || !u.Changed || u.Vouched || u.Why != nil || string(u.Trust()) != string(own.Certificate[0]) {
		t.Fatalf("one an authority answered for, that shows its own: %+v", u)
	}
	at.Known = false
	if u := come(); u == nil || u.Changed {
		t.Fatalf("one this computer never came to: %+v", u)
	}
}

// A window that a server cannot talk to is told what to install, and only once
// it has said who is there.
func TestVersionsThatDoNotGoTogether(t *testing.T) {
	g, at := opened(t)
	g.number = Number + 1
	_, _, err := at.Come(t.Context(), "v1.0.0", nil, nil)
	var v *VersionError
	if !errors.As(err, &v) || !v.Newer || v.Server != "v2.0.0" || !errors.Is(err, Other) || !strings.Contains(err.Error(), "install v2.0.0") {
		t.Errorf("a newer server: %v", err)
	}
	at.Password = "a guess"
	if _, _, err := at.Come(t.Context(), "v1.0.0", nil, func(code string) string { return "in my words: " + code }); !errors.Is(err, Refused) || err.Error() != "in my words: refused" {
		t.Errorf("a stranger is told %v", err)
	}
}

// The connection of a server this window cannot talk to stays for its update, is made again
// when it ended, and goes once the two can talk.
func TestAServerOfAnotherVersionIsAskedForTheUpdate(t *testing.T) {
	for by, change := range map[string]func(*Server){"a password": func(*Server) {}, "a token": func(s *Server) { s.Password, s.Token = "", "token-0" }} {
		g, at := opened(t)
		g.number = Number + 1
		change(&at)
		l, s := linked(t, at)
		eventually(t, by+": the versions are not said", func() bool { return errors.Is(s.last().Err, Other) })
		answers := func() *remote.Client {
			t.Helper()
			c, err := l.Updates(t.Context())
			if err != nil {
				t.Fatalf("%s: %v", by, err)
			}
			var said string
			if err := c.Call(t.Context(), nil, "Echo", []any{"x"}, &said); err != nil || said != "x" {
				t.Fatalf("%s: %q, %v", by, said, err)
			}
			return c
		}
		first := answers()
		if again := answers(); again != first || g.count() != 1 {
			t.Errorf("%s: it came %d times for one connection", by, g.count())
		}
		first.Close()
		second := answers()
		if second == first || g.count() != 2 {
			t.Errorf("%s: it came %d times", by, g.count())
		}
		second.Close()
		g.mu.Lock()
		g.number = Number // it was updated, or put back
		g.mu.Unlock()
		if _, err := l.Updates(t.Context()); !errors.Is(err, Away) {
			t.Errorf("%s: a server this window can talk to: %v", by, err)
		}
		eventually(t, by+": it does not come back", func() bool { return s.last().Connected })
		if c := answers(); c != s.client {
			t.Errorf("%s: another connection than its own is asked", by)
		}
		l.Close()
		if _, err := l.Updates(t.Context()); err == nil {
			t.Errorf("%s: it is asked once it is closed", by)
		}
	}
}

type told struct {
	mu     sync.Mutex
	states []State
	kept   []string
	client *remote.Client
}

func (s *told) last() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.states) == 0 {
		return State{}
	}
	return s.states[len(s.states)-1]
}

func linked(t *testing.T, at Server) (*Link, *told) {
	t.Helper()
	s := &told{}
	l := &Link{Version: "v1", Arrived: func(_ context.Context, c *remote.Client, _ Welcome) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.client = c
		return nil
	}, Changed: func(x State) {
		s.mu.Lock()
		s.states = append(s.states, x)
		s.mu.Unlock()
	}, Kept: func(token string) {
		s.mu.Lock()
		s.kept = append(s.kept, token)
		s.mu.Unlock()
	}}
	l.Open(at)
	t.Cleanup(l.Close)
	return l, s
}

// A server that stops is found again when it is back, by the token it gave and
// not by the password; and one that cannot be reached says so at once.
func TestALostServerIsFoundAgain(t *testing.T) {
	g, at := opened(t)
	at.Dial = distance.Dial(4*time.Millisecond, nil)
	_, s := linked(t, at)
	eventually(t, "it is never connected", func() bool { return s.last().Connected })
	if w := s.last(); w.Name != "alice" || w.Role != accounts.Operator || w.Server != "HQ" || w.Version != "v2.0.0" {
		t.Errorf("it is told %+v", w)
	}
	echo := func() (said string, err error) {
		s.mu.Lock()
		c := s.client
		s.mu.Unlock()
		err = c.Call(t.Context(), nil, "Echo", []any{"x"}, &said)
		return said, err
	}
	if said, err := echo(); err != nil || said != "x" {
		t.Errorf("%q, %v", said, err)
	}
	g.srv.Close()
	eventually(t, "nobody says that it is lost", func() bool { return !s.last().Connected })
	if w := s.last(); !w.Come || w.Blocked() || !errors.Is(w.Err, Away) || w.Name != "alice" {
		t.Errorf("once lost: %+v", w)
	}
	began := time.Now()
	if _, err := echo(); !errors.Is(err, Away) || time.Since(began) > 10*time.Second {
		t.Errorf("a call meanwhile: %v after %v", err, time.Since(began))
	}
	g.open(t)
	eventually(t, "it is not found again", func() bool { return s.last().Connected })
	if who := g.last(); who.Token != "token-1" || who.Password != "" {
		t.Errorf("it came back by %+v", who)
	}
	if s.kept[0] != "token-1" {
		t.Errorf("what is kept: %q", s.kept)
	}
}

// A refusal is not tried again until somebody has done something about it.
func TestARefusalWaitsForSomebody(t *testing.T) {
	g, at := opened(t)
	at.Token = "of another year"
	l, s := linked(t, at)
	eventually(t, "it is not refused", func() bool { return s.last().Blocked() })
	if err := s.last().Err; !errors.Is(err, SignedOut) || len(s.kept) != 1 || s.kept[0] != "" {
		t.Errorf("it is refused with %v, and keeps %q", err, s.kept)
	}
	time.Sleep(50 * time.Millisecond)
	if n := g.count(); n != 1 {
		t.Errorf("it was tried %d times", n)
	}
	l.SignIn("alice", "her password", "", true)
	eventually(t, "the password does not let her in", func() bool { return s.last().Connected })
	if !g.last().Keep {
		t.Error("she is not to be remembered")
	}
}

// By their browser nothing is said of them but what it came back with; what stood in the way
// before is over as soon as it is asked for, and it is asked for once.
func TestSomebodySignsInByTheirBrowser(t *testing.T) {
	g, at := opened(t)
	at.Token = "of another year"
	l, s := linked(t, at)
	eventually(t, "it is not refused", func() bool { return s.last().Blocked() })
	s.mu.Lock()
	before := len(s.states)
	s.mu.Unlock()
	l.SignInByBrowser(true, "abcd", true)
	s.mu.Lock()
	if next := s.states[before]; next.Err != nil || next.Connected {
		t.Errorf("once it is asked for: %+v", next)
	}
	s.mu.Unlock()
	eventually(t, "their browser is not asked for", func() bool { a := AskOf(s.last().Err); return a != nil && a.For == AsksBrowser })
	if who := g.last(); !who.Browser || !who.Another || who.User != "" || who.Password != "" || who.Token != "" || who.Invite != "abcd" || !who.Keep {
		t.Errorf("it came by %+v", who)
	}
	n := g.count()
	time.Sleep(50 * time.Millisecond)
	if g.count() != n || !s.last().Blocked() {
		t.Error("it is asked for again by itself")
	}
	l.Reply(Answer{Ticket: "ticket", Back: &openid.Back{Code: "the-code"}})
	eventually(t, "it does not let them in", func() bool { return s.last().Connected })
	if who := g.last(); who.Browser || who.Answer.Ticket != "ticket" {
		t.Errorf("it came by %+v", who)
	}
}

// One that is never reached ends when it is told to.
func TestALinkIsClosedWhileItIsMade(t *testing.T) {
	arrived := make(chan struct{})
	l := &Link{Version: "v1"}
	l.Open(Server{Address: "127.0.0.1:1", Token: "token", Dial: func(ctx context.Context, _ string) (net.Conn, error) {
		close(arrived)
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	<-arrived
	done := make(chan struct{})
	go func() { l.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Error("it goes on")
	}
}
