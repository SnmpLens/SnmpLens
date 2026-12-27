package native

import (
	"strings"
	"time"

	"SnmpLens/pkg/certificate"
	"SnmpLens/pkg/finding"
)

// Certificates as every tool that looks at one shows them, and what pkg/certificate found of
// them in the window's language.

// certificateFound is a finding of pkg/certificate, "" for any other.
func (u *ui) certificateFound(f finding.Finding) string {
	tr, args := u.tr, u.maskedArgs(f)
	switch f.Code {
	case "cert.expired":
		return tr.T("native.tls.found.certExpired", args...)
	case "cert.early":
		return tr.T("native.tls.found.certEarly", args...)
	case "cert.noNames":
		return tr.T("native.tls.found.certNoNames", args...)
	case "cert.name":
		return tr.T("native.tls.found.certName", args...)
	case "cert.incomplete":
		return u.whereIssuer(f, tr.T("native.tls.found.certIncomplete", args...))
	case "cert.unsent":
		return u.whereIssuer(f, tr.T("native.tls.found.certUnsent", args...))
	case "cert.noAuthorities":
		return tr.T("native.tls.found.certNoAuthorities")
	case "cert.use":
		return tr.T("native.tls.found.certUse")
	case "cert.other":
		return tr.T("native.tls.found.certOther", args...)
	case "cert.self":
		return tr.T("native.tls.found.certSelf")
	case "cert.authority":
		return tr.T("native.tls.found.certAuthority", args...)
	case "cert.weak":
		return tr.T("native.tls.found.certWeak", args...)
	case "cert.shortKey":
		return tr.T("native.tls.found.certShortKey", args...)
	case "cert.chainExpired":
		return tr.T("native.tls.found.certChainExpired", args...)
	case "cert.order":
		return tr.T("native.tls.found.certOrder")
	case "cert.extra":
		return tr.T("native.tls.found.certExtra", args...)
	case "cert.long":
		return tr.T("native.tls.found.certLong", args...)
	case "cert.soon":
		return tr.T("native.tls.found.certSoon", args...)
	case "cert.good":
		return tr.T("native.tls.found.certGood", args...)
	}
	return ""
}

// whereIssuer adds where the certificate that is missing can be had, when that is said.
func (u *ui) whereIssuer(f finding.Finding, text string) string {
	if at := argOf(f, "address"); at != "" {
		return u.tr.T("native.tls.found.certAt", "text", text, "address", u.anon.shownText(at))
	}
	return text
}

// argOf is a word that a finding gives, "" when it has none of that name.
func argOf(f finding.Finding, name string) string {
	for i := 0; i+1 < len(f.Args); i += 2 {
		if f.Args[i] == name {
			s, _ := f.Args[i+1].(string)
			return s
		}
	}
	return ""
}

// maskedArgs are a finding's, the names and the addresses in them hidden in Anonymous Mode.
func (u *ui) maskedArgs(f finding.Finding) []any {
	args := u.findingArgs(f)
	for i := 0; i+1 < len(args); i += 2 {
		if s, ok := args[i+1].(string); ok {
			switch args[i] {
			case "name", "names", "issuer", "subject":
				s = u.namesText(s)
			case "hash", "versions":
			default:
				s = u.anon.shownText(s)
			}
			args[i+1] = s
		}
	}
	return args
}

// namesText is a list of names, each hidden in Anonymous Mode.
func (u *ui) namesText(s string) string {
	if !u.anon.on {
		return s
	}
	names := strings.Split(s, ", ")
	for i, n := range names {
		names[i] = u.dnsText(n)
	}
	return strings.Join(names, ", ")
}

// chainSections are the certificates of a chain, and the authority that vouches for them.
func (u *ui) chainSections(c *certificate.Chain) []toolSection {
	out := u.certificateSections(c.Certificates)
	if len(out) > 0 {
		out[0] = out[0].with(fact{u.tr.T("native.tls.trustedBy"), u.dnsText(c.Trusted)})
	}
	return out
}

// certificateSections are the certificates a server sent: its own with all that it says, and
// those that came with it a line each.
func (u *ui) certificateSections(sent []certificate.Certificate) []toolSection {
	if len(sent) == 0 {
		return nil
	}
	tr := u.tr
	out := []toolSection{u.certificateSection(tr.T("native.tls.certificate"), &sent[0])}
	if len(sent) == 1 {
		return out
	}
	s := toolSection{title: tr.T("native.tls.chain"), weights: []float32{3, 3, 1.2, 1.2},
		head: []string{tr.T("native.tls.subject"), tr.T("native.tls.issuer"), tr.T("native.tls.until"), tr.T("native.tls.publicKey")}}
	for _, c := range sent[1:] {
		s.rows = append(s.rows, []string{u.dnsText(c.Subject), u.dnsText(c.Issuer), dayText(c.Until), c.Key})
	}
	return append(out, s)
}

func dayText(t time.Time) string { return t.Local().Format("2006-01-02") }

// certificateSection is one of them, with all that is worth reading.
func (u *ui) certificateSection(title string, c *certificate.Certificate) toolSection {
	tr := u.tr
	s := toolSection{title: title, facts: []fact{{tr.T("native.tls.subject"), u.dnsText(c.Subject)}, {tr.T("native.tls.issuer"), u.dnsText(c.Issuer)}}}
	if len(c.Names) > 0 {
		names := make([]string, len(c.Names))
		for i, n := range c.Names {
			names[i] = u.dnsText(n)
		}
		text := strings.Join(names, ", ")
		if c.More > 0 {
			text = tr.T("native.tls.namesMore", "names", text, "count", c.More)
		}
		s.facts = append(s.facts, fact{tr.T("native.tls.names"), text})
	}
	minute := func(t time.Time) string { return t.Local().Format("2006-01-02 15:04") }
	s = s.with(fact{tr.T("native.tls.validity"), minute(c.From) + " → " + minute(c.Until)}, fact{tr.T("native.tls.publicKey"), c.Key}, fact{tr.T("native.tls.signature"), c.Signature})
	if u.anon.on {
		return s // the public logs of certificates give the name for either of the others
	}
	return s.with(fact{tr.T("native.tls.serial"), c.Serial}, fact{tr.T("native.tls.fingerprint"), c.SHA256})
}

// with adds facts, those that say something.
func (s toolSection) with(facts ...fact) toolSection {
	for _, f := range facts {
		if f.value != "" {
			s.facts = append(s.facts, f)
		}
	}
	return s
}
