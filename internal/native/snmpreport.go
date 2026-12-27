package native

import (
	"slices"
	"strconv"
	"strings"

	"gioui.org/layout"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/snmpdiag"
)

// What the SNMP diagnostic found, in words: the sections that are drawn, and that the report
// copied is written from.

// snmpArgs are a finding's, as its sentence shows them.
func (u *ui) snmpArgs(f snmpdiag.Finding) []any {
	args := u.findingArgs(f)
	for i := 0; i+1 < len(args); i += 2 {
		name, _ := args[i].(string)
		text, _ := args[i+1].(string)
		switch name {
		case "took":
			switch v := f.Args[i+1].(type) {
			case float64:
				args[i+1] = tookMs(v)
			case int:
				args[i+1] = tookMs(float64(v))
			}
		case "from":
			// What a computer with no address of its own would have said.
			args[i+1] = u.anon.shownAddr(cmpOr(text, u.tr.T("native.tools.here")))
		case "address", "asked":
			args[i+1] = u.anon.shownAddr(text)
		case "error":
			args[i+1] = u.anon.shownText(text)
		case "protocol":
			args[i+1] = cmpOr(protocolLabels[text], text)
		case "version", "answers":
			args[i+1] = snmpWay(text, "")
		}
	}
	return args
}

// tookMs is how long an answer took, in as many figures as say something.
func tookMs(ms float64) string {
	digits := 0
	if ms < 10 {
		digits = 1
	}
	if ms < 1 {
		digits = 2
	}
	return strconv.FormatFloat(ms, 'f', digits, 64) + " ms"
}

// snmpFindingText is a finding in the window's language. Every code pkg/snmpdiag has is here
// (snmptool_test.go).
func (u *ui) snmpFindingText(f snmpdiag.Finding) string {
	tr, args := u.tr, u.snmpArgs(f)
	switch f.Code {
	case "noCommunity":
		return tr.T("native.snmpdiag.found.noCommunity")
	case "noUser":
		return tr.T("native.snmpdiag.found.noUser")
	case "noProtocol":
		return tr.T("native.snmpdiag.found.noProtocol")
	case "noAuthPass":
		return tr.T("native.snmpdiag.found.noAuthPass")
	case "noPrivPass":
		return tr.T("native.snmpdiag.found.noPrivPass")
	case "closed":
		return tr.T("native.snmpdiag.found.closed", args...)
	case "wayRefused":
		return tr.T("native.snmpdiag.found.wayRefused", args...)
	case "noWay":
		return tr.T("native.snmpdiag.found.noWay", args...)
	case "notSent":
		return tr.T("native.snmpdiag.found.notSent", args...)
	case "otherAddress":
		return tr.T("native.snmpdiag.found.otherAddress", args...)
	case "communitySilent":
		return tr.T("native.snmpdiag.found.communitySilent", args...)
	case "cryptSilent":
		return tr.T("native.snmpdiag.found.cryptSilent", args...)
	case "userSilent":
		return tr.T("native.snmpdiag.found.userSilent", args...)
	case "engineSilent":
		return tr.T("native.snmpdiag.found.engineSilent", args...)
	case "portSilent":
		return tr.T("native.snmpdiag.found.portSilent", args...)
	case "allSilentNoEcho":
		return tr.T("native.snmpdiag.found.allSilentNoEcho", args...)
	case "allSilent":
		return tr.T("native.snmpdiag.found.allSilent", args...)
	case "unknownUser":
		return tr.T("native.snmpdiag.found.unknownUser")
	case "wrongAuth":
		return tr.T("native.snmpdiag.found.wrongAuth", args...)
	case "wrongPriv":
		return tr.T("native.snmpdiag.found.wrongPriv", args...)
	case "wrongLevel":
		return tr.T("native.snmpdiag.found.wrongLevel", args...)
	case "takesLevel":
		return tr.T("native.snmpdiag.found.takesLevel", args...)
	case "bootsFull":
		return tr.T("native.snmpdiag.found.bootsFull")
	case "wrongTime":
		return tr.T("native.snmpdiag.found.wrongTime")
	case "twoEngines":
		return tr.T("native.snmpdiag.found.twoEngines")
	case "wrongContext":
		return tr.T("native.snmpdiag.found.wrongContext")
	case "noAccess":
		return tr.T("native.snmpdiag.found.noAccess", args...)
	case "forged":
		return tr.T("native.snmpdiag.found.forged")
	case "oddAnswer":
		return tr.T("native.snmpdiag.found.oddAnswer")
	}
	return u.snmpAnsweredText(f.Code, args)
}

// snmpAnsweredText is what is said of a device that answers.
func (u *ui) snmpAnsweredText(code string, args []any) string {
	tr := u.tr
	switch code {
	case "late":
		return tr.T("native.snmpdiag.found.late", args...)
	case "otherVersion":
		return tr.T("native.snmpdiag.found.otherVersion", args...)
	case "answers":
		return tr.T("native.snmpdiag.found.answers", args...)
	case "lost":
		return tr.T("native.snmpdiag.found.lost", args...)
	case "slow":
		return tr.T("native.snmpdiag.found.slow", args...)
	case "seesNothing":
		return tr.T("native.snmpdiag.found.seesNothing")
	case "seesSystem":
		return tr.T("native.snmpdiag.found.seesSystem")
	case "v1Counters":
		return tr.T("native.snmpdiag.found.v1Counters")
	case "noCounters64":
		return tr.T("native.snmpdiag.found.noCounters64")
	case "largeLost":
		return tr.T("native.snmpdiag.found.largeLost", args...)
	case "piecesSpared":
		return tr.T("native.snmpdiag.found.piecesSpared", args...)
	case "piecesLost":
		return tr.T("native.snmpdiag.found.piecesLost", args...)
	case "cutsItself":
		return tr.T("native.snmpdiag.found.cutsItself", args...)
	case "piecesPass":
		return tr.T("native.snmpdiag.found.piecesPass", args...)
	case "clearHasV3":
		return tr.T("native.snmpdiag.found.clearHasV3")
	case "clear":
		return tr.T("native.snmpdiag.found.clear")
	case "openUnsigned":
		return tr.T("native.snmpdiag.found.openUnsigned")
	case "openUnencrypted":
		return tr.T("native.snmpdiag.found.openUnencrypted")
	case "noSecret":
		return tr.T("native.snmpdiag.found.noSecret")
	case "notEncrypted":
		return tr.T("native.snmpdiag.found.notEncrypted")
	case "md5":
		return tr.T("native.snmpdiag.found.md5")
	case "des":
		return tr.T("native.snmpdiag.found.des")
	}
	return code
}

// snmpStateText is what became of a question.
func (u *ui) snmpStateText(state, why, reason, from string, empty bool) string {
	tr := u.tr
	text := state
	switch state {
	case snmpdiag.Answered:
		text = tr.T("native.snmpdiag.is.answered")
		if empty {
			text = tr.T("native.snmpdiag.is.empty")
		}
	case snmpdiag.Silent:
		text = tr.T("native.snmpdiag.is.silent")
	case snmpdiag.Refused:
		text = tr.T("native.snmpdiag.is.refused")
	case snmpdiag.Unreachable:
		text = tr.T("native.snmpdiag.is.unreachable")
	case snmpdiag.Failed:
		text = tr.T("native.snmpdiag.is.failed", "error", u.anon.shownSaid(reason))
	case snmpdiag.Stopped:
		text = tr.T("native.snmpdiag.is.stopped")
	case snmpdiag.Nothing:
		text = tr.T("native.snmpdiag.is.nothing")
	case snmpdiag.Denied:
		text = u.snmpDeniedText(why, reason)
	}
	if from != "" {
		text = tr.T("native.snmpdiag.is.from", "result", text, "address", u.anon.shownAddr(from))
	}
	return text
}

// snmpDeniedText is what a device that refuses gives as its reason.
func (u *ui) snmpDeniedText(why, reason string) string {
	tr := u.tr
	switch why {
	case snmpdiag.WhyLevel:
		return tr.T("native.snmpdiag.is.level")
	case snmpdiag.WhyWindow:
		return tr.T("native.snmpdiag.is.window")
	case snmpdiag.WhyUser:
		return tr.T("native.snmpdiag.is.user")
	case snmpdiag.WhyEngine:
		return tr.T("native.snmpdiag.is.engine")
	case snmpdiag.WhyDigest:
		return tr.T("native.snmpdiag.is.digest")
	case snmpdiag.WhyCrypt:
		return tr.T("native.snmpdiag.is.crypt")
	case snmpdiag.WhyContext:
		return tr.T("native.snmpdiag.is.context")
	case snmpdiag.WhyAccess:
		return tr.T("native.snmpdiag.is.access")
	case snmpdiag.WhyForged:
		return tr.T("native.snmpdiag.is.forged")
	case snmpdiag.WhyOdd:
		return tr.T("native.snmpdiag.is.malformed")
	}
	if said := cmpOr(reason, why); said != "" {
		return tr.T("native.snmpdiag.is.deniedAs", "error", u.anon.shownSaid(said))
	}
	return tr.T("native.snmpdiag.is.denied")
}

// snmpPartText is a part of what a device may have.
func (u *ui) snmpPartText(name string) string {
	tr := u.tr
	switch name {
	case snmpdiag.SeesSystem:
		return tr.T("native.snmpdiag.sees.system")
	case snmpdiag.SeesInterfaces:
		return tr.T("native.snmpdiag.sees.interfaces")
	case snmpdiag.SeesCounters64:
		return tr.T("native.snmpdiag.sees.counters64")
	case snmpdiag.SeesIP:
		return tr.T("native.snmpdiag.sees.ip")
	case snmpdiag.SeesHost:
		return tr.T("native.snmpdiag.sees.host")
	case snmpdiag.SeesBridge:
		return tr.T("native.snmpdiag.sees.bridge")
	case snmpdiag.SeesEntity:
		return tr.T("native.snmpdiag.sees.entity")
	case snmpdiag.SeesLLDP:
		return tr.T("native.snmpdiag.sees.lldp")
	case snmpdiag.SeesVendor:
		return tr.T("native.snmpdiag.sees.vendor")
	}
	return name
}

// --- The report ---

func (u *ui) snmpSections() []toolSection {
	run := &u.network.pages.snmp.ask
	if run.report == nil {
		return nil
	}
	return run.shown.kept(u, run.version, func() []toolSection { return u.snmpReport(run.report) })
}

func (u *ui) snmpReport(r *snmpdiag.Report) []toolSection {
	var out []toolSection
	add := func(s toolSection) {
		if len(s.found)+len(s.facts)+len(s.rows) > 0 || s.note != "" {
			out = append(out, s)
		}
	}
	verdict := u.verdict(r.Findings, u.snmpFindingText)
	if r.Done {
		verdict.note = u.tr.T("native.snmpdiag.asked", "count", r.Asked)
		if u.walkOffered() > 0 {
			verdict.chart = u.walkButton
		}
	}
	add(verdict)
	add(u.snmpWaySection(r))
	add(u.snmpTriesSection(r))
	add(u.snmpDeviceSection(r))
	add(u.snmpOpensSection(r))
	add(u.snmpSpeedSection(r))
	add(u.snmpSizeSection(r))
	add(u.snmpEngineSection(r))
	return out
}

// walkButton has the walks of the target ask for what its answers bear.
func (u *ui) walkButton(gtx C) D {
	t := &u.network.pages.snmp
	n := u.walkOffered()
	if n == 0 {
		return D{}
	}
	b := u.th.Button(&t.setWalk, kit.Primary, u.tr.T("native.snmpdiag.setWalk", "values", n)).WithIcon("check").Smaller()
	return layout.Flex{}.Layout(gtx, layout.Rigid(u.forRole(&t.setWalk, accounts.Admin, b)))
}

func (u *ui) snmpWaySection(r *snmpdiag.Report) toolSection {
	tr := u.tr
	s := toolSection{title: tr.T("native.snmpdiag.way")}
	at := tr.T("native.snmpdiag.udp", "address", u.anon.shownAddr(r.Address), "port", r.Port)
	if r.Address != "" {
		s.facts = append(s.facts, fact{tr.T("native.snmpdiag.askedAt"), at})
	}
	var others []string
	for _, a := range r.Addresses {
		if a != r.Address {
			others = append(others, u.anon.shownAddr(a))
		}
	}
	if len(others) > 0 {
		s.facts = append(s.facts, fact{tr.T("native.snmpdiag.otherAddresses"), strings.Join(others, ", ")})
	}
	if r.From != "" {
		s.facts = append(s.facts, fact{tr.T("native.snmpdiag.leaves"), u.anon.shownAddr(r.From)})
		s.note = tr.T("native.snmpdiag.leavesNote")
	}
	s.facts = append(s.facts, fact{tr.T("native.snmpdiag.as"), u.snmpAsText(r.As)})
	if e := r.Echo; e != nil {
		text := tr.T("native.snmpdiag.echoNone")
		switch {
		case e.Back > 0:
			text = tr.T("native.snmpdiag.echoBack", "back", e.Back, "sent", e.Sent, "ms", msText(e.AvgMs))
		case e.Err != "":
			text = tr.T("native.snmpdiag.echoNotSent", "error", u.anon.shownSaid(e.Err))
		}
		s.facts = append(s.facts, fact{tr.T("native.snmpdiag.echo"), text})
	}
	s.facts = append(s.facts, fact{tr.T("native.snmpdiag.waits"), tr.T("native.snmpdiag.seconds", "seconds", strconv.FormatFloat(r.WaitMs/1000, 'f', -1, 64))})
	return s
}

func (u *ui) snmpTriesSection(r *snmpdiag.Report) toolSection {
	tr := u.tr
	s := toolSection{title: tr.T("native.snmpdiag.tries"), weights: []float32{3, 4, 1.2},
		head: []string{tr.T("native.snmpdiag.colWay"), tr.T("native.snmpdiag.colResult"), tr.T("native.snmpdiag.colTime")}}
	took := func(ms float64) string {
		if ms == 0 {
			return "-"
		}
		return tookMs(ms)
	}
	line := func(way string, t snmpdiag.Try) {
		s.rows = append(s.rows, []string{way, u.snmpStateText(t.State, t.Why, t.Err, t.From, t.Empty), took(t.TookMs)})
	}
	if e := r.Engine; e != nil {
		s.rows = append(s.rows, []string{tr.T("native.snmpdiag.noIdentifiers"), u.snmpStateText(e.State, "", e.Err, e.From, false), took(e.TookMs)})
	}
	for _, t := range slices.Concat(r.Versions, r.Lower) {
		line(snmpWay(t.Version, t.Level), t)
	}
	if t := r.Bare; t != nil {
		line(tr.T("native.snmpdiag.noContext", "way", snmpWay(t.Version, t.Level)), *t)
	}
	return s
}

func (u *ui) snmpEngineSection(r *snmpdiag.Report) toolSection {
	e := r.Engine
	if e == nil || e.State != snmpdiag.Answered {
		return toolSection{}
	}
	tr := u.tr
	s := toolSection{title: tr.T("native.snmpdiag.engine"), note: tr.T("native.snmpdiag.engineNote")}
	add := func(name, value string) {
		if value != "" {
			s.facts = append(s.facts, fact{name, value})
		}
	}
	add(tr.T("native.snmpdiag.engineID"), u.anon.shownSecret(e.ID))
	add(tr.T("native.snmpdiag.deviceVendor"), u.anon.shownVendor(e.Vendor))
	add(tr.T("native.snmpdiag.engineHolds"), u.anon.shownSecret(e.Holds))
	add(tr.T("native.snmpdiag.engineBoots"), counted(int(e.Boots), tr.Locale()))
	add(tr.T("native.snmpdiag.engineUp"), duration(float64(e.UpSec)*100))
	if e.Takes > 0 {
		add(tr.T("native.snmpdiag.engineTakes"), u.octetsText(int(e.Takes)))
	}
	return s
}

func (u *ui) octetsText(n int) string {
	return u.tr.T("native.snmpdiag.octets", "octets", counted(n, u.tr.Locale()))
}

func (u *ui) snmpDeviceSection(r *snmpdiag.Report) toolSection {
	d := r.Device
	if d == nil {
		return toolSection{}
	}
	tr := u.tr
	s := toolSection{title: tr.T("native.snmpdiag.device")}
	for _, f := range []fact{
		{tr.T("native.snmpdiag.deviceName"), u.anon.shownHost(d.Name)}, {tr.T("native.snmpdiag.deviceText"), u.anon.shownDescr(d.Text)},
		{tr.T("native.snmpdiag.deviceVendor"), u.anon.shownVendor(d.Vendor)}, {tr.T("native.snmpdiag.engineUp"), duration(float64(d.UpSec) * 100)},
	} {
		if f.value != "" {
			s.facts = append(s.facts, f)
		}
	}
	return s
}

func (u *ui) snmpOpensSection(r *snmpdiag.Report) toolSection {
	tr := u.tr
	s := toolSection{title: tr.T("native.snmpdiag.opens"), weights: []float32{3, 2.4, 2.4},
		head: []string{tr.T("native.snmpdiag.colPart"), "OID", tr.T("native.snmpdiag.colResult")}}
	for _, p := range r.Opens {
		text := tr.T("native.snmpdiag.shown")
		if p.State != snmpdiag.Answered {
			text = u.snmpStateText(p.State, "", p.Err, "", false)
		}
		if p.State == snmpdiag.Nothing {
			s.note = tr.T("native.snmpdiag.opensNote")
		}
		s.rows = append(s.rows, []string{u.snmpPartText(p.Name), p.OID, text})
	}
	return s
}

func (u *ui) snmpSpeedSection(r *snmpdiag.Report) toolSection {
	v := r.Speed
	if v == nil {
		return toolSection{}
	}
	tr := u.tr
	s := toolSection{title: tr.T("native.snmpdiag.speed")}
	s.facts = append(s.facts, fact{tr.T("native.snmpdiag.speedAnswered"), tr.T("native.snmpdiag.ofSent", "count", v.Sent-v.Lost, "sent", v.Sent)})
	if len(v.TimesMs) > 0 {
		s.facts = append(s.facts, fact{tr.T("native.snmpdiag.fastest"), tookMs(v.LeastMs)}, fact{tr.T("native.snmpdiag.half"), tookMs(v.HalfMs)},
			fact{tr.T("native.snmpdiag.slowest"), tookMs(v.MostMs)})
	}
	return s
}

func (u *ui) snmpSizeSection(r *snmpdiag.Report) toolSection {
	z := r.Size
	if z == nil {
		return toolSection{}
	}
	tr := u.tr
	s := toolSection{title: tr.T("native.snmpdiag.size"), weights: []float32{2, 2, 2, 3, 1.2},
		head: []string{tr.T("native.snmpdiag.colValues"), tr.T("native.snmpdiag.colGot"), tr.T("native.snmpdiag.colOctets"),
			tr.T("native.snmpdiag.colResult"), tr.T("native.snmpdiag.colTime")}}
	number := func(n int) string { return counted(n, tr.Locale()) }
	tries := slices.Clone(z.Tries)
	slices.SortStableFunc(tries, func(a, b snmpdiag.SizeTry) int { return a.Asked - b.Asked })
	for _, t := range tries {
		row := []string{number(t.Asked), "-", "-", u.snmpStateText(t.State, "", "", "", false), "-"}
		if t.State == snmpdiag.Answered {
			row[1], row[2], row[4] = number(t.Values), number(t.Octets), tookMs(t.TookMs)
		} else if t.About > 0 {
			row[2] = tr.T("native.snmpdiag.about", "octets", number(t.About))
		}
		s.rows = append(s.rows, row)
	}
	switch {
	case z.Untried == "v1":
		s.note = tr.T("native.snmpdiag.sizeV1")
	case z.Short:
		s.note = tr.T("native.snmpdiag.sizeShort")
	case r.Walk > 0 && len(s.rows) > 0:
		s.note = tr.T("native.snmpdiag.sizeWalk", "walk", r.Walk)
	}
	return s
}
