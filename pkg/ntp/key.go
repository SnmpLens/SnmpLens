package ntp

import (
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	// The digests a key may be used with, by their number in crypto.
	_ "crypto/md5"
	_ "crypto/sha1"
	_ "crypto/sha256"
	_ "crypto/sha512"
)

// KeyKinds are the digests a request can be signed with, as chrony's and ntpd's key
// files name them. MD5 and SHA1 are what most servers have, whatever they are worth.
var KeyKinds = []string{"MD5", "SHA1", "SHA256", "SHA384", "SHA512", "AES128", "AES256"}

var digests = map[string]crypto.Hash{"MD5": crypto.MD5, "SHA1": crypto.SHA1, "SHA256": crypto.SHA256, "SHA384": crypto.SHA384, "SHA512": crypto.SHA512}

// ciphers are the kinds that are AES-CMAC (RFC 8573), by the length of their key.
var ciphers = map[string]int{"AES128": 16, "AES256": 32}

// Key is one shared with the server.
type Key struct {
	ID     uint32 `json:"id"`
	Kind   string `json:"kind"`
	Octets []byte `json:"octets"`
}

// ParseKey reads a key as it is written in a key file: HEX: or ASCII: before it as
// chrony has them, and without either in hexadecimal past 20 characters, as ntpd does.
func ParseKey(id uint32, kind, text string) (*Key, error) {
	k := &Key{ID: id, Kind: kind}
	if id == 0 {
		return nil, errors.New("key 0 is no key: a server uses it to say that it refuses one")
	}
	text = strings.TrimSpace(text)
	switch written, isHex := strings.CutPrefix(text, "HEX:"); {
	case isHex:
		b, err := hex.DecodeString(written)
		if err != nil {
			return nil, errors.New("the key is not in hexadecimal")
		}
		k.Octets = b
	case strings.HasPrefix(text, "ASCII:"):
		k.Octets = []byte(strings.TrimPrefix(text, "ASCII:"))
	default:
		k.Octets = []byte(text)
		if b, err := hex.DecodeString(text); err == nil && len(text) > 20 {
			k.Octets = b
		}
	}
	return k, k.check()
}

func (k *Key) check() error {
	if n, ok := ciphers[k.Kind]; ok {
		if len(k.Octets) != n {
			return fmt.Errorf("a key of %s has %d octets, and this one %d", k.Kind, n, len(k.Octets))
		}
		return nil
	}
	if _, ok := digests[k.Kind]; !ok {
		return fmt.Errorf("%q is not a kind of key SnmpLens has", k.Kind)
	}
	if len(k.Octets) == 0 {
		return errors.New("the key is empty")
	}
	return nil
}

// digest is what a packet is signed with: the digest of the key and the packet, or its
// CMAC.
func (k *Key) digest(packet []byte) []byte {
	if _, ok := ciphers[k.Kind]; ok {
		block, err := aes.NewCipher(k.Octets)
		if err != nil {
			return nil
		}
		return cmac(block, packet)
	}
	h := digests[k.Kind].New()
	h.Write(k.Octets)
	h.Write(packet)
	return h.Sum(nil)
}

// most is the longest digest a version carries: past it, version 4 would read an
// extension field.
func most(version uint8) int {
	if version >= 4 {
		return maxMAC4 - 4
	}
	return 64
}

// Sign adds the key's number and the digest to a packet that ends there.
func (k *Key) Sign(packet []byte) []byte {
	d := k.digest(packet)
	d = d[:min(len(d), most(packet[0]>>3&7))]
	return append(binary.BigEndian.AppendUint32(packet, k.ID), d...)
}

// Signed says that b, read as p, was signed with the key.
func (k *Key) Signed(b []byte, p *Packet) bool {
	if len(p.MAC) <= 4 || binary.BigEndian.Uint32(p.MAC) != k.ID {
		return false
	}
	d, got := k.digest(b[:len(b)-len(p.MAC)]), p.MAC[4:]
	// Some cut a digest at 20 octets in every version, and none shorter than MD5's.
	if len(got) != len(d) && len(got) != 20 || len(got) > len(d) {
		return false
	}
	return subtle.ConstantTimeCompare(got, d[:len(got)]) == 1
}

// cmac is AES-CMAC (RFC 4493).
func cmac(block cipher.Block, message []byte) []byte {
	var k1 [16]byte
	block.Encrypt(k1[:], k1[:])
	double(&k1)
	var last [16]byte
	whole := (len(message) - 1) / 16 * 16
	if len(message) == 0 {
		whole = 0
	}
	n := copy(last[:], message[whole:])
	if n < 16 {
		last[n] = 0x80
		double(&k1)
	}
	var x [16]byte
	for i := 0; i < whole; i += 16 {
		subtle.XORBytes(x[:], x[:], message[i:i+16])
		block.Encrypt(x[:], x[:])
	}
	subtle.XORBytes(x[:], x[:], last[:])
	subtle.XORBytes(x[:], x[:], k1[:])
	block.Encrypt(x[:], x[:])
	return x[:]
}

// double multiplies by x in GF(2^128), as RFC 4493 and RFC 5297 do.
func double(b *[16]byte) {
	high, low := binary.BigEndian.Uint64(b[:8]), binary.BigEndian.Uint64(b[8:])
	carry := high >> 63
	binary.BigEndian.PutUint64(b[:8], high<<1|low>>63)
	binary.BigEndian.PutUint64(b[8:], low<<1^carry*0x87)
}
