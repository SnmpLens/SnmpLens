package server

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io/fs"
	"log/slog"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/datadir"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/netaddr"
)

// The certificate a server shows. It makes its own the first time, which a person
// compares once by its fingerprint; one from an authority takes its place in the same
// two files, and is read again when they change, since those last weeks.
const (
	CertificateFile = "server.crt"
	KeyFile         = "server.key"
)

// ownName is the name a certificate made here is of: a window that was shown its
// fingerprint expects that name, whatever address it reaches the server at.
const ownName = "snmplens-server"

type certificate struct {
	cert, key string

	mu         sync.Mutex
	kept       *tls.Certificate
	from, with time.Time // the files' times when it was read
}

func (p Place) certificate() *certificate {
	return &certificate{cert: cmp.Or(p.Certificate, filepath.Join(p.Dir, CertificateFile)), key: cmp.Or(p.CertificateKey, filepath.Join(p.Dir, KeyFile))}
}

func (p Place) openCertificate() (*certificate, error) {
	c := p.certificate()
	if _, err := os.Stat(c.cert); errors.Is(err, fs.ErrNotExist) && p.Certificate == "" && p.CertificateKey == "" {
		if err := c.make(); err != nil {
			return nil, err
		}
	}
	return c, c.read()
}

// read reads the files when they have changed, or says why they cannot be.
func (c *certificate) read() error {
	a, err := os.Stat(c.cert)
	if err != nil {
		return err
	}
	b, err := os.Stat(c.key)
	if err != nil {
		return err
	}
	if c.kept != nil && a.ModTime().Equal(c.from) && b.ModTime().Equal(c.with) {
		return nil
	}
	got, err := tls.LoadX509KeyPair(c.cert, c.key)
	if err != nil {
		return err
	}
	if c.kept != nil && !bytes.Equal(c.kept.Certificate[0], got.Certificate[0]) {
		logs.Say(slog.LevelInfo, "server: another certificate is shown from now on", "fingerprint", team.Fingerprint(got.Certificate[0]))
	}
	c.kept, c.from, c.with = &got, a.ModTime(), b.ModTime()
	return nil
}

// get is what is shown now. Files that are being replaced, one of the two already,
// leave the one there was.
func (c *certificate) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.read(); err != nil {
		logs.Warnf("server: the certificate cannot be read again, and the one there was is still shown: %v", err)
	}
	return c.kept, nil
}

// Fingerprint is that of the certificate the server shows, which is made when there is none
// yet.
func (p Place) Fingerprint() (string, error) {
	c, err := p.openCertificate()
	if err != nil {
		return "", err
	}
	return c.fingerprint(), nil
}

func (c *certificate) fingerprint() string {
	k, _ := c.get(nil)
	return team.Fingerprint(k.Certificate[0])
}

func (c *certificate) make() error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return err
	}
	x := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "SnmpLens server"}, DNSNames: []string{ownName},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, x, x, &key.PublicKey, key)
	if err != nil {
		return err
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	// The key first: without a certificate, both are made again.
	if err := datadir.Write(c.key, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})); err != nil {
		return err
	}
	return datadir.Write(c.cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// Answers says where this server listens and until when its certificate is good, or why it
// does not answer there: what does is known by that certificate, since another program may
// have the port.
func (p Place) Answers(ctx context.Context) (at string, until time.Time, err error) {
	c := p.certificate()
	if err := c.read(); err != nil {
		return "", until, err
	}
	shown, err := x509.ParseCertificate(c.kept.Certificate[0])
	if err != nil {
		return "", until, err
	}
	said, err := os.ReadFile(filepath.Join(p.Dir, ListenFile))
	if err != nil {
		return "", until, err
	}
	if at, err = netaddr.Nearest(strings.TrimSpace(string(said))); err != nil {
		return "", until, err
	}
	return at, shown.NotAfter, team.Server{Address: at, Trust: shown.Raw}.Reach(ctx)
}
