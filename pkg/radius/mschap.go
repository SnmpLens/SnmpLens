package radius

import (
	"bytes"
	"crypto/des"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/hex"
	"math/bits"
	"strconv"
	"strings"
	"unicode/utf16"

	//lint:ignore SA1019 MS-CHAP is made of it, and nothing else is
	"golang.org/x/crypto/md4"
)

// MS-CHAPv2 (RFC 2759) and the keys that come of it (RFC 3079). Its digests are what they are:
// it is what most networks still have.

// ntHash is what a server of Microsoft's keeps of a password.
func ntHash(password string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(password)) {
		b = append(b, byte(u), byte(u>>8))
	}
	h := md4.New()
	h.Write(b)
	return h.Sum(nil)
}

func sha(parts ...[]byte) []byte {
	h := sha1.New()
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

// bare is a name without the domain before it, which is not part of what is hashed.
func bare(user string) string { return user[strings.LastIndexByte(user, '\\')+1:] }

// response is NT-Response: the password is known, and is not said.
func ntResponse(hash, server, peer []byte, user string) []byte {
	challenge := sha(peer, server, []byte(bare(user)))[:8]
	key := append(append([]byte(nil), hash...), make([]byte, 5)...) // 21 octets, 7 for each third
	out := make([]byte, 24)
	for i := range 3 {
		c, err := des.NewCipher(withParity(key[7*i : 7*i+7]))
		if err != nil {
			return out // a key of eight octets is always one
		}
		c.Encrypt(out[8*i:], challenge)
	}
	return out
}

// withParity spreads the 56 bits of a key of DES over eight octets.
func withParity(k []byte) []byte {
	var v uint64
	for _, b := range k {
		v = v<<8 | uint64(b)
	}
	out := make([]byte, 8)
	for i := range out {
		b := byte(v>>(49-7*i)) << 1
		out[i] = b | byte(1^bits.OnesCount8(b)&1)
	}
	return out
}

var (
	signsWith  = []byte("Magic server to client signing constant")
	signsAfter = []byte("Pad to make it do more than one iteration")
)

// serverProof is what a server that knows the password answers (RFC 2759, 8.7).
func serverProof(hash, server, peer, response []byte, user string) string {
	digest := sha(twice(hash), response, signsWith)
	challenge := sha(peer, server, []byte(bare(user)))[:8]
	return "S=" + strings.ToUpper(hex.EncodeToString(sha(digest, challenge, signsAfter)))
}

func twice(hash []byte) []byte {
	h := md4.New()
	h.Write(hash)
	return h.Sum(nil)
}

// proves says that a message of success holds the proof.
func proves(message, proof string) bool {
	return len(message) >= len(proof) && subtle.ConstantTimeCompare([]byte(strings.ToUpper(message[:len(proof)])), []byte(proof)) == 1
}

// chapKeys are what each side encrypts with, as the server names them (RFC 3079, 3.4).
func chapKeys(hash, response []byte) (send, receive []byte) {
	master := sha(twice(hash), response, []byte("This is the MPPE Master Key"))[:16]
	of := func(words string) []byte {
		return sha(master, make([]byte, 40), []byte(words), bytes.Repeat([]byte{0xf2}, 40))[:16]
	}
	return of("On the client side, this is the receive key; on the server side, it is the send key."),
		of("On the client side, this is the send key; on the server side, it is the receive key.")
}

// chapError is the number in "E=691 R=1 C=... V=3 M=..." (RFC 2759, 6), 0 for none.
func chapError(message string) int {
	_, rest, ok := strings.Cut(message, "E=")
	if !ok {
		return 0
	}
	end := strings.IndexFunc(rest, func(r rune) bool { return r < '0' || r > '9' })
	if end < 0 {
		end = len(rest)
	}
	n, err := strconv.Atoi(rest[:end])
	if err != nil {
		return 0
	}
	return n
}
