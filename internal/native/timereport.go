package native

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"SnmpLens/pkg/ntp"
)

// What the time servers' tool found, in words: the sections that are drawn, and that the
// report copied is written from.

// findingText is a finding in the window's language. Every code pkg/ntp has is here
// (timetool_test.go).
func (u *ui) findingText(f ntp.Finding) string {
	tr, args := u.tr, u.findingArgs(f)
	switch f.Code {
	case ntp.Silent:
		return tr.T("native.time.found.silent")
	case ntp.Refused:
		return tr.T("native.time.found.refused")
	case ntp.Unreachable:
		return tr.T("native.time.found.unreachable")
	case "kiss":
		return tr.T("native.time.found.kiss", args...)
	case "wrong.origin":
		return tr.T("native.time.found.origin")
	case "wrong.mode":
		return tr.T("native.time.found.mode")
	case "wrong.order":
		return tr.T("native.time.found.order")
	case "wrong.unreadable":
		return tr.T("native.time.found.unreadable")
	case "notSet":
		return tr.T("native.time.found.notSet")
	case "set":
		return tr.T("native.time.found.set", args...)
	case "loop":
		return tr.T("native.time.found.loop")
	case "itself":
		return tr.T("native.time.found.itself")
	case "aged":
		return tr.T("native.time.found.aged", args...)
	case "far":
		return tr.T("native.time.found.far", args...)
	case "apart":
		return tr.T("native.time.found.apart", args...)
	case "coarse":
		return tr.T("native.time.found.coarse", args...)
	case "leap":
		return tr.T("native.time.found.leap", args...)
	case "lost":
		return tr.T("native.time.found.lost", args...)
	case "noFour":
		return tr.T("native.time.found.noFour")
	case "otherVersion":
		return tr.T("native.time.found.otherVersion")
	case "key.fooled":
		return tr.T("native.time.found.keyFooled")
	case "key.good":
		return tr.T("native.time.found.keyGood", args...)
	case "key.refused":
		return tr.T("native.time.found.keyRefused", args...)
	case "key.silent":
		return tr.T("native.time.found.keySilent", args...)
	case "key.unsigned":
		return tr.T("native.time.found.keyUnsigned", args...)
	case "key.weak":
		return tr.T("native.time.found.keyWeak", args...)
	case "list":
		return tr.T("native.time.found.list", args...)
	case "control":
		return tr.T("native.time.found.control", args...)
	case "hurried":
		return tr.T("native.time.found.hurried")
	case "interleaved":
		return tr.T("native.time.found.interleaved")
	}
	return u.ntsFindingText(f.Code, args)
}

func (u *ui) ntsFindingText(code string, args []any) string {
	tr := u.tr
	switch code {
	case "nts.cert":
		return tr.T("native.time.found.cert")
	case "nts.cert." + ntp.CertExpired:
		return tr.T("native.time.found.certExpired")
	case "nts.cert." + ntp.CertName:
		return tr.T("native.time.found.certName")
	case "nts.cert." + ntp.CertAuthority:
		return tr.T("native.time.found.certAuthority")
	case "nts.cert." + ntp.CertOther:
		return tr.T("native.time.found.certOther")
	case "nts.certSoon":
		return tr.T("native.time.found.certSoon", args...)
	case "nts.fewCookies":
		return tr.T("native.time.found.fewCookies", args...)
	case "nts.fooled":
		return tr.T("native.time.found.fooled")
	case "nts.noCookies":
		return tr.T("native.time.found.noCookies")
	case "nts.noKeys":
		return tr.T("native.time.found.noKeys")
	case "nts.noNak":
		return tr.T("native.time.found.noNak")
	case "nts.noProtocol":
		return tr.T("native.time.found.noProtocol")
	case "nts.noServer":
		return tr.T("native.time.found.noServer")
	case "nts.stayed":
		return tr.T("native.time.found.stayed", args...)
	case "nts.noTime":
		return tr.T("native.time.found.noTime")
	case "nts.noTLS":
		return tr.T("native.time.found.noTLS")
	case "nts.oldTLS":
		return tr.T("native.time.found.oldTLS")
	case "nts.sealed":
		return tr.T("native.time.found.sealed", args...)
	case "nts.unsealed":
		return tr.T("native.time.found.unsealed", args...)
	case "nts.warned":
		return tr.T("native.time.found.warned", args...)
	case "load.none":
		return tr.T("native.time.found.loadNone")
	case "load.limited":
		return tr.T("native.time.found.loadLimited", args...)
	case "load.lost":
		return tr.T("native.time.found.loadLost", args...)
	case "load.followed":
		return tr.T("native.time.found.loadFollowed")
	case "load.held":
		return tr.T("native.time.found.loadHeld", args...)
	case "load.heldAll":
		return tr.T("native.time.found.loadHeldAll", args...)
	case "load.behind":
		return tr.T("native.time.found.loadBehind")
	}
	return code
}

// cameText is what became of one question, in a word or two.
func (u *ui) cameText(e *ntp.Exchange) string {
	tr := u.tr
	switch e.Why {
	case "":
	case ntp.Silent:
		return tr.T("native.time.came.silent")
	case ntp.Refused:
		return tr.T("native.time.came.refused")
	case ntp.Unreachable:
		return tr.T("native.time.came.unreachable")
	case ntp.WrongOrigin:
		return tr.T("native.time.came.origin")
	case ntp.WrongMode:
		return tr.T("native.time.came.mode")
	case ntp.WrongOrder:
		return tr.T("native.time.came.order")
	default:
		return tr.T("native.time.came.unreadable")
	}
	if e.Answer == nil {
		return tr.T("native.time.came.silent")
	}
	if k := e.Answer.Kiss(); k != "" {
		return tr.T("native.time.came.kiss", "code", k)
	}
	return tr.T("native.time.came.version", "version", int(e.Answer.Version))
}

func (u *ui) offsetWords(d time.Duration) string {
	if d < 0 {
		return u.tr.T("native.time.behind", "time", lengthText(-d))
	}
	return u.tr.T("native.time.ahead", "time", lengthText(d))
}

// exchangeCells are the last columns of a grid of questions.
func exchangeCells(e *ntp.Exchange) []string {
	if e.Answer == nil || e.Why != "" || e.Answer.Kiss() != "" {
		return []string{"-", "-"}
	}
	return []string{offsetText(e.Offset), lengthText(e.Delay)}
}

func clockAt(t time.Time) string { return t.Local().Format("15:04:05.000000") }

// addressText is a server and where it was found.
func (u *ui) addressText(server, address string, port int, all []string) []fact {
	tr := u.tr
	out := []fact{{tr.T("native.time.server"), u.dnsText(server)},
		{tr.T("native.time.asked"), u.anon.shownText(netip.AddrPortFrom(mustAddr(address), uint16(port)).String())}}
	if len(all) > 1 {
		out = append(out, fact{tr.T("native.time.addresses"), u.anon.shownText(strings.Join(all, ", "))})
	}
	return out
}

func mustAddr(s string) netip.Addr {
	a, _ := netip.ParseAddr(s)
	return a
}

// timeSections is all that was found of a server: the load first, which is what was asked
// last.
func (u *ui) timeSections() []toolSection {
	t := &u.network.tools.time
	return t.ask.shown.kept(u, t.ask.version+t.load.version, func() []toolSection {
		var out []toolSection
		if t.load.report != nil {
			out = u.stressSections(t.load.report)
		}
		r := t.ask.report
		if r == nil {
			return out
		}
		var found []ntp.Finding
		var parts []toolSection
		if r.Time != nil {
			found = append(found, r.Time.Findings...)
			parts = u.analysisSections(r.Time)
		}
		if r.NTS != nil {
			found = append(found, r.NTS.Findings...)
			for _, s := range u.securedSections(r.NTS) {
				s.title = "NTS · " + s.title
				parts = append(parts, s)
			}
		}
		return append(append(out, u.verdict(found, u.findingText)), parts...)
	})
}

func (u *ui) analysisSections(r *ntp.Report) []toolSection {
	tr := u.tr
	var out []toolSection
	who := toolSection{title: tr.T("native.time.timeGiven"), facts: u.addressText(r.Server, r.Address, r.Port, r.Addresses)}
	best := r.Best()
	if best != nil {
		who.facts = append(who.facts,
			fact{tr.T("native.time.offset"), u.offsetWords(best.Offset)},
			fact{tr.T("native.time.delay"), lengthText(best.Delay)},
			fact{tr.T("native.time.jitter"), lengthText(r.Jitter())},
			fact{tr.T("native.time.distance"), lengthText(best.Distance())})
	}
	out = append(out, who)
	if best == nil {
		for i := range r.Versions {
			if r.Versions[i].Answer != nil {
				best = &r.Versions[i]
				break
			}
		}
	}
	if best != nil {
		out = append(out, toolSection{title: tr.T("native.time.said"), facts: u.packetFacts(best), note: tr.T("native.time.saidNote")})
	}
	if len(r.Versions) > 0 {
		s := toolSection{title: tr.T("native.time.versions"), weights: []float32{1, 2, 1, 1.4, 1.4, 1.4},
			head: []string{tr.T("native.time.version"), tr.T("native.time.answer"), tr.T("native.time.stratum"), tr.T("native.time.offset"), tr.T("native.time.delay"), tr.T("native.time.octets")}}
		for i := range r.Versions {
			e := &r.Versions[i]
			stratum := "-"
			if e.Answer != nil {
				stratum = strconv.Itoa(int(e.Answer.Stratum))
			}
			s.rows = append(s.rows, append(append([]string{"NTPv" + strconv.Itoa(e.Version), u.cameText(e), stratum}, exchangeCells(e)...), sizesText(e)))
		}
		out = append(out, s)
	}
	if k := r.Key; k != nil {
		out = append(out, u.keySection(k))
	}
	if len(r.Chain) > 0 {
		s := toolSection{title: tr.T("native.time.way"), weights: []float32{2, 1.6, 1, 1.4, 1.4},
			head: []string{tr.T("native.time.server"), tr.T("native.time.answer"), tr.T("native.time.stratum"), tr.T("native.time.offset"), tr.T("native.time.delay")}, note: tr.T("native.time.wayNote")}
		for i := range r.Chain {
			h := &r.Chain[i]
			stratum := "-"
			if h.Reading.Answer != nil {
				stratum = strconv.Itoa(int(h.Reading.Answer.Stratum))
			}
			s.rows = append(s.rows, append([]string{u.anon.shownText(h.Address), u.cameText(&h.Reading), stratum}, exchangeCells(&h.Reading)...))
		}
		out = append(out, s)
	}
	if len(r.Readings) > 0 {
		out = append(out, u.readingsSection(r))
	}
	if t := r.Told; t != nil {
		out = append(out, u.toldSections(t)...)
	}
	return out
}

func sizesText(e *ntp.Exchange) string {
	return strconv.Itoa(e.Asked) + " → " + strconv.Itoa(e.Octets)
}

func (u *ui) readingsSection(r *ntp.Report) toolSection {
	tr := u.tr
	s := toolSection{title: tr.T("native.time.readings"), weights: []float32{0.5, 1.6, 1.6, 1.4, 1.4},
		head: []string{"#", tr.T("native.time.sent"), tr.T("native.time.answer"), tr.T("native.time.offset"), tr.T("native.time.delay")}}
	for i := range r.Readings {
		e := &r.Readings[i]
		s.rows = append(s.rows, append([]string{strconv.Itoa(i + 1), clockAt(e.Sent), u.cameText(e)}, exchangeCells(e)...))
	}
	return s
}

// packetFacts is an answer field by field, each as it was sent beside what it means.
func (u *ui) packetFacts(e *ntp.Exchange) []fact {
	tr := u.tr
	a := e.Answer
	leap := tr.T("native.time.leap0")
	switch a.Leap {
	case 1:
		leap = tr.T("native.time.leap1")
	case 2:
		leap = tr.T("native.time.leap2")
	case 3:
		leap = tr.T("native.time.leap3")
	}
	stratum := tr.T("native.time.stratumNone")
	switch {
	case a.Itself():
		stratum = tr.T("native.time.ownClock")
	case a.Stratum == 1:
		stratum = tr.T("native.time.stratumFirst")
	case a.Stratum > 1 && a.Stratum < 16:
		stratum = tr.T("native.time.stratumOther")
	}
	from := fmt.Sprintf("0x%08X", a.Reference[:])
	if clock, address := a.Source(); clock != "" {
		from += " (" + clock + ")"
	} else if a.Itself() {
		from += " (" + tr.T("native.time.ownClock") + ")"
	} else if address.IsValid() {
		from += " (" + tr.T("native.time.sourceAddress", "address", u.anon.shownText(address.String())) + ")"
	}
	if u.anon.on {
		if _, address := a.Source(); address.IsValid() {
			from = u.anon.shownText(address.String())
		}
	}
	both := func(raw int, means string) string { return strconv.Itoa(raw) + " (" + means + ")" }
	out := []fact{
		{tr.T("native.time.leap"), both(int(a.Leap), leap)},
		{tr.T("native.time.version"), strconv.Itoa(int(a.Version))},
		{tr.T("native.time.mode"), strconv.Itoa(int(a.Mode))},
		{tr.T("native.time.stratum"), both(int(a.Stratum), stratum)},
		{tr.T("native.time.poll"), both(int(a.Poll), lengthText(ntp.Tick(a.Poll)))},
		{tr.T("native.time.precision"), both(int(a.Precision), lengthText(ntp.Tick(a.Precision)))},
		{tr.T("native.time.rootDelay"), lengthText(a.RootDelay)},
		{tr.T("native.time.rootDispersion"), lengthText(a.RootDispersion)},
		{tr.T("native.time.reference"), from},
	}
	updated := tr.T("native.time.never")
	if a.Updated != 0 {
		at := a.Updated.Time(e.Sent)
		updated = at.Local().Format("2006-01-02 15:04:05.000000") + " (" + tr.T("native.time.ago", "time", lengthText(a.Transmit.Time(e.Sent).Sub(at))) + ")"
	}
	received, answered := a.Receive.Time(e.Sent), a.Transmit.Time(e.Sent)
	out = append(out, fact{tr.T("native.time.updated"), updated},
		fact{"T1 · " + tr.T("native.time.t1"), clockAt(e.Sent)},
		fact{"T2 · " + tr.T("native.time.t2"), clockAt(received)},
		fact{"T3 · " + tr.T("native.time.t3"), clockAt(answered)},
		fact{"T4 · " + tr.T("native.time.t4"), clockAt(e.Sent.Add(e.Delay + answered.Sub(received)))},
		fact{tr.T("native.time.octets"), sizesText(e)})
	if n := len(a.Extensions); n > 0 {
		types := make([]string, n)
		for i, x := range a.Extensions {
			types[i] = fmt.Sprintf("0x%04X (%d)", x.Type, len(x.Body))
		}
		out = append(out, fact{tr.T("native.time.extensions"), strings.Join(types, ", ")})
	}
	return out
}

func (u *ui) keySection(k *ntp.Keyed) toolSection {
	tr := u.tr
	yes, no := tr.T("native.time.yes"), tr.T("native.time.no")
	word := func(b bool) string {
		if b {
			return yes
		}
		return no
	}
	s := toolSection{title: tr.T("native.time.key"), facts: []fact{
		{tr.T("native.time.keyIs"), k.Kind + ", " + strconv.FormatUint(uint64(k.ID), 10)},
		{tr.T("native.time.answer"), u.cameText(&k.With)},
		{tr.T("native.time.keySigned"), word(k.Signed)},
		{tr.T("native.time.octets"), sizesText(&k.With)}}}
	if k.Tried {
		s.facts = append(s.facts, fact{tr.T("native.time.keyOther"), word(k.Fooled)})
	}
	return s
}

// toldSections is what a server tells whoever asks: its variables, and the servers it has.
func (u *ui) toldSections(t *ntp.Told) []toolSection {
	tr := u.tr
	size := func(asked, back int) string {
		if back == 0 {
			return tr.T("native.time.nothing")
		}
		return tr.T("native.time.returned", "asked", asked, "octets", back)
	}
	out := []toolSection{{title: tr.T("native.time.strangers"), note: tr.T("native.time.strangersNote"), facts: []fact{
		{tr.T("native.time.controlAnswer"), size(t.Asked, t.Octets)}, {tr.T("native.time.listAnswer"), size(t.ListAsked, t.Listed)}}}}
	for _, v := range t.Vars {
		out[0].facts = append(out[0].facts, fact{v.Name, u.anon.shownText(v.Value)})
	}
	if len(t.Peers) == 0 {
		return out
	}
	s := toolSection{title: tr.T("native.time.peers"), weights: []float32{2, 1.6, 0.9, 1.2, 1.2, 1.2, 0.9},
		head: []string{tr.T("native.time.server"), tr.T("native.time.peerState"), tr.T("native.time.stratum"), tr.T("native.time.offset"), tr.T("native.time.delay"), tr.T("native.time.jitter"), "reach"}}
	for i := range t.Peers {
		p := &t.Peers[i]
		get := func(name string) string {
			for _, v := range p.Vars {
				if v.Name == name {
					return v.Value
				}
			}
			return ""
		}
		ms := func(name string) string {
			if v := get(name); v != "" {
				return v + " ms"
			}
			return "-"
		}
		s.rows = append(s.rows, []string{u.anon.shownText(dashed(get("srcadr"))), u.peerState(p), dashed(get("stratum")), ms("offset"), ms("delay"), ms("jitter"), dashed(get("reach"))})
	}
	return append(out, s)
}

// peerState is what a server makes of one of its own (RFC 9327, 3.2).
func (u *ui) peerState(p *ntp.Peer) string {
	switch {
	case p.Selected >= 6:
		return u.tr.T("native.time.peerFollowed")
	case p.Selected >= 4:
		return u.tr.T("native.time.peerCandidate")
	case p.Reachable:
		return u.tr.T("native.time.peerRejected")
	}
	return u.tr.T("native.time.peerSilent")
}

// securedSections is what NTS came to.
func (u *ui) securedSections(r *ntp.NTSReport) []toolSection {
	tr := u.tr
	var out []toolSection
	who := toolSection{title: tr.T("native.time.connection"), facts: u.addressText(r.Server, r.Address, r.Port, r.Addresses)}
	if r.Detail != "" {
		who.facts = append(who.facts, fact{tr.T("native.time.detail"), u.anon.shownText(r.Detail)})
	}
	if s := r.Secured; s != nil {
		if s.Version != "" {
			who.facts = append(who.facts, fact{"TLS", s.Version + ", " + s.Cipher})
		}
		who.facts = append(who.facts, fact{tr.T("native.time.took"), lengthText(s.Took)})
		if s.Detail != "" {
			who.facts = append(who.facts, fact{tr.T("native.time.detail"), u.anon.shownText(s.Detail)})
		}
	}
	out = append(out, who)
	if s := r.Secured; s != nil {
		out = append(out, u.certificateSections(s.Certificates)...)
	}
	if a := r.Agreed; a != nil {
		s := toolSection{title: tr.T("native.time.exchange"), facts: []fact{
			{tr.T("native.time.algorithm"), ntp.AlgorithmName(a.Algorithm)},
			{tr.T("native.time.cookies"), tr.T("native.time.cookiesOf", "count", a.Cookies, "octets", a.Length)},
			{tr.T("native.time.timeServer"), u.anon.shownText(dashed(r.TimeServer))}}}
		for _, o := range r.Offers {
			word := tr.T("native.time.notTaken")
			if o.Taken {
				word = tr.T("native.time.taken")
			}
			s.facts = append(s.facts, fact{o.Name, word})
		}
		out = append(out, s)
	}
	if len(r.Readings) > 0 {
		s := toolSection{title: tr.T("native.time.readings"), weights: []float32{0.5, 1.6, 1.6, 1.2, 1.4, 1.4, 1},
			head: []string{"#", tr.T("native.time.sent"), tr.T("native.time.answer"), tr.T("native.time.sealed"), tr.T("native.time.offset"), tr.T("native.time.delay"), tr.T("native.time.cookies")}}
		for i := range r.Readings {
			e := &r.Readings[i]
			sealed := tr.T("native.time.no")
			if e.Sealed {
				sealed = tr.T("native.time.yes")
			}
			s.rows = append(s.rows, append(append([]string{strconv.Itoa(i + 1), clockAt(e.Sent), u.cameText(&e.Exchange), sealed}, exchangeCells(&e.Exchange)...), strconv.Itoa(e.Cookies)))
		}
		out = append(out, s)
	}
	tried := toolSection{title: tr.T("native.time.tries"), note: tr.T("native.time.triesNote")}
	for _, t := range []struct {
		name string
		e    *ntp.Exchange
	}{{tr.T("native.time.tryDamaged"), r.Damaged}, {tr.T("native.time.tryForged"), r.Forged}, {tr.T("native.time.tryPlain"), r.Plain}} {
		if t.e != nil {
			tried.facts = append(tried.facts, fact{t.name, u.cameText(t.e)})
		}
	}
	if len(tried.facts) > 0 {
		out = append(out, tried)
	}
	return out
}

// stressSections is a load.
func (u *ui) stressSections(r *ntp.LoadReport) []toolSection {
	tr := u.tr
	count := func(n int) string { return counted(n, tr.Locale()) }
	took := func(s *ntp.Second, d time.Duration) string {
		if s.Answered == 0 {
			return "-" // and not 0, which would be the best there is
		}
		return lengthText(d)
	}
	t := r.Total()
	sum := toolSection{title: tr.T("native.time.total"), facts: append(u.addressText(r.Server, r.Address, r.Port, nil),
		fact{tr.T("native.time.loadSent"), count(t.Sent)}, fact{tr.T("native.time.loadAnswered"), count(t.Answered)},
		fact{tr.T("native.time.loadLost"), count(t.Lost())}, fact{tr.T("native.time.loadRefused"), count(t.Denied)},
		fact{tr.T("native.time.longest"), took(&t, t.Longest)})}
	if r.Held > 0 {
		sum.facts = append(sum.facts, fact{tr.T("native.time.held"), count(r.Held)})
	}
	s := toolSection{title: tr.T("native.time.bySecond"), weights: []float32{0.7, 1, 1, 1, 1, 1, 1.1, 1.1, 1.1, 1.1},
		head: []string{tr.T("native.time.second"), tr.T("native.time.loadRate"), tr.T("native.time.loadSent"), tr.T("native.time.loadAnswered"), tr.T("native.time.loadLost"), tr.T("native.time.loadRefused"),
			"50 %", "95 %", "99 %", tr.T("native.time.longest")}}
	for i := range r.Seconds {
		x := &r.Seconds[i]
		s.rows = append(s.rows, []string{strconv.Itoa(x.At + 1), count(x.Rate), count(x.Sent), count(x.Answered), count(x.Lost()), count(x.Denied),
			took(x, x.Half), took(x, x.Most95), took(x, x.Most99), took(x, x.Longest)})
	}
	found := u.verdict(r.Findings, u.findingText)
	found.title = tr.T("native.time.loadOpen")
	return []toolSection{found, sum, {title: tr.T("native.time.chartRate"), chart: u.loadRateChart}, {title: tr.T("native.time.chartTimes"), chart: u.loadTimesChart}, s}
}

// counted is a count as the window's language writes it.
