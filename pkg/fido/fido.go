// Package fido is a security key (FIDO2: a YubiKey and its like, and on Windows whatever
// Windows knows) as a second factor: what one is asked, and how what it signs is looked at.
//
// What it signs names what it was signed for (ClientData): the question, and the certificate
// the connection was under. Whoever stands between a window and its server shows a
// certificate of their own, so what they are given is worth nothing to the true server.
//
// Only what a second factor needs is here. A key is touched, and its PIN is not asked for:
// the password is the other factor. Who made it is not asked either.
package fido

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"

	"github.com/fxamacker/cbor/v2"
)

// RP is who a key is told it is for, whatever the server: a key signs for nobody else with
// what it made for SnmpLens, and which server it is for is in what it signs.
const RP = "snmplens"

// What a key is asked to do, as the data it signs says it.
const (
	Making  = "webauthn.create"
	Signing = "webauthn.get"
)

// ClientData is what a key signs the digest of: what is done, the question drawn by the
// server, and the certificate of the connection. Both sides make it, and neither takes the
// other's.
func ClientData(doing string, question, certificate []byte) []byte {
	sum := sha256.Sum256(certificate)
	// Made of a struct, so always in this order, which is the one WebAuthn has.
	data, _ := json.Marshal(struct {
		Type      string `json:"type"`
		Challenge string `json:"challenge"`
		Origin    string `json:"origin"`
	}{doing, base64.RawURLEncoding.EncodeToString(question), RP + ":" + hex.EncodeToString(sum[:])})
	return data
}

// Request is what is asked of a key.
type Request struct {
	ClientData []byte
	// Known are the keys there are already: one of them signs, and none of them is made again.
	Known [][]byte
	// User and Name are whose the one that is made is, as the key itself or Windows shows it.
	User []byte
	Name string
}

// Answer is what a key gave: Data for one that is made, and all three for one that signs.
type Answer struct {
	ID        []byte `json:"id,omitempty"`
	Data      []byte `json:"data"`
	Signature []byte `json:"signature,omitempty"`
}

var (
	// ErrNone is no key plugged in.
	ErrNone = errors.New("no security key is plugged in")
	// ErrShut is one this account may not use.
	ErrShut = errors.New("this account may not use the security key that is plugged in")
	// ErrStranger is one that was not made for this.
	ErrStranger = errors.New("this security key is not one of theirs")
	// ErrAlready is one that was.
	ErrAlready = errors.New("this security key is one of theirs already")
	// ErrWantsPIN is one set to do nothing without its PIN.
	ErrWantsPIN = errors.New("this security key does nothing without its PIN, which SnmpLens does not ask for here")
	// ErrNotTouched is one nobody touched, or somebody who said no.
	ErrNotTouched = errors.New("the security key was not touched")
	// ErrNotHere is a computer where SnmpLens uses none.
	ErrNotHere = errors.New("SnmpLens uses no security key on this computer")
)

// --- What it signed ---

// The bits of an answer, and where its parts are (WebAuthn, authenticator data).
const (
	touched  = 0x01
	hasKey   = 0x40
	dataHead = 32 + 1 + 4
	keyHead  = dataHead + 16 + 2
	// maxID is as long as the name of a key may be.
	maxID = 1023
)

// ErrWrong is an answer that proves nothing.
var ErrWrong = errors.New("this does not come from the security key")

// Key is one that was made: the name it is asked by, and what its signatures are looked at
// with, as it gave it (COSE).
type Key struct {
	ID, Public []byte
	Count      uint32
}

// head reads what every answer begins with.
func head(data []byte) (flags byte, count uint32, err error) {
	is := sha256.Sum256([]byte(RP))
	if len(data) < dataHead || !bytes.Equal(data[:32], is[:]) || data[32]&touched == 0 {
		return 0, 0, ErrWrong
	}
	return data[32], binary.BigEndian.Uint32(data[33:]), nil
}

// Made reads a key that was just made.
func Made(a Answer) (Key, error) {
	flags, count, err := head(a.Data)
	if err != nil {
		return Key{}, err
	}
	if flags&hasKey == 0 || len(a.Data) < keyHead {
		return Key{}, ErrWrong
	}
	long, rest := int(binary.BigEndian.Uint16(a.Data[keyHead-2:])), a.Data[keyHead:]
	if long == 0 || long > maxID || len(rest) < long {
		return Key{}, ErrWrong
	}
	var public cbor.RawMessage
	if _, err := reads.UnmarshalFirst(rest[long:], &public); err != nil {
		return Key{}, ErrWrong
	}
	k := Key{ID: bytes.Clone(rest[:long]), Public: bytes.Clone(public), Count: count}
	_, err = verifier(k.Public)
	return k, err
}

// Signed looks at what a key signed, and gives how many times it has signed by now: 0 for one
// that does not count.
func (k Key) Signed(clientData []byte, a Answer) (count uint32, err error) {
	if _, count, err = head(a.Data); err != nil {
		return 0, err
	}
	is, err := verifier(k.Public)
	if err != nil {
		return 0, err
	}
	digest := sha256.Sum256(clientData)
	sum := sha256.Sum256(append(bytes.Clone(a.Data), digest[:]...))
	if !is(sum[:], a.Signature) {
		return 0, ErrWrong
	}
	// One that counts and is behind is a copy, or the original after one.
	if (count > 0 || k.Count > 0) && count <= k.Count {
		return 0, fmt.Errorf("%w: it has signed fewer times than it had", ErrWrong)
	}
	return count, nil
}

// The two ways to sign that are asked for: what every key does, and what Windows does with
// the chip of some computers.
const (
	es256 = -7
	rs256 = -257
)

// reads takes nothing odd: what it reads comes from the other side of the network.
var reads = func() cbor.DecMode {
	m, err := cbor.DecOptions{DupMapKey: cbor.DupMapKeyEnforcedAPF, IndefLength: cbor.IndefLengthForbidden,
		TagsMd: cbor.TagsForbidden, MaxNestedLevels: 8, MaxArrayElements: 1024, MaxMapPairs: 1024}.DecMode()
	if err != nil {
		panic(err)
	}
	return m
}()

// verifier is how what is signed with a key is looked at.
func verifier(public []byte) (func(sum, signature []byte) bool, error) {
	var kind struct {
		Type int `cbor:"1,keyasint"`
		Alg  int `cbor:"3,keyasint"`
	}
	if err := reads.Unmarshal(public, &kind); err != nil {
		return nil, ErrWrong
	}
	switch {
	case kind.Type == 2 && kind.Alg == es256:
		var on struct {
			Curve int    `cbor:"-1,keyasint"`
			X     []byte `cbor:"-2,keyasint"`
			Y     []byte `cbor:"-3,keyasint"`
		}
		if err := reads.Unmarshal(public, &on); err != nil || on.Curve != 1 || len(on.X) != 32 || len(on.Y) != 32 {
			return nil, ErrWrong
		}
		// Which refuses a point that is not on the curve.
		k, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, on.X...), on.Y...))
		if err != nil {
			return nil, ErrWrong
		}
		return func(sum, signature []byte) bool { return ecdsa.VerifyASN1(k, sum, signature) }, nil
	case kind.Type == 3 && kind.Alg == rs256:
		var by struct {
			N []byte `cbor:"-1,keyasint"`
			E []byte `cbor:"-2,keyasint"`
		}
		if err := reads.Unmarshal(public, &by); err != nil || len(by.N) < 256 || len(by.N) > 512 || len(by.E) == 0 || len(by.E) > 4 {
			return nil, ErrWrong
		}
		k := &rsa.PublicKey{N: new(big.Int).SetBytes(by.N), E: int(new(big.Int).SetBytes(by.E).Int64())}
		return func(sum, signature []byte) bool {
			return rsa.VerifyPKCS1v15(k, crypto.SHA256, sum, signature) == nil
		}, nil
	}
	return nil, fmt.Errorf("%w: it signs in a way that was not asked for", ErrWrong)
}
