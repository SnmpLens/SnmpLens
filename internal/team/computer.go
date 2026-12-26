package team

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"
	"net"
	"time"
)

// Each side of a connection shows a certificate and proves that it has the key of it: the
// server the one a person compared, or an authority vouches for, and a computer one it made
// by itself, which nobody vouches for. It says that this is the same computer as the last
// time and nothing else, which is enough for what stays signed in on it to be worth nothing
// anywhere else (accounts.Token).

// NewComputer makes the key of a computer, as its secret store keeps it. It is of a kind that
// what a system locks keys in (a TPM, a Secure Enclave) can keep as well.
func NewComputer() (string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", err
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(raw), nil
}

// shows is the certificate a computer shows: made for the occasion, since all that is read of
// it is its key. One that has none is a computer nobody saw before, and will again.
func shows(computer string) (tls.Certificate, error) {
	if computer == "" {
		var err error
		if computer, err = NewComputer(); err != nil {
			return tls.Certificate{}, err
		}
	}
	raw, err := base64.StdEncoding.DecodeString(computer)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("the key of this computer cannot be read: %w", err)
	}
	kept, err := x509.ParsePKCS8PrivateKey(raw)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("the key of this computer cannot be read: %w", err)
	}
	key, ok := kept.(*ecdsa.PrivateKey)
	if !ok {
		return tls.Certificate{}, fmt.Errorf("the key of this computer is a %T", kept)
	}
	now := time.Now()
	x := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "SnmpLens computer"},
		NotBefore: now.Add(-24 * time.Hour), NotAfter: now.Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, x, x, &key.PublicKey, key)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, err
}

// Asks is how a server has whoever connects show the key of their computer. That they have it
// is proved by the connection itself, and nobody has to vouch for it.
func Asks(c *tls.Config) *tls.Config {
	c.ClientAuth = tls.RequireAnyClientCert
	return c
}

// ComputerOf is what the computer at the other end of a connection is known by, once something
// was read of it: the SHA-256 of its public key, "" when it showed none.
func ComputerOf(c net.Conn) string {
	t, ok := c.(*tls.Conn)
	if !ok {
		return ""
	}
	shown := t.ConnectionState().PeerCertificates
	if len(shown) == 0 {
		return ""
	}
	sum := sha256.Sum256(shown[0].RawSubjectPublicKeyInfo)
	return hex.EncodeToString(sum[:])
}
