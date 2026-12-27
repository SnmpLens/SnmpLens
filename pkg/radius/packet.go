// Package radius tries an account on a RADIUS server the way an access point, a switch or a
// VPN does, and says what the server answered and what is wrong with it (RFC 2865, 2869,
// 3579, 5997, 6614).
package radius

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/subtle"
	"encoding/binary"
	"errors"
)

// The ports a server is asked on.
const (
	Port    = 1812
	PortTLS = 2083
)

// The codes of the packets this package sends and reads.
const (
	accessRequest      = 1
	accessAccept       = 2
	accessReject       = 3
	accountingResponse = 5
	accessChallenge    = 11
	statusServer       = 12
)

// The attributes it looks at itself. The others are only named (attributes.go).
const (
	attrUserName       = 1
	attrUserPassword   = 2
	attrCHAPPassword   = 3
	attrNASAddress     = 4
	attrServiceType    = 6
	attrFramedMTU      = 12
	attrReplyMessage   = 18
	attrState          = 24
	attrVendor         = 26
	attrCalled         = 30
	attrCalling        = 31
	attrNASIdentifier  = 32
	attrCHAPChallenge  = 60
	attrNASPortType    = 61
	attrTunnelType     = 64
	attrTunnelMedium   = 65
	attrTunnelPassword = 69
	attrEAPMessage     = 79
	attrMAC            = 80 // Message-Authenticator
	attrTunnelGroup    = 81
	attrNASIPv6        = 95
)

const (
	headerSize = 20
	maxPacket  = 4096 // RFC 2865, 3
	maxValue   = 253
)

// attr is an attribute as it is sent.
type attr struct {
	kind  byte
	value []byte
}

func text(kind byte, s string) attr { return attr{kind, []byte(s)} }
func number(kind byte, n int) attr {
	return attr{kind, binary.BigEndian.AppendUint32(nil, uint32(n))}
}

// ofVendor is an attribute of a vendor's own (RFC 2865, 5.26).
func ofVendor(vendor uint32, kind byte, value []byte) attr {
	b := binary.BigEndian.AppendUint32(nil, vendor)
	return attr{attrVendor, append(append(b, kind, byte(len(value)+2)), value...)}
}

// packet is one of RADIUS (RFC 2865, 3).
type packet struct {
	code, id byte
	auth     [16]byte
	attrs    []attr
	raw      []byte
}

var errPacket = errors.New("this is not a RADIUS packet")

// read reads one. What is after the length it gives is padding (RFC 2865, 3).
func read(b []byte) (*packet, error) {
	if len(b) < headerSize {
		return nil, errPacket
	}
	size := int(binary.BigEndian.Uint16(b[2:]))
	if size < headerSize || size > maxPacket || size > len(b) {
		return nil, errPacket
	}
	p := &packet{code: b[0], id: b[1], raw: append([]byte(nil), b[:size]...)}
	copy(p.auth[:], b[4:])
	for rest := p.raw[headerSize:]; len(rest) > 0; {
		if len(rest) < 2 || rest[1] < 2 || int(rest[1]) > len(rest) {
			return nil, errPacket
		}
		p.attrs = append(p.attrs, attr{rest[0], rest[2:rest[1]:rest[1]]})
		rest = rest[rest[1]:]
	}
	return p, nil
}

func (p *packet) bytes() []byte {
	b := append(make([]byte, 0, 256), p.code, p.id, 0, 0)
	b = append(b, p.auth[:]...)
	for _, a := range p.attrs {
		b = append(append(b, a.kind, byte(len(a.value)+2)), a.value...)
	}
	binary.BigEndian.PutUint16(b[2:], uint16(len(b)))
	return b
}

// get is the first attribute of a kind, nil for none.
func (p *packet) get(kind byte) []byte {
	for _, a := range p.attrs {
		if a.kind == kind {
			return a.value
		}
	}
	return nil
}

func (p *packet) has(kind byte) bool {
	for _, a := range p.attrs {
		if a.kind == kind {
			return true
		}
	}
	return false
}

// vendor is the first attribute of a vendor's of a kind, nil for none.
func (p *packet) vendor(of uint32, kind byte) (found []byte) {
	for _, a := range p.attrs {
		if a.kind == attrVendor {
			eachOfVendor(a.value, func(v uint32, k byte, value []byte) {
				if v == of && k == kind && found == nil {
					found = value
				}
			})
		}
	}
	return found
}

// eachOfVendor gives what one attribute of a vendor holds, which may be several. false says
// that it is not written as RFC 2865 recommends, as some vendors do.
func eachOfVendor(b []byte, each func(vendor uint32, kind byte, value []byte)) bool {
	if len(b) < 6 {
		return false
	}
	vendor, rest := binary.BigEndian.Uint32(b), b[4:]
	for at := rest; len(at) > 0; at = at[at[1]:] {
		if len(at) < 2 || at[1] < 2 || int(at[1]) > len(at) {
			return false
		}
	}
	for ; len(rest) > 0; rest = rest[rest[1]:] {
		each(vendor, rest[0], rest[2:rest[1]:rest[1]])
	}
	return true
}

// eap is the EAP packet carried in as many attributes as it takes (RFC 3579, 3.1).
func (p *packet) eap() []byte {
	var out []byte
	for _, a := range p.attrs {
		if a.kind == attrEAPMessage {
			out = append(out, a.value...)
		}
	}
	return out
}

func carrying(eap []byte) []attr {
	var out []attr
	for len(eap) > 0 {
		n := min(len(eap), maxValue)
		out = append(out, attr{attrEAPMessage, eap[:n]})
		eap = eap[n:]
	}
	return out
}

// sealed is a request with the Message-Authenticator before all the rest, where a server that
// guards against CVE-2024-3596 looks for it.
func (p *packet) sealed(secret string) []byte {
	p.attrs = append([]attr{{attrMAC, make([]byte, 16)}}, p.attrs...)
	b := p.bytes()
	copy(b[headerSize+2:], macOf(b, secret))
	return b
}

func macOf(b []byte, secret string) []byte {
	h := hmac.New(md5.New, []byte(secret))
	h.Write(b)
	return h.Sum(nil)
}

// signed says that an answer to a request was made by one that knows the secret (RFC 2865, 3).
func (p *packet) signed(asked [16]byte, secret string) bool {
	h := md5.New()
	h.Write(p.raw[:4])
	h.Write(asked[:])
	h.Write(p.raw[headerSize:])
	h.Write([]byte(secret))
	return subtle.ConstantTimeCompare(h.Sum(nil), p.auth[:]) == 1
}

// checked says whether an answer has a Message-Authenticator, and whether it is right.
func (p *packet) checked(asked [16]byte, secret string) (has, right bool) {
	b := append([]byte(nil), p.raw...)
	copy(b[4:], asked[:])
	for at := headerSize; at < len(b); at += int(b[at+1]) {
		if b[at] != attrMAC {
			continue
		}
		if b[at+1] != 18 {
			return true, false
		}
		sent := append([]byte(nil), b[at+2:at+18]...)
		clear(b[at+2 : at+18])
		return true, hmac.Equal(macOf(b, secret), sent)
	}
	return false, false
}

// hidden is a password as User-Password has it (RFC 2865, 5.2).
func hidden(password, secret string, auth [16]byte) []byte {
	b := append([]byte(password), make([]byte, -len(password)&15)...)
	if len(b) == 0 {
		b = make([]byte, 16)
	}
	last := auth[:]
	for at := 0; at < len(b); at += 16 {
		key := md5.Sum(append([]byte(secret), last...))
		subtle.XORBytes(b[at:at+16], b[at:at+16], key[:])
		last = b[at : at+16]
	}
	return b
}

// revealed is a key hidden with a salt (RFC 2548, 2.4.2), nil for what is not one.
func revealed(value []byte, secret string, auth [16]byte) []byte {
	if len(value) < 18 || (len(value)-2)%16 != 0 {
		return nil
	}
	salt, body := value[:2], value[2:]
	out := make([]byte, len(body))
	last := append(append([]byte(nil), auth[:]...), salt...)
	for at := 0; at < len(body); at += 16 {
		key := md5.Sum(append([]byte(secret), last...))
		subtle.XORBytes(out[at:], body[at:at+16], key[:])
		last = body[at : at+16]
	}
	if n := int(out[0]); n < len(out) {
		return out[1 : 1+n]
	}
	return nil
}
