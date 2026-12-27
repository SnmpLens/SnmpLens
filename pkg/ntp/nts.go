package ntp

import (
	"encoding/binary"
	"errors"
	"strconv"
)

// The records of NTS key establishment (RFC 8915, 4.1).
const (
	recordEnd      = 0
	recordProtocol = 1
	recordError    = 2
	recordWarning  = 3
	recordAEAD     = 4
	recordCookie   = 5
	recordServer   = 6
	recordPort     = 7
	critical       = 0x8000
)

// The extension fields of a packet that NTS protects (RFC 8915, 5).
const (
	fieldUnique      = 0x0104
	fieldCookie      = 0x0204
	fieldPlaceholder = 0x0304
	fieldSeal        = 0x0404
)

// The algorithms of NTS that a server may choose, by their number at IANA. The first is
// the one that all must have.
const (
	SIV256    = 15
	SIV384    = 16
	SIV512    = 17
	GCMSIV128 = 30
)

// Algorithms are those asked for, by their names.
var Algorithms = []struct {
	ID   uint16
	Name string
}{{SIV256, "AES-SIV-CMAC-256"}, {SIV384, "AES-SIV-CMAC-384"}, {SIV512, "AES-SIV-CMAC-512"}, {GCMSIV128, "AES-128-GCM-SIV"}}

// AlgorithmName is the name of one, or its number.
func AlgorithmName(id uint16) string {
	for _, a := range Algorithms {
		if a.ID == id {
			return a.Name
		}
	}
	return "AEAD " + strconv.Itoa(int(id))
}

// sealKey is the length of the key of an algorithm this package can seal with, 0 for the
// others, which are asked for and not used.
func sealKey(id uint16) int {
	switch id {
	case SIV256:
		return 32
	case SIV512:
		return 64
	}
	return 0
}

// record is one of the key exchange's.
type record struct {
	kind uint16 // without its critical bit
	must bool
	body []byte
}

func appendRecord(b []byte, kind uint16, body []byte) []byte {
	b = binary.BigEndian.AppendUint16(b, kind)
	b = binary.BigEndian.AppendUint16(b, uint16(len(body)))
	return append(b, body...)
}

func numbers(n ...uint16) []byte {
	var b []byte
	for _, v := range n {
		b = binary.BigEndian.AppendUint16(b, v)
	}
	return b
}

// first is the number a record holds, or the first of them.
func (r *record) first() (uint16, bool) {
	if len(r.body) < 2 {
		return 0, false
	}
	return binary.BigEndian.Uint16(r.body), true
}

// keyQuestion asks for keys to protect NTPv4 with, by one of the algorithms.
func keyQuestion(algorithms ...uint16) []byte {
	b := appendRecord(nil, critical|recordProtocol, numbers(0))
	b = appendRecord(b, critical|recordAEAD, numbers(algorithms...))
	return appendRecord(b, critical|recordEnd, nil)
}

var errSealed = errors.New("the answer is not sealed with the keys that were agreed")

// protect adds to a packet what NTS asks for: a number that will not be used twice, a
// cookie, room for as many more as there are holes, and the seal.
func protect(p Packet, s *siv, unique, cookie []byte, holes int, nonce []byte) []byte {
	p.Extensions = []Extension{{Type: fieldUnique, Body: unique}, {Type: fieldCookie, Body: cookie}}
	for range holes {
		p.Extensions = append(p.Extensions, Extension{Type: fieldPlaceholder, Body: make([]byte, len(cookie))})
	}
	return seal(p.Append(nil), s, nonce, nil)
}

// seal ends a packet with the authenticator, which hides text and holds for all that is
// before it.
func seal(b []byte, s *siv, nonce, text []byte) []byte {
	sealed := s.seal(text, b, nonce)
	body := binary.BigEndian.AppendUint16(nil, uint16(len(nonce)))
	body = binary.BigEndian.AppendUint16(body, uint16(len(sealed)))
	body = append(body, padded(nonce)...)
	return appendExtension(b, fieldSeal, append(body, padded(sealed)...))
}

func padded(b []byte) []byte { return append(append([]byte(nil), b...), make([]byte, -len(b)&3)...) }

// unseal checks the authenticator of b, read as p, and gives the cookies hidden in it.
func unseal(b []byte, p *Packet, s *siv) (cookies [][]byte, err error) {
	e := p.extension(fieldSeal)
	if e == nil || len(e.Body) < 4 {
		return nil, errSealed
	}
	n, c := int(binary.BigEndian.Uint16(e.Body)), int(binary.BigEndian.Uint16(e.Body[2:]))
	at := 4 + (n+3)&^3
	if at+c > len(e.Body) {
		return nil, errSealed
	}
	text, err := s.open(e.Body[at:at+c], b[:e.at], e.Body[4:4+n])
	if err != nil {
		return nil, errSealed
	}
	for len(text) >= 4 {
		size := int(binary.BigEndian.Uint16(text[2:]))
		if size < 4 || size > len(text) {
			return cookies, nil
		}
		if binary.BigEndian.Uint16(text) == fieldCookie {
			cookies = append(cookies, text[4:size])
		}
		text = text[size:]
	}
	return cookies, nil
}
