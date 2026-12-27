package radius

import (
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"time"

	"SnmpLens/pkg/certificate"
)

// Why a certificate is not to be trusted.
const (
	CertExpired   = "expired"   // or not yet good, by the clock of whoever asks
	CertAuthority = "authority" // nobody known signed it
	CertName      = "name"      // it is another server's
	CertUnnamed   = "unnamed"   // nobody said which name it is to have
	CertUsage     = "usage"     // it is not a server's
	CertWeak      = "weak"      // it is signed in a way that nobody takes any more
)

// Who vouches for one.
const (
	BySystem = "system"
	ByGiven  = "given"  // the authority given with the request
	ByPerson = "person" // who saw it, and said to go on
)

// Shown is what a server shows as it opens a connection sealed by TLS: that of RadSec, or the
// one made inside EAP, which is what a telephone looks at before it gives a password.
type Shown struct {
	Version      string                    `json:"version,omitempty"`
	Cipher       string                    `json:"cipher,omitempty"`
	Certificates []certificate.Certificate `json:"certificates,omitempty"`
	// Refused is all that is wrong with it, and By who vouches for it, "" for nobody:
	// nothing of an account is sent then.
	Refused []string `json:"refused,omitempty"`
	By      string   `json:"by,omitempty"`
	// Name is the one it was compared with, "" when it was with none.
	Name string `json:"name,omitempty"`
	// Alone says that nothing came with it to lead to its authority, and OnlyCN that its
	// name is in its subject alone.
	Alone  bool `json:"alone,omitempty"`
	OnlyCN bool `json:"onlyCN,omitempty"`
	// Weak are the length of a key that is too short, and a digest that is too old.
	WeakKey  int    `json:"weakKey,omitempty"`
	WeakSign string `json:"weakSignature,omitempty"`
	Old      bool   `json:"old,omitempty"` // a version of TLS before 1.2
	// Bare says that it asked for a certificate and that none was given, and Others that it
	// named authorities and that ours is of none of them.
	Bare   bool `json:"bare,omitempty"`
	Others bool `json:"others,omitempty"`
	// Detail is what Go says of it.
	Detail string `json:"detail,omitempty"`
}

// Accept is what to put in Request.Accepted to go on with the certificate shown.
func (s *Shown) Accept() string {
	if s == nil || len(s.Certificates) == 0 {
		return ""
	}
	return s.Certificates[0].SHA256
}

const maxChain = 10

// judged is what is asked of the certificate of a server.
type judged struct {
	names    []string // any of which is its own
	roots    *x509.CertPool
	given    bool
	accepted []string
	now      time.Time
	anyway   bool // nothing that is anybody's is about to be sent
}

func (j *judged) look(chain []*x509.Certificate) Shown {
	var s Shown
	if len(chain) == 0 {
		s.Refused = []string{CertAuthority}
		return s
	}
	leaf := chain[0]
	for _, c := range chain[:min(len(chain), maxChain)] {
		s.Certificates = append(s.Certificates, certificate.Read(c))
	}
	refuse := func(why string, err error) {
		if !slices.Contains(s.Refused, why) {
			s.Refused = append(s.Refused, why)
		}
		if err != nil && s.Detail == "" {
			s.Detail = Clean(err.Error())
		}
	}
	switch leaf.SignatureAlgorithm {
	case x509.MD5WithRSA, x509.SHA1WithRSA, x509.ECDSAWithSHA1, x509.DSAWithSHA1:
		s.WeakSign = leaf.SignatureAlgorithm.String()
	}
	if j.now.Before(leaf.NotBefore) || j.now.After(leaf.NotAfter) {
		refuse(CertExpired, nil)
	}
	between := x509.NewCertPool()
	for _, c := range chain[1:] {
		between.AddCert(c)
	}
	// Its own dates apart, so that one out of date is not said to be nobody's as well.
	at := j.now
	if at.Before(leaf.NotBefore) {
		at = leaf.NotBefore
	} else if at.After(leaf.NotAfter) {
		at = leaf.NotAfter
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: j.roots, Intermediates: between, CurrentTime: at, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}); err != nil {
		var bad x509.CertificateInvalidError
		switch {
		case errors.As(err, &bad) && bad.Reason == x509.Expired:
			refuse(CertExpired, err)
		case s.WeakSign != "" && strings.Contains(err.Error(), "insecure algorithm"):
			// Its authority is known, and Go says all the same that it is not: the signature
			// is one that is not looked at any more.
			refuse(CertWeak, err)
		default:
			refuse(CertAuthority, err)
			s.Alone = len(chain) == 1 && leaf.Subject.String() != leaf.Issuer.String()
		}
	}
	if !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageServerAuth) && !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageAny) {
		refuse(CertUsage, nil)
	}
	switch {
	case len(j.names) > 0:
		s.Name = j.names[0]
		named := false
		for _, n := range j.names {
			if ok, onlyCN := isNamed(leaf, n); ok && !named {
				named, s.Name, s.OnlyCN = true, n, onlyCN
			}
		}
		if !named {
			refuse(CertName, nil)
		}
	default:
		refuse(CertUnnamed, nil)
	}
	if k, ok := leaf.PublicKey.(*rsa.PublicKey); ok && k.N.BitLen() < 2048 {
		s.WeakKey = k.N.BitLen()
	}
	switch {
	case slices.Contains(j.accepted, s.Certificates[0].SHA256):
		s.By = ByPerson
	case len(s.Refused) > 0:
	case j.given:
		s.By = ByGiven
	default:
		s.By = BySystem
	}
	return s
}

// isNamed says that a certificate is that of a name. One with no other name is read by its
// subject, as those that ask by EAP still do.
func isNamed(c *x509.Certificate, name string) (ok, onlyCN bool) {
	if c.VerifyHostname(name) == nil {
		return true, false
	}
	if len(c.DNSNames)+len(c.IPAddresses) > 0 {
		return false, false
	}
	return strings.EqualFold(c.Subject.CommonName, name), true
}

func (s *Shown) opened(c tls.ConnectionState) {
	s.Version, s.Cipher, s.Old = tls.VersionName(c.Version), tls.CipherSuiteName(c.CipherSuite), c.Version < tls.VersionTLS12
}

// hostName is what a certificate can be compared with when nothing else was said: the name the
// server is asked by, "" for an address.
func hostName(host string) string {
	if _, err := netip.ParseAddr(host); err == nil {
		return ""
	}
	return host
}

// everySuite are all that this program knows: a server is not left because what it has is old,
// it is told.
func everySuite() []uint16 {
	var out []uint16
	for _, s := range append(tls.CipherSuites(), tls.InsecureCipherSuites()...) {
		out = append(out, s.ID)
	}
	return out
}

// tlsConfig is what both connections have in common. The groups are named so that the hello is
// as short as a telephone's: a post-quantum share makes it two packets.
func tlsConfig(newest uint16) *tls.Config {
	return &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS10, MaxVersion: newest, CipherSuites: everySuite(),
		CurvePreferences: []tls.CurveID{tls.X25519, tls.CurveP256, tls.CurveP384, tls.CurveP521}}
}

// showing has a configuration look at the certificate the server shows before anything else is
// said, and present one of its own when it is asked for, which TLS does after.
func showing(c *tls.Config, own *tls.Certificate, j judged, into *Shown) {
	c.VerifyConnection = func(s tls.ConnectionState) error {
		*into = j.look(s.PeerCertificates)
		into.opened(s)
		if into.By == "" && !j.anyway {
			return errDistrusted
		}
		return nil
	}
	c.GetClientCertificate = func(q *tls.CertificateRequestInfo) (*tls.Certificate, error) {
		if own == nil {
			into.Bare = true
			return &tls.Certificate{}, nil
		}
		into.Others = len(q.AcceptableCAs) > 0 && q.SupportsCertificate(own) != nil
		return own, nil
	}
}
