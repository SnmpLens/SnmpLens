package native

import (
	"image"
	"strconv"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/ntp"
	"SnmpLens/pkg/preset"
)

// timeView is the server and what was found of it, on one page.
func (u *ui) timeView(gtx C) D {
	t := &u.network.tools.time
	th, tr := u.th, u.tr
	refs := u.network.refs.TimeServers()
	fields := u.withFrom(u.offered(&t.offer, u.toolFieldWide(tr.T("native.time.serverLabel"), &t.server, firstOr(refs, "ntp.example.com"), 230), refs),
		th.Checkbox(&t.nts, tr.T("native.time.withNTS")).Layout,
		toolRunButton(u, &t.ask, u.notFromServer(), tr.T("native.time.analyse"), "search"),
		th.Button(&t.openLoad, kit.Secondary, tr.T("native.time.loadOpen")).WithIcon("zap").Layout,
		t.more.button(u))
	under := t.more.line(u.timeOptions()...)
	if t.more.open && t.other.Value {
		under = append(under, u.pemField(&t.ca))
	}
	if t.loading {
		under = append(under, th.Rule, u.loadForm)
	}
	form := u.toolForm(fields, under...)
	asking, failed := t.ask.cancel != nil || t.load.cancel != nil, cmpOr(t.ask.failed, t.load.failed)
	if failed != "" || t.whole() == nil {
		return u.toolCard(gtx, form, gapped(12, u.toolState(tr.T("native.time.hint"), asking, failed)))
	}
	from := t.ask.from
	if t.ask.report == nil {
		from = t.load.from
	}
	return u.toolCard(gtx, form, gapped(10, u.toolBar(from, asking, toolSaves(u, &t.ask, t.load.report != nil)...)),
		layout.Rigid(layout.Spacer{Height: 8}.Layout), layout.Flexed(1, u.toolList(&t.list, u.timeSections())))
}

// timeOptions are what is seldom changed.
func (u *ui) timeOptions() []func(C) D {
	t := &u.network.tools.time
	th, tr := u.th, u.tr
	counts := make([]string, len(timeReadings))
	for i, n := range timeReadings {
		counts[i] = strconv.Itoa(n)
	}
	out := append([]func(C) D{u.toolFieldWide(tr.T("native.tool.portLabel"), &t.port, strconv.Itoa(ntp.Port), 70),
		u.toolSelect(tr.T("native.time.readingsLabel"), &t.readings, 80, counts...)}, u.keyFields(&t.key)...)
	out = append(out, th.Checkbox(&t.strangers, tr.T("native.time.askStrangers")).Layout, th.Checkbox(&t.chain, tr.T("native.time.follow")).Layout)
	if t.nts.Value || t.loading {
		out = append(out, u.toolFieldWide(tr.T("native.time.ntsPortLabel"), &t.ntsPort, strconv.Itoa(ntp.KEPort), 70),
			th.Checkbox(&t.other, tr.T("native.time.otherAuthority")).Layout, th.Checkbox(&t.anyway, tr.T("native.time.anyway")).Layout)
	}
	return out
}

// keyFields are a key's: its kind, and what it is when there is one.
func (u *ui) keyFields(k *timeKey) []func(C) D {
	tr := u.tr
	out := []func(C) D{u.toolSelect(tr.T("native.time.keyLabel"), &k.kind, 120, append([]string{tr.T("native.time.noKey")}, ntp.KeyKinds...)...)}
	if k.kind.Selected > 0 {
		out = append(out, u.toolFieldWide(tr.T("native.time.keyNumber"), &k.id, "1", 70),
			u.toolFieldWide(tr.T("native.time.keySecret"), &k.secret, "", 200))
	}
	return out
}

// loadForm is a load's, or what it is about to send.
func (u *ui) loadForm(gtx C) D {
	t := &u.network.tools.time
	th, tr := u.th, u.tr
	if t.asking != nil {
		return u.loadQuestion(gtx)
	}
	fields := []func(C) D{u.toolSelect(tr.T("native.time.whatLabel"), &t.what, 190, tr.T("native.time.whatTime"), tr.T("native.time.whatSealed"), tr.T("native.time.whatKeys")),
		u.toolFieldWide(tr.T("native.time.rateLabel"), &t.rate, "1000", 90), th.Checkbox(&t.climb, tr.T("native.time.climb")).Layout}
	if !t.climb.Value {
		fields = append(fields, u.toolFieldWide(tr.T("native.time.secondsLabel"), &t.seconds, "10", 70))
	}
	fields = append(fields, toolRunButton(u, &t.load, u.notLoaded(), tr.T("native.time.loadStart"), "zap"))
	return u.rows(gtx, 8, func(gtx C) D { return kit.Flow(gtx, 12, fields...) }, u.sub(tr.T("native.time.loadHint")))
}

// loadQuestion is what is about to leave, and to whom.
func (u *ui) loadQuestion(gtx C) D {
	t := &u.network.tools.time
	th, tr := u.th, u.tr
	l := t.asking
	count := func(n int) string { return counted(n, tr.Locale()) }
	text := tr.T("native.time.loadAsk", "rate", count(l.Rate), "seconds", l.Seconds, "total", count(l.Rate*l.Seconds), "server", u.dnsText(l.Server))
	if l.Climb {
		text = tr.T("native.time.climbAsk", "rate", count(l.Rate), "server", u.dnsText(l.Server))
	}
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return th.Card(gtx, 16, func(gtx C) D {
		return u.rows(gtx, 0,
			func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "triangle-alert", 18, th.C.Warn) }),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Flexed(1, th.Label(14, th.C.Text, text).Wrapped(4).Layout))
			},
			func(gtx C) D {
				return layout.Inset{Top: 12, Bottom: 12}.Layout(gtx, th.Label(13, th.C.TextLight, tr.T("native.time.loadOwn")).Wrapped(4).Layout)
			},
			func(gtx C) D {
				return kit.Flow(gtx, 10, th.Button(&t.confirm, kit.Primary, tr.T("native.time.loadSend")).WithIcon("zap").Layout,
					th.Button(&t.abort, kit.Secondary, tr.T("common.cancel")).Layout)
			})
	})
}

// --- A load's charts ---

// loadLine is one of its curves, by the second.
func (u *ui) loadLine(label string, place int, format func(float64) string, of func(*ntp.Second) float64) line {
	r := u.network.tools.time.load.report
	l := line{label: label, colour: seriesColour(place, u.m.dark()), format: format, points: make([]sample, len(r.Seconds))}
	for i := range r.Seconds {
		v := of(&r.Seconds[i])
		l.points[i] = sample{at: r.At.Add(time.Duration(r.Seconds[i].At) * time.Second), v: &v}
	}
	return l
}

func (u *ui) loadChart(gtx C, st *chartState, lines ...line) D {
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(200)))
	// All of it, however short: a chart follows the last minute otherwise.
	whole := time.Duration(max(len(u.network.tools.time.load.report.Seconds)-1, 5)) * time.Second
	gtx.Constraints = layout.Exact(size)
	u.plotWith(gtx, st, lines, plotSpec{window: whole, style: preset.StyleLine, zero: true, legend: true})
	return D{Size: size}
}

func (u *ui) loadRateChart(gtx C) D {
	count := func(v float64) string { return counted(int(v), u.tr.Locale()) }
	return u.loadChart(gtx, &u.network.tools.time.rateSt,
		u.loadLine(u.tr.T("native.time.loadSent"), 0, count, func(s *ntp.Second) float64 { return float64(s.Sent) }),
		u.loadLine(u.tr.T("native.time.loadAnswered"), 1, count, func(s *ntp.Second) float64 { return float64(s.Answered) }),
		u.loadLine(u.tr.T("native.time.loadLost"), 2, count, func(s *ntp.Second) float64 { return float64(s.Lost()) }))
}

func (u *ui) loadTimesChart(gtx C) D {
	ms := func(v float64) string { return msText(v) + " ms" }
	in := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
	return u.loadChart(gtx, &u.network.tools.time.answersSt,
		u.loadLine("50 %", 0, ms, func(s *ntp.Second) float64 { return in(s.Half) }),
		u.loadLine("95 %", 1, ms, func(s *ntp.Second) float64 { return in(s.Most95) }),
		u.loadLine("99 %", 2, ms, func(s *ntp.Second) float64 { return in(s.Most99) }))
}
