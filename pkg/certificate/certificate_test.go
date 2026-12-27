package certificate

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"SnmpLens/pkg/finding"
)

var now = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

const day = 24 * time.Hour

// signer is an authority of the tests, or the server at the end.
type signer struct {
	cert *x509.Certificate
	key  crypto.Signer
}

var serial int64

// make has by sign a certificate, or itself when by is nil.
func (by *signer) make(t testing.TB, name string, how func(*x509.Certificate)) *signer {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return by.with(t, name, key, how)
}

func (by *signer) with(t testing.TB, name string, key crypto.Signer, how func(*x509.Certificate)) *signer {
	t.Helper()
	serial++
	c := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: name}, NotBefore: now.Add(-10 * day), NotAfter: now.Add(80 * day),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	if how != nil {
		how(c)
	}
	parent, private := c, key
	if by != nil {
		parent, private = by.cert, by.key
	}
	der, err := x509.CreateCertificate(rand.Reader, c, parent, key.Public(), private)
	if err != nil {
		t.Fatal(name, err)
	}
	out, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &signer{out, key}
}

func authority(c *x509.Certificate) {
	c.IsCA, c.BasicConstraintsValid, c.KeyUsage, c.ExtKeyUsage = true, true, x509.KeyUsageCertSign, nil
}

func named(names ...string) func(*x509.Certificate) {
	return func(c *x509.Certificate) { c.DNSNames = names }
}

func all(how ...func(*x509.Certificate)) func(*x509.Certificate) {
	return func(c *x509.Certificate) {
		for _, h := range how {
			h(c)
		}
	}
}

func rsaKey(t testing.TB, bits int) crypto.Signer {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func codes(c Chain) []string {
	var out []string
	for _, f := range c.Findings {
		out = append(out, strings.TrimPrefix(f.Code, "cert."))
	}
	return out
}

func arg(c Chain, code, name string) any {
	for _, f := range c.Findings {
		if f.Code != "cert."+code {
			continue
		}
		for i := 0; i+1 < len(f.Args); i += 2 {
			if f.Args[i] == name {
				return f.Args[i+1]
			}
		}
	}
	return nil
}

// Each thing that can be wrong is said by its own name, and several are said together.
func TestEachFaultIsSaid(t *testing.T) {
	root := (*signer)(nil).make(t, "Test Root", authority)
	old := (*signer)(nil).with(t, "Old Root", rsaKey(t, 2048), all(authority, func(c *x509.Certificate) { c.SignatureAlgorithm = x509.SHA1WithRSA }))
	middle := root.make(t, "Test Middle", authority)
	stranger := (*signer)(nil).make(t, "Stranger Root", authority)
	web := named("www.example.test")
	logged := func(c *x509.Certificate) {
		c.ExtraExtensions = append(c.ExtraExtensions, pkix.Extension{Id: transparency, Value: []byte{4, 1, 0}})
	}
	at := func(url string) func(*x509.Certificate) {
		return func(c *x509.Certificate) { c.IssuingCertificateURL = []string{url} }
	}
	dates := func(from, until time.Duration) func(*x509.Certificate) {
		return func(c *x509.Certificate) { c.NotBefore, c.NotAfter = now.Add(from), now.Add(until) }
	}
	gone := root.make(t, "Gone Middle", all(authority, dates(-100*day, -day)))
	short := root.with(t, "Short Middle", rsaKey(t, 1024), authority)
	leaf := middle.make(t, "www", web)
	for name, c := range map[string]struct {
		sent    []*signer
		name    string
		want    []string
		refused string
	}{
		"good":                {sent: []*signer{leaf, middle}, want: []string{"good"}},
		"good, and the root":  {sent: []*signer{leaf, middle, root}, want: []string{"good"}},
		"no name asked":       {sent: []*signer{root.make(t, "x", web)}, name: "-", want: []string{"good"}},
		"soon":                {sent: []*signer{root.make(t, "x", all(web, dates(-day, 10*day)))}, want: []string{"soon"}},
		"expired":             {sent: []*signer{root.make(t, "x", all(web, dates(-90*day, -3*day)))}, want: []string{"expired"}, refused: Expired},
		"not yet":             {sent: []*signer{root.make(t, "x", all(web, dates(3*day, 90*day)))}, want: []string{"early"}, refused: Early},
		"another's":           {sent: []*signer{root.make(t, "x", named("mail.example.test"))}, want: []string{"name"}, refused: Name},
		"without a name":      {sent: []*signer{root.make(t, "www.example.test", nil)}, want: []string{"noNames"}, refused: Name},
		"by itself":           {sent: []*signer{(*signer)(nil).make(t, "x", web)}, want: []string{"self"}, refused: Self},
		"unknown root":        {sent: []*signer{stranger.make(t, "x", web), stranger}, want: []string{"authority"}, refused: Authority},
		"root not sent":       {sent: []*signer{stranger.make(t, "x", web)}, want: []string{"unsent"}, refused: Authority},
		"middle not sent":     {sent: []*signer{middle.make(t, "x", all(web, logged, at("http://ca.example.test/m.crt")))}, want: []string{"incomplete"}, refused: Incomplete},
		"in disorder":         {sent: []*signer{leaf, root, middle}, want: []string{"order", "good"}},
		"with somebody else":  {sent: []*signer{leaf, middle, stranger}, want: []string{"extra", "good"}},
		"middle gone":         {sent: []*signer{gone.make(t, "x", web), gone}, want: []string{"chainExpired"}, refused: Expired},
		"SHA-1":               {sent: []*signer{old.make(t, "x", all(web, func(c *x509.Certificate) { c.SignatureAlgorithm = x509.SHA1WithRSA })), old}, want: []string{"weak"}, refused: Weak},
		"RSA 1024":            {sent: []*signer{root.with(t, "x", rsaKey(t, 1024), web)}, want: []string{"shortKey", "good"}},
		"RSA 1024 in between": {sent: []*signer{short.make(t, "x", all(web, func(c *x509.Certificate) { c.SignatureAlgorithm = x509.SHA256WithRSA })), short}, want: []string{"shortKey", "good"}},
		"too long":            {sent: []*signer{root.make(t, "x", all(web, dates(-day, 3000*day)))}, want: []string{"long", "good"}},
		"for people":          {sent: []*signer{root.make(t, "x", all(web, func(c *x509.Certificate) { c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth} }))}, want: []string{"use"}, refused: Other},
		"all at once": {sent: []*signer{(*signer)(nil).with(t, "x", rsaKey(t, 1024), all(named("a.example.test"), dates(-90*day, -3*day)))},
			want: []string{"expired", "name", "self", "shortKey"}, refused: Expired},
	} {
		roots := x509.NewCertPool()
		roots.AddCert(root.cert)
		roots.AddCert(old.cert)
		var sent []*x509.Certificate
		for _, one := range c.sent {
			sent = append(sent, one.cert)
		}
		ask := "www.example.test"
		if c.name == "-" {
			ask = ""
		}
		got := Describe(sent, ask, roots, now)
		if !slices.Equal(codes(got), c.want) || got.Refused != c.refused {
			t.Errorf("%s: %v, refused %q (%s); wanted %v, %q", name, codes(got), got.Refused, got.Detail, c.want, c.refused)
		}
		if (got.Refused == "") != (got.Detail == "") || len(got.Certificates) != len(sent) {
			t.Errorf("%s: %+v", name, got)
		}
		if block, _ := pem.Decode([]byte(got.PEM())); block == nil || !slices.Equal(block.Bytes, sent[0].Raw) {
			t.Errorf("%s: the PEM is not the certificate", name)
		}
		switch name {
		case "good":
			if got.Trusted != "Test Root" {
				t.Errorf("trusted by %q", got.Trusted)
			}
		case "expired":
			if arg(got, "expired", "days") != 3 {
				t.Errorf("%v", got.Findings)
			}
		case "middle not sent":
			if arg(got, "incomplete", "address") != "http://ca.example.test/m.crt" || arg(got, "incomplete", "issuer") != "Test Middle" {
				t.Errorf("%v", got.Findings)
			}
		case "another's":
			if arg(got, "name", "names") != "mail.example.test" {
				t.Errorf("%v", got.Findings)
			}
		}
	}
}

// Somebody whose system has the certificate that is missing (a browser, Windows, or an
// authority given here) is told that others have not.
func TestWhatIsMissingIsSaidEvenWhereItIsKnown(t *testing.T) {
	root := (*signer)(nil).make(t, "Test Root", authority)
	middle := root.make(t, "Test Middle", authority)
	leaf := middle.make(t, "www", named("www.example.test"))
	chains, err := leaf.cert.Verify(x509.VerifyOptions{Roots: pool(root), Intermediates: pool(middle), CurrentTime: now})
	if err != nil {
		t.Fatal(err)
	}
	if lost := unsent(chains, []*x509.Certificate{leaf.cert}); lost == nil || !lost.Equal(middle.cert) {
		t.Errorf("%v", lost)
	}
	if lost := unsent(chains, []*x509.Certificate{leaf.cert, middle.cert}); lost != nil {
		t.Errorf("%v is said to be missing, and only the root is, which is as it should be", lost.Subject)
	}
	// Given as an authority, the one in the middle is the end of the way: nothing is missing
	// for whoever trusts it.
	if got := Describe([]*x509.Certificate{leaf.cert}, "www.example.test", pool(middle), now); got.Refused != "" {
		t.Errorf("%+v", got.Findings)
	}
}

func pool(list ...*signer) *x509.CertPool {
	p := x509.NewCertPool()
	for _, s := range list {
		p.AddCert(s.cert)
	}
	return p
}

// What a stranger wrote is on one line, and there is an end to it.
func TestWhatAStrangerWroteIsBounded(t *testing.T) {
	names := make([]string, 0, 400)
	for i := range 400 {
		names = append(names, "n"+strings.Repeat("a", i%30)+".example.test")
	}
	c := (*signer)(nil).make(t, "a\nb\x1b[31m\u202eevil"+strings.Repeat("x", 5000), all(named(names...), func(c *x509.Certificate) {
		c.IPAddresses = []net.IP{net.IPv4(127, 0, 0, 1)}
		c.IssuingCertificateURL = []string{"http://x/" + strings.Repeat("y", 5000)}
	}))
	got := Describe([]*x509.Certificate{c.cert}, "", x509.NewCertPool(), now).Certificates[0]
	if len(got.Names) != maxNames || got.More != 301 {
		t.Errorf("%d names, and %d more", len(got.Names), got.More)
	}
	for _, s := range []string{got.Subject, got.Issuer, got.IssuerAt} {
		plain(t, s)
	}
}

func plain(t *testing.T, s string) {
	t.Helper()
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > maxText+1 {
		t.Errorf("%d characters: %q", utf8.RuneCountInString(s), s)
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			t.Errorf("%q is in %q", r, s)
		}
	}
}

func TestAnAuthorityIsRead(t *testing.T) {
	if p, err := Authorities(" \n"); p != nil || err != nil {
		t.Errorf("none given: %v, %v", p, err)
	}
	if _, err := Authorities("not a certificate"); err == nil {
		t.Error("anything is taken for an authority")
	}
	root := (*signer)(nil).make(t, "Mine", authority)
	p, err := Authorities(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: root.cert.Raw})))
	if err != nil {
		t.Fatal(err)
	}
	if got := Describe([]*x509.Certificate{root.make(t, "x", named("x.test")).cert}, "x.test", p, now); got.Refused != "" || got.Trusted != "Mine" {
		t.Errorf("%+v", got)
	}
}

func TestHowLongAPublicOneMayLast(t *testing.T) {
	for from, want := range map[string]int{"2019-01-01": 825, "2020-08-31": 825, "2020-09-01": 398, "2026-03-14": 398, "2026-03-15": 200, "2027-03-15": 100, "2029-03-15": 47} {
		d, _ := time.Parse(time.DateOnly, from)
		if got := mostDays(d); got != want {
			t.Errorf("%s: %d", from, got)
		}
	}
}

// Whatever comes, nothing breaks and what is said of it is bounded.
func FuzzDescribe(f *testing.F) {
	root := (*signer)(nil).make(f, "Test Root", authority)
	leaf := root.make(f, "www", named("www.example.test"))
	f.Add(leaf.cert.Raw, root.cert.Raw, "www.example.test")
	f.Add(root.cert.Raw, leaf.cert.Raw, "")
	f.Fuzz(func(t *testing.T, a, b []byte, name string) {
		var sent []*x509.Certificate
		for _, raw := range [][]byte{a, b} {
			if c, err := x509.ParseCertificate(raw); err == nil {
				sent = append(sent, c)
			}
		}
		got := Describe(sent, name, pool(root), now)
		if len(got.Findings) > 20 || len(sent) > 0 && len(got.Findings) == 0 {
			t.Errorf("%d findings", len(got.Findings))
		}
		for _, c := range got.Certificates {
			for _, s := range append([]string{c.Subject, c.Issuer, c.IssuerAt, c.Serial, c.Key}, c.Names...) {
				plain(t, s)
			}
		}
		for _, one := range got.Findings {
			if one.Grade < finding.Good || one.Grade > finding.Bad {
				t.Error(one)
			}
		}
	})
}
