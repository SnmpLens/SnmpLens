package tlscheck

import (
	"bytes"
	"context"
	"crypto"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ocsp"

	"SnmpLens/pkg/finding"
	"SnmpLens/pkg/moment/momenttest"
	"SnmpLens/pkg/testport"
)

var quiet = log.New(io.Discard, "", 0)

func look(t *testing.T, q Request) Report {
	t.Helper()
	if q.Server == "" {
		q.Server = "127.0.0.1"
	}
	if q.Timeout == 0 {
		q.Timeout = time.Second
	}
	r, err := Check(t.Context(), q, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Done || r.Asked > MaxConnections {
		t.Errorf("done %v after %d connections", r.Done, r.Asked)
	}
	return r
}

// codes are those of a report, from a grade up.
func codes(r Report, least finding.Grade) []string {
	var out []string
	for _, f := range r.Findings {
		if f.Grade >= least {
			out = append(out, f.Code)
		}
	}
	return out
}

func accepted(r Report) string {
	var out []string
	for _, v := range r.Versions {
		if v.State == Accepted {
			out = append(out, v.Name)
		}
	}
	return strings.Join(out, " ")
}

func names(v Version) []string {
	out := make([]string, len(v.Suites))
	for i, s := range v.Suites {
		out[i] = s.Name
	}
	return out
}

// Go's own server is found to offer just what Go says that it offers, which holds the hellos
// to a real one.
func TestAServerOfTodayIsFoundAsItIs(t *testing.T) {
	a := newAuthority(t)
	port := web(t, &tls.Config{Certificates: []tls.Certificate{a.server(t, rsaKey(t)), a.server(t, newKey(t))}, MinVersion: tls.VersionTLS12},
		http.Header{"Strict-Transport-Security": {"max-age=31536000; includeSubDomains"}})
	var first Report
	said := 0
	r, err := Check(t.Context(), Request{Server: "127.0.0.1", Port: port, CA: a.pem()}, func(r Report) {
		if said++; r.Certificate != nil && first.Certificate == nil {
			first = r
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.Certificate == nil || first.Done || accepted(first) != "" || first.Certificate.Refused != "" {
		t.Errorf("the certificate did not come first: %+v", first)
	}
	if got := accepted(r); got != "TLS 1.3 TLS 1.2" {
		t.Errorf("accepted: %s", got)
	}
	var want12, want13 []string
	for _, s := range tls.CipherSuites() {
		if slices.Contains(s.SupportedVersions, tls.VersionTLS13) {
			want13 = append(want13, s.Name)
		} else {
			want12 = append(want12, s.Name)
		}
	}
	for i, want := range [][]string{want13, want12} {
		got := names(r.Versions[i])
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v\nwanted %v", r.Versions[i].Name, got, want)
		}
		if r.Versions[i].Order != ByServer {
			t.Errorf("%s: the order is said to be the %q's", r.Versions[i].Name, r.Versions[i].Order)
		}
	}
	var groups []string
	for _, g := range r.Groups {
		groups = append(groups, g.Name)
	}
	if got := strings.Join(groups, " "); got != "X25519MLKEM768 SecP256r1MLKEM768 SecP384r1MLKEM1024 X25519 P-256 P-384 P-521" {
		t.Errorf("groups: %s", got)
	}
	if c := r.Connection; c == nil || c.Version != "TLS 1.3" || c.Group != "X25519MLKEM768" || !slices.Equal(c.ALPN, []string{"http/1.1", "h2"}) {
		t.Errorf("%+v", r.Connection)
	}
	if w := r.Web; w == nil || w.Status != 200 || w.HSTSDays != 365 {
		t.Errorf("%+v", r.Web)
	}
	// Each kind of key has its certificate: the older version asks for both.
	if len(r.Others) != 1 {
		t.Errorf("%d other certificates", len(r.Others))
	}
	if got := codes(r, finding.Note); len(got) != 0 {
		t.Errorf("found: %v", got)
	}
	if got := codes(r, finding.Good); !slices.Equal(got, []string{"cert.good", "tls.has13", "tls.clean", "tls.quantum", "tls.hsts"}) {
		t.Errorf("good: %v", got)
	}
	if !r.Done || r.Renegotiation != "safe" || strings.Count(r.PEM(), "BEGIN CERTIFICATE") != 2 {
		t.Errorf("%+v", r)
	}
	t.Logf("%d connections, %d reports", r.Asked, said)
}

const (
	gcm  = 0xC02F // ECDHE-RSA
	cbc  = 0xC013
	dhe  = 0x0033
	rsa3 = 0x000A
	rc4  = 0x0005
	aes  = 0x002F
)

// Each thing that an old server does is said, and no other.
func TestWhatIsOldIsSaid(t *testing.T) {
	a := newAuthority(t)
	cert := a.server(t, rsaKey(t)).Certificate
	good := []uint16{gcm, cbc}
	curves := []uint16{x25519, secp}
	for name, c := range map[string]struct {
		server *old
		takes  string
		want   []string // those that are not good
		check  func(*testing.T, Report, *old)
	}{
		"fit": {server: &old{takes: map[uint16][]uint16{tls12: good, tls13: {0x1301}}}, takes: "TLS 1.3 TLS 1.2", want: []string{"tls.noQuantum"}},
		"no 1.3": {server: &old{takes: map[uint16][]uint16{tls12: good}}, takes: "TLS 1.2", want: []string{"tls.no13", "tls.noQuantum"},
			check: func(t *testing.T, r Report, _ *old) {
				if len(r.Groups) != 2 || r.Versions[1].Order != ByServer {
					t.Errorf("%+v", r)
				}
			}},
		"all of the old": {server: &old{takes: map[uint16][]uint16{tls12: {gcm, aes, rsa3}, tls11: {aes, rsa3}, tls10: {aes, rsa3}, ssl30: {rsa3, rc4}}},
			takes: "TLS 1.2 TLS 1.1 TLS 1.0 SSL 3", want: []string{"tls.ssl3", "tls.suite.rc4", "tls.old", "tls.suite.3des", "tls.suite.static", "tls.no13", "tls.noQuantum"},
			check: func(t *testing.T, r Report, _ *old) {
				if got := names(r.Versions[4]); !slices.Equal(got, []string{"TLS_RSA_WITH_3DES_EDE_CBC_SHA", "TLS_RSA_WITH_RC4_128_SHA"}) {
					t.Errorf("SSL 3: %v", got)
				}
			}},
		"nothing else":       {server: &old{takes: map[uint16][]uint16{tls10: {aes, cbc}}}, takes: "TLS 1.0", want: []string{"tls.onlyOld", "tls.old", "tls.suite.static", "tls.noQuantum"}},
		"no forward secrecy": {server: &old{takes: map[uint16][]uint16{tls12: {0x009C, aes}}}, takes: "TLS 1.2", want: []string{"tls.noForward", "tls.no13"}},
		"in the clear": {server: &old{takes: map[uint16][]uint16{tls12: {gcm, 0x0002, 0x0003, 0x0018, 0x0009, 0x0006}}}, takes: "TLS 1.2",
			want: []string{"tls.suite.null", "tls.suite.export", "tls.suite.anonymous", "tls.suite.des", "tls.no13", "tls.noQuantum"}},
		"a short prime":            {server: &old{takes: map[uint16][]uint16{tls12: {dhe}}, prime: 1024}, takes: "TLS 1.2", want: []string{"tls.prime", "tls.no13"}},
		"a prime of OpenSSL's own": {server: &old{takes: map[uint16][]uint16{tls12: {gcm, 0x0034}}, prime: 1024}, takes: "TLS 1.2", want: []string{"tls.suite.anonymous", "tls.no13", "tls.noQuantum"}},
		"a very short one": {server: &old{takes: map[uint16][]uint16{tls12: {dhe}}, prime: 512}, takes: "TLS 1.2", want: []string{"tls.prime", "tls.no13"},
			check: func(t *testing.T, r Report, _ *old) {
				if r.Prime != 512 || r.Findings[0].Grade != finding.Bad {
					t.Errorf("%d bits, %v", r.Prime, r.Findings)
				}
			}},
		"a weak curve":     {server: &old{takes: map[uint16][]uint16{tls12: {gcm}}, curves: []uint16{secp, 19}}, takes: "TLS 1.2", want: []string{"tls.curve", "tls.no13", "tls.noQuantum"}},
		"RFC 5746 unknown": {server: &old{takes: map[uint16][]uint16{tls12: good}, unsafe: true}, takes: "TLS 1.2", want: []string{"tls.renegotiation", "tls.no13", "tls.noQuantum"}},
		"compressed":       {server: &old{takes: map[uint16][]uint16{tls12: good}, deflate: true}, takes: "TLS 1.2", want: []string{"tls.compressed", "tls.no13", "tls.noQuantum"}},
		"by the client": {server: &old{takes: map[uint16][]uint16{tls12: {cbc, gcm, aes}}, byClient: true}, takes: "TLS 1.2", want: []string{"tls.suite.static", "tls.no13", "tls.noQuantum"},
			check: func(t *testing.T, r Report, _ *old) {
				if v := r.Versions[1]; v.Order != ByClient || v.Suites[0].ID != gcm {
					t.Errorf("%+v", v)
				}
			}},
		"hangs up to refuse":     {server: &old{takes: map[uint16][]uint16{tls12: good}, how: "close"}, takes: "TLS 1.2", want: []string{"tls.no13", "tls.noQuantum"}},
		"says nothing to refuse": {server: &old{takes: map[uint16][]uint16{tls12: good}, how: "silence"}, takes: "TLS 1.2", want: []string{"tls.no13", "tls.noQuantum"}},
		"asks who it is": {server: &old{takes: map[uint16][]uint16{tls12: {aes}}, asks: true}, takes: "TLS 1.2", want: []string{"tls.noForward", "tls.no13", "tls.clientAsked"},
			check: func(t *testing.T, r Report, _ *old) {
				if r.Client == nil || !slices.Equal(r.Client.Authorities, []string{"CN=Test Root"}) {
					t.Errorf("%+v", r.Client)
				}
			}},
		"stops half way": {server: &old{takes: map[uint16][]uint16{tls12: {gcm, cbc, aes, dhe, rsa3, rc4}}, prime: 2048, most: 14}, takes: "TLS 1.2",
			want: nil, check: func(t *testing.T, r Report, _ *old) {
				if !r.Cut || !r.Versions[1].Partial || !slices.Contains(codes(r, finding.Warn), "tls.cut") || slices.Contains(codes(r, finding.Good), "tls.clean") {
					t.Errorf("cut %v, partial %v: %v", r.Cut, r.Versions[1].Partial, codes(r, finding.Good))
				}
			}},
		"chooses what was not offered": {server: &old{takes: map[uint16][]uint16{tls12: good}, strange: true}, takes: "", want: []string{"tls.noTLS"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o := c.server
			o.cert = cert
			if o.curves == nil {
				o.curves = curves
			}
			port := listen(t, o.serve)
			// One that is silent to refuse is waited for at each question.
			first := maxTimeout
			if o.how == "silence" {
				first = 500 * time.Millisecond
			}
			var r Report
			momenttest.Patiently(first, func(wait time.Duration) bool {
				r = look(t, Request{Port: port, CA: a.pem(), Timeout: wait})
				return accepted(r) == c.takes
			})
			if got := accepted(r); got != c.takes {
				t.Errorf("accepted %q, wanted %q", got, c.takes)
			}
			got := codes(r, finding.Note)
			// The ordinary client of the first connection goes no further with a server that only
			// answers hellos.
			got = slices.DeleteFunc(got, func(s string) bool { return s == "tls.refusal" })
			if c.want != nil && !slices.Equal(got, c.want) {
				t.Errorf("found %v\nwanted %v", got, c.want)
			}
			o.mu.Lock()
			defer o.mu.Unlock()
			if len(o.bad) > 0 {
				t.Errorf("a hello is not one: %v", o.bad[0])
			}
			if c.check != nil {
				c.check(t, r, o)
			}
			if c.takes != "" && (r.Certificate == nil || r.Certificate.Refused != "") {
				t.Errorf("the certificate: %+v", r.Certificate)
			}
		})
	}
}

// The oldest versions of a server that has them all are not asked cipher by cipher when that
// would take more connections than are allowed.
func TestThereIsAnEndToTheConnections(t *testing.T) {
	a := newAuthority(t)
	many := numbers(common)[9:]
	var before []uint16
	for _, s := range many {
		if beforeTLS12(known[s].Name) {
			before = append(before, s)
		}
	}
	o := &old{takes: map[uint16][]uint16{tls12: many, tls11: before, tls10: before, ssl30: before}, cert: a.server(t, rsaKey(t)).Certificate, curves: []uint16{secp}, prime: 2048}
	r := look(t, Request{Port: listen(t, o.serve), CA: a.pem()})
	if accepted(r) != "TLS 1.2 TLS 1.1 TLS 1.0 SSL 3" || len(r.Versions[1].Suites) != len(many) {
		t.Errorf("%s, and %d of %d ciphers", accepted(r), len(r.Versions[1].Suites), len(many))
	}
	for _, v := range r.Versions[2:] {
		if v.As != "TLS 1.2" || len(v.Suites) > 0 || v.Partial {
			t.Errorf("%+v", v)
		}
	}
	if r.Cut || slices.Contains(codes(r, finding.Note), "tls.partial") {
		t.Errorf("%v", codes(r, finding.Note))
	}
	t.Logf("%d connections", r.Asked)

	// With every cipher there is, the newest version takes what the others leave it.
	all := append(numbers(common), numbers(rare)...)
	before = slices.DeleteFunc(slices.Clone(all), func(id uint16) bool { return !beforeTLS12(known[id].Name) })
	o = &old{takes: map[uint16][]uint16{tls12: all, tls11: before, tls10: before}, cert: a.server(t, rsaKey(t)).Certificate, curves: []uint16{secp}, prime: 2048}
	r = look(t, Request{Port: listen(t, o.serve), CA: a.pem()})
	if accepted(r) != "TLS 1.2 TLS 1.1 TLS 1.0" || len(r.Versions[1].Suites) < 80 || !r.Versions[1].Partial || r.Versions[2].As != "TLS 1.2" || r.Versions[3].As != "TLS 1.2" || !slices.Contains(codes(r, finding.Note), "tls.partial") {
		t.Errorf("%s after %d connections: %+v, %v", accepted(r), r.Asked, r.Versions[2:], codes(r, finding.Note))
	}
}

func TestACertificateIsAskedOfTheClient(t *testing.T) {
	a := newAuthority(t)
	pool := x509.NewCertPool()
	pool.AddCert(a.cert)
	for name, c := range map[string]struct {
		how      tls.ClientAuthType
		most     uint16
		required bool
	}{"asked": {tls.RequestClientCert, tls.VersionTLS13, false}, "required": {tls.RequireAnyClientCert, tls.VersionTLS13, true}, "required before 1.3": {tls.RequireAnyClientCert, tls.VersionTLS12, true}} {
		for _, spoken := range []bool{true, false} {
			t.Run(name+" "+strconv.FormatBool(spoken), func(t *testing.T) {
				t.Parallel()
				config := &tls.Config{Certificates: []tls.Certificate{a.server(t, newKey(t))}, ClientAuth: c.how, ClientCAs: pool, MaxVersion: c.most}
				var port int
				if spoken {
					port = web(t, config, nil)
				} else {
					port = listen(t, func(conn net.Conn) { _, _ = io.Copy(io.Discard, tls.Server(conn, config)) })
				}
				r := look(t, Request{Port: port, CA: a.pem()})
				if r.Client == nil || r.Client.Required != c.required || !slices.Equal(r.Client.Authorities, []string{"CN=Test Root"}) {
					t.Errorf("%+v", r.Client)
				}
				if r.Refusal != "" || r.Certificate == nil || r.Certificate.Refused != "" {
					t.Errorf("refused: %q, certificate %+v", r.Refusal, r.Certificate)
				}
				if got := r.Web != nil && r.Web.Status == 200; got != (spoken && !c.required) {
					t.Errorf("its page: %+v", r.Web)
				}
			})
		}
	}
}

// What is on the port and is not what was asked for is said by its own name.
func TestWhatIsNotThere(t *testing.T) {
	speak := func(first string) func(net.Conn) {
		return func(conn net.Conn) {
			_, _ = io.WriteString(conn, first)
			_, _ = io.Copy(io.Discard, conn)
		}
	}
	gone := listen(t, func(net.Conn) {})
	closed := testport.Free(t, "tcp", "127.0.0.1")
	for name, c := range map[string]struct {
		port     int
		protocol string
		want     string
	}{
		"nothing there":   {closed, "", "tls.closed"},
		"hangs up":        {gone, "", "tls.noTLS"},
		"SSH":             {listen(t, speak("SSH-2.0-OpenSSH_9.6\r\n")), "", "tls.notTLS"},
		"quiet":           {listen(t, speak("")), "", "tls.mute"},
		"SSH for mail":    {listen(t, speak("SSH-2.0-OpenSSH_9.6\r\n")), SMTP, "tls.wrongWords"},
		"mail without it": {listen(t, talk(t, nil, "220 mail", "EHLO", "250 mail")), SMTP, "tls.noStart"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			most := maxTimeout
			if c.want == "tls.mute" {
				most = 300 * time.Millisecond
			}
			r := look(t, Request{Port: c.port, Protocol: c.protocol, Timeout: most})
			if got := codes(r, finding.Good); !slices.Equal(got, []string{c.want}) {
				t.Errorf("%v (%s)", got, r.Detail)
			}
		})
	}
}

// talk is a server that says a line, waits for one that begins with the next word, and so on,
// then goes on with do.
func talk(t *testing.T, do func(net.Conn), words ...string) func(net.Conn) {
	return func(conn net.Conn) {
		for i, w := range words {
			if i%2 == 0 {
				if w != "" {
					_, _ = io.WriteString(conn, strings.ReplaceAll(w, "\n", "\r\n")+"\r\n")
				}
				continue
			}
			l, err := line(conn)
			if err != nil {
				return
			}
			if !strings.HasPrefix(l, w) {
				t.Errorf("the client said %q, not %s", l, w)
				return
			}
		}
		if do != nil {
			do(conn)
		}
	}
}

// Each protocol is spoken as its servers speak it, their longest answers included, and TLS
// begins right after.
func TestTLSBeginsInTheWordsOfAProtocol(t *testing.T) {
	a := newAuthority(t)
	config := &tls.Config{Certificates: []tls.Certificate{a.server(t, newKey(t))}}
	secure := func(conn net.Conn) { _, _ = io.Copy(io.Discard, tls.Server(conn, config)) }
	exchange := func(question, answer []byte) func(net.Conn) {
		return func(conn net.Conn) {
			got := make([]byte, len(question))
			if _, err := io.ReadFull(conn, got); err != nil {
				return
			}
			if !bytes.Equal(got, question) {
				t.Errorf("asked %x\nwanted %x", got, question)
				return
			}
			_, _ = conn.Write(answer)
			secure(conn)
		}
	}
	for protocol, serve := range map[string]func(net.Conn){
		SMTP:       talk(t, secure, "220-mail.test ESMTP\n220 ready", "EHLO [127.0.0.1]", "250-mail.test\n250-PIPELINING\n250-starttls\n250 8BITMIME", "STARTTLS", "220 go ahead"),
		IMAP:       talk(t, secure, "* OK [CAPABILITY IMAP4rev1 STARTTLS] ready", "a STARTTLS", "* CAPABILITY x\na OK begin"),
		POP3:       talk(t, secure, "+OK ready", "STLS", "+OK begin"),
		FTP:        talk(t, secure, "220-Welcome\n 220 is not the end\n331-nor this\n220 end", "AUTH TLS", "234 go"),
		LDAP:       exchange([]byte("\x30\x1d\x02\x01\x01\x77\x18\x80\x161.3.6.1.4.1.1466.20037"), []byte{0x30, 0x0C, 2, 1, 1, 0x78, 7, 10, 1, 0, 4, 0, 4, 0}),
		PostgreSQL: exchange([]byte{0, 0, 0, 8, 4, 0xD2, 0x16, 0x2F}, []byte("S")),
		RDP:        exchange([]byte{3, 0, 0, 19, 14, 0xE0, 0, 0, 0, 0, 0, 1, 0, 8, 0, 3, 0, 0, 0}, []byte{3, 0, 0, 19, 14, 0xD0, 0, 0, 0x12, 0x34, 0, 2, 0x1F, 8, 0, 2, 0, 0, 0}),
	} {
		t.Run(protocol, func(t *testing.T) {
			t.Parallel()
			r := look(t, Request{Port: listen(t, serve), Protocol: protocol, CA: a.pem()})
			if r.Failed != "" || r.Connection == nil || accepted(r) != "TLS 1.3 TLS 1.2" || r.Certificate.Refused != "" {
				t.Errorf("%s %s: %+v", r.Failed, r.Detail, r)
			}
			if r.Web != nil || len(r.Connection.ALPN) > 0 {
				t.Error("it is taken for a web server")
			}
		})
	}
}

// A busy server drops a connection now and then, before or after a word of its protocol:
// nothing it takes is missing for that.
func TestADroppedConnectionIsNoRefusal(t *testing.T) {
	a := newAuthority(t)
	cert := a.server(t, rsaKey(t)).Certificate
	takes := []uint16{gcm, cbc, aes, dhe, rsa3, rc4}
	for at := 7; at < 19; at += 2 {
		for protocol, how := range map[string]string{Direct: "an alert", SMTP: "close"} {
			t.Run(fmt.Sprint(protocol, " from ", at), func(t *testing.T) {
				t.Parallel()
				o := &old{takes: map[uint16][]uint16{tls12: takes}, cert: cert, curves: []uint16{secp}, prime: 2048, how: how}
				serve := o.serve
				if protocol == Direct {
					o.drops = [2]int{at, at + 1}
				} else {
					var n atomic.Int32
					words := talk(t, o.serve, "220 mail", "EHLO", "250-mail\n250 STARTTLS", "STARTTLS", "220 go")
					serve = func(conn net.Conn) {
						if i := int(n.Add(1)); i < at || i > at+2 {
							words(conn)
						}
					}
				}
				r := look(t, Request{Port: listen(t, serve), Protocol: protocol, CA: a.pem()})
				if got := len(r.Versions[1].Suites); got != len(takes) || r.Cut || r.Versions[1].Partial || accepted(r) != "TLS 1.2" {
					t.Errorf("%d ciphers of %d after %d connections, cut %v: %+v", got, len(takes), r.Asked, r.Cut, r.Versions)
				}
			})
		}
	}
}

// The connections it drops may be those that would have told a refusal from a server that has
// had enough: it is asked again for as long as it answers, and is not said to have stopped.
func TestARefusalIsFoundThroughDroppedConnections(t *testing.T) {
	a := newAuthority(t)
	o := &old{takes: map[uint16][]uint16{tls12: {gcm}}, cert: a.server(t, rsaKey(t)).Certificate, curves: []uint16{secp}, prime: 2048, how: "close"}
	var n atomic.Int32
	words := talk(t, o.serve, "220 mail", "EHLO", "250-mail\n250 STARTTLS", "STARTTLS", "220 go")
	port := listen(t, func(conn net.Conn) {
		if !slices.Contains([]int32{2, 4, 5}, n.Add(1)) {
			words(conn)
		}
	})
	taken := hello{version: tls12, suites: []uint16{gcm}, groups: []uint16{secp}}
	c := &check{timeout: 5 * time.Second, protocol: SMTP, port: port, at: netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(port)),
		slots: make(chan struct{}, atOnce), seen: map[[32]byte]bool{}, sure: &taken}
	refused := taken
	refused.suites = []uint16{cbc}
	if got, err := c.ask(t.Context(), refused); got != nil || !errors.As(err, new(alert)) || c.report.Cut {
		t.Errorf("%+v, %v after %d connections, cut %v", got, err, n.Load(), c.report.Cut)
	}
}

func TestWhatIsHungUpAtOnceIsAskedAgain(t *testing.T) {
	a := newAuthority(t)
	takes := []uint16{gcm, cbc, aes, dhe, rsa3, rc4}
	o := &old{takes: map[uint16][]uint16{tls12: takes}, cert: a.server(t, rsaKey(t)).Certificate, curves: []uint16{x25519, secp}, prime: 2048, stutters: true}
	r := look(t, Request{Port: listen(t, o.serve), CA: a.pem()})
	if got := len(r.Versions[1].Suites); got != len(takes) || r.Cut || r.Versions[1].Partial || len(r.Groups) != 2 || r.Versions[1].Order != ByServer {
		t.Errorf("%d ciphers of %d after %d connections: %+v", got, len(takes), r.Asked, r)
	}
}

// A mail server without a certificate for some is as it comes, and no fault.
func TestAMailServerIsJudgedAsOne(t *testing.T) {
	a := newAuthority(t)
	o := &old{takes: map[uint16][]uint16{tls12: {gcm, 0x0034}}, cert: a.server(t, rsaKey(t)).Certificate, curves: []uint16{secp}, prime: 1024}
	r := look(t, Request{Port: listen(t, talk(t, o.serve, "220 mail", "EHLO", "250-mail\n250 STARTTLS", "STARTTLS", "220 go")), Protocol: SMTP, CA: a.pem()})
	if got := codes(r, finding.Note); slices.Contains(got, "tls.suite.anonymous") || !slices.Contains(got, "tls.anonymousMail") || slices.Contains(codes(r, finding.Good), "tls.clean") {
		t.Errorf("found %v", got)
	}
}

// Whoever has the protocol and no TLS in it says so in its own way.
func TestAProtocolWithoutTLS(t *testing.T) {
	answers := func(n int, answer string) func(net.Conn) {
		return func(conn net.Conn) {
			_, _ = io.ReadFull(conn, make([]byte, n))
			_, _ = io.WriteString(conn, answer)
			_, _ = io.Copy(io.Discard, conn)
		}
	}
	for name, c := range map[string]struct {
		protocol string
		serve    func(net.Conn)
		want     string
	}{
		"IMAP":                   {IMAP, talk(t, nil, "* OK x", "a STARTTLS", "a BAD unknown"), "noStart"},
		"POP3":                   {POP3, talk(t, nil, "+OK x", "STLS", "-ERR no"), "noStart"},
		"FTP":                    {FTP, talk(t, nil, "220 x", "AUTH TLS", "530 log in first"), "noStart"},
		"SMTP, for the moment":   {SMTP, talk(t, nil, "220 x", "EHLO", "250-x\n250 STARTTLS", "STARTTLS", "454 not now"), "noStart"},
		"SMTP that refuses":      {SMTP, talk(t, nil, "554 go away"), "noStart"},
		"SMTP that is FTP":       {SMTP, talk(t, nil, "220 x", "EHLO", "530 log in first"), "wrongWords"},
		"FTP that is full":       {FTP, talk(t, nil, "421 too many"), "noStart"},
		"IMAP that is broken":    {IMAP, talk(t, nil, "* BYE Auth process broken"), "noStart"},
		"IMAP that is POP3":      {IMAP, talk(t, nil, "+OK ready"), "wrongWords"},
		"POP3 that is broken":    {POP3, talk(t, nil, "-ERR Auth process broken"), "noStart"},
		"LDAP":                   {LDAP, answers(31, "\x30\x10\x02\x01\x01\x78\x0b\x0a\x01\x34\x04\x00\x04\x04none"), "noStart"},
		"LDAP that is not":       {LDAP, answers(31, "HTTP/1.1 400 Bad Request\r\n"), "wrongWords"},
		"PostgreSQL":             {PostgreSQL, answers(8, "N"), "noStart"},
		"PostgreSQL that is not": {PostgreSQL, answers(8, "?"), "wrongWords"},
		"RDP refuses":            {RDP, answers(19, "\x03\x00\x00\x13\x0e\xd0\x00\x00\x12\x34\x00\x03\x00\x08\x00\x02\x00\x00\x00"), "noStart"},
		"RDP before TLS":         {RDP, answers(19, "\x03\x00\x00\x0b\x06\xd0\x00\x00\x12\x34\x00"), "noStart"},
		"RDP that is not":        {RDP, answers(19, "HTTP/1.1 400 Bad Request\r\n"), "wrongWords"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if r := look(t, Request{Port: listen(t, c.serve), Protocol: c.protocol}); r.Failed != c.want || r.Detail == "" {
				t.Errorf("%q: %q", r.Failed, r.Detail)
			}
		})
	}
}

// A check that is given up leaves at once, wherever it is.
func TestItStopsAtOnce(t *testing.T) {
	var open atomic.Int32
	port := listen(t, func(conn net.Conn) {
		open.Add(1)
		defer open.Add(-1)
		_, _ = io.Copy(io.Discard, conn)
	})
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(200*time.Millisecond, cancel)
	begun := time.Now()
	r, err := Check(ctx, Request{Server: "127.0.0.1", Port: port, Timeout: 30 * time.Second}, nil)
	if took := time.Since(begun); err != nil || r.Done || took > 15*time.Second {
		t.Errorf("%v, done %v, after %s", err, r.Done, took)
	}
	for range 100 {
		if open.Load() == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("%d connections are still open", open.Load())
}

func TestWhereARequestGoes(t *testing.T) {
	for _, c := range []struct {
		q     Request
		host  string
		port  int
		speak string
	}{
		{Request{Server: "a.test"}, "a.test", 443, Direct},
		{Request{Server: "a.test", Port: 587}, "a.test", 587, SMTP},
		{Request{Server: "a.test:993"}, "a.test", 993, Direct},
		{Request{Server: "a.test", Protocol: IMAP}, "a.test", 143, IMAP},
		{Request{Server: "a.test", Port: 2525, Protocol: SMTP}, "a.test", 2525, SMTP},
		{Request{Server: "https://a.test/path?x=1"}, "a.test", 443, Direct},
		{Request{Server: "https://a.test:8443/"}, "a.test", 8443, Direct},
		{Request{Server: "https://a.test?token=x"}, "a.test", 443, Direct},
		{Request{Server: "ftps://me:secret@a.test:2121/in"}, "a.test", 2121, Direct},
		{Request{Server: "me:secret@a.test"}, "a.test", 443, Direct},
		{Request{Server: "ldap://[2001:db8::1]"}, "2001:db8::1", 389, LDAP},
		{Request{Server: "2001:db8::1"}, "2001:db8::1", 443, Direct},
	} {
		if host, port, speak := c.q.Target(); host != c.host || port != c.port || speak != c.speak {
			t.Errorf("%+v: %s %d %s", c.q, host, port, speak)
		}
	}
	for _, q := range []Request{{Server: ""}, {Server: "a b"}, {Server: "127.0.0.1", Port: 70000}, {Server: "127.0.0.1", Protocol: "gopher"}, {Server: "127.0.0.1", CA: "x"}, {Server: "127.0.0.1", Name: "-x y"}} {
		if _, err := Check(t.Context(), q, nil); err == nil {
			t.Errorf("%+v is taken", q)
		}
	}
}

// An address is pasted with what is in it, and the report is kept, and given to others.
func TestThePasswordOfAnAddressIsNotInTheReport(t *testing.T) {
	port := listen(t, func(net.Conn) {})
	for _, typed := range []string{"https://me:secret@127.0.0.1/secret?secret", "me:secret@127.0.0.1"} {
		r, err := Check(t.Context(), Request{Server: typed, Port: port}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := json.Marshal(r); strings.Contains(string(b), "secret") || r.Server != "127.0.0.1" {
			t.Errorf("%s", b)
		}
	}
	if _, err := Check(t.Context(), Request{Server: "https://me:secret@not a name"}, nil); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("%v", err)
	}
}

// The table holds each number once, by the name that Go has for it when it has one.
func TestTheTableOfCiphers(t *testing.T) {
	seen, named := map[uint16]string{}, map[string]bool{}
	for _, list := range [][]Suite{suites13, common, rare} {
		for _, s := range list {
			// Netscape gave each of its two a second number.
			if seen[s.ID] != "" || named[s.Name] && !strings.HasPrefix(s.Name, "SSL_") {
				t.Errorf("%04X %s is there twice", s.ID, s.Name)
			}
			seen[s.ID], named[s.Name] = s.Name, true
		}
	}
	for _, s := range slices.Concat(tls.CipherSuites(), tls.InsecureCipherSuites()) {
		if seen[s.ID] != s.Name {
			t.Errorf("%04X is %q here, and %s", s.ID, seen[s.ID], s.Name)
		}
	}
	for name, want := range map[string]struct {
		grade finding.Grade
		why   string
	}{
		"TLS_AES_256_GCM_SHA384": {finding.Good, ""}, "TLS_AES_128_CCM_8_SHA256": {finding.Note, ShortTag}, "TLS_SHA256_SHA256": {finding.Bad, Null},
		"TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256": {finding.Good, ""}, "TLS_DHE_RSA_WITH_CHACHA20_POLY1305_SHA256": {finding.Good, ""},
		"TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA": {finding.Note, CBC}, "TLS_RSA_WITH_AES_128_GCM_SHA256": {finding.Warn, Static},
		"TLS_ECDH_RSA_WITH_AES_128_GCM_SHA256": {finding.Warn, Static}, "TLS_DH_RSA_WITH_AES_128_CBC_SHA": {finding.Warn, Static},
		"TLS_ECDHE_RSA_WITH_3DES_EDE_CBC_SHA": {finding.Warn, TripleDES}, "TLS_RSA_WITH_DES_CBC_SHA": {finding.Bad, DES},
		"TLS_DHE_RSA_EXPORT_WITH_DES40_CBC_SHA": {finding.Bad, Export}, "TLS_DH_anon_WITH_AES_256_GCM_SHA384": {finding.Bad, Anonymous},
		"TLS_ECDHE_RSA_WITH_RC4_128_SHA": {finding.Bad, RC4}, "TLS_RSA_WITH_NULL_SHA256": {finding.Bad, Null}, "TLS_RSA_WITH_IDEA_CBC_SHA": {finding.Warn, IDEA},
		"SSL_RSA_FIPS_WITH_DES_CBC_SHA": {finding.Bad, DES}, "SSL_RSA_FIPS_WITH_3DES_EDE_CBC_SHA": {finding.Warn, TripleDES},
	} {
		if s := graded(0, name); s.Grade != want.grade || s.Why != want.why {
			t.Errorf("%s: %d %q", name, s.Grade, s.Why)
		}
	}
	for id, s := range known {
		if s.ID != id || s.Name != seen[id] {
			t.Errorf("%04X: %+v", id, s)
		}
	}
}

func TestMaxAge(t *testing.T) {
	for header, want := range map[string]int{"max-age=31536000; includeSubDomains": 365, `includeSubDomains; Max-Age="86400"`: 1, "max-age=0": 0, "": 0, "max-age=-1": 0, "max-age=99999999999999999999": 0, "preload": 0} {
		if got := maxAge(header); got != want {
			t.Errorf("%s: %d", header, got)
		}
	}
}

// Nothing that a server answers breaks the one who reads it.
func FuzzAnswer(f *testing.F) {
	o := &old{takes: map[uint16][]uint16{tls12: {gcm}}, curves: []uint16{secp}, cert: [][]byte{{1, 2, 3}}, asks: false, prime: 1024}
	a := &asks{version: tls12, groups: []uint16{secp}, shared: false, complete: true}
	f.Add(o.answer(a, tls12, gcm))
	f.Add(o.answer(a, tls12, dhe))
	f.Add(o.answer(a, tls13, 0x1301))
	f.Add(o.answer(a, ssl30, aes))
	f.Add([]byte{21, 3, 1, 0, 2, 1, 112, 21, 3, 1, 0, 2, 2, 40})
	f.Add([]byte{22, 3, 3, 0, 15, 13, 0, 0, 11, 1, 1, 0, 0, 0, 5, 0, 3, 48, 1, 0})
	f.Fuzz(func(t *testing.T, raw []byte) {
		a, err := read(bytes.NewReader(raw))
		if err != nil && !errors.As(err, new(alert)) && !slices.ContainsFunc([]error{io.EOF, io.ErrUnexpectedEOF, errNotTLS, errTooLong, errBroken}, func(e error) bool { return errors.Is(err, e) }) {
			t.Error(err)
		}
		if a != nil && (len(a.certificates) > 30 || len(a.authorities) > maxAuthorities) {
			t.Errorf("%d certificates and %d authorities", len(a.certificates), len(a.authorities))
		}
		_ = readAuthorities(raw, tls12)
		_ = readAuthorities(raw, tls10)
	})
}

// said is a connection whose other end has already said all it will.
type said struct {
	net.Conn
	in io.Reader
}

func (s said) Read(b []byte) (int, error)  { return s.in.Read(b) }
func (s said) Write(b []byte) (int, error) { return len(b), nil }
func (s said) LocalAddr() net.Addr         { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }

func FuzzStart(f *testing.F) {
	for i := range Protocols {
		f.Add(i, []byte("220 x\r\n250 STARTTLS\r\n220 y\r\n"))
		f.Add(i, []byte("* OK x\r\n* y\r\na OK\r\n+OK\r\n"))
		f.Add(i, []byte{0x30, 0x0C, 2, 1, 1, 0x78, 7, 10, 1, 0, 4, 0, 4, 0})
		f.Add(i, []byte{3, 0, 0, 19, 14, 0xD0, 0, 0, 0x12, 0x34, 0, 2, 0x1F, 8, 0, 2, 0, 0, 0})
	}
	f.Fuzz(func(t *testing.T, i int, raw []byte) {
		if i < 0 || i >= len(Protocols) {
			return
		}
		err := start(said{in: bytes.NewReader(raw)}, Protocols[i].Name)
		if code, words := failure(err); strings.ContainsAny(words, "\r\n\x1b") || len([]rune(words)) > 310 {
			t.Errorf("%s: %q", code, words)
		}
	})
}

// Whatever is asked for, the hello is one that a strict reader takes.
func FuzzHello(f *testing.F) {
	f.Add(uint16(tls13), 9, "server.test", true, false)
	f.Add(uint16(ssl30), 100, "", false, true)
	f.Fuzz(func(t *testing.T, version uint16, count int, name string, empty, deflate bool) {
		if version < ssl30 || version > tls13 || len(name) > 255 {
			return
		}
		h := hello{version: version, suites: numbers(rare)[:max(min(count, maxSuites), 0)], groups: ids(curves), name: name, empty: empty, deflate: deflate}
		a, err := hear(bytes.NewReader(h.record()))
		if err != nil {
			t.Fatal(err)
		}
		if a.version != version || !a.complete || version > ssl30 && a.name != name || a.shared != (version == tls13 && !empty) {
			t.Errorf("%+v", a)
		}
	})
}

// What an authority says of a certificate comes with it, signed by the authority or by
// somebody it named, and nobody else's word is taken.
func TestAStapleIsRead(t *testing.T) {
	root := newAuthority(t)
	leaf := root.server(t, newKey(t)).Leaf
	key := newKey(t)
	named := root.sign(t, &x509.Certificate{Subject: pkix.Name{CommonName: "Responder"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageOCSPSigning}}, key).Leaf
	other := newAuthority(t)
	now := time.Now().Truncate(time.Minute)
	made := func(status int, by *x509.Certificate, key crypto.Signer, with *x509.Certificate) []byte {
		raw, err := ocsp.CreateResponse(root.cert, by, ocsp.Response{Status: status, SerialNumber: leaf.SerialNumber, ThisUpdate: now, NextUpdate: now.Add(time.Hour), RevokedAt: now, Certificate: with}, key)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for name, one := range map[string]struct {
		raw  []byte
		want string
	}{
		"by the authority":                     {made(ocsp.Good, root.cert, root.key, nil), "good"},
		"by the authority, with its own":       {made(ocsp.Good, root.cert, root.key, root.cert), "good"},
		"revoked":                              {made(ocsp.Revoked, root.cert, root.key, root.cert), "revoked"},
		"by one it named":                      {made(ocsp.Good, named, key, named), "good"},
		"by another authority":                 {made(ocsp.Good, other.cert, other.key, other.cert), "unread"},
		"by another authority, without saying": {made(ocsp.Good, other.cert, other.key, nil), "unread"},
		"not one":                              {[]byte("nothing"), "unread"},
	} {
		if s := readStaple(one.raw, []*x509.Certificate{leaf, root.cert}); s == nil || s.Status != one.want {
			t.Errorf("%s: %+v", name, s)
		}
	}
}

// overtaken is a server's connection where what was written and not read yet is lost when
// it is closed over something that was sent meanwhile, as Windows has it.
type overtaken struct {
	net.Conn
	mu    sync.Mutex
	came  []byte
	first bool
	held  []byte
}

func (o *overtaken) Read(b []byte) (int, error) {
	time.Sleep(50 * time.Millisecond) // for whoever does not wait to have written
	n, err := o.Conn.Read(b)
	o.mu.Lock()
	defer o.mu.Unlock()
	o.came = append(o.came, b[:n]...)
	return n, err
}

// Write lets the server's side of the handshake through, and holds what follows.
func (o *overtaken) Write(b []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.first {
		o.first = true
		return o.Conn.Write(b)
	}
	o.held = append(o.held, b...)
	return len(b), nil
}

func (o *overtaken) Close() error {
	_ = o.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	rest, _ := io.ReadAll(o.Conn)
	o.mu.Lock()
	defer o.mu.Unlock()
	// The records of the client that say something encrypted: its certificate and the end
	// of the handshake, and nothing else when it waited.
	said := 0
	for in := append(o.came, rest...); len(in) > 5; {
		if in[0] == 23 {
			said++
		}
		in = in[min(len(in), 5+int(in[3])<<8+int(in[4])):]
	}
	if said > 2 {
		_ = o.Conn.(*net.TCPConn).SetLinger(0)
		return o.Conn.Close()
	}
	_, _ = o.Conn.Write(o.held)
	return o.Conn.Close()
}

// A server that wants a certificate says so after the handshake, and hangs up: whoever has
// asked for a page meanwhile may never read it.
func TestARefusalIsWaitedForBeforeAPageIsAsked(t *testing.T) {
	a := newAuthority(t)
	config := &tls.Config{Certificates: []tls.Certificate{a.server(t, newKey(t))}, ClientAuth: tls.RequireAnyClientCert, NextProtos: []string{"http/1.1"}}
	port := listen(t, func(conn net.Conn) {
		s := tls.Server(&overtaken{Conn: conn}, config)
		_ = s.Handshake()
		_ = s.Close()
	})
	if r := look(t, Request{Port: port, CA: a.pem()}); r.Client == nil || !r.Client.Required {
		t.Errorf("%+v", r.Client)
	}
}

// One that hangs up on the first word without an answer says it as well.
func TestAServerThatHangsUpWantsACertificate(t *testing.T) {
	a := newAuthority(t)
	config := &tls.Config{Certificates: []tls.Certificate{a.server(t, newKey(t))}, ClientAuth: tls.RequestClientCert, NextProtos: []string{"http/1.1"}}
	port := listen(t, func(conn net.Conn) {
		s := tls.Server(conn, config)
		_, _ = s.Read(make([]byte, 1))
		_ = conn.(*net.TCPConn).SetLinger(0)
		_ = conn.Close()
	})
	if r := look(t, Request{Port: port, CA: a.pem()}); r.Client == nil || !r.Client.Required {
		t.Errorf("%+v", r.Client)
	}
}
