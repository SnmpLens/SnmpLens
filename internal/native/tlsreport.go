package native

import (
	"net"
	"slices"
	"strconv"
	"strings"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/finding"
	"SnmpLens/pkg/tlscheck"
)

// What was found of a server's TLS, in words: the sections that are drawn, and that the
// report copied is written from.

// protocolText is the name of what is spoken before TLS.
func protocolText(protocol string) string {
	switch protocol {
	case tlscheck.PostgreSQL:
		return "PostgreSQL"
	case "":
		return "TLS"
	}
	return strings.ToUpper(protocol)
}

// tlsFound is a finding in the window's language. Every code pkg/tlscheck and
// pkg/certificate have is here (tlstool_test.go).
func (u *ui) tlsFound(f finding.Finding, r *tlscheck.Report) string {
	tr, args := u.tr, u.maskedArgs(f)
	// What the server says of it in its own words comes after.
	said := func(text string) string {
		if s := argOf(f, "said"); s != "" {
			return tr.T("native.tls.found.said", "text", text, "said", u.anon.shownSaid(s))
		}
		return text
	}
	switch f.Code {
	case "tls.noStart":
		return said(tr.T("native.tls.found.noStart"))
	case "tls.wrongWords":
		return said(tr.T("native.tls.found.wrongWords", "protocol", protocolText(r.Protocol)))
	case "tls.notTLS":
		return said(tr.T("native.tls.found.notTLS"))
	case "tls.closed":
		return tr.T("native.tls.found.closed")
	case "tls.silent":
		return tr.T("native.tls.found.silent")
	case "tls.unreachable":
		return tr.T("native.tls.found.unreachable", "error", u.anon.shownSaid(argOf(f, "said")))
	case "tls.noTLS":
		return said(tr.T("native.tls.found.noTLS"))
	case "tls.mute":
		return tr.T("native.tls.found.mute")
	case "tls.unknownName":
		return tr.T("native.tls.found.unknownName")
	case "tls.otherRefused":
		return tr.T("native.tls.found.otherRefused", args...)
	case "tls.refusal":
		return tr.T("native.tls.found.refusal", args...)
	case "tls.prime":
		return tr.T("native.tls.found.prime", args...)
	case "tls.renegotiation":
		return tr.T("native.tls.found.renegotiation")
	case "tls.compressed":
		return tr.T("native.tls.found.compressed")
	case "tls.revoked":
		return tr.T("native.tls.found.revoked")
	case "tls.stapleOld":
		return tr.T("native.tls.found.stapleOld")
	case "tls.hsts":
		return tr.T("native.tls.found.hsts", args...)
	case "tls.noHSTS":
		return tr.T("native.tls.found.noHSTS")
	case "tls.clientRequired":
		return tr.T("native.tls.found.clientRequired")
	case "tls.clientAsked":
		return tr.T("native.tls.found.clientAsked")
	case "tls.cut":
		return tr.T("native.tls.found.cut", args...)
	case "tls.ssl3":
		return tr.T("native.tls.found.ssl3")
	case "tls.old":
		return tr.T("native.tls.found.old", args...)
	case "tls.suite." + tlscheck.Null:
		return tr.T("native.tls.found.null")
	case "tls.suite." + tlscheck.Export:
		return tr.T("native.tls.found.export")
	case "tls.suite." + tlscheck.Anonymous:
		return tr.T("native.tls.found.anonymous")
	case "tls.anonymousMail":
		return tr.T("native.tls.found.anonymousMail")
	case "tls.suite." + tlscheck.DES:
		return tr.T("native.tls.found.des")
	case "tls.suite." + tlscheck.RC2:
		return tr.T("native.tls.found.rc2")
	case "tls.suite." + tlscheck.RC4:
		return tr.T("native.tls.found.rc4")
	case "tls.suite." + tlscheck.TripleDES:
		return tr.T("native.tls.found.tripleDES")
	case "tls.suite." + tlscheck.IDEA:
		return tr.T("native.tls.found.idea")
	case "tls.suite." + tlscheck.Static:
		return tr.T("native.tls.found.static")
	case "tls.noForward":
		return tr.T("native.tls.found.noForward")
	case "tls.partial":
		return tr.T("native.tls.found.partial")
	case "tls.onlyOld":
		return tr.T("native.tls.found.onlyOld")
	case "tls.no13":
		return tr.T("native.tls.found.no13")
	case "tls.has13":
		return tr.T("native.tls.found.has13")
	case "tls.clean":
		return tr.T("native.tls.found.clean")
	case "tls.curve":
		return tr.T("native.tls.found.curve", args...)
	case "tls.quantum":
		return tr.T("native.tls.found.quantum", args...)
	case "tls.noQuantum":
		return tr.T("native.tls.found.noQuantum")
	}
	return cmpOr(u.certificateFound(f), f.Code)
}

// suiteWorth is what a cipher is worth, in a word or two.
func (u *ui) suiteWorth(s tlscheck.Suite) string {
	tr := u.tr
	switch s.Why {
	case "":
		return tr.T("native.tls.why.good")
	case tlscheck.CBC:
		return tr.T("native.tls.why.cbc")
	case tlscheck.ShortTag:
		return tr.T("native.tls.why.shortTag")
	case tlscheck.Static:
		return tr.T("native.tls.why.static")
	case tlscheck.TripleDES:
		return tr.T("native.tls.why.tripleDES")
	case tlscheck.IDEA:
		return tr.T("native.tls.why.idea")
	case tlscheck.DES, tlscheck.RC2, tlscheck.RC4:
		return tr.T("native.tls.why.broken", "cipher", strings.ToUpper(s.Why))
	case tlscheck.Export:
		return tr.T("native.tls.why.export")
	case tlscheck.Anonymous:
		return tr.T("native.tls.why.anonymous")
	case tlscheck.Null:
		return tr.T("native.tls.why.null")
	}
	return s.Why
}

func (t *tlsTool) sections(u *ui) []toolSection {
	if t.run.report == nil {
		return nil
	}
	return t.run.shown.kept(u, t.run.version, func() []toolSection { return u.tlsSections(t.run.report) })
}

func (u *ui) tlsSections(r *tlscheck.Report) []toolSection {
	tr := u.tr
	out := []toolSection{u.verdict(r.Findings, func(f finding.Finding) string { return u.tlsFound(f, r) })}
	if r.Certificate != nil {
		out = append(out, u.chainSections(r.Certificate)...)
	}
	for i := range r.Others {
		if sent := r.Others[i].Certificates; len(sent) > 0 {
			out = append(out, u.certificateSection(tr.T("native.tls.otherCertificate"), &sent[0]).with(fact{tr.T("native.tls.trustedBy"), u.dnsText(r.Others[i].Trusted)}))
		}
	}
	if len(r.Versions) > 0 {
		out = append(append(out, u.versionsSection(r.Versions)), u.cipherSections(r.Versions)...)
	}
	if len(r.Groups) > 0 || r.Prime > 0 {
		names := make([]string, len(r.Groups))
		for i, g := range r.Groups {
			names[i] = g.Name
		}
		s := toolSection{title: tr.T("native.tls.exchange")}.with(fact{tr.T("native.tls.groups"), strings.Join(names, ", ")})
		if r.Prime > 0 {
			s = s.with(fact{tr.T("native.tls.primeOf"), tr.T("native.tls.bits", "count", r.Prime)})
		}
		out = append(out, s)
	}
	return append(out, u.connectionSection(r))
}

func (u *ui) versionsSection(list []tlscheck.Version) toolSection {
	tr := u.tr
	s := toolSection{title: tr.T("native.tls.versions"), weights: []float32{1, 1, 1.4, 1},
		head: []string{tr.T("native.tls.version"), tr.T("native.tls.accepted"), tr.T("native.tls.ciphers"), tr.T("native.tls.chosenBy")}}
	for i := range list {
		v := &list[i]
		word, mark := "…", kit.StateUnknown
		switch v.State {
		case tlscheck.Accepted:
			word, mark = tr.T("native.tls.yes"), kit.StateGood
			switch v.Name {
			case "TLS 1.1", "TLS 1.0":
				mark = kit.StateWarn
			case "SSL 3":
				mark = kit.StateBad
			}
		case tlscheck.Refused:
			word, mark = tr.T("native.tls.no"), kit.StateValue
		case tlscheck.Unknown:
			word, mark = tr.T("native.tls.unknown"), kit.StateWarn
		}
		ciphers, by := "-", "-"
		switch {
		case v.As != "" && len(v.Suites) == 0:
			ciphers = tr.T("native.tls.asIn", "version", v.As)
		case v.As != "":
			ciphers = tr.T("native.tls.asIn", "version", v.As) + " + " + strconv.Itoa(len(v.Suites))
		case v.Partial && len(v.Suites) == 0:
			ciphers = "?"
		case v.Partial:
			ciphers = tr.T("native.tls.atLeast", "count", len(v.Suites))
		case len(v.Suites) > 0:
			ciphers = strconv.Itoa(len(v.Suites))
		}
		switch v.Order {
		case tlscheck.ByServer:
			by = tr.T("native.tls.byServer")
		case tlscheck.ByClient:
			by = tr.T("native.tls.byClient")
		}
		s.rows, s.marks = append(s.rows, []string{v.Name, word, ciphers, by}), append(s.marks, mark)
	}
	return s
}

// cipherSections are the ciphers of each version, once for those that have the same.
func (u *ui) cipherSections(list []tlscheck.Version) []toolSection {
	tr := u.tr
	var out []toolSection
	for i := 0; i < len(list); i++ {
		v := &list[i]
		if len(v.Suites) == 0 {
			continue
		}
		names := []string{v.Name}
		for i+1 < len(list) && list[i+1].Order == v.Order && slices.Equal(list[i+1].Suites, v.Suites) {
			i++
			names = append(names, list[i].Name)
		}
		s := toolSection{title: tr.T("native.tls.ciphersOf", "versions", strings.Join(names, ", ")), weights: []float32{2, 1},
			head: []string{tr.T("native.tls.cipher"), tr.T("native.tls.worth")}}
		for _, one := range v.Suites {
			s.rows, s.marks = append(s.rows, []string{one.Name, u.suiteWorth(one)}), append(s.marks, gradeOf(one.Grade))
		}
		switch v.Order {
		case tlscheck.ByServer:
			s.note = tr.T("native.tls.byServerNote")
		case tlscheck.ByClient:
			s.note = tr.T("native.tls.byClientNote")
		}
		out = append(out, s)
	}
	return out
}

// connectionSection is what an ordinary client gets, and what else the server said.
func (u *ui) connectionSection(r *tlscheck.Report) toolSection {
	tr := u.tr
	yes := func(b bool) string {
		if b {
			return tr.T("native.tls.yes")
		}
		return tr.T("native.tls.no")
	}
	s := toolSection{title: tr.T("native.tls.connection")}
	if c := r.Connection; c != nil {
		s = s.with(fact{tr.T("native.tls.version"), c.Version}, fact{tr.T("native.tls.cipher"), c.Suite}, fact{tr.T("native.tls.group"), c.Group},
			fact{tr.T("native.tls.alpn"), strings.Join(c.ALPN, ", ")}, fact{tr.T("native.tls.took"), lengthText(c.Took)})
	}
	if r.Certificate != nil {
		s = s.with(fact{tr.T("native.tls.clientCertificate"), u.clientText(r.Client)}, fact{tr.T("native.tls.staple"), u.stapleText(r.Staple)})
	}
	if w := r.Web; w != nil {
		s = s.with(fact{tr.T("native.tls.webAnswer"), "HTTP " + strconv.Itoa(w.Status)}, fact{"HSTS", cmpOr(w.HSTS, tr.T("native.tls.no"))})
	}
	if r.Renegotiation != "" {
		s = s.with(fact{tr.T("native.tls.compression"), yes(r.Compressed)}, fact{tr.T("native.tls.safeRenegotiation"), yes(r.Renegotiation == "safe")})
	}
	if r.Name != "" && r.Name != r.Server {
		s = s.with(fact{tr.T("native.tls.nameAsked"), u.dnsText(r.Name)})
	}
	if r.Address != "" {
		s = s.with(fact{tr.T("native.tls.askedAt"), u.anon.shownText(net.JoinHostPort(r.Address, strconv.Itoa(r.Port))) + ", " + protocolText(r.Protocol)})
	}
	if len(r.Addresses) > 1 {
		s = s.with(fact{tr.T("native.tls.addresses"), u.anon.shownText(strings.Join(r.Addresses, ", "))})
	}
	return s.with(fact{tr.T("native.tls.asked"), strconv.Itoa(r.Asked)})
}

func (u *ui) clientText(c *tlscheck.Client) string {
	if c == nil {
		return u.tr.T("native.tls.no")
	}
	what := u.tr.T("native.tls.optional")
	if c.Required {
		what = u.tr.T("native.tls.required")
	}
	if len(c.Authorities) == 0 {
		return what
	}
	names := make([]string, len(c.Authorities))
	for i, n := range c.Authorities {
		names[i] = u.dnsText(n)
	}
	return u.tr.T("native.tls.signedBy", "what", what, "names", strings.Join(names, "; "))
}

func (u *ui) stapleText(s *tlscheck.Staple) string {
	tr := u.tr
	if s == nil {
		return tr.T("native.tls.stapleNone")
	}
	switch s.Status {
	case "good":
		return tr.T("native.tls.stapleGood", "until", s.Until.Local().Format("2006-01-02 15:04"))
	case "revoked":
		return tr.T("native.tls.stapleRevoked")
	case "unread":
		return tr.T("native.tls.stapleUnread")
	}
	return tr.T("native.tls.stapleUnknown")
}
