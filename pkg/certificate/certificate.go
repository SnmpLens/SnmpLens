// Package certificate describes the certificates a server shows: what each says of itself,
// whether they lead to an authority that is trusted, and everything that is wrong with them
// at once, where a library stops at the first thing it meets. It asks nobody anything: the
// certificate that a server forgot to send is named, not fetched.
package certificate

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"SnmpLens/pkg/finding"
)

// What is kept of what a stranger wrote.
const (
	maxSent  = 20
	maxNames = 100
	maxText  = 300
	// maxBits is an RSA key nobody has: checking a signature by one takes time.
	maxBits = 16384
)

// Certificate is one that a server shows, as it says it of itself.
type Certificate struct {
	Subject string   `json:"subject"`
	Issuer  string   `json:"issuer"`
	Names   []string `json:"names,omitempty"`
	// More is how many names it has beyond those.
	More  int       `json:"more,omitempty"`
	From  time.Time `json:"from"`
	Until time.Time `json:"until"`
	Key   string    `json:"key"`
	// Signature is what its issuer signed it with.
	Signature string `json:"signature,omitempty"`
	Serial    string `json:"serial,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
	// Authority says that it may sign others, and Self that it is signed by itself.
	Authority bool `json:"authority,omitempty"`
	Self      bool `json:"self,omitempty"`
	// IssuerAt is where it says that the certificate of its issuer is to be had.
	IssuerAt string `json:"issuerAt,omitempty"`
	PEM      string `json:"pem,omitempty"`
}

// Why a certificate is refused: the first reason there is, when there are several.
const (
	Expired    = "expired"
	Early      = "early"      // not good yet
	Name       = "name"       // it is another server's
	Self       = "self"       // signed by itself, and not one of the authorities
	Incomplete = "incomplete" // the server does not send who signed it
	Authority  = "authority"  // nobody known signed it
	Weak       = "weak"       // signed in a way that can be forged
	Other      = "other"
)

// Chain is what a server showed, and what it is worth.
type Chain struct {
	// Certificates are those sent, the server's own first.
	Certificates []Certificate `json:"certificates,omitempty"`
	// Name is the one it was held to, "" for none.
	Name string `json:"name,omitempty"`
	// Trusted is the authority that vouches for it, "" when none does.
	Trusted string `json:"trusted,omitempty"`
	// Refused is why it is not to be trusted, "" when it is, and Detail what Go says of it.
	Refused string `json:"refused,omitempty"`
	Detail  string `json:"detail,omitempty"`
	// Findings are the codes of cert.*.
	Findings []finding.Finding `json:"findings,omitempty"`
}

// PEM is all that was sent, as a file of certificates.
func (c *Chain) PEM() string {
	var b strings.Builder
	for _, one := range c.Certificates {
		b.WriteString(one.PEM)
	}
	return b.String()
}

// ErrNoAuthority is what was given as an authority's certificate and is none.
var ErrNoAuthority error = noAuthority{}

type noAuthority struct{}

func (noAuthority) Error() string {
	return "there is no certificate in what was given as the authority's"
}
func (noAuthority) ErrorCode() string { return "noAuthority" }

// Authorities are those of this computer and, beside them, the ones given in PEM: nil, which
// is what crypto/x509 takes for the computer's own, when none is given.
func Authorities(given string) (*x509.CertPool, error) {
	if strings.TrimSpace(given) == "" {
		return nil, nil
	}
	roots, err := x509.SystemCertPool()
	if err != nil {
		roots = x509.NewCertPool()
	}
	if len(given) > 1<<20 || !roots.AppendCertsFromPEM([]byte(given)) {
		return nil, ErrNoAuthority
	}
	return roots, nil
}

// soon is how long before the end of a certificate it is said.
const soon = 30 * 24 * time.Hour

// Describe reads what a server sent, its own certificate first, and holds it to a name, to
// the authorities (nil for this computer's own) and to the time.
func Describe(sent []*x509.Certificate, name string, roots *x509.CertPool, now time.Time) Chain {
	sent = sent[:min(len(sent), maxSent)]
	c := Chain{Name: name}
	for _, one := range sent {
		c.Certificates = append(c.Certificates, Read(one))
	}
	if len(sent) == 0 {
		return c
	}
	say := func(g finding.Grade, code string, args ...any) {
		c.Findings = append(c.Findings, finding.Finding{Grade: g, Code: "cert." + code, Args: args})
	}
	refuse := func(why, detail string) {
		if c.Refused == "" {
			c.Refused, c.Detail = why, Clean(detail)
		}
	}
	leaf := sent[0]
	switch {
	case now.After(leaf.NotAfter):
		refuse(Expired, "it ended on "+leaf.NotAfter.UTC().Format(time.DateTime)+" UTC")
		say(finding.Bad, "expired", "days", days(now.Sub(leaf.NotAfter)))
	case now.Before(leaf.NotBefore):
		refuse(Early, "it begins on "+leaf.NotBefore.UTC().Format(time.DateTime)+" UTC")
		say(finding.Bad, "early", "days", days(leaf.NotBefore.Sub(now)))
	}
	if name != "" {
		if err := leaf.VerifyHostname(name); err != nil {
			refuse(Name, err.Error())
			if own := c.Certificates[0]; len(own.Names) == 0 {
				say(finding.Bad, "noNames", "name", Clean(name))
			} else {
				say(finding.Bad, "name", "name", Clean(name), "names", some(own.Names, 5))
			}
		}
	}
	way := path(sent)
	c.vouched(sent, way, roots, now, refuse, say)
	c.sound(sent, way, now, say)
	if c.Refused != "" {
		return c
	}
	if left := leaf.NotAfter.Sub(now); left < soon {
		say(finding.Warn, "soon", "days", days(left))
	} else {
		say(finding.Good, "good", "days", days(left))
	}
	return c
}

// vouched looks for an authority that is known, whatever the dates and the name are.
func (c *Chain) vouched(sent []*x509.Certificate, way []int, roots *x509.CertPool, now time.Time, refuse func(string, string), say func(finding.Grade, string, ...any)) {
	if slices.ContainsFunc(sent, huge) {
		refuse(Other, "an RSA key of more than "+strconv.Itoa(maxBits)+" bits")
		say(finding.Bad, "other", "error", c.Detail)
		return
	}
	leaf, top := sent[0], sent[way[len(way)-1]]
	address := c.Certificates[way[len(way)-1]].IssuerAt
	between := x509.NewCertPool()
	for _, one := range sent[1:] {
		between.AddCert(one)
	}
	// At a time it was good, or an expired one would hide that nobody vouches for it.
	at := now
	if at.After(leaf.NotAfter) {
		at = leaf.NotAfter
	} else if at.Before(leaf.NotBefore) {
		at = leaf.NotBefore
	}
	chains, err := leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: between, CurrentTime: at})
	if err == nil {
		c.Trusted = title(chains[0][len(chains[0])-1])
		// This computer may have had the one that is missing: others have not.
		if lost := unsent(chains, sent); lost != nil {
			say(finding.Bad, "incomplete", "issuer", title(lost), "address", address)
		}
		return
	}
	var invalid x509.CertificateInvalidError
	switch issuer := Clean(nameOf(top.Issuer.String(), top.Issuer.CommonName)); {
	case roots == nil && noAuthorities():
		refuse(Other, "this computer has no list of authorities")
		say(finding.Warn, "noAuthorities")
	case weak(sent, way) != "":
		// Said by sound: no library verifies such a signature any more, so who made it is not
		// known.
		refuse(Weak, err.Error())
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired && invalid.Cert != nil && invalid.Cert != leaf:
		refuse(Expired, err.Error())
	case errors.As(err, &invalid) && invalid.Reason == x509.IncompatibleUsage:
		refuse(Other, err.Error())
		say(finding.Bad, "use")
	case errors.As(err, &invalid):
		refuse(Other, err.Error())
		say(finding.Bad, "other", "error", Clean(err.Error()))
	case self(leaf):
		refuse(Self, err.Error())
		say(finding.Bad, "self")
	case self(top):
		refuse(Authority, err.Error())
		say(finding.Bad, "authority", "issuer", issuer)
	case public(leaf) && len(way) == 1:
		refuse(Incomplete, err.Error())
		say(finding.Bad, "incomplete", "issuer", issuer, "address", address)
	default:
		// Either it is missing, or it is an authority nobody here knows: nothing tells which.
		refuse(Authority, err.Error())
		say(finding.Bad, "unsent", "issuer", issuer, "address", address)
	}
}

// noAuthorities says that there are none here to vouch for anybody, as in a container that
// was given no list of them. Elsewhere than on Linux the system answers by itself.
func noAuthorities() bool {
	pool, err := x509.SystemCertPool()
	return err != nil || pool.Equal(x509.NewCertPool())
}

// sound says what is wrong with the certificates themselves, and with how they were sent.
func (c *Chain) sound(sent []*x509.Certificate, way []int, now time.Time, say func(finding.Grade, string, ...any)) {
	if hash := weak(sent, way); hash != "" {
		say(finding.Bad, "weak", "hash", hash)
	}
	for _, i := range way {
		if k, ok := sent[i].PublicKey.(*rsa.PublicKey); ok && k.N.BitLen() < 2048 && (i == 0 || !self(sent[i])) {
			say(finding.Bad, "shortKey", "subject", title(sent[i]), "bits", k.N.BitLen())
		}
	}
	grade := finding.Warn
	if c.Refused != "" {
		grade = finding.Bad
	}
	for _, one := range sent[1:] {
		if now.After(one.NotAfter) {
			say(grade, "chainExpired", "subject", title(one))
		}
	}
	inOrder := true
	for i, at := range way {
		inOrder = inOrder && at == i
	}
	switch {
	case !inOrder:
		say(finding.Warn, "order")
	case len(sent) > len(way):
		say(finding.Note, "extra", "count", len(sent)-len(way))
	}
	leaf := sent[0]
	if most := mostDays(leaf.NotBefore); !self(leaf) && leaf.NotAfter.Sub(leaf.NotBefore) > time.Duration(most)*24*time.Hour {
		say(finding.Note, "long", "days", days(leaf.NotAfter.Sub(leaf.NotBefore)), "most", most)
	}
}

// path is the way from the server's own certificate to the last that was sent, each signed
// by the next: where each is in what was sent.
func path(sent []*x509.Certificate) []int {
	way, seen := []int{0}, map[int]bool{0: true}
	for at := 0; !self(sent[at]); {
		next := -1
		for i, one := range sent {
			if !seen[i] && signed(sent[at], one) {
				next = i
				break
			}
		}
		if next < 0 {
			break
		}
		way, seen[next], at = append(way, next), true, next
	}
	return way
}

// signed says that one is by's work. A signature of a kind that is refused today is taken at
// its word: the names say who was meant.
func signed(one, by *x509.Certificate) bool {
	if !bytes.Equal(one.RawIssuer, by.RawSubject) || huge(by) {
		return false
	}
	err := one.CheckSignatureFrom(by)
	return err == nil || errors.As(err, new(x509.InsecureAlgorithmError))
}

func self(c *x509.Certificate) bool {
	if !bytes.Equal(c.RawIssuer, c.RawSubject) || huge(c) {
		return false
	}
	err := c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature)
	return err == nil || errors.As(err, new(x509.InsecureAlgorithmError))
}

func huge(c *x509.Certificate) bool {
	k, ok := c.PublicKey.(*rsa.PublicKey)
	return ok && k.N.BitLen() > maxBits
}

// unsent is what every way to an authority goes through that the server did not send. The
// system's own verifier may have fetched it (Windows does), or have it from another server.
func unsent(chains [][]*x509.Certificate, sent []*x509.Certificate) *x509.Certificate {
	var lost *x509.Certificate
	for _, chain := range chains {
		whole := true
		for _, one := range chain[:len(chain)-1] {
			if !slices.ContainsFunc(sent, one.Equal) {
				lost, whole = one, false
				break
			}
		}
		if whole {
			return nil
		}
	}
	return lost
}

// weak is the digest that some signature on the way can be forged with, "" when none is. That
// of an authority on itself proves nothing, and is not looked at.
func weak(sent []*x509.Certificate, way []int) string {
	for _, i := range way {
		if self(sent[i]) {
			continue
		}
		switch sent[i].SignatureAlgorithm {
		case x509.MD2WithRSA:
			return "MD2"
		case x509.MD5WithRSA:
			return "MD5"
		case x509.SHA1WithRSA, x509.DSAWithSHA1, x509.ECDSAWithSHA1:
			return "SHA-1"
		}
	}
	return ""
}

var (
	transparency = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 11129, 2, 4, 2}
	forumPolicy  = asn1.ObjectIdentifier{2, 23, 140, 1}
)

// public says that a certificate comes from an authority that browsers know: it is in the
// public logs, or says that it follows the rules they set. None of those signs with its root,
// so when the issuer is not known here, it is the server that does not send it.
func public(c *x509.Certificate) bool {
	for _, e := range c.Extensions {
		if e.Id.Equal(transparency) {
			return true
		}
	}
	for _, p := range c.PolicyIdentifiers {
		if len(p) > len(forumPolicy) && p[:len(forumPolicy)].Equal(forumPolicy) {
			return true
		}
	}
	return false
}

// mostDays is how long a public authority may have a certificate last, by the day it was
// made (CA/Browser Forum, Baseline Requirements 6.3.2).
func mostDays(from time.Time) int {
	on := func(y int, m time.Month, d int) bool { return !from.Before(time.Date(y, m, d, 0, 0, 0, 0, time.UTC)) }
	switch {
	case on(2029, 3, 15):
		return 47
	case on(2027, 3, 15):
		return 100
	case on(2026, 3, 15):
		return 200
	case on(2020, 9, 1):
		return 398
	}
	return 825
}

func days(d time.Duration) int { return int(d / (24 * time.Hour)) }

// title is what a certificate is called in a sentence.
func title(c *x509.Certificate) string {
	return Clean(nameOf(c.Subject.String(), c.Subject.CommonName))
}

func nameOf(whole, common string) string {
	if common != "" {
		return common
	}
	return whole
}

func some(names []string, most int) string {
	if len(names) <= most {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:most], ", ") + "…"
}

// Read is what a certificate says of itself.
func Read(c *x509.Certificate) Certificate {
	sum := sha256.Sum256(c.Raw)
	out := Certificate{Subject: Clean(c.Subject.String()), Issuer: Clean(c.Issuer.String()), From: c.NotBefore, Until: c.NotAfter, Key: key(c),
		Signature: c.SignatureAlgorithm.String(), SHA256: hex.EncodeToString(sum[:]), Authority: c.IsCA, Self: self(c),
		PEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw}))}
	if c.SerialNumber != nil {
		out.Serial = Clean(c.SerialNumber.Text(16))
	}
	if len(c.IssuingCertificateURL) > 0 {
		out.IssuerAt = Clean(c.IssuingCertificateURL[0])
	}
	out.More = max(len(c.DNSNames)+len(c.IPAddresses)-maxNames, 0)
	for _, n := range c.DNSNames[:min(len(c.DNSNames), maxNames)] {
		out.Names = append(out.Names, Clean(n))
	}
	for _, ip := range c.IPAddresses[:min(len(c.IPAddresses), maxNames-len(out.Names))] {
		out.Names = append(out.Names, ip.String())
	}
	return out
}

func key(c *x509.Certificate) string {
	switch k := c.PublicKey.(type) {
	case *rsa.PublicKey:
		return "RSA " + strconv.Itoa(k.N.BitLen())
	case *ecdsa.PublicKey:
		return "ECDSA " + k.Curve.Params().Name
	case ed25519.PublicKey:
		return "Ed25519"
	}
	return c.PublicKeyAlgorithm.String()
}

// Clean is a text a stranger wrote as it may be shown: on one line, with nothing that would
// change how what is beside it is read, and no longer than a line or two.
func Clean(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, s[:min(len(s), 4*maxText)]))
	if r := []rune(s); len(r) > maxText {
		return string(r[:maxText]) + "…"
	}
	return s
}
