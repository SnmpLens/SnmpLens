package mibindex

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// PublicKeys are the Ed25519 keys an index is accepted from, in hex. The key
// is the index's own, never the updater's: the key that lets SnmpLens replace
// itself must not also sign a file built from third parties' MIBs, and each
// can then be rotated without the other.
//
// Rotation is the updater's (pkg/updater, updaterPublicKeys): ADD the new key,
// release, sign with the new one, and remove the old one a release later.
//
// Empty, no downloaded index verifies, and SnmpLens keeps the one it carries.
var PublicKeys = []string{
	// Made on 2026-12-08; its private half is the MIB_INDEX_PRIVATE_KEY secret
	// of SnmpLens/mib-index.
	"0273dc4eddf0344fb54aa09a0a78573c8711d45ecd4524dc19aa8ce959d810de",
}

// Sign signs data with a private key given in hex (64 bytes, as keygen writes
// it) and returns the signature as one line of base64.
func Sign(data []byte, privateHex string) ([]byte, error) {
	raw, err := hex.DecodeString(strings.TrimSpace(privateHex))
	if err != nil || len(raw) != ed25519.PrivateKeySize {
		return nil, errors.New("the private key is not 64 bytes of hex")
	}
	sig := ed25519.Sign(ed25519.PrivateKey(raw), data)
	return []byte(base64.StdEncoding.EncodeToString(sig) + "\n"), nil
}

// PublicOf is the public half of a private key in hex.
func PublicOf(privateHex string) (string, error) {
	raw, err := hex.DecodeString(strings.TrimSpace(privateHex))
	if err != nil || len(raw) != ed25519.PrivateKeySize {
		return "", errors.New("the private key is not 64 bytes of hex")
	}
	return hex.EncodeToString(ed25519.PrivateKey(raw).Public().(ed25519.PublicKey)), nil
}

// Verify checks a signature Sign made against the keys given, PublicKeys
// when none are.
func Verify(data, sigText []byte, keys ...string) error {
	if len(keys) == 0 {
		keys = PublicKeys
	}
	if len(keys) == 0 {
		return errors.New("this build trusts no key for the MIB index")
	}
	sig, err := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(sigText)))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return errors.New("the signature is not an Ed25519 signature in base64")
	}
	for _, k := range keys {
		pub, err := hex.DecodeString(k)
		if err != nil || len(pub) != ed25519.PublicKeySize {
			return fmt.Errorf("public key %q is not 32 bytes of hex", k)
		}
		if ed25519.Verify(ed25519.PublicKey(pub), data, sig) {
			return nil
		}
	}
	return errors.New("the signature matches no key this build trusts")
}
