package radius

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// A server of the tests' own, that can be wrong in every way a real one is. It is written apart
// from what it tries: only the digests that the RFCs' own examples hold are shared.
type server struct {
	t      *testing.T
	secret string
	users  map[string]string
	extra  []attr // of an accept
	reply  []attr // of a refusal

	chain   tls.Certificate
	minimum uint16
	newest  uint16
	clients *x509.CertPool // whose certificates EAP-TLS and RadSec let in

	silent      bool
	silentFrom  int // it answers so many, then nothing
	dropOver    int // it never sees what is larger
	noMAC       bool
	foreign     bool // it signs with another secret
	garbage     bool
	first       byte // the method it begins with
	refuseName  bool
	takeName    bool
	refuseTLS   bool // after the handshake
	noKeys      bool
	otherKeys   bool
	noSuccess   bool
	liar        bool // it does not know the password, and lets in all the same
	chapError   int
	binding     bool
	short       bool // bound by keys asked for shorter, as hostapd's are
	badBinding  bool
	inner       byte // what it asks inside PEAP
	otp         string
	mixed       bool
	endless     bool
	delay       time.Duration
	fragment    int
	headerInner bool // it writes the whole header of the first packet inside PEAP, as some do

	mu       sync.Mutex
	seen     []*packet
	tries    int // of a password
	sessions map[string]*session
	at       string
	port     int
}

func newServer(t *testing.T) *server {
	return &server{t: t, secret: "a long shared secret", users: map[string]string{"alice": "wonderland"}, sessions: map[string]*session{}, fragment: 1000,
		chain: madeCert(t, theCA(t), certOf{names: []string{"radius.example.org"}})}
}

func (s *server) start() *server { return s.startOn("127.0.0.1") }

func (s *server) startOn(at string) *server {
	c, err := net.ListenPacket("udp", net.JoinHostPort(at, "0"))
	if err != nil {
		if at != "127.0.0.1" {
			s.t.Skip(err) // a computer with no IPv6
		}
		s.t.Fatal(err)
	}
	s.port, s.at = c.LocalAddr().(*net.UDPAddr).Port, at
	s.t.Cleanup(func() { c.Close() })
	go func() {
		buf := make([]byte, 5000)
		for {
			n, from, err := c.ReadFrom(buf)
			if err != nil {
				return
			}
			if s.dropOver > 0 && n > s.dropOver {
				continue
			}
			if b := s.answer(append([]byte(nil), buf[:n]...)); b != nil {
				_, _ = c.WriteTo(b, from)
			}
		}
	}()
	return s
}

// startTLS has it answer over RadSec.
func (s *server) startTLS() *server {
	config := &tls.Config{Certificates: []tls.Certificate{s.chain}, MinVersion: tls.VersionTLS10, MaxVersion: s.newest}
	if s.clients != nil {
		config.ClientAuth, config.ClientCAs = tls.RequireAndVerifyClientCert, s.clients
	}
	l, err := tls.Listen("tcp", "127.0.0.1:0", config)
	if err != nil {
		s.t.Fatal(err)
	}
	s.port, s.at = l.Addr().(*net.TCPAddr).Port, "127.0.0.1"
	s.secret = "radsec"
	s.t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				for {
					head := make([]byte, 4)
					if _, err := io.ReadFull(c, head); err != nil {
						return
					}
					rest := make([]byte, int(binary.BigEndian.Uint16(head[2:]))-4)
					if _, err := io.ReadFull(c, rest); err != nil {
						return
					}
					if b := s.answer(append(head, rest...)); b != nil {
						_, _ = c.Write(b)
					}
				}
			}()
		}
	}()
	return s
}

// packets are those it was sent, and count how many times a password was tried.
func (s *server) packets() []*packet {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.seen)
}

func (s *server) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tries
}

// request is one to it, by a method.
func (s *server) request(method string) Request {
	return Request{Server: s.at, Port: s.port, Method: method, Secret: s.secret, User: "alice", Password: "wonderland",
		Name: "radius.example.org", CA: theCA(s.t).pem, Timeout: 3 * time.Second}
}

func (s *server) answer(b []byte) []byte {
	p, err := read(b)
	if err != nil {
		s.t.Errorf("a packet that cannot be read: %v", err)
		return nil
	}
	if p.attrs[0].kind != attrMAC {
		s.t.Error("the Message-Authenticator is not first")
	}
	if has, right := p.checked(p.auth, s.secret); !has || !right {
		if !s.foreign {
			return nil // as every server that looks at it: it says nothing
		}
	}
	s.mu.Lock()
	s.seen = append(s.seen, p)
	n := len(s.seen)
	s.mu.Unlock()
	if s.silent || s.silentFrom > 0 && n > s.silentFrom {
		return nil
	}
	if s.garbage {
		return []byte("HTTP/1.1 400 Bad Request\r\n\r\n")
	}
	time.Sleep(s.delay)
	if p.code == statusServer {
		return s.sign(p, accessAccept, []attr{text(attrReplyMessage, "FreeRADIUS up 3 days")})
	}
	if e := p.eap(); e != nil {
		return s.inEAP(p, e)
	}
	return s.plain(p)
}

func (s *server) sign(asked *packet, code byte, attrs []attr) []byte {
	secret := s.secret
	if s.foreign {
		secret = "another one"
	}
	p := &packet{code: code, id: asked.id, auth: asked.auth, attrs: attrs}
	b := p.bytes()
	if !s.noMAC {
		b = p.sealed(secret)
	}
	return signAnswer(b, secret)
}

func (s *server) plain(p *packet) []byte {
	s.mu.Lock()
	s.tries++
	s.mu.Unlock()
	password, known := s.users[string(p.get(attrUserName))]
	ok, extra := false, append([]attr(nil), s.extra...)
	switch {
	case p.has(attrUserPassword):
		given := s.shown(p.get(attrUserPassword), p.auth)
		if s.otp != "" && p.has(attrState) {
			ok = given == s.otp && string(p.get(attrState)) == "state of alice"
			break
		}
		ok = known && given == password
		if ok && s.otp != "" {
			return s.sign(p, accessChallenge, []attr{text(attrReplyMessage, "Enter the code of your telephone"), text(attrState, "state of alice")})
		}
	case p.has(attrCHAPPassword):
		v := p.get(attrCHAPPassword)
		h := md5.Sum(append(append([]byte{v[0]}, password...), p.get(attrCHAPChallenge)...))
		ok = known && bytes.Equal(h[:], v[1:])
	default:
		v := p.vendor(vendorMicrosoft, msCHAP2Response)
		proof, right := s.chap(string(p.get(attrUserName)), p.vendor(vendorMicrosoft, msCHAPChallenge), v[2:18], v[26:50])
		if ok = right; ok {
			extra = append(extra, ofVendor(vendorMicrosoft, msCHAP2Success, append([]byte{v[0]}, proof...)))
			send, receive := chapKeys(ntHash(password), v[26:50])
			extra = append(extra, s.keys(p, append(append([]byte(nil), receive...), send...), 16)...)
		} else {
			return s.sign(p, accessReject, append([]attr{ofVendor(vendorMicrosoft, msCHAPError, append([]byte{v[0]}, s.why()...))}, s.reply...))
		}
	}
	if !ok {
		return s.sign(p, accessReject, s.reply)
	}
	return s.sign(p, accessAccept, extra)
}

func (s *server) why() string {
	n := s.chapError
	if n == 0 {
		n = 691
	}
	return fmt.Sprintf("E=%d R=0 C=%032X V=3 M=no", n, 7)
}

// chap says what the server proves itself with, and whether the response is right.
func (s *server) chap(user string, challenge, peer, response []byte) (string, bool) {
	password, known := s.users[user]
	hash := ntHash(password)
	right := known && s.chapError == 0 && bytes.Equal(ntResponse(hash, challenge, peer, user), response)
	if s.liar {
		return "S=0123456789012345678901234567890123456789 M=welcome", true
	}
	return serverProof(hash, challenge, peer, response, user) + " M=welcome", right
}

func (s *server) shown(b []byte, auth [16]byte) string {
	out, last := make([]byte, len(b)), auth[:]
	for at := 0; at < len(b); at += 16 {
		k := md5.Sum(append([]byte(s.secret), last...))
		for i := range 16 {
			out[at+i] = b[at+i] ^ k[i]
		}
		last = b[at : at+16]
	}
	return strings.TrimRight(string(out), "\x00")
}

// keys are those an access point is given, hidden as RFC 2548 has them.
func (s *server) keys(p *packet, of []byte, size int) []attr {
	if s.noKeys {
		return nil
	}
	of = append([]byte(nil), of...)
	if s.otherKeys {
		of[3] ^= 1
	}
	hide := func(salt byte, key []byte) []byte {
		b := append([]byte{byte(len(key))}, key...)
		b = append(b, make([]byte, -len(b)&15)...)
		out := []byte{0x80, salt}
		last := append(append([]byte(nil), p.auth[:]...), out...)
		for at := 0; at < len(b); at += 16 {
			k := md5.Sum(append([]byte(s.secret), last...))
			for i := range 16 {
				b[at+i] ^= k[i]
			}
			last = b[at : at+16]
		}
		return append(out, b...)
	}
	return []attr{ofVendor(vendorMicrosoft, msReceiveKey, hide(1, of[:size])), ofVendor(vendorMicrosoft, msSendKey, hide(2, of[size:2*size]))}
}

// session is an exchange of EAP: its goroutine asks, and is given what the client answers.
type session struct {
	s        *server
	in       chan message
	out      chan message // one with the code of a success or a failure ends it
	keys     []byte
	id       byte
	read, wr bytes.Buffer
	kind     byte
}

func (s *server) inEAP(p *packet, b []byte) []byte {
	m, ok := readEAP(b)
	if !ok || m.code != eapResponse {
		s.t.Errorf("a client answers % x", b)
		return nil
	}
	s.mu.Lock()
	state := string(p.get(attrState))
	c := s.sessions[state]
	if c == nil {
		c = &session{s: s, in: make(chan message), out: make(chan message), id: m.id}
		state = fmt.Sprintf("state %d", len(s.sessions))
		s.sessions[state] = c
		go c.run(string(p.get(attrUserName)))
	}
	s.mu.Unlock()
	c.in <- m
	back := <-c.out
	switch back.code {
	case eapFailure:
		return s.sign(p, accessReject, append(carrying(back.bytes()), s.reply...))
	case eapSuccess:
		attrs := append([]attr(nil), s.extra...)
		if c.keys != nil {
			attrs = append(attrs, s.keys(p, c.keys, 32)...)
		}
		if !s.noSuccess {
			attrs = append(attrs, carrying(back.bytes())...)
		}
		return s.sign(p, accessAccept, attrs)
	}
	return s.sign(p, accessChallenge, append(carrying(back.bytes()), text(attrState, state)))
}

func (c *session) ask(kind byte, data []byte) message {
	c.id++
	c.out <- message{eapRequest, c.id, kind, data}
	return <-c.in
}

func (c *session) end(ok bool) {
	code := byte(eapFailure)
	if ok {
		code = eapSuccess
	}
	c.out <- message{code: code, id: c.id}
}

func (c *session) run(outer string) {
	s := c.s
	m := <-c.in
	if m.kind != typeIdentity || string(m.data) != outer {
		s.t.Errorf("the name is not the one of User-Name: %q", m.data)
	}
	if s.refuseName || s.takeName {
		c.end(s.takeName)
		return
	}
	c.kind = typePEAP
	data := []byte{flagStart}
	if s.first != 0 {
		c.kind, data = s.first, []byte("0123456789abcdef0")
	}
	if m = c.ask(c.kind, data); m.kind == typeNak && len(m.data) == 1 {
		c.kind = m.data[0]
		m = c.ask(c.kind, []byte{flagStart})
	}
	if s.mixed {
		c.ask(typeNotification, nil)
		return
	}
	c.take(m)
	config := &tls.Config{Certificates: []tls.Certificate{s.chain}, MinVersion: max(s.minimum, tls.VersionTLS10), MaxVersion: s.newest}
	if c.kind == typeTLS {
		config.ClientAuth, config.ClientCAs = tls.RequireAndVerifyClientCert, s.clients
	}
	conn := tls.Server(c, config)
	if err := conn.Handshake(); err != nil {
		if c.wr.Len() > 0 {
			c.turn()
		}
		c.end(false)
		return
	}
	state := conn.ConnectionState()
	keys, err := sessionKeys(&state, c.kind, 128)
	if err != nil {
		s.t.Error(err)
	}
	if s.endless {
		for {
			_, _ = conn.Write([]byte{typeNotification, 'x'})
			c.turn()
		}
	}
	ok := false
	switch {
	case s.refuseTLS:
		if state.Version < tls.VersionTLS13 {
			c.turn()
		}
	case c.kind == typeTLS:
		if state.Version >= tls.VersionTLS13 {
			_, _ = conn.Write([]byte{0})
		}
		c.turn()
		ok = true
	case c.kind == typeTTLS:
		ok = c.ttls(conn, &state)
	default:
		if state.Version < tls.VersionTLS13 {
			c.turn()
		}
		ok, keys = c.peap(conn, keys)
	}
	if ok {
		c.keys = keys
	}
	c.end(ok)
}

func (c *session) ttls(conn *tls.Conn, state *tls.ConnectionState) bool {
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		c.s.t.Error(err)
		return false
	}
	of := map[uint32][]byte{}
	for _, a := range avps(buf[:n]) {
		of[a.vendor<<8|a.code] = append([]byte(nil), a.data...)
	}
	user := string(of[attrUserName])
	c.s.mu.Lock()
	c.s.tries++
	c.s.mu.Unlock()
	if p, ok := of[attrUserPassword]; ok {
		password, known := c.s.users[user]
		if len(p)%16 != 0 {
			c.s.t.Error("the length of the password is not hidden")
		}
		return known && strings.TrimRight(string(p), "\x00") == password
	}
	drawn, err := state.ExportKeyingMaterial("ttls challenge", nil, 17)
	v := of[vendorMicrosoft<<8|msCHAP2Response]
	if err != nil || len(v) != 50 || !bytes.Equal(drawn[:16], of[vendorMicrosoft<<8|msCHAPChallenge]) || v[0] != drawn[16] {
		c.s.t.Error("the challenge is not the tunnel's")
		return false
	}
	proof, right := c.s.chap(user, drawn[:16], v[2:18], v[26:50])
	if !right {
		_, _ = conn.Write(avp(vendorMicrosoft, msCHAPError, append([]byte{v[0]}, c.s.why()...)))
		c.turn()
		return false
	}
	_, _ = conn.Write(avp(vendorMicrosoft, msCHAP2Success, append([]byte{v[0]}, proof...)))
	c.turn()
	return true
}

func (c *session) peap(conn *tls.Conn, keys []byte) (bool, []byte) {
	s := c.s
	buf := make([]byte, 4096)
	say := func(b []byte) []byte {
		_, _ = conn.Write(b)
		n, err := conn.Read(buf)
		if err != nil {
			s.t.Error(err)
			return []byte{0}
		}
		return append([]byte(nil), buf[:n]...)
	}
	first := []byte{typeIdentity}
	if s.headerInner {
		first = message{eapRequest, 9, typeIdentity, nil}.bytes()
	}
	b := say(first)
	if b[0] != typeIdentity {
		s.t.Errorf("% x is not a name", b)
		return false, nil
	}
	user := string(b[1:])
	if s.inner != 0 {
		if b = say([]byte{s.inner, 1, 2, 3}); b[0] != typeNak || b[1] != typeMSCHAP {
			s.t.Errorf("% x is not a refusal of the method", b)
		}
		return false, nil
	}
	s.mu.Lock()
	s.tries++
	s.mu.Unlock()
	challenge := []byte("sixteen octets..")
	b = say(append(append([]byte{typeMSCHAP, opChallenge, 7, 0, 0, 16}, challenge...), "server"...))
	if len(b) < 55 || b[0] != typeMSCHAP || b[1] != opResponse || b[5] != 49 || string(b[55:]) != user || int(binary.BigEndian.Uint16(b[3:])) != len(b)-1 {
		s.t.Errorf("% x is not a response", b)
		return false, nil
	}
	peer, response := b[6:22], b[30:54]
	proof, right := s.chap(user, challenge, peer, response)
	result := byte(2)
	if right {
		b = say(append([]byte{typeMSCHAP, opSuccess, 7, 0, 0}, proof...))
		if right = b[1] == opSuccess; right {
			result = 1
		}
	} else {
		b = say(append([]byte{typeMSCHAP, opFailure, 7, 0, 0}, s.why()...))
		if b[1] != opFailure {
			s.t.Errorf("% x does not take the failure", b)
		}
	}
	tlv := []byte{0x80, tlvResult, 0, 2, 0, result}
	var made []byte
	if s.binding && right {
		send, receive := chapKeys(ntHash(s.users[user]), response)
		from := keys
		if s.short {
			state := conn.ConnectionState()
			from, _ = sessionKeys(&state, typePEAP, 64)
		}
		made = spreadBySpec(from[:40], "Inner Methods Compound Keys", append(append([]byte(nil), receive...), send...), 60)
		bind := append([]byte{0, tlvBinding, 0, 56, 0, 0, 0, 0}, bytes.Repeat([]byte{5}, 32)...)
		bind = append(bind, make([]byte, 20)...)
		h := hmac.New(sha1.New, made[40:])
		h.Write(bind)
		h.Write([]byte{typePEAP})
		copy(bind[40:], h.Sum(nil))
		if s.badBinding {
			bind[45] ^= 1
		}
		tlv = append(tlv, bind...)
	}
	b = say(message{eapRequest, 10, typeTLV, tlv}.bytes())
	m, ok := readEAP(b)
	if !ok || m.kind != typeTLV || len(m.data) < 6 || m.id != 10 {
		s.t.Errorf("% x does not answer the result", b)
		return false, nil
	}
	if made != nil {
		if len(m.data) != 66 {
			return false, nil // it was not bound
		}
		bind := append([]byte(nil), m.data[6:]...)
		got := append([]byte(nil), bind[40:]...)
		clear(bind[40:])
		h := hmac.New(sha1.New, made[40:])
		h.Write(bind)
		h.Write([]byte{typePEAP})
		if !hmac.Equal(got, h.Sum(nil)) || bind[7] != 1 {
			s.t.Error("the binding is not answered with its key")
		}
		keys = spreadBySpec(made[:40], "Session Key Generating Function", []byte{0}, 128)
	}
	return right && m.data[5] == 1, keys
}

// spreadBySpec is PRF+ as [MS-PEAP] 3.1.5.5.2.2 has it, written again.
func spreadBySpec(key []byte, words string, more []byte, size int) []byte {
	var out, last []byte
	for i := 1; len(out) < size; i++ {
		h := hmac.New(sha1.New, key)
		fmt.Fprintf(h, "%s%s%s%c\x00\x00", last, words, more, i)
		last = h.Sum(nil)
		out = append(out, last...)
	}
	return out[:size]
}

func (c *session) Write(b []byte) (int, error) { return c.wr.Write(b) }
func (c *session) Read(b []byte) (int, error) {
	for c.read.Len() == 0 {
		c.turn()
	}
	return c.read.Read(b)
}

// turn says all that was written, in parts, and takes in what the client says.
func (c *session) turn() {
	out := append([]byte(nil), c.wr.Bytes()...)
	c.wr.Reset()
	for {
		n := min(len(out), c.s.fragment)
		data := []byte{0}
		if n < len(out) {
			data = binary.BigEndian.AppendUint32([]byte{flagMore | flagLength}, uint32(len(out)))
		}
		m := c.ask(c.kind, append(data, out[:n]...))
		if out = out[n:]; len(out) == 0 {
			c.take(m)
			return
		}
		if len(m.data) != 1 || m.data[0] != 0 {
			c.s.t.Errorf("% x does not ask for the rest", m.data)
		}
	}
}

func (c *session) take(m message) {
	for {
		if m.kind != c.kind || len(m.data) == 0 {
			c.s.t.Errorf("%s in the middle of a tunnel", eapName(m.kind))
			c.read.WriteByte(0)
			return
		}
		data := m.data[1:]
		if m.data[0]&flagLength != 0 {
			data = data[4:]
		}
		c.read.Write(data)
		if m.data[0]&flagMore == 0 {
			return
		}
		m = c.ask(c.kind, []byte{0})
	}
}

func (*session) Close() error                     { return nil }
func (*session) LocalAddr() net.Addr              { return &net.UDPAddr{} }
func (*session) RemoteAddr() net.Addr             { return &net.UDPAddr{} }
func (*session) SetDeadline(time.Time) error      { return nil }
func (*session) SetReadDeadline(time.Time) error  { return nil }
func (*session) SetWriteDeadline(time.Time) error { return nil }

// ca is an authority of the tests'.
type ca struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  string
}

func newCA(t *testing.T, name string) *ca {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	like := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: time.Now().Add(8760 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, like, like, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	return &ca{cert, key, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))}
}

var (
	oneCA   *ca
	caOnce  sync.Once
	otherCA = sync.OnceValue(func() *ca { return newCA(nil, "Another authority") })
)

func theCA(t *testing.T) *ca {
	caOnce.Do(func() { oneCA = newCA(t, "The tests' authority") })
	return oneCA
}

type certOf struct {
	names    []string
	cn       string
	from, to time.Time
	usage    []x509.ExtKeyUsage
	rsa      int
	larger   int // octets of names, to make a chain that takes several packets
	sha1     bool
}

func madeCert(t *testing.T, by *ca, of certOf) tls.Certificate {
	t.Helper()
	if of.cn == "" && len(of.names) > 0 {
		of.cn = of.names[0]
	}
	if of.from.IsZero() {
		of.from = time.Now().Add(-24 * time.Hour)
	}
	if of.to.IsZero() {
		of.to = time.Now().Add(90 * 24 * time.Hour)
	}
	if of.usage == nil {
		of.usage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	}
	for i := 0; i < of.larger; i += 60 {
		of.names = append(of.names, fmt.Sprintf("n%03d.%s.example.org", i, strings.Repeat("x", 45)))
	}
	like := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: of.cn}, DNSNames: of.names, NotBefore: of.from, NotAfter: of.to, ExtKeyUsage: of.usage}
	if of.sha1 {
		like.SignatureAlgorithm = x509.ECDSAWithSHA1
	}
	var public, private any
	if of.rsa > 0 {
		k, err := rsa.GenerateKey(rand.Reader, of.rsa)
		if err != nil {
			t.Fatal(err)
		}
		public, private = k.Public(), k
	} else {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		public, private = k.Public(), k
	}
	der, err := x509.CreateCertificate(rand.Reader, like, by.cert, public, by.key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: private}
}

// inPEM is a certificate and its key as a person pastes them.
func inPEM(t *testing.T, c tls.Certificate) (certificate, key string) {
	der, err := x509.MarshalPKCS8PrivateKey(c.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Certificate[0]})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

var timeNow = time.Now

// signedBy is an answer to a request with an authenticator.
func signedBy(p *packet, asked [16]byte, secret string) []byte {
	p.auth = asked
	return signAnswer(p.sealed(secret), secret)
}

func signAnswer(b []byte, secret string) []byte {
	h := md5.New()
	h.Write(b)
	h.Write([]byte(secret))
	copy(b[4:], h.Sum(nil))
	return b
}
