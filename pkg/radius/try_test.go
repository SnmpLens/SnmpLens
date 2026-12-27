package radius

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// tried is what a request comes to, with no more in it than it may say.
func tried(t *testing.T, q Request) Report {
	t.Helper()
	r, err := Try(context.Background(), q, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{q.Password, q.Secret, q.Answer} {
		if len(secret) > 3 && secret != "radsec" && bytes.Contains(b, []byte(secret)) {
			t.Errorf("the report says %q", secret)
		}
	}
	if bytes.Contains(b, []byte("PRIVATE KEY")) {
		t.Error("the report has a key")
	}
	if !r.Done {
		t.Error("it is not over")
	}
	return r
}

func codes(r Report) (out []string) {
	for _, f := range r.Findings {
		out = append(out, f.Code)
	}
	return out
}

func holds(t *testing.T, r Report, outcome string, want ...string) {
	t.Helper()
	got := codes(r)
	if r.Outcome != outcome {
		t.Errorf("it came to %q (%s), not %q: %v", r.Outcome, r.Detail, outcome, got)
	}
	for _, w := range want {
		if no, not := strings.CutPrefix(w, "-"); not == slices.Contains(got, no) {
			t.Errorf("%s: %v", w, got)
		}
	}
}

func TestAnAccountIsLetIn(t *testing.T) {
	for _, method := range []string{PAP, CHAP, MSCHAP, PEAP, TTLSPAP, TTLSMSCHAP} {
		for _, newest := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
			if newest == tls.VersionTLS12 && !InTunnel(method) {
				continue
			}
			t.Run(method+" "+tls.VersionName(newest), func(t *testing.T) {
				s := newServer(t)
				s.newest = newest
				s.extra = []attr{{attrTunnelType, []byte{0, 0, 0, 13}}, {attrTunnelMedium, []byte{0, 0, 0, 6}}, text(attrTunnelGroup, "42"), number(27, 3600)}
				s.start()
				r := tried(t, s.request(method))
				holds(t, r, Accepted, "accepted", "vlan", "-unsigned", "-unsigned.eap", "-unproven")
				if r.VLAN != "42" || !r.Whole {
					t.Errorf("the VLAN is %q", r.VLAN)
				}
				if !slices.Contains(r.Attributes, Attribute{Name: "Session-Timeout", Value: "3600"}) || !slices.Contains(r.Attributes, Attribute{Name: "Tunnel-Type", Value: "VLAN (13)"}) {
					t.Errorf("%+v", r.Attributes)
				}
				if InTunnel(method) {
					holds(t, r, Accepted, "keys.good", "cert.given", "-noSuccess")
					if r.Tunnel == nil || r.Tunnel.Version != tls.VersionName(newest) || r.Tunnel.By != ByGiven || r.Tunnel.Name != "radius.example.org" {
						t.Errorf("%+v", r.Tunnel)
					}
					if len(r.Rounds) < 5 || r.Rounds[0].Said != "Identity" || r.Rounds[1].Back == "" {
						t.Errorf("%+v", r.Rounds)
					}
				}
				if s.count() != 1 {
					t.Errorf("the password was tried %d times", s.count())
				}
			})
		}
	}
}

func TestAnAccountIsRefused(t *testing.T) {
	for _, method := range []string{PAP, CHAP, MSCHAP, PEAP, TTLSPAP, TTLSMSCHAP} {
		t.Run(method, func(t *testing.T) {
			s := newServer(t)
			s.reply = []attr{text(attrReplyMessage, "No\nmore")}
			s.start()
			q := s.request(method)
			q.Password = "a wrong one"
			r := tried(t, q)
			why := "chap.password"
			if method == PAP || method == CHAP || method == TTLSPAP {
				why = "rejected.account"
			}
			holds(t, r, Rejected, "rejected", why)
			if r.Message != "No more" {
				t.Errorf("%q", r.Message)
			}
			if s.count() != 1 {
				t.Errorf("the password was tried %d times", s.count())
			}
		})
	}
	for code, want := range map[int]string{646: "chap.hours", 647: "chap.disabled", 648: "chap.expired", 649: "chap.dialin", 709: "chap.other"} {
		s := newServer(t)
		s.chapError = code
		s.start()
		for _, method := range []string{MSCHAP, PEAP, TTLSMSCHAP} {
			holds(t, tried(t, s.request(method)), Rejected, want, "-rejected.account")
		}
	}
}

func TestACertificateComesIn(t *testing.T) {
	pool := x509.NewCertPool()
	pool.AddCert(theCA(t).cert)
	mine := madeCert(t, theCA(t), certOf{names: []string{"alice.example.org"}, usage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, larger: 1500})
	for _, newest := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
		t.Run(tls.VersionName(newest), func(t *testing.T) {
			s := newServer(t)
			s.newest, s.clients = newest, pool
			s.start()
			q := s.request(EAPTLS)
			q.User, q.Password = "", ""
			q.UserCertificate, q.UserKey = inPEM(t, mine)
			q.MTU = 600 // so that both sides send theirs in parts
			r := tried(t, q)
			holds(t, r, Accepted, "keys.good", "-client.others", "-unproven")
			if r.User != "alice.example.org" {
				t.Errorf("it came in as %q", r.User)
			}
			stranger := madeCert(t, otherCA(), certOf{names: []string{"mallory"}, usage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
			q.UserCertificate, q.UserKey = inPEM(t, stranger)
			r = tried(t, q)
			holds(t, r, Rejected, "client.others")
			if r.Alert == 0 {
				t.Errorf("the alert is lost: %+v", codes(r))
			}
		})
	}
}

func TestNothingIsGivenToACertificateNobodyTrusts(t *testing.T) {
	past := time.Now().Add(-time.Hour)
	for name, c := range map[string]struct {
		cert certOf
		by   *ca
		with func(*Request)
		want string
	}{
		"expired":   {certOf{names: []string{"radius.example.org"}, to: past}, theCA(t), nil, "cert.expired"},
		"early":     {certOf{names: []string{"radius.example.org"}, from: time.Now().Add(time.Hour)}, theCA(t), nil, "cert.early"},
		"another":   {certOf{names: []string{"radius.example.org"}}, otherCA(), nil, "cert.alone"},
		"wrongName": {certOf{names: []string{"mail.example.org"}}, theCA(t), nil, "cert.name"},
		"usage":     {certOf{names: []string{"radius.example.org"}, usage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}, theCA(t), nil, "cert.usage"},
		"unsafe":    {certOf{names: []string{"radius.example.org"}, sha1: true}, theCA(t), nil, "cert.unsafe"},
		"system":    {certOf{names: []string{"radius.example.org"}}, theCA(t), func(q *Request) { q.CA = "" }, "cert.alone"},
		"unnamed":   {certOf{names: []string{"radius.example.org"}}, theCA(t), func(q *Request) { q.Name = "" }, "cert.unnamed"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, method := range []string{PEAP, TTLSPAP} {
				s := newServer(t)
				s.chain = madeCert(t, c.by, c.cert)
				s.start()
				q := s.request(method)
				if c.with != nil {
					c.with(&q)
				}
				r := tried(t, q)
				holds(t, r, Distrusted, "distrusted", c.want, "-cert.weakSignature")
				if s.count() != 0 {
					t.Error("the password was given")
				}
				for _, p := range s.packets() {
					if p.has(attrUserPassword) {
						t.Error("the password was given")
					}
				}
				// Whoever has seen it goes on with that one, and no other.
				q.Accepted = []string{r.Tunnel.Accept()}
				r = tried(t, q)
				holds(t, r, Accepted, "cert.pinned", c.want, "keys.good")
				if r.Tunnel.By != ByPerson {
					t.Errorf("%q vouches for it", r.Tunnel.By)
				}
				s = newServer(t)
				s.chain = madeCert(t, c.by, c.cert)
				q.Port = s.start().port
				holds(t, tried(t, q), Distrusted, c.want)
				if s.count() != 0 {
					t.Error("the password was given to another certificate")
				}
			}
		})
	}
}

func TestWhatIsPoorInACertificateIsSaid(t *testing.T) {
	s := newServer(t)
	s.chain = madeCert(t, theCA(t), certOf{cn: "radius.example.org", rsa: 1024, to: time.Now().Add(5*24*time.Hour + time.Hour)})
	s.newest = tls.VersionTLS11
	s.start()
	r := tried(t, s.request(TTLSPAP))
	holds(t, r, Accepted, "cert.onlyCN", "cert.weakKey", "cert.soon", "tls.old")
	for _, f := range r.Findings {
		if f.Code == "cert.soon" && f.Args[1] != 5 {
			t.Errorf("%v", f.Args)
		}
	}
}

func TestSilenceAndWhoAnswers(t *testing.T) {
	quick := func(s *server, method string) Request {
		q := s.request(method)
		q.Timeout = 600 * time.Millisecond
		return q
	}
	t.Run("silent", func(t *testing.T) {
		var s *server
		for _, method := range []string{PAP, PEAP} {
			s = newServer(t)
			s.silent = true
			s.start()
			r := tried(t, quick(s, method))
			holds(t, r, Silent, "silent")
			if seen := s.packets(); len(seen) != sends || !bytes.Equal(seen[0].raw, seen[2].raw) {
				t.Errorf("%d packets, and the same is what is sent again", len(seen))
			}
			if r.Rounds[0].Tries != sends {
				t.Errorf("%+v", r.Rounds[0])
			}
		}
		holds(t, tried(t, quick(s, Status)), Silent, "status.silent")
	})
	t.Run("another secret", func(t *testing.T) {
		s := newServer(t).start()
		q := quick(s, PAP)
		q.Secret = "not this one"
		holds(t, tried(t, q), Silent, "silent")
		s = newServer(t)
		s.foreign = true
		s.start()
		for _, method := range []string{PAP, PEAP, Status} {
			r := tried(t, quick(s, method))
			holds(t, r, Secret, "secret")
			if len(r.Attributes) != 0 {
				t.Error("what it says is believed")
			}
		}
	})
	t.Run("nobody", func(t *testing.T) {
		c, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := c.LocalAddr().(*net.UDPAddr).Port
		c.Close()
		r := tried(t, Request{Server: "127.0.0.1", Port: port, Method: PAP, Secret: "s", User: "u", Timeout: 2 * time.Second})
		holds(t, r, Refused, "refused")
	})
	t.Run("not RADIUS", func(t *testing.T) {
		s := newServer(t)
		s.garbage = true
		s.start()
		holds(t, tried(t, quick(s, PAP)), Unreadable, "unreadable")
	})
	t.Run("half way", func(t *testing.T) {
		for mtu, want := range map[int]string{1400: "stalled.large", 1000: "stalled"} {
			s := newServer(t)
			s.silentFrom = 2
			s.start()
			q := quick(s, TTLSPAP)
			q.MTU = mtu
			holds(t, tried(t, q), Silent, want, "-silent")
		}
	})
	t.Run("large packets are lost", func(t *testing.T) {
		pool := x509.NewCertPool()
		pool.AddCert(theCA(t).cert)
		s := newServer(t)
		s.dropOver, s.clients = 1472, pool
		s.start()
		q := quick(s, EAPTLS)
		q.UserCertificate, q.UserKey = inPEM(t, madeCert(t, theCA(t), certOf{names: []string{"alice"}, usage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, larger: 3000}))
		q.MTU = 1500
		holds(t, tried(t, q), Silent, "stalled.sent")
		q.MTU = 1000
		holds(t, tried(t, q), Accepted)
	})
	t.Run("stopped", func(t *testing.T) {
		s := newServer(t)
		s.silent = true
		s.start()
		ctx, stop := context.WithCancel(context.Background())
		time.AfterFunc(50*time.Millisecond, stop)
		q := s.request(PAP)
		q.Timeout = time.Minute
		started := time.Now()
		r, err := Try(ctx, q, nil)
		if err != nil || r.Done || time.Since(started) > 20*time.Second {
			t.Errorf("%v %v", err, r.Done)
		}
		if r.Outcome != "" || len(r.Findings) > 0 {
			t.Errorf("a try that was stopped says %q, %v", r.Outcome, r.Findings)
		}
	})
}

func TestWhatAServerDoesWrong(t *testing.T) {
	for name, c := range map[string]struct {
		set     func(*server)
		method  string
		outcome string
		want    []string
	}{
		"unsigned":              {func(s *server) { s.noMAC = true }, PAP, Accepted, []string{"unsigned"}},
		"unsigned in EAP":       {func(s *server) { s.noMAC = true }, PEAP, Accepted, []string{"unsigned.eap", "-unsigned"}},
		"no keys":               {func(s *server) { s.noKeys = true }, PEAP, Accepted, []string{"keys.missing"}},
		"other keys":            {func(s *server) { s.otherKeys = true }, TTLSPAP, Accepted, []string{"keys.different"}},
		"other keys of a VPN":   {func(s *server) { s.otherKeys = true }, MSCHAP, Accepted, []string{"keys.different"}},
		"no success":            {func(s *server) { s.noSuccess = true }, PEAP, Accepted, []string{"noSuccess"}},
		"no proof, VPN":         {func(s *server) { s.liar = true }, MSCHAP, Accepted, []string{"unproven"}},
		"no proof, TTLS":        {func(s *server) { s.liar = true }, TTLSMSCHAP, Accepted, []string{"unproven"}},
		"no proof, PEAP":        {func(s *server) { s.liar = true }, PEAP, Rejected, nil},
		"bound":                 {func(s *server) { s.binding = true }, PEAP, Accepted, []string{"keys.good", "-unbound"}},
		"bound by hostapd":      {func(s *server) { s.binding, s.short = true, true }, PEAP, Accepted, []string{"keys.good", "-unbound"}},
		"bound to another":      {func(s *server) { s.binding, s.badBinding = true, true }, PEAP, Rejected, []string{"unbound"}},
		"refused by its name":   {func(s *server) { s.refuseName = true }, PEAP, Rejected, []string{"rejected.name"}},
		"let in by its name":    {func(s *server) { s.takeName = true }, PEAP, Accepted, []string{"unasked"}},
		"refused in TLS":        {func(s *server) { s.refuseTLS = true }, PEAP, Rejected, []string{"rejected.account"}},
		"MD5 first":             {func(s *server) { s.first = 4 }, PEAP, Accepted, []string{"keys.good"}},
		"another method":        {func(s *server) { s.inner = 6 }, PEAP, Rejected, []string{"rejected.inner"}},
		"all of the header":     {func(s *server) { s.headerInner = true }, PEAP, Accepted, []string{"keys.good"}},
		"another in the middle": {func(s *server) { s.mixed = true }, TTLSPAP, Broken, []string{"broken"}},
		"without an end":        {func(s *server) { s.endless = true }, PEAP, Broken, []string{"broken"}},
		"slow":                  {func(s *server) { s.delay = 1100 * time.Millisecond }, PAP, Accepted, []string{"slow"}},
		"TLS that is too new":   {func(s *server) { s.minimum = tls.VersionTLS13 }, PEAP, Rejected, []string{"alert.version"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newServer(t)
			c.set(s)
			s.start()
			q := s.request(c.method)
			q.OldTLS = s.minimum == tls.VersionTLS13
			holds(t, tried(t, q), c.outcome, c.want...)
		})
	}
}

func TestACodeIsAskedFor(t *testing.T) {
	s := newServer(t)
	s.otp = "123456"
	s.start()
	q := s.request(PAP)
	r := tried(t, q)
	holds(t, r, Challenged, "challenged")
	if r.Message != "Enter the code of your telephone" || string(r.State) != "state of alice" {
		t.Errorf("%q %q", r.Message, r.State)
	}
	q.State, q.Answer = r.State, "123456"
	holds(t, tried(t, q), Accepted)
	q.Answer = "654321"
	holds(t, tried(t, q), Rejected)
}

func TestStatusServer(t *testing.T) {
	s := newServer(t).start()
	r := tried(t, Request{Server: s.at, Port: s.port, Method: Status, Secret: s.secret})
	holds(t, r, Alive, "alive")
	if s.packets()[0].code != statusServer || s.packets()[0].has(attrUserName) || len(r.Attributes) != 1 {
		t.Errorf("%+v", r)
	}
}

// The port is said with the server or beside it, and the first wins.
func TestAPortGoesWithTheServer(t *testing.T) {
	for _, at := range []string{"127.0.0.1", "::1"} {
		t.Run(at, func(t *testing.T) {
			s := newServer(t).startOn(at)
			q := s.request(PAP)
			q.Server, q.Port = net.JoinHostPort(at, strconv.Itoa(s.port)), 9
			r := tried(t, q)
			holds(t, r, Accepted, "accepted")
			if r.Address != at || r.Port != s.port {
				t.Errorf("asked %s at %d", r.Address, r.Port)
			}
		})
	}
}

func TestRadSec(t *testing.T) {
	pool := x509.NewCertPool()
	pool.AddCert(theCA(t).cert)
	for _, newest := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
		s := newServer(t)
		s.newest = newest
		s.clients = pool
		s.startTLS()
		q := s.request(PAP)
		q.TLS, q.Secret = true, ""
		r := tried(t, q)
		holds(t, r, r.Outcome, "client.asked", "-accepted")
		if s.count() != 0 {
			t.Error("a client without its certificate came in")
		}
		if r.Alert == 0 && r.Outcome != Closed {
			t.Errorf("%s: %v", r.Outcome, codes(r))
		}
		q.Certificate, q.Key = inPEM(t, madeCert(t, theCA(t), certOf{names: []string{"switch"}, usage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}))
		for _, method := range []string{PAP, PEAP, Status} {
			q.Method = method
			r := tried(t, q)
			outcome := Accepted
			if method == Status {
				outcome = Alive
			}
			holds(t, r, outcome, "cert.given", "-client.asked", "-unsigned")
			if r.Link == nil || r.Link.Version != tls.VersionName(newest) || r.Port != s.port {
				t.Errorf("%+v", r.Link)
			}
		}
		q.Name, q.Method = "other.example.org", PAP
		before := len(s.packets())
		holds(t, tried(t, q), Distrusted, "cert.name")
		if len(s.packets()) != before {
			t.Error("something was asked all the same")
		}
		q.Method = Status
		holds(t, tried(t, q), Alive, "cert.name")
	}
	s := newServer(t).start()
	q := s.request(PAP)
	q.TLS = true
	holds(t, tried(t, q), Refused, "refused")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("220 mail.example.org ESMTP\r\n"))
		}
	}()
	q.Port = l.Addr().(*net.TCPAddr).Port
	holds(t, tried(t, q), LinkFailed, "link.failed")
}

func TestWhatIsSaidOfWhoeverAsks(t *testing.T) {
	s := newServer(t).start()
	q := s.request(PEAP)
	q.Outer, q.NASAddress, q.NASName, q.Called, q.Calling, q.Service, q.MTU = "anonymous@example.org", "2001:db8::7", "ap-1", "AA-BB-CC-DD-EE-FF:guests", "00-11-22-33-44-55", 2, 1200
	r := tried(t, q)
	holds(t, r, Accepted)
	for _, p := range s.packets() {
		if string(p.get(attrUserName)) != q.Outer {
			t.Errorf("the name outside is %q", p.get(attrUserName))
		}
	}
	want := []Attribute{{Name: "NAS-IPv6-Address", Value: "2001:db8::7"}, {Name: "NAS-Identifier", Value: "ap-1"}, {Name: "NAS-Port-Type", Value: "Wireless-802.11 (19)"}, {Name: "Service-Type", Value: "Framed-User (2)"},
		{Name: "Called-Station-Id", Value: q.Called}, {Name: "Calling-Station-Id", Value: q.Calling}, {Name: "Framed-MTU", Value: "1200"}}
	if !slices.Equal(r.Sent, want) {
		t.Errorf("%+v", r.Sent)
	}
	r = tried(t, s.request(PAP))
	if !slices.Equal(r.Sent, []Attribute{{Name: "NAS-IP-Address", Value: "127.0.0.1"}}) {
		t.Errorf("%+v", r.Sent)
	}
}

// What is wrong with a request is said without a word of what it keeps to itself.
func TestARequestThatCannotBeSent(t *testing.T) {
	cert, key := inPEM(t, madeCert(t, theCA(t), certOf{names: []string{"alice"}}))
	_, other := inPEM(t, madeCert(t, theCA(t), certOf{names: []string{"bob"}}))
	good := Request{Server: "127.0.0.1", Method: PAP, Secret: "s3cret words", User: "alice", Password: "pass words"}
	for name, change := range map[string]func(*Request){
		"method":    func(q *Request) { q.Method = "leap" },
		"secret":    func(q *Request) { q.Secret = "" },
		"user":      func(q *Request) { q.User = "" },
		"password":  func(q *Request) { q.Password = strings.Repeat("pass words", 20) },
		"no key":    func(q *Request) { q.Method, q.UserCertificate = EAPTLS, cert },
		"not a key": func(q *Request) { q.Method, q.UserCertificate, q.UserKey = EAPTLS, cert, "s3cret words" },
		"other key": func(q *Request) { q.Method, q.UserCertificate, q.UserKey = EAPTLS, cert, other },
		"locked": func(q *Request) {
			q.Method, q.UserCertificate, q.UserKey = EAPTLS, cert, strings.ReplaceAll(key, "PRIVATE", "ENCRYPTED PRIVATE")
		},
		"authority":  func(q *Request) { q.CA = "s3cret words" },
		"address":    func(q *Request) { q.NASAddress = "s3cret words" },
		"port":       func(q *Request) { q.Port = 70000 },
		"option":     func(q *Request) { q.Server = "-x" },
		"name":       func(q *Request) { q.Called = strings.Repeat("x", 300) },
		"link's key": func(q *Request) { q.TLS, q.Certificate = true, cert },
	} {
		q := good
		change(&q)
		_, err := Try(context.Background(), q, nil)
		if err == nil {
			t.Errorf("%s: it was sent", name)
			continue
		}
		for _, secret := range []string{"s3cret", "pass words", "BEGIN PRIVATE", "MIG"} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
}
