package radius

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"reflect"
	"strconv"
	"time"
)

// EAP (RFC 3748) and the methods that open TLS inside it: EAP-TLS (RFC 5216, 9190), EAP-TTLS
// (RFC 5281) and PEAPv0, with the keys as TLS 1.3 has them (RFC 9427).

const (
	eapRequest  = 1
	eapResponse = 2
	eapSuccess  = 3
	eapFailure  = 4

	typeIdentity     = 1
	typeNotification = 2
	typeNak          = 3
	typeTLS          = 13
	typeTTLS         = 21
	typePEAP         = 25
	typeMSCHAP       = 26
	typeTLV          = 33

	flagLength = 0x80
	flagMore   = 0x40
	flagStart  = 0x20
)

// eapNames are the methods, by the number they have at IANA.
var eapNames = map[byte]string{typeIdentity: "Identity", typeNotification: "Notification", typeNak: "Nak", 4: "MD5", 5: "OTP", 6: "GTC", typeTLS: "TLS", 17: "LEAP", 18: "SIM", typeTTLS: "TTLS", 23: "AKA", typePEAP: "PEAP",
	typeMSCHAP: "MSCHAPv2", typeTLV: "TLV", 43: "FAST", 47: "PSK", 49: "IKEv2", 50: "AKA'", 52: "PWD", 55: "TEAP"}

func eapName(kind byte) string {
	if n := eapNames[kind]; n != "" {
		return n
	}
	return strconv.Itoa(int(kind))
}

// message is a packet of EAP: a request or a response has a kind, the two others nothing.
type message struct {
	code, id, kind byte
	data           []byte
}

func readEAP(b []byte) (message, bool) {
	if len(b) < 4 {
		return message{}, false
	}
	size := int(binary.BigEndian.Uint16(b[2:]))
	m := message{code: b[0], id: b[1]}
	if size < 4 || size > len(b) {
		return message{}, false
	}
	switch m.code {
	case eapSuccess, eapFailure:
		return m, true
	case eapRequest, eapResponse:
		if size < 5 {
			return message{}, false
		}
		m.kind, m.data = b[4], b[5:size]
		return m, true
	}
	return message{}, false
}

func (m message) bytes() []byte {
	b := []byte{m.code, m.id, 0, 0}
	if m.code == eapRequest || m.code == eapResponse {
		b = append(append(b, m.kind), m.data...)
	}
	binary.BigEndian.PutUint16(b[2:], uint16(len(b)))
	return b
}

// said is a packet of EAP in a few words, for whoever reads the exchange.
func (m message) said() string {
	switch m.code {
	case eapSuccess:
		return "EAP-Success"
	case eapFailure:
		return "EAP-Failure"
	}
	out := eapName(m.kind)
	if m.kind != typeTLS && m.kind != typeTTLS && m.kind != typePEAP || len(m.data) == 0 {
		return out
	}
	switch flags := m.data[0]; {
	case flags&flagStart != 0:
		out += " start"
	case flags&flagMore != 0:
		out += " …"
	case len(m.data) == 1:
		out += " ACK"
	}
	return out
}

var (
	errEnded      = errors.New("the server has decided")
	errDistrusted = errors.New("the certificate is not trusted")
	errMixed      = errors.New("the server changed to another method in the middle of one")
	errEndless    = errors.New("the server never comes to an end")
)

// maxRounds bounds an exchange, and maxFlight what one side says at once inside TLS.
const (
	maxRounds = 120
	maxFlight = 256 << 10
)

// tunnel carries TLS in packets of EAP, one side after the other: what is written waits until
// something is to be read, which is when the other side is given its turn.
type tunnel struct {
	t       *try
	kind    byte
	id      byte // of the request that is to be answered
	in, out bytes.Buffer
	err     error
}

func (c *tunnel) Write(b []byte) (int, error) { return c.out.Write(b) }

func (c *tunnel) Read(b []byte) (int, error) {
	for c.in.Len() == 0 {
		if err := c.turn(); err != nil {
			return 0, err
		}
	}
	return c.in.Read(b)
}

// turn sends all that was written, in as many parts as it takes, and takes in what the server
// says next.
func (c *tunnel) turn() error {
	if c.err == nil {
		c.err = c.exchange()
	}
	return c.err
}

func (c *tunnel) exchange() error {
	out := append([]byte(nil), c.out.Bytes()...)
	c.out.Reset()
	// 4 octets of 802.1X are counted in the MTU, 10 are of EAP.
	room := c.t.MTU - 4 - 10
	var m message
	first := true
	for {
		n := min(len(out), room)
		flags, part := byte(0), []byte(nil)
		if n < len(out) {
			flags |= flagMore
			if first {
				flags |= flagLength
				part = binary.BigEndian.AppendUint32(nil, uint32(len(out)))
			}
		}
		var err error
		if m, err = c.next(append(append([]byte{flags}, part...), out[:n]...)); err != nil {
			return err
		}
		out, first = out[n:], false
		if len(out) == 0 {
			break
		}
		if len(m.data) > 1 {
			return errMixed // it answers before it was all said
		}
	}
	for size := 0; ; {
		if len(m.data) == 0 {
			return errMixed
		}
		flags, part := m.data[0], m.data[1:]
		if flags&flagLength != 0 {
			if len(part) < 4 {
				return errMixed
			}
			part = part[4:]
		}
		if size += len(part); size > maxFlight {
			return errEndless
		}
		c.in.Write(part)
		if flags&flagMore == 0 {
			return nil
		}
		var err error
		if m, err = c.next([]byte{0}); err != nil {
			return err
		}
	}
}

// next is one more packet of the method, and the server's.
func (c *tunnel) next(data []byte) (message, error) {
	m, err := c.t.eapRound(message{eapResponse, c.id, c.kind, data})
	if err != nil {
		return m, err
	}
	if m.kind != c.kind {
		return m, errMixed
	}
	c.id = m.id
	return m, nil
}

func (*tunnel) Close() error                     { return nil }
func (*tunnel) LocalAddr() net.Addr              { return &net.UDPAddr{} }
func (*tunnel) RemoteAddr() net.Addr             { return &net.UDPAddr{} }
func (*tunnel) SetDeadline(time.Time) error      { return nil }
func (*tunnel) SetReadDeadline(time.Time) error  { return nil }
func (*tunnel) SetWriteDeadline(time.Time) error { return nil }

// sessionKeys are the ones an access point encrypts the radio with. A connection of TLS 1.2
// without the extended master secret does not give any that can be believed.
func sessionKeys(c *tls.ConnectionState, kind byte, size int) ([]byte, error) {
	if c.Version >= tls.VersionTLS13 {
		return c.ExportKeyingMaterial("EXPORTER_EAP_TLS_Key_Material", []byte{kind}, size)
	}
	label := "client EAP encryption"
	if kind == typeTTLS {
		label = "ttls keying material"
	}
	return c.ExportKeyingMaterial(label, nil, size)
}

// alertOf is what the other side says is wrong with TLS, by its number (RFC 8446, 6) and in
// Go's words, 0 for an error that is not that.
func alertOf(err error) (code int, words string) {
	var op *net.OpError
	if !errors.As(err, &op) || op.Op != "remote error" || op.Err == nil {
		return 0, ""
	}
	if v := reflect.ValueOf(op.Err); v.Kind() == reflect.Uint8 {
		return int(v.Uint()), Clean(op.Err.Error())
	}
	return 0, ""
}

// eap goes through EAP to the end.
func (t *try) eap(kind byte) error {
	name := t.outer()
	m, err := t.eapRound(message{eapResponse, 1, typeIdentity, []byte(name)})
	for asked := false; ; {
		if err != nil {
			return err
		}
		reply := message{eapResponse, m.id, m.kind, nil}
		switch {
		case m.kind == kind:
			if len(m.data) == 0 || m.data[0]&flagStart == 0 {
				return errMixed
			}
			t.report.Phase = PhaseTLS
			return t.inTLS(&tunnel{t: t, kind: kind, id: m.id})
		case m.kind == typeIdentity:
			reply.data = []byte(name)
		case m.kind == typeNotification:
		case asked:
			return errMixed
		default:
			// It begins with another: it is told which one is wanted, once.
			t.report.Offered, t.report.Phase, asked = eapName(m.kind), PhaseMethod, true
			reply.kind, reply.data = typeNak, []byte{kind}
		}
		m, err = t.eapRound(reply)
	}
}

// inTLS opens the connection and says inside what the method says there.
func (t *try) inTLS(c *tunnel) error {
	shown := &Shown{}
	config := tlsConfig(t.newest())
	config.Time = t.now
	showing(config, t.person, t.judged(t.Name, hostName(t.host)), shown)
	conn := tls.Client(c, config)
	err := conn.Handshake()
	if len(shown.Certificates) > 0 {
		t.report.Tunnel = shown
	}
	if errors.Is(err, errDistrusted) {
		return err // and no more is said: the server is left to forget it
	}
	if err == nil {
		state := conn.ConnectionState()
		t.keys, _ = sessionKeys(&state, c.kind, 128)
		t.short, _ = sessionKeys(&state, c.kind, 64)
		t.report.Phase = PhaseInner
		switch t.Method {
		case EAPTLS:
			err = t.drain(conn)
		case PEAP:
			err = t.inPEAP(conn, c, &state)
		default:
			err = t.inTTLS(conn, c, &state)
		}
	}
	if code, words := alertOf(err); code != 0 {
		t.report.Alert, t.report.Detail = code, words
	} else if err != nil && c.err == nil && !errors.Is(err, io.EOF) {
		t.report.Failed, t.report.Detail = true, Clean(err.Error())
	}
	// Whatever became of TLS, the server has a word to say, and is given its turn.
	for i := 0; i < 3 && t.final == nil && c.err == nil; i++ {
		_ = c.turn()
	}
	return c.err
}

// drain reads until the server has decided.
func (t *try) drain(conn *tls.Conn) error {
	buf := make([]byte, 4096)
	for {
		if _, err := conn.Read(buf); err != nil {
			return err
		}
	}
}

// chap is one exchange of MS-CHAPv2 inside a tunnel.
type chap struct {
	hash, server, peer, response []byte
	user                         string
}

func (t *try) chapWith(server []byte) *chap {
	c := &chap{hash: ntHash(t.Password), server: append([]byte(nil), server...), peer: make([]byte, 16), user: t.User}
	_, _ = rand.Read(c.peer)
	c.response = ntResponse(c.hash, c.server, c.peer, c.user)
	return c
}

func (c *chap) proof() string { return serverProof(c.hash, c.server, c.peer, c.response, c.user) }

// inTTLS gives the account as the attributes of Diameter (RFC 5281, 11.2).
func (t *try) inTTLS(conn *tls.Conn, tn *tunnel, state *tls.ConnectionState) error {
	if state.Version >= tls.VersionTLS13 {
		// What ends the handshake waits to be sent, and goes alone, as others have it.
		if err := tn.turn(); err != nil {
			return err
		}
	}
	say := avp(0, attrUserName, []byte(t.User))
	var c *chap
	if t.Method == TTLSPAP {
		say = append(say, avp(0, attrUserPassword, append([]byte(t.Password), make([]byte, (16-len(t.Password)%16)%16)...))...)
	} else {
		drawn, err := state.ExportKeyingMaterial("ttls challenge", nil, 17)
		if err != nil {
			return err
		}
		c = t.chapWith(drawn[:16])
		say = append(say, avp(vendorMicrosoft, msCHAPChallenge, c.server)...)
		say = append(say, avp(vendorMicrosoft, msCHAP2Response, chap2Response(drawn[16], c))...)
	}
	if _, err := conn.Write(say); err != nil {
		return err
	}
	buf := make([]byte, 16<<10)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return err
		}
		for _, a := range avps(buf[:n]) {
			switch {
			case a.vendor == 0 && a.code == attrReplyMessage:
				t.report.Message = readable(a.data)
			case a.vendor == vendorMicrosoft && a.code == msCHAP2Success && c != nil && len(a.data) > 1:
				t.report.Proven = proves(string(a.data[1:]), c.proof())
			case a.vendor == vendorMicrosoft && a.code == msCHAPError && len(a.data) > 1:
				t.report.ChapError = chapError(string(a.data[1:]))
			}
		}
	}
}

func chap2Response(id byte, c *chap) []byte {
	b := append([]byte{id, 0}, c.peer...)
	return append(append(b, make([]byte, 8)...), c.response...)
}

// diameter is an attribute as TTLS has them.
type diameter struct {
	code, vendor uint32
	data         []byte
}

// avp writes one, for its reader to refuse what it does not know.
func avp(vendor, code uint32, data []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, code)
	flags, head := uint32(0x40), 8
	if vendor != 0 {
		flags, head = 0xc0, 12
	}
	b = binary.BigEndian.AppendUint32(b, flags<<24|uint32(head+len(data)))
	if vendor != 0 {
		b = binary.BigEndian.AppendUint32(b, vendor)
	}
	b = append(b, data...)
	return append(b, make([]byte, -len(b)&3)...)
}

func avps(b []byte) (out []diameter) {
	for len(b) >= 8 {
		a := diameter{code: binary.BigEndian.Uint32(b)}
		size, head := int(binary.BigEndian.Uint32(b[4:])&0xffffff), 8
		if b[4]&0x80 != 0 {
			head = 12
		}
		if size < head || size > len(b) {
			return out
		}
		if head == 12 {
			a.vendor = binary.BigEndian.Uint32(b[8:])
		}
		a.data = b[head:size]
		out = append(out, a)
		b = b[min((size+3)&^3, len(b)):]
	}
	return out
}

// inPEAP answers the EAP that the server speaks inside the tunnel.
func (t *try) inPEAP(conn *tls.Conn, tn *tunnel, state *tls.ConnectionState) error {
	buf := make([]byte, 16<<10)
	var c *chap
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return err
		}
		m, whole := innerEAP(buf[:n], tn.id)
		reply := message{eapResponse, m.id, m.kind, nil}
		switch m.kind {
		case typeIdentity:
			reply.data = []byte(t.User)
		case typeNotification:
		case typeMSCHAP:
			if reply.data = t.inMSCHAP(m.data, &c); reply.data == nil {
				return errMixed
			}
		case typeTLV:
			reply.data = t.results(m.data, c)
		default:
			t.report.Wanted = eapName(m.kind)
			reply.kind, reply.data = typeNak, []byte{typeMSCHAP}
		}
		b := reply.bytes()
		if !whole {
			b = b[4:]
		}
		if _, err := conn.Write(b); err != nil {
			return err
		}
	}
}

// innerEAP reads a packet inside PEAPv0, which leaves out the four octets that the packet
// around it has already, but of its own messages, and for some servers of the first.
func innerEAP(b []byte, id byte) (m message, whole bool) {
	if len(b) >= 5 && b[0] == eapRequest && int(binary.BigEndian.Uint16(b[2:])) == len(b) && (b[4] == typeTLV || b[4] == typeIdentity && len(b) == 5) {
		m, _ = readEAP(b)
		return m, b[4] == typeTLV
	}
	if len(b) == 0 {
		return message{code: eapRequest, id: id}, false
	}
	return message{eapRequest, id, b[0], b[1:]}, false
}

const (
	opChallenge = 1
	opResponse  = 2
	opSuccess   = 3
	opFailure   = 4
)

// inMSCHAP answers EAP-MSCHAPv2: what the server says, and nil for what cannot be answered.
func (t *try) inMSCHAP(b []byte, c **chap) []byte {
	if len(b) < 4 {
		return nil
	}
	op, id, rest := b[0], b[1], b[4:]
	switch op {
	case opChallenge:
		if len(rest) < 17 || rest[0] != 16 || *c != nil {
			return nil // a second time would be a second try
		}
		*c = t.chapWith(rest[1:17])
		value := chap2Response(0, *c)[2:]
		out := append([]byte{opResponse, id, 0, 0, 49}, value...)
		out = append(append(out, 0), t.User...)
		binary.BigEndian.PutUint16(out[2:], uint16(len(out)))
		return out
	case opSuccess:
		if t.report.Proven = *c != nil && proves(string(rest), (*c).proof()); !t.report.Proven {
			return []byte{opFailure}
		}
		return []byte{opSuccess}
	case opFailure:
		t.report.ChapError = chapError(string(rest))
		return []byte{opFailure}
	}
	return nil
}

const (
	tlvResult  = 3
	tlvNak     = 4
	tlvBinding = 12
)

// results answers what PEAP ends with: whether it is a success, and, for servers of
// Microsoft's and others, that whoever is in the tunnel is who answered inside it.
func (t *try) results(b []byte, c *chap) []byte {
	var out []byte
	ok := byte(2)
	for len(b) >= 4 {
		kind, size := binary.BigEndian.Uint16(b), int(binary.BigEndian.Uint16(b[2:]))
		if size > len(b)-4 {
			break
		}
		value := b[4 : 4+size]
		switch kind & 0x3fff {
		case tlvResult:
			if size == 2 && value[1] == 1 && t.report.Proven {
				ok = 1
			}
		case tlvBinding:
			if size == 56 && value[3] == 0 && c != nil && len(t.keys) == 128 {
				out = append(out, t.bound(b[:60], c)...)
			}
		default:
			if kind&0x8000 != 0 {
				out = append(out, 0x80, tlvNak, 0, 6, 0, 0, 0, 0, b[0], b[1])
			}
		}
		b = b[4+size:]
	}
	return append([]byte{0x80, tlvResult, 0, 2, 0, ok}, out...)
}

// bound answers the cryptobinding of PEAP ([MS-PEAP], 3.1.5.5), and has the keys made of both
// authentications, as the server does then.
func (t *try) bound(asked []byte, c *chap) []byte {
	send, receive := chapKeys(c.hash, c.response)
	seed := append(append([]byte("Inner Methods Compound Keys"), receive...), send...)
	mac := func(b, key []byte) []byte {
		b = append([]byte(nil), b...)
		clear(b[40:60])
		h := hmac.New(sha1.New, key)
		h.Write(b)
		h.Write([]byte{typePEAP})
		return h.Sum(nil)
	}
	// What TLS 1.3 gives depends on how much is asked of it, and hostapd asks for half of what
	// RFC 9427, 2.2 has.
	made := spread(t.keys[:40], seed, 60)
	if !hmac.Equal(mac(asked, made[40:]), asked[40:60]) && len(t.short) >= 40 {
		made = spread(t.short[:40], seed, 60)
	}
	if !hmac.Equal(mac(asked, made[40:]), asked[40:60]) {
		t.report.Unbound = true
		return nil
	}
	out := append([]byte(nil), asked...)
	out[0], out[4], out[5], out[6], out[7] = 0, 0, 0, 0, 1
	copy(out[40:], mac(out, made[40:]))
	t.keys = spread(made[:40], append([]byte("Session Key Generating Function"), 0), 128)
	return out
}

// spread is PRF+ of PEAPv0.
func spread(key, seed []byte, size int) []byte {
	var out, last []byte
	for n := byte(1); len(out) < size; n++ {
		h := hmac.New(sha1.New, key)
		h.Write(last)
		h.Write(seed)
		h.Write([]byte{n, 0, 0})
		last = h.Sum(nil)
		out = append(out, last...)
	}
	return out[:size]
}
