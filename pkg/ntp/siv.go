package ntp

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/subtle"
	"errors"
)

// siv is AEAD_AES_SIV_CMAC (RFC 5297), which every server of NTS has: a nonce used
// twice gives away that two messages are the same, and nothing else.
type siv struct{ mac, ctr cipher.Block }

// newSIV takes a key of 32 octets, or of 64.
func newSIV(key []byte) (*siv, error) {
	if len(key) != 32 && len(key) != 64 {
		return nil, errors.New("not a key of AES-SIV")
	}
	mac, err := aes.NewCipher(key[:len(key)/2])
	if err != nil {
		return nil, err
	}
	ctr, err := aes.NewCipher(key[len(key)/2:])
	return &siv{mac, ctr}, err
}

// s2v is the synthetic IV of the strings, the last being what is encrypted.
func (s *siv) s2v(strings ...[]byte) []byte {
	var d [16]byte
	copy(d[:], cmac(s.mac, make([]byte, 16)))
	last := strings[len(strings)-1]
	for _, a := range strings[:len(strings)-1] {
		double(&d)
		subtle.XORBytes(d[:], d[:], cmac(s.mac, a))
	}
	if len(last) >= 16 {
		t := append([]byte(nil), last...)
		end := t[len(t)-16:]
		subtle.XORBytes(end, end, d[:])
		return cmac(s.mac, t)
	}
	double(&d)
	var padded [16]byte
	padded[copy(padded[:], last)] = 0x80
	subtle.XORBytes(d[:], d[:], padded[:])
	return cmac(s.mac, d[:])
}

func (s *siv) xor(iv, text []byte) []byte {
	var q [16]byte
	copy(q[:], iv)
	q[8] &= 0x7f
	q[12] &= 0x7f
	out := make([]byte, len(text))
	cipher.NewCTR(s.ctr, q[:]).XORKeyStream(out, text)
	return out
}

// seal encrypts text, and binds it to the strings before it.
func (s *siv) seal(text []byte, with ...[]byte) []byte {
	iv := s.s2v(append(with, text)...)
	return append(iv, s.xor(iv, text)...)
}

var errSeal = errors.New("the seal is not the one of these keys")

func (s *siv) open(sealed []byte, with ...[]byte) ([]byte, error) {
	if len(sealed) < 16 {
		return nil, errSeal
	}
	text := s.xor(sealed[:16], sealed[16:])
	if subtle.ConstantTimeCompare(s.s2v(append(with, text)...), sealed[:16]) != 1 {
		return nil, errSeal
	}
	return text, nil
}
