// Package authority is who vouches for the certificate of what a server asks who people are:
// the authorities of this computer, or a company's own once somebody compared it and trusted it.
package authority

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"strings"
)

// Pool are the certificates written in PEM, nil for those this computer trusts.
func Pool(pem string) (*x509.CertPool, error) {
	if strings.TrimSpace(pem) == "" {
		return nil, nil
	}
	pool := x509.NewCertPool()
	if len(pem) > 1<<20 || !pool.AppendCertsFromPEM([]byte(pem)) {
		return nil, errors.New("this is no certificate: one begins with -----BEGIN CERTIFICATE-----")
	}
	return pool, nil
}

// Unknown is a server that shows a certificate nobody this computer trusts has signed: Shown is
// the last one it shows, which is the nearest there is to who did.
type Unknown struct {
	At    string
	Shown *x509.Certificate
	Err   error
}

func (e *Unknown) Error() string {
	return fmt.Sprintf("%s shows a certificate that nobody this computer trusts has signed: %v", e.At, e.Err)
}
func (e *Unknown) Unwrap() error { return e.Err }

// Of is what is wrong with the certificate of the server at an address, nil when an error is
// about something else: *Unknown for one that could be trusted.
func Of(err error, at string) error {
	var bad *tls.CertificateVerificationError
	if !errors.As(err, &bad) || len(bad.UnverifiedCertificates) == 0 {
		return nil
	}
	var unknown x509.UnknownAuthorityError
	if errors.As(err, &unknown) {
		return &Unknown{At: at, Shown: bad.UnverifiedCertificates[len(bad.UnverifiedCertificates)-1], Err: bad.Err}
	}
	return fmt.Errorf("%s: %w", at, bad)
}
