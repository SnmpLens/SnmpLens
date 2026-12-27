package ntp

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"
)

// ntsServer is a server of NTS, as one that is in order: its cookies hold the keys, and
// are sealed with a key of its own.
type ntsServer struct {
	how    ntsHow
	cookie *siv
	time   netip.AddrPort
	ke     string
	ca     string
}

// ntsHow is what is wrong with it.
type ntsHow struct {
	noProtocol, noCookies, unsealed, silentNak, old bool
	cert                                            func(c *x509.Certificate)
	warn                                            bool
	silent                                          bool // once it was asked for keys
	sends                                           string
}

func newNTSServer(t *testing.T, how ntsHow) *ntsServer {
	t.Helper()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	own, err := newSIV(key)
	if err != nil {
		t.Fatal(err)
	}
	s := &ntsServer{how: how, cookie: own}
	s.time = answering(t, s.answer)

	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "ntp.test"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour), IsCA: true, BasicConstraintsValid: true}
	if how.cert != nil {
		how.cert(c)
	}
	der, err := x509.CreateCertificate(rand.Reader, c, c, private.Public(), private)
	if err != nil {
		t.Fatal(err)
	}
	s.ca = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	config := &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: private}}, NextProtos: []string{ntsProtocol}, MinVersion: tls.VersionTLS13}
	if how.noProtocol {
		config.NextProtos = nil
	}
	if how.old {
		config.MinVersion = tls.VersionTLS12
	}
	l, err := tls.Listen("tcp", "127.0.0.1:0", config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s.ke = l.Addr().String()
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go s.exchange(conn.(*tls.Conn))
		}
	}()
	return s
}

func (s *ntsServer) exchange(conn *tls.Conn) {
	defer conn.Close()
	var asked []uint16
	for {
		r, err := readRecord(conn)
		if err != nil {
			return
		}
		if r.kind == recordAEAD {
			for b := r.body; len(b) >= 2; b = b[2:] {
				asked = append(asked, uint16(b[0])<<8|uint16(b[1]))
			}
		}
		if r.kind == recordEnd {
			break
		}
	}
	if s.how.silent {
		_, _ = conn.Read(make([]byte, 1)) // until the other end leaves
		return
	}
	b := appendRecord(nil, critical|recordProtocol, numbers(0))
	if s.how.warn {
		b = appendRecord(b, critical|recordWarning, numbers(9))
	}
	if !slices.Contains(asked, SIV256) {
		_, _ = conn.Write(appendRecord(appendRecord(b, recordAEAD, nil), critical|recordEnd, nil))
		return
	}
	b = appendRecord(b, recordAEAD, numbers(SIV256))
	b = appendRecord(b, recordPort, numbers(s.time.Port()))
	if s.how.sends != "" {
		b = appendRecord(b, recordServer, []byte(s.how.sends))
	}
	state := conn.ConnectionState()
	var keys []byte
	for i := range 2 {
		k, err := state.ExportKeyingMaterial(ntsExporter, []byte{0, 0, 0, SIV256, byte(i)}, 32)
		if err != nil {
			return
		}
		keys = append(keys, k...)
	}
	for range 8 {
		if !s.how.noCookies {
			b = appendRecord(b, recordCookie, s.bake(keys))
		}
	}
	_, _ = conn.Write(appendRecord(b, critical|recordEnd, nil))
}

func (s *ntsServer) bake(keys []byte) []byte {
	nonce := make([]byte, 16)
	_, _ = rand.Read(nonce)
	return append(nonce, s.cookie.seal(keys, nonce)...)
}

func (s *ntsServer) answer(q []byte) [][]byte {
	p, err := Read(q)
	unique, cookie := p.extension(fieldUnique), p.extension(fieldCookie)
	if err != nil || unique == nil {
		return [][]byte{told(q, func(*Packet) {})}
	}
	nak := func() [][]byte {
		if s.how.silentNak {
			return nil
		}
		return [][]byte{told(q, func(a *Packet) {
			a.Leap, a.Stratum, a.Reference = NotSynchronised, 0, [4]byte{'N', 'T', 'S', 'N'}
			a.Extensions = []Extension{*unique}
		})}
	}
	if cookie == nil || len(cookie.Body) < 32 {
		return nak()
	}
	keys, err := s.cookie.open(cookie.Body[16:], cookie.Body[:16])
	if err != nil {
		return nak()
	}
	ask, _ := newSIV(keys[:32])
	back, _ := newSIV(keys[32:])
	if _, err := unseal(q, &p, ask); err != nil {
		return nak()
	}
	var fresh []byte
	for _, e := range p.Extensions {
		if e.Type == fieldCookie || e.Type == fieldPlaceholder {
			fresh = appendExtension(fresh, fieldCookie, s.bake(keys))
		}
	}
	b := told(q, func(a *Packet) { a.Extensions = []Extension{*unique} })
	if s.how.unsealed {
		back, _ = newSIV(make([]byte, 32))
	}
	return [][]byte{seal(b, back, make([]byte, 16), fresh)}
}

func testNTS(t *testing.T, s *ntsServer, q NTSRequest) NTSReport {
	t.Helper()
	q.Server, q.Readings, q.Every, q.Timeout = s.ke, 2, minEvery, 2*time.Second
	r, err := CheckNTS(t.Context(), q, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Done {
		t.Fatal("not done")
	}
	return r
}

func ntsCodes(r NTSReport, least Grade) []string {
	return codes(Report{Findings: r.Findings}, least)
}

// The keys are agreed, the times sealed, and whoever has not the keys gets none.
func TestAServerOfNTS(t *testing.T) {
	t.Parallel()
	s := newNTSServer(t, ntsHow{})
	r := testNTS(t, s, NTSRequest{CA: s.ca})
	if c := r.Secured; c == nil || c.Version != "TLS 1.3" || c.Refused != "" || c.Old || len(c.Certificates) != 1 || c.Certificates[0].Subject != "CN=ntp.test" {
		t.Errorf("%+v", r.Secured)
	}
	if a := r.Agreed; a == nil || a.Algorithm != SIV256 || a.Cookies != 8 || a.Port != int(s.time.Port()) || a.Length != 96 {
		t.Errorf("%+v", r.Agreed)
	}
	if len(r.Readings) != 2 || !r.Readings[0].Sealed || r.Readings[0].Cookies != 1 || !r.Readings[1].Sealed || r.Best() == nil || r.TimeServer != s.time.String() {
		t.Errorf("%+v", r.Readings)
	}
	for name, e := range map[string]*Exchange{"damaged": r.Damaged, "forged": r.Forged} {
		if e == nil || e.Answer == nil || e.Answer.Kiss() != "NTSN" {
			t.Errorf("%s: %+v", name, e)
		}
	}
	if r.Plain == nil || !r.Plain.Good() || len(r.Offers) != len(Algorithms) || !r.Offers[0].Taken || r.Offers[2].Taken {
		t.Errorf("%+v, %+v", r.Plain, r.Offers)
	}
	if got := ntsCodes(r, Good); !slices.Equal(got, []string{"nts.cert", "nts.sealed"}) {
		t.Errorf("%v", got)
	}
}

func TestAServerOfNTSThatIsWrong(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		how    ntsHow
		blind  bool
		anyway bool
		want   []string
	}{
		"nobody signed":    {blind: true, want: []string{"nts.cert.authority"}},
		"gone on with":     {blind: true, anyway: true, want: []string{"nts.cert.authority"}},
		"expired":          {how: ntsHow{cert: func(c *x509.Certificate) { c.NotAfter = time.Now().Add(-time.Minute) }}, want: []string{"nts.cert.expired"}},
		"another's":        {how: ntsHow{cert: func(c *x509.Certificate) { c.IPAddresses = []net.IP{net.IPv4(192, 0, 2, 1)} }}, want: []string{"nts.cert.name"}},
		"nearly over":      {how: ntsHow{cert: func(c *x509.Certificate) { c.NotAfter = time.Now().Add(50 * time.Hour) }}, want: []string{"nts.certSoon"}},
		"another protocol": {how: ntsHow{noProtocol: true}, want: []string{"nts.noProtocol"}},
		"no cookies":       {how: ntsHow{noCookies: true}, want: []string{"nts.noCookies", "nts.fewCookies"}},
		"another seal":     {how: ntsHow{unsealed: true}, want: []string{"nts.unsealed"}},
		"says no to none":  {how: ntsHow{silentNak: true}, want: []string{"nts.noNak", "nts.noNak"}},
		"an old TLS":       {how: ntsHow{old: true}, want: []string{"nts.oldTLS"}},
		"a warning":        {how: ntsHow{warn: true}, want: []string{"nts.warned"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newNTSServer(t, c.how)
			q := NTSRequest{CA: s.ca, Anyway: c.anyway}
			if c.blind {
				q.CA = ""
			}
			r := testNTS(t, s, q)
			if got := ntsCodes(r, Note); !slices.Equal(got, c.want) {
				t.Errorf("%v, %s", got, r.Detail)
			}
			if c.anyway != (r.Best() != nil && r.Secured.Refused != "") {
				t.Errorf("gone on: %+v", r)
			}
		})
	}
}

// A server may send to another for the time: whoever says that it may not be asked is heard.
func TestAnotherServerIsAskedOnlyIfItMayBe(t *testing.T) {
	t.Parallel()
	s := newNTSServer(t, ntsHow{sends: "127.0.0.1"})
	var offered []string
	r := testNTS(t, s, NTSRequest{CA: s.ca, Follows: func(to string) bool { offered = append(offered, to); return false }})
	if got := ntsCodes(r, Note); !slices.Equal(got, []string{"nts.stayed"}) || r.TimeServer != "" || len(r.Readings) != 0 || !slices.Equal(offered, []string{"127.0.0.1"}) {
		t.Errorf("%v, asked %q %v, offered %q", got, r.TimeServer, r.Readings, offered)
	}
	r = testNTS(t, s, NTSRequest{CA: s.ca, Follows: func(string) bool { return true }})
	if r.TimeServer != s.time.String() || r.Best() == nil {
		t.Errorf("one that may be asked: %q, %+v", r.TimeServer, r.Readings)
	}
}

func FuzzReadRecord(f *testing.F) {
	f.Add(keyQuestion(SIV256))
	f.Fuzz(func(t *testing.T, b []byte) {
		in := bytes.NewReader(b)
		for {
			if _, err := readRecord(in); err != nil {
				return
			}
		}
	})
}
