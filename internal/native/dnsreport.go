package native

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"SnmpLens/pkg/dnscheck"
	"SnmpLens/pkg/finding"
	"SnmpLens/pkg/netaddr"
)

// What the DNS lookup found, in words: the sections that are drawn, and that the report
// copied is written from.

// dnsRows is how many records of an answer are drawn, and dnsLines how many lines one takes:
// a key or a text may be a page long.
const (
	dnsRows  = 100
	dnsLines = 6
)

func (t *dnsTool) sections(u *ui) []toolSection {
	if t.ask.report == nil {
		return nil
	}
	return t.ask.shown.kept(u, t.ask.version, func() []toolSection { return u.dnsSections(t.ask.report) })
}

func (u *ui) dnsSections(r *dnscheck.Report) []toolSection {
	out := []toolSection{u.verdict(r.Findings, u.dnsFound)}
	out = append(out, u.dnsAnswers(r)...)
	out = append(out, u.dnsWho(r))
	if s := u.dnsGroups(r); len(s.rows) > 0 {
		out = append(out, s)
	}
	if len(r.Serials) > 0 {
		out = append(out, u.dnsSerials(r))
	}
	if len(r.Steps) > 0 {
		out = append(out, u.dnsWay(r))
	}
	if r.Trust != nil {
		out = append(out, u.dnsTrust(r.Trust)...)
	}
	if len(r.Secured) > 0 {
		out = append(out, u.dnsSecured(r))
	}
	if len(r.Exams) > 0 {
		out = append(out, u.dnsExams(r))
	}
	return out
}

// dnsText masks a name in Anonymous Mode: a record is as telling as a host.
func (u *ui) dnsText(s string) string {
	if masked := u.anon.shownText(s); masked != s {
		return masked
	}
	if name := strings.TrimSuffix(s, "."); u.anon.on && name != "" {
		return u.anon.host(name) // written with its last dot or without, it is one host
	}
	return s
}

// dnsNames masks a list of names, each of which may be followed by a type.
func (u *ui) dnsNames(s string) string {
	if !u.anon.on {
		return s
	}
	list := strings.Split(s, ", ")
	for i, one := range list {
		name, rest, more := strings.Cut(one, " ")
		if list[i] = u.dnsText(name); more {
			list[i] += " " + rest
		}
	}
	return strings.Join(list, ", ")
}

func (u *ui) dnsZone(zone string) string {
	if zone == "." {
		return u.tr.T("native.dns.rootZone")
	}
	return u.dnsText(strings.TrimSuffix(zone, "."))
}

// dnsAnswers is the answer that counts, whoever gave it, and what is named in its place when
// it has no record.
func (u *ui) dnsAnswers(r *dnscheck.Report) []toolSection {
	tr := u.tr
	var records, authority []dnscheck.Record
	by := ""
	for _, typ := range r.Types {
		a := r.Main(typ)
		if a == nil {
			continue
		}
		by = a.Server
		for _, rec := range a.Records {
			// Asked for eight types, a name that is another's says so eight times.
			if !slices.Contains(records, rec) {
				records = append(records, rec)
			}
		}
		for _, rec := range a.Authority {
			if len(a.Records) == 0 && !slices.Contains(authority, rec) {
				authority = append(authority, rec)
			}
		}
	}
	title := tr.T("native.dns.answer")
	if slices.ContainsFunc(r.Answers, func(a dnscheck.Answer) bool { return a.Server != by }) {
		title = tr.T("native.dns.answerOf", "server", u.dnsText(by))
	}
	if len(records) == 0 {
		title, records = tr.T("native.dns.authority"), authority
	}
	if len(records) == 0 {
		return nil
	}
	s := toolSection{title: title, weights: []float32{1.6, 0.6, 0.6, 3.2}, wrap: dnsLines,
		head: []string{tr.T("common.name"), tr.T("common.type"), "TTL", tr.T("common.value")}}
	if len(records) > dnsRows {
		records, s.note = records[:dnsRows], tr.T("native.dns.first", "count", dnsRows)
	}
	for _, rec := range records {
		value := u.dnsText(rec.Value)
		if rec.Unicode != "" {
			value += " (" + u.dnsText(rec.Unicode) + ")"
		}
		s.rows = append(s.rows, []string{u.dnsText(rec.Name), rec.Type, ttlText(rec.TTL), value})
	}
	return []toolSection{s}
}

// dnsWho is the servers that were asked, one a line whatever was asked of it.
func (u *ui) dnsWho(r *dnscheck.Report) toolSection {
	tr := u.tr
	asked := u.dnsZone(r.Asked)
	if r.Unicode != "" {
		asked += " (" + u.dnsText(r.Unicode) + ")"
	}
	s := toolSection{title: tr.T("native.dns.who"), weights: []float32{1.9, 1, 1.1, 0.9, 2.2}, wrap: dnsLines,
		facts: []fact{{tr.T("native.dns.asked"), asked + ", " + strings.Join(r.Types, " ")}, {tr.T("native.dns.sent"), counted(r.Sent, tr.Locale())}},
		head:  []string{tr.T("native.dns.server"), tr.T("native.dns.code"), tr.T("native.dns.records"), tr.T("native.dns.took"), tr.T("native.dns.details")}}
	at := map[string]int{}
	for _, a := range r.Answers {
		if _, seen := at[a.Server]; seen {
			continue
		}
		at[a.Server] = len(s.rows)
		var codes, details []string
		records, took := 0, time.Duration(0)
		add := func(list *[]string, s string) {
			if s != "" && !slices.Contains(*list, s) {
				*list = append(*list, s)
			}
		}
		for _, b := range r.Answers {
			if b.Server != a.Server {
				continue
			}
			records, took = records+len(b.Records), max(took, b.Took)
			add(&codes, u.dnsCame(b.Code, b.Why))
			u.dnsDetails(&b, func(s string) { add(&details, s) })
		}
		s.rows = append(s.rows, []string{u.dnsAt(a.Server, a.Address), strings.Join(codes, ", "), strconv.Itoa(records), lengthText(took), dashed(strings.Join(details, " · "))})
	}
	return s
}

func (u *ui) dnsDetails(a *dnscheck.Answer, add func(string)) {
	tr := u.tr
	switch a.Origin {
	case dnscheck.System:
		add(tr.T("native.dns.originSystem"))
	case dnscheck.Zone:
		add(tr.T("native.dns.originZone"))
	}
	if a.Over == dnscheck.OverTCP {
		add("TCP")
	}
	if a.Authoritative {
		add(tr.T("native.dns.sayOwn"))
	}
	if a.Checked {
		add(tr.T("native.dns.sayChecked"))
	}
	if a.Cut {
		add(tr.T("native.dns.sayCut"))
	}
	for _, why := range a.Reasons {
		add(u.dnsText(why))
	}
	if a.Why != dnscheck.Silent && a.Why != dnscheck.Closed { // which say it all
		add(u.dnsText(a.Detail))
	}
}

// dnsAt is a server as it was named, and where it was found when that says more.
func (u *ui) dnsAt(server, address string) string {
	name := u.dnsText(strings.TrimSuffix(server, "."))
	if host, _ := netaddr.SplitTarget(address, 53); host != "" && !strings.Contains(server, host) {
		name += " (" + u.anon.shownText(host) + ")"
	}
	return name
}

// dnsCame is what became of a question, in a word or two: the server's code, or why none came.
func (u *ui) dnsCame(code, why string) string {
	tr := u.tr
	switch why {
	case dnscheck.Silent:
		return tr.T("native.dns.cameSilent")
	case dnscheck.Closed:
		return tr.T("native.dns.cameClosed")
	case dnscheck.Dropped:
		return tr.T("native.dns.cameDropped")
	case dnscheck.Unreachable:
		return tr.T("native.dns.cameUnreachable")
	case dnscheck.Unreadable:
		return tr.T("native.dns.cameUnreadable")
	case dnscheck.NoTLS:
		return tr.T("native.dns.cameNoTLS")
	case dnscheck.NoPage:
		return tr.T("native.dns.cameNoPage")
	case dnscheck.NoAddress:
		return tr.T("native.dns.cameNoAddress")
	}
	return dashed(code)
}

// dnsGroups is who says what, of the types not all say the same of.
func (u *ui) dnsGroups(r *dnscheck.Report) toolSection {
	tr := u.tr
	many := map[string]int{}
	for _, g := range r.Groups {
		many[g.Type]++
	}
	s := toolSection{title: tr.T("native.dns.groups"), weights: []float32{0.6, 2.4, 2.4}, wrap: dnsLines,
		head: []string{tr.T("common.type"), tr.T("native.dns.answer"), tr.T("native.dns.server")}}
	for _, g := range r.Groups {
		if many[g.Type] < 2 {
			continue
		}
		values, servers := make([]string, len(g.Values)), make([]string, len(g.Servers))
		for i, v := range g.Values {
			values[i] = u.dnsText(v)
		}
		for i, v := range g.Servers {
			servers[i] = u.dnsText(v)
		}
		said := g.Code
		if len(values) > 0 {
			said = strings.Join(values, ", ")
		}
		s.rows = append(s.rows, []string{g.Type, said, strings.Join(servers, ", ")})
	}
	return s
}

func (u *ui) dnsSerials(r *dnscheck.Report) toolSection {
	tr := u.tr
	s := toolSection{title: tr.T("native.dns.serials", "zone", u.dnsZone(r.Zone)), weights: []float32{2, 1, 1}, wrap: dnsLines,
		head: []string{tr.T("native.dns.server"), tr.T("native.dns.serial"), tr.T("native.dns.state")}}
	for _, v := range r.Serials {
		serial, state := strconv.FormatUint(uint64(v.Serial), 10), tr.T("native.dns.serialGood")
		switch {
		case v.Why != "":
			serial, state = "-", u.dnsCame(v.Why, v.Why)
		case v.Late:
			state = tr.T("native.dns.serialLate")
		}
		s.rows = append(s.rows, []string{u.dnsAt(v.Server, v.Address), serial, state})
	}
	return s
}

// dnsWay is each server asked on the way from the root, under the zone it is one of.
func (u *ui) dnsWay(r *dnscheck.Report) toolSection {
	tr := u.tr
	s := toolSection{title: tr.T("native.dns.way"), weights: []float32{1.2, 2.2, 0.9, 1.8}, wrap: dnsLines,
		head: []string{tr.T("native.dns.zone"), tr.T("native.dns.server"), tr.T("native.dns.took"), tr.T("native.dns.answer")}}
	for _, step := range r.Steps {
		if len(step.Asked) == 0 {
			s.rows = append(s.rows, []string{u.dnsZone(step.Zone), "-", "-", tr.T("native.dns.nobody")})
		}
		for _, h := range step.Asked {
			s.rows = append(s.rows, []string{u.dnsZone(step.Zone), u.dnsAt(h.Server, h.Address), lengthText(h.Took), u.dnsHop(&step, &h)})
		}
	}
	return s
}

func (u *ui) dnsHop(step *dnscheck.Step, h *dnscheck.Hop) string {
	tr := u.tr
	switch {
	case h.Why != "":
		return u.dnsCame(h.Code, h.Why)
	case h.Lame:
		return tr.T("native.dns.hopLame")
	case h.Code != "NOERROR" && h.Code != "NXDOMAIN":
		return h.Code
	}
	switch step.Result {
	case dnscheck.Referral:
		return tr.T("native.dns.leadsTo", "zone", u.dnsZone(step.Next))
	case dnscheck.Alias:
		return tr.T("native.dns.leadsAlias", "name", u.dnsZone(step.Next))
	case dnscheck.NoData:
		return tr.T("native.dns.hopNoData")
	case dnscheck.NoName:
		return tr.T("native.dns.hopNoName")
	}
	return tr.T("native.dns.hopAnswers")
}

// dnsState is how far a zone or a set of records can be believed, or what is wrong with it.
func (u *ui) dnsState(state, why string) string {
	tr := u.tr
	switch state {
	case dnscheck.Secure:
		return tr.T("native.dns.stateSecure")
	case dnscheck.Insecure:
		return tr.T("native.dns.stateInsecure")
	}
	switch why {
	case dnscheck.Expired:
		return tr.T("native.dns.whyExpired")
	case dnscheck.Early:
		return tr.T("native.dns.whyEarly")
	case dnscheck.NoKey:
		return tr.T("native.dns.whyNoKey")
	case dnscheck.Unsigned:
		return tr.T("native.dns.whyUnsigned")
	case dnscheck.NoProof:
		return tr.T("native.dns.whyNoProof")
	case dnscheck.Untold:
		return tr.T("native.dns.whyAlgorithm")
	case dnscheck.TooMuch:
		return tr.T("native.dns.whyTooMuch")
	case dnscheck.Alternative:
		return tr.T("native.dns.whyOtherRoot")
	case dnscheck.Forged:
		return tr.T("native.dns.whyForged")
	}
	return tr.T("native.dns.whyNoAnswer")
}

func dnsUntil(s *dnscheck.Signature) string {
	if s == nil {
		return "-"
	}
	return dayAt(s.Until)
}

func dayAt(t time.Time) string { return t.Local().Format("2006-01-02 15:04") }

// dnsTrust is the chain of keys, and what signs the answer at its end.
func (u *ui) dnsTrust(t *dnscheck.Trust) []toolSection {
	tr := u.tr
	s := toolSection{title: tr.T("native.dns.chain"), weights: []float32{1.2, 1.2, 1.7, 2.3, 1.3}, wrap: dnsLines, note: tr.T("native.dns.chainNote"),
		head: []string{tr.T("native.dns.zone"), tr.T("native.dns.state"), tr.T("native.dns.chainDigests"), tr.T("native.dns.chainKeys"), tr.T("native.dns.chainUntil")}}
	for _, l := range t.Links {
		state := u.dnsState(l.State, l.Why)
		if l.Proof != "" {
			state += " (" + l.Proof + ")"
		}
		var digests, keys []string
		for _, d := range l.Digests {
			text := strconv.Itoa(int(d.Tag)) + " " + d.Kind
			if d.Match {
				text += " ="
			}
			digests = append(digests, text)
		}
		for _, k := range l.Keys {
			text := strconv.Itoa(int(k.Tag))
			if k.Entry {
				text += "*"
			}
			if text += " " + k.Algorithm; k.Bits > 0 && strings.HasPrefix(k.Algorithm, "RSA") {
				text += " " + strconv.Itoa(k.Bits)
			}
			keys = append(keys, text)
		}
		s.rows = append(s.rows, []string{u.dnsZone(l.Zone), state, dashed(strings.Join(digests, ", ")), dashed(strings.Join(keys, ", ")), dnsUntil(l.Signature)})
	}
	var out []toolSection
	if len(s.rows) > 0 {
		out = append(out, s)
	}
	if len(t.Seals) == 0 {
		return out
	}
	s = toolSection{title: tr.T("native.dns.sealed"), weights: []float32{1.8, 0.7, 2, 1.7, 1.3}, wrap: dnsLines,
		head: []string{tr.T("common.name"), tr.T("common.type"), tr.T("native.dns.signedBy"), tr.T("native.dns.state"), tr.T("native.dns.chainUntil")}}
	for _, l := range t.Seals {
		state := u.dnsState(l.State, l.Why)
		if l.State == dnscheck.Secure && l.Absent != "" {
			state = tr.T("native.dns.sealAbsent")
		} else if l.State == dnscheck.Secure && l.Wildcard {
			state = tr.T("native.dns.sealWildcard")
		}
		by := "-"
		if l.Signature != nil {
			by = u.dnsZone(l.Zone) + ", " + strconv.Itoa(int(l.Signature.Tag)) + " " + l.Signature.Algorithm
		}
		s.rows = append(s.rows, []string{u.dnsZone(l.Name), l.Type, by, state, dnsUntil(l.Signature)})
	}
	return append(out, s)
}

func (u *ui) dnsSecured(r *dnscheck.Report) toolSection {
	tr := u.tr
	s := toolSection{title: tr.T("native.dns.encrypted"), weights: []float32{1.7, 1.2, 1.5, 1.5, 1.2, 1.2}, wrap: dnsLines,
		head: []string{tr.T("native.dns.server"), tr.T("native.dns.connection"), tr.T("native.dns.issuedTo"), tr.T("native.dns.issuedBy"), tr.T("native.dns.until"), tr.T("native.dns.state")}}
	for _, c := range r.Secured {
		how := lengthText(c.Took)
		if c.HTTP != "" {
			how = c.HTTP + ", " + how
		}
		if c.Version != "" {
			how = c.Version + ", " + how
		}
		row := []string{u.dnsText(c.Server), how, "-", "-", "-", u.dnsCert(c.Refused)}
		if k := c.Certificate; k != nil {
			row[2], row[3], row[4] = u.dnsText(k.Subject), u.dnsText(k.Issuer), dayAt(k.Until)
		}
		s.rows = append(s.rows, row)
	}
	return s
}

func (u *ui) dnsCert(refused string) string {
	switch refused {
	case "":
		return u.tr.T("native.dns.certGood")
	case dnscheck.CertExpired:
		return u.tr.T("native.dns.certExpired")
	case dnscheck.CertName:
		return u.tr.T("native.dns.certName")
	case dnscheck.CertAuthority:
		return u.tr.T("native.dns.certAuthority")
	}
	return u.tr.T("native.dns.certOther")
}

// dnsExams has a column a server: there are three at most, and what each does is compared.
func (u *ui) dnsExams(r *dnscheck.Report) toolSection {
	tr := u.tr
	word := func(answer string) string {
		switch answer {
		case dnscheck.Yes:
			return tr.T("native.dns.yes")
		case dnscheck.No:
			return tr.T("native.dns.no")
		}
		return "-"
	}
	s := toolSection{title: tr.T("native.dns.exams"), weights: []float32{1.6}, wrap: dnsLines, head: []string{""},
		rows: [][]string{{"TCP"}, {tr.T("native.dns.examSize")}, {tr.T("native.dns.examCookies")}, {tr.T("native.dns.examResolves")}}}
	add := func(row int, text string) { s.rows[row] = append(s.rows[row], text) }
	for _, e := range r.Exams {
		if e.Zone != "" && len(s.rows) == 4 {
			s.rows = append(s.rows, []string{tr.T("native.dns.examTransfer", "zone", u.dnsZone(e.Zone))})
		}
	}
	for _, e := range r.Exams {
		s.head, s.weights = append(s.head, u.dnsText(e.Server)), append(s.weights, 1.6)
		if e.Why != "" {
			add(0, u.dnsCame(e.Code, e.Why))
			for row := range s.rows[1:] {
				add(row+1, "-")
			}
			continue
		}
		add(0, word(e.TCP))
		size, cookies := tr.T("native.dns.octets", "count", 512), dnscheck.No
		if e.EDNS {
			size = tr.T("native.dns.octets", "count", counted(e.Size, tr.Locale()))
		}
		if e.Cookies {
			cookies = dnscheck.Yes
		}
		add(1, size)
		add(2, word(cookies))
		add(3, word(e.Resolves))
		if len(s.rows) == 5 {
			gave := word(e.Transfer)
			switch {
			case e.Transfer == dnscheck.Yes && e.More:
				gave = tr.T("native.dns.gaveMore", "count", counted(e.Records, tr.Locale()))
			case e.Transfer == dnscheck.Yes:
				gave = tr.T("native.dns.gave", "count", e.Records)
			}
			add(4, gave)
		}
	}
	return s
}

// ttlText is how long a record may be kept, as dig's short form writes it:
// 45s, 5m, 1h30m, 2d.
func ttlText(s uint32) string {
	if s == 0 {
		return "0s"
	}
	var b strings.Builder
	for _, p := range []struct {
		n    uint32
		unit string
	}{{86400, "d"}, {3600, "h"}, {60, "m"}, {1, "s"}} {
		if v := s / p.n; v > 0 {
			b.WriteString(strconv.FormatUint(uint64(v), 10) + p.unit)
			s %= p.n
		}
	}
	return b.String()
}

// dnsFound is a finding in the window's language. Every code pkg/dnscheck has is here
// (dnstool_test.go).
func (u *ui) dnsFound(f finding.Finding) string {
	tr, args := u.tr, u.findingArgs(f)
	for i := 1; i < len(args); i += 2 {
		if text, ok := args[i].(string); ok {
			switch args[i-1] {
			case "name", "alias", "server", "servers", "zone":
				args[i] = u.dnsNames(text)
			case "reason", "detail":
				args[i] = u.dnsText(text)
			}
		}
	}
	switch f.Code {
	case "found":
		return tr.T("native.dns.found.found", args...)
	case "noData":
		return tr.T("native.dns.found.noData", args...)
	case "noName":
		return tr.T("native.dns.found.noName", args...)
	case "aliasNoName":
		return tr.T("native.dns.found.aliasNoName", args...)
	case "elsewhere":
		return tr.T("native.dns.found.elsewhere", args...)
	case "cut":
		return tr.T("native.dns.found.cut", args...)
	case "servfail":
		return tr.T("native.dns.found.servfail", args...)
	case "servfailSeen":
		return tr.T("native.dns.found.servfailSeen", args...)
	case "refused":
		return tr.T("native.dns.found.refused", args...)
	case "code":
		return tr.T("native.dns.found.code", args...)
	case "reason":
		return tr.T("native.dns.found.reason", args...)
	case "silent":
		return tr.T("native.dns.found.silent", args...)
	case "closed":
		return tr.T("native.dns.found.closed", args...)
	case "dropped":
		return tr.T("native.dns.found.dropped", args...)
	case "unreachable":
		return tr.T("native.dns.found.unreachable", args...)
	case "noAddress":
		return tr.T("native.dns.found.noAddress", args...)
	case "unreadable":
		return tr.T("native.dns.found.unreadable", args...)
	case "noTLS":
		return tr.T("native.dns.found.noTLS", args...)
	case "noPage":
		return tr.T("native.dns.found.noPage", args...)
	case "certExpired":
		return tr.T("native.dns.found.certExpired", args...)
	case "certName":
		return tr.T("native.dns.found.certName", args...)
	case "certAuthority":
		return tr.T("native.dns.found.certAuthority", args...)
	case "certOther":
		return tr.T("native.dns.found.certOther", args...)
	case "same":
		return tr.T("native.dns.found.same", args...)
	case "differ":
		return tr.T("native.dns.found.differ", args...)
	case "differPlace":
		return tr.T("native.dns.found.differPlace", args...)
	case "ownDiffer":
		return tr.T("native.dns.found.ownDiffer", args...)
	case "late":
		return tr.T("native.dns.found.late", args...)
	case "serials":
		return tr.T("native.dns.found.serials", args...)
	case "way":
		return tr.T("native.dns.found.way", args...)
	case "wayDiffers":
		return tr.T("native.dns.found.wayDiffers", args...)
	case "lame":
		return tr.T("native.dns.found.lame", args...)
	case "wayCode":
		return tr.T("native.dns.found.wayCode", args...)
	case "waySilent":
		return tr.T("native.dns.found.waySilent", args...)
	case "onlyAbove":
		return tr.T("native.dns.found.onlyAbove", args...)
	case "onlyOwn":
		return tr.T("native.dns.found.onlyOwn", args...)
	case "noGlue":
		return tr.T("native.dns.found.noGlue", args...)
	case "nowhere":
		return tr.T("native.dns.found.nowhere", args...)
	case "circle":
		return tr.T("native.dns.found.circle", args...)
	case "stuck":
		return tr.T("native.dns.found.stuck", args...)
	case "bounded":
		return tr.T("native.dns.found.bounded", args...)
	case "noRoot":
		return tr.T("native.dns.found.noRoot", args...)
	case "aliasCircle":
		return tr.T("native.dns.found.aliasCircle", args...)
	case "secure":
		return tr.T("native.dns.found.secure", args...)
	case "insecure":
		return tr.T("native.dns.found.insecure", args...)
	case "optOut":
		return tr.T("native.dns.found.optOut", args...)
	case "expired":
		return tr.T("native.dns.found.expired", args...)
	case "early":
		return tr.T("native.dns.found.early", args...)
	case "forged":
		return tr.T("native.dns.found.forged", args...)
	case "noKey":
		return tr.T("native.dns.found.noKey", args...)
	case "noSigner":
		return tr.T("native.dns.found.noSigner", args...)
	case "unsigned":
		return tr.T("native.dns.found.unsigned", args...)
	case "noProof":
		return tr.T("native.dns.found.noProof", args...)
	case "otherRoot":
		return tr.T("native.dns.found.otherRoot", args...)
	case "untold":
		return tr.T("native.dns.found.untold", args...)
	case "tooMuch":
		return tr.T("native.dns.found.tooMuch", args...)
	case "trustSilent":
		return tr.T("native.dns.found.trustSilent", args...)
	case "soon":
		return tr.T("native.dns.found.soon", args...)
	case "weakAlgorithm":
		return tr.T("native.dns.found.weakAlgorithm", args...)
	case "weakDigest":
		return tr.T("native.dns.found.weakDigest", args...)
	case "shortKey":
		return tr.T("native.dns.found.shortKey", args...)
	case "rounds":
		return tr.T("native.dns.found.rounds", args...)
	case "bare":
		return tr.T("native.dns.found.bare", args...)
	case "checks":
		return tr.T("native.dns.found.checks", args...)
	case "unchecked":
		return tr.T("native.dns.found.unchecked", args...)
	case "believes":
		return tr.T("native.dns.found.believes", args...)
	case "tcp":
		return tr.T("native.dns.found.tcp", args...)
	case "noTCP":
		return tr.T("native.dns.found.noTCP", args...)
	case "noEDNS":
		return tr.T("native.dns.found.noEDNS", args...)
	case "large":
		return tr.T("native.dns.found.large", args...)
	case "open":
		return tr.T("native.dns.found.open", args...)
	case "resolves":
		return tr.T("native.dns.found.resolves", args...)
	case "ownOnly":
		return tr.T("native.dns.found.ownOnly", args...)
	case "transfer":
		return tr.T("native.dns.found.transfer", args...)
	case "transferMore":
		return tr.T("native.dns.found.transferMore", args...)
	case "noTransfer":
		return tr.T("native.dns.found.noTransfer", args...)
	}
	return f.Code
}
