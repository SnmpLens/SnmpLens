package native

import (
	"cmp"
	"context"
	"image"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/finding"
	"SnmpLens/pkg/network"
)

// The traceroute: the way to a host followed as mtr does, round after round, with what is
// concluded of it above what was measured (pkg/network, FollowPath and PathTally). One round
// is the traceroute it was.

// pathEvery are the times from a round to the next, 1 s first chosen, and pathRounds how
// many there are; 0 is until it is stopped.
var (
	pathEvery  = []time.Duration{200 * time.Millisecond, 500 * time.Millisecond, time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, time.Minute}
	pathRounds = []int{0, 1, 10, 30, 100}
)

type tracePage struct {
	init                bool
	target              widget.Editor
	over, every, rounds kit.Select
	names, largest      widget.Bool
	ask                 toolRun[network.PathReport]
	// chosen is the step whose times are drawn, 0 for the last one there is.
	chosen  int
	steps   [network.PathSteps + 1]widget.Clickable
	chartSt chartState
}

func (p *tracePage) ensure() {
	if p.init {
		return
	}
	p.init = true
	for _, ed := range []*widget.Editor{&p.target, &p.ask.port} {
		ed.SingleLine, ed.Submit = true, true
	}
	p.ask.port.SetText("443")
	p.every.Selected, p.names.Value = slices.Index(pathEvery, time.Second), true
}

func (u *ui) traceUpdate(gtx C) {
	p := &u.network.trace
	p.ensure()
	if p.ask.wants(gtx, &p.target, &p.ask.port) && strings.TrimSpace(p.target.Text()) != "" {
		u.startTrace()
	}
	for i := range p.steps {
		if p.steps[i].Clicked(gtx) {
			p.chosen = i
		}
	}
	toolExports(u, gtx, &p.ask, u.pathSections(true), "traceroute")
}

// pathOver is what probes may be made of by the computer they leave from, and the one
// chosen. Nothing is known of a computer that did not say it yet, or that has none.
func (u *ui) pathOver() (offered []string, over string) {
	p := &u.network.trace
	from, _ := u.toolsComputer()
	if offered = from.Path.Over; len(offered) == 0 {
		return nil, network.PathICMP
	}
	p.over.Selected = min(p.over.Selected, len(offered)-1)
	return offered, offered[p.over.Selected]
}

// notTraced says why whoever is here may not follow the way to an address as the form says.
func (u *ui) notTraced(target string) string {
	why := u.notTo(target, true)
	if _, over := u.pathOver(); why == "" && over == network.PathTCP && u.leaves() != fromHere && !u.may(accounts.Operator) {
		return u.say(roleOnly[accounts.Operator])
	}
	return why
}

func (u *ui) startTrace() {
	p := &u.network.trace
	q := network.PathRequest{Target: strings.TrimSpace(p.target.Text()), Rounds: pathRounds[p.rounds.Selected],
		Every: pathEvery[p.every.Selected], Names: p.names.Value}
	if _, q.Over = u.pathOver(); q.Over == network.PathTCP {
		port, ok := u.numberTyped(&p.ask.port, -1, 1, 65535)
		if !ok {
			return
		}
		q.Port = port
	}
	from, _ := u.toolsComputer()
	q.Largest = p.largest.Value && from.Path.Largest
	if why := u.notTraced(q.Target); why != "" {
		u.m.tell(message{text: why}, kit.StateBad)
		return
	}
	p.chosen, p.chartSt = 0, chartState{}
	begin(u, &p.ask, func(ctx context.Context, tools app.NetTools, said func(network.PathReport)) (network.PathReport, error) {
		return u.followed(ctx, tools, q, said)
	})
}

// followed makes a report of what is said of a path. What it had by the time it broke off,
// a server being gone, is worth more than the reason alone.
func (u *ui) followed(ctx context.Context, tools app.NetTools, q network.PathRequest, said func(network.PathReport)) (network.PathReport, error) {
	var mu sync.Mutex
	tally := network.NewPathTally(q)
	err := tools.Path(ctx, q, func(n network.PathNews) {
		mu.Lock()
		defer mu.Unlock()
		tally.Take(n)
		said(tally.Report())
	})
	mu.Lock()
	defer mu.Unlock()
	r := tally.Report()
	if err != nil && ctx.Err() == nil && r.Rounds > 0 {
		u.m.tell(message{key: "native.path.cut", args: []any{"error", u.reason(err)}}, kit.StateBad)
		err = nil
	}
	return r, err
}

func (u *ui) traceView(gtx C) D {
	p := &u.network.trace
	p.ensure()
	th, tr := u.th, u.tr
	target := strings.TrimSpace(p.target.Text())
	offered, over := u.pathOver()
	fields := []func(C) D{u.toolField(tr.T("network.tracerouteTarget"), &p.target, "8.8.8.8")}
	if len(offered) > 1 {
		names := make([]string, len(offered))
		for i, o := range offered {
			names[i] = u.pathOverText(o)
		}
		fields = append(fields, u.toolSelect(tr.T("native.path.over"), &p.over, 130, names...))
	}
	if over == network.PathTCP {
		fields = append(fields, u.toolFieldWide(tr.T("native.tool.portLabel"), &p.ask.port, "443", 70))
	}
	action := toolRunButton(u, &p.ask, u.notTraced(target), tr.T("network.tracerouteRun"), "route")
	if p.ask.cancel == nil && target == "" {
		action = th.Button(&p.ask.run, kit.Primary, tr.T("network.tracerouteRun")).WithIcon("route").Off(true).Layout
	}
	rounds := make([]string, len(pathRounds))
	for i, n := range pathRounds {
		if rounds[i] = strconv.Itoa(n); n == 0 {
			rounds[i] = tr.T("network.pingUntilStopped")
		}
	}
	how := []func(C) D{
		u.toolSelect(tr.T("native.path.every"), &p.every, 90, durations(pathEvery)...),
		u.toolSelect(tr.T("native.path.rounds"), &p.rounds, 130, rounds...),
		th.Checkbox(&p.names, tr.T("native.path.names")).Layout,
	}
	from, _ := u.toolsComputer()
	if from.Path.Largest {
		how = append(how, th.Checkbox(&p.largest, tr.T("native.path.largest")).Layout)
	}
	sends := tr.T("native.path.sends", "count", network.PathSteps, "every", durations(pathEvery)[p.every.Selected])
	if p.largest.Value && from.Path.Largest {
		sends += " " + tr.T("native.path.sendsLargest", "count", network.PathLargestSends)
	}
	return toolView(u, gtx, &p.ask, toolPage{
		fields: append(u.withFrom(fields...), action),
		under: []layout.Widget{func(gtx C) D { return kit.Flow(gtx, 12, how...) },
			th.Label(12, th.C.Muted, sends).Wrapped(3).Layout},
		hint:     tr.T("native.path.hint"),
		sections: u.pathSections(false),
	})
}

func (u *ui) pathOverText(over string) string {
	switch over {
	case network.PathUDP:
		return "UDP"
	case network.PathTCP:
		return "TCP"
	}
	return u.tr.T("native.path.icmp")
}

// pathSections is the report as it is drawn or, written, as it is copied: the steps are
// then a grid like any other, where the page has lines to press.
func (u *ui) pathSections(written bool) []toolSection {
	p := &u.network.trace
	r := p.ask.report
	if r == nil {
		return nil
	}
	tr := u.tr
	verdict := u.verdict(r.Found, func(f finding.Finding) string { return u.pathWords(r, f) })
	if l := r.Largest; l != nil && l.Trying > 0 {
		verdict.note = tr.T("native.path.trying", "octets", counted(l.Trying, tr.Locale()))
	}
	host := u.dnsText(r.Request.Target)
	if r.Address != "" && r.Address != r.Request.Target {
		host += " (" + u.anon.shownAddr(r.Address) + ")"
	}
	way := toolSection{title: tr.T("native.path.way", "host", host)}
	if r.Request.Over == network.PathTCP {
		way.title += ", TCP " + strconv.Itoa(r.Request.Port)
	} else {
		way.title += ", " + strings.ToUpper(r.Request.Over)
	}
	out := []toolSection{verdict}
	switch {
	case len(r.Hops) == 0:
	case written:
		way.head = u.pathHead()
		for i := range r.Hops {
			way.rows = append(way.rows, u.pathCells(r, &r.Hops[i]))
		}
		out = append(out, way)
	default:
		way.chart = func(gtx C) D { return u.pathGrid(gtx, r) }
		way.note = tr.T("native.path.done", "count", r.Rounds)
		out = append(out, way)
		if h := u.pathChosen(r); h != nil && len(h.Times) > 1 && h.Answered > 0 {
			out = append(out, toolSection{title: tr.T("native.path.step", "step", h.Hop, "host", u.pathWho(h, 0)),
				chart: func(gtx C) D { return u.pathChart(gtx, r, h) }, note: tr.T("native.path.lostShaded")})
		}
	}
	if len(r.Changes) > 0 {
		s := toolSection{title: tr.T("native.path.changes"), weights: []float32{1, 0.6, 3, 3},
			head: []string{tr.T("native.path.when"), tr.T("native.path.stepShort"), tr.T("native.path.before"), tr.T("native.path.after")}}
		shown := func(list []string) string {
			out := make([]string, len(list))
			for i, a := range list {
				out[i] = u.anon.shownAddr(a)
			}
			return cmpOr(strings.Join(out, ", "), "-")
		}
		for _, c := range slices.Backward(r.Changes[max(len(r.Changes)-50, 0):]) {
			s.rows = append(s.rows, []string{pathClock(r, c.S), strconv.Itoa(c.Hop), shown(c.From), shown(c.To)})
		}
		out = append(out, s)
	}
	return out
}

func pathClock(r *network.PathReport, s float64) string {
	return r.At.Add(time.Duration(s * float64(time.Second))).Local().Format("15:04:05")
}

// pathChosen is the step whose times are drawn.
func (u *ui) pathChosen(r *network.PathReport) *network.PathHop {
	n := u.network.trace.chosen
	if n < 1 || n > len(r.Hops) {
		n = len(r.Hops)
	}
	if n == 0 {
		return nil
	}
	return &r.Hops[n-1]
}

// pathWho is one of those heard at a step: its name, with its address.
func (u *ui) pathWho(h *network.PathHop, i int) string {
	if i >= len(h.Seen) {
		if h.By != "" {
			return u.tr.T("native.path.refusedBy", "address", u.anon.shownAddr(h.By))
		}
		return u.tr.T("native.path.noAnswer")
	}
	s, address := h.Seen[i], u.anon.shownAddr(h.Seen[i].Address)
	if s.Name == "" {
		return address
	}
	return u.anon.shownHost(s.Name) + " (" + address + ")"
}

func (u *ui) pathHead() []string {
	tr := u.tr
	return []string{"#", tr.T("native.path.who"), tr.T("native.path.lost"), tr.T("native.path.sent"), tr.T("native.path.last"),
		tr.T("native.path.average"), tr.T("native.path.best"), tr.T("native.path.worst"), tr.T("native.path.varies")}
}

var pathWeights = []float32{0.45, 4.6, 1.2, 1.1, 1.1, 1.1, 1.1, 1.1, 1.1}

// pathCells is a step as its line says it.
func (u *ui) pathCells(r *network.PathReport, h *network.PathHop) []string {
	out := []string{strconv.Itoa(h.Hop), u.pathWho(h, 0), "-", strconv.Itoa(h.Sent), "-", "-", "-", "-", "-"}
	for i := 1; i < len(h.Seen); i++ {
		out[1] += ", " + u.pathWho(h, i)
	}
	if h.Sent > 0 {
		out[2] = pathShare(h.Loss())
	}
	if h.Avg > 0 {
		for i, ms := range []float64{h.Last, h.Avg, h.Best, h.Worst, h.Varies} {
			out[4+i] = msText(ms)
		}
	}
	return out
}

// pathShare is a loss: one there is is never written as none, nor one that is not whole as
// all of it.
func pathShare(share float64) string {
	p := math.Round(share*1000) / 10
	if share > 0 {
		p = max(p, 0.1)
	}
	if share < 1 {
		p = min(p, 99.9)
	}
	return strconv.FormatFloat(p, 'f', -1, 64) + " %"
}

// pathLosesFrom is the first step where what is missing is a loss, and not a router that
// limits its answers: 0 when there is none, or when it is not known.
func pathLosesFrom(r *network.PathReport) int {
	for _, f := range r.Found {
		for i := 0; i+1 < len(f.Args); i += 2 {
			if f.Code == "path.loss" && f.Args[i] == "to" || f.Code == "path.lossFirst" && f.Args[i] == "step" {
				n, _ := f.Args[i+1].(int)
				return n
			}
		}
	}
	return 0
}

// pathGrid is the steps, each a line to press.
func (u *ui) pathGrid(gtx C, r *network.PathReport) D {
	th, c := u.th, u.th.C
	p := &u.network.trace
	cells := func(gtx C, draw func(gtx C, i int) D) D {
		out := make([]layout.FlexChild, len(pathWeights))
		for i := range out {
			out[i] = layout.Flexed(pathWeights[i], func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Inset{Left: 4, Right: 6, Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D { return draw(gtx, i) })
			})
		}
		return layout.Flex{}.Layout(gtx, out...)
	}
	head, loses, chosen := u.pathHead(), pathLosesFrom(r), u.pathChosen(r)
	lines := []layout.Widget{func(gtx C) D {
		return cells(gtx, func(gtx C, i int) D { return th.Label(12, c.Muted, head[i]).Layout(gtx) })
	}, th.Rule}
	for i := range r.Hops {
		h := &r.Hops[i]
		click := &p.steps[h.Hop]
		text := u.pathCells(r, h)
		lines = append(lines, func(gtx C) D {
			return click.Layout(gtx, func(gtx C) D {
				return layout.Background{}.Layout(gtx, func(gtx C) D {
					size := gtx.Constraints.Min
					switch {
					case h == chosen:
						kit.Fill(gtx, kit.Mix(c.Accent, c.Bg, 0.12), image.Rectangle{Max: size}, gtx.Dp(4))
					case click.Hovered() || gtx.Focused(click):
						kit.Fill(gtx, kit.Mix(c.Accent, c.Bg, 0.05), image.Rectangle{Max: size}, gtx.Dp(4))
					}
					return D{Size: size}
				}, func(gtx C) D {
					return cells(gtx, func(gtx C, i int) D {
						colour := c.Text
						switch {
						case i == 1:
							return u.pathWhoLines(gtx, h)
						case i == 2 && h.Loss() > 0:
							colour = c.Muted // a router that keeps its answers to itself
							if loses > 0 && h.Hop >= loses || h.Hop == r.End {
								colour = c.Bad
							}
						case i == 0 || h.Answered == 0:
							colour = c.Muted
						}
						return th.Code(12, colour, text[i]).Layout(gtx)
					})
				})
			})
		})
	}
	return u.rows(gtx, 1, lines...)
}

// pathWhoLines are those heard at a step, a line each: several where the network has
// several ways, or had another before.
func (u *ui) pathWhoLines(gtx C, h *network.PathHop) D {
	th, c := u.th, u.th.C
	if len(h.Seen) == 0 {
		return th.Label(12, c.Muted, u.pathWho(h, 0)).Layout(gtx)
	}
	const most = 4
	lines := make([]layout.Widget, 0, most+1)
	for i := range h.Seen[:min(len(h.Seen), most)] {
		colour := c.Text
		if h.Seen[i].Past {
			colour = c.Muted
		}
		lines = append(lines, th.Code(12, colour, u.pathWho(h, i)).Layout)
	}
	if n := len(h.Seen) - most; n > 0 {
		lines = append(lines, th.Label(12, c.Muted, u.tr.T("native.path.more", "count", n)).Layout)
	}
	if h.Refusal != "" {
		lines = append(lines, th.Label(12, c.Bad, u.tr.T("native.path.refusedBy", "address", u.anon.shownAddr(h.By))).Layout)
	}
	return u.rows(gtx, 0, lines...)
}

// pathChart is the round trips of a step.
func (u *ui) pathChart(gtx C, r *network.PathReport, h *network.PathHop) D {
	// What is lost is known later than what came after it.
	times := slices.SortedFunc(slices.Values(h.Times), func(a, b network.PathTime) int { return cmp.Compare(a.S, b.S) })
	l := line{colour: seriesColour(0, u.m.dark()), points: make([]sample, len(times))}
	var lost []time.Time
	for i := range times {
		l.points[i].at = r.At.Add(time.Duration(times[i].S * float64(time.Second)))
		if times[i].Ms >= 0 {
			l.points[i].v = &times[i].Ms
		} else {
			lost = append(lost, l.points[i].at)
		}
	}
	return u.roundTrips(gtx, &u.network.trace.chartSt, l, lost, r.Request.Every, 170)
}

// pathWords is a finding in the window's language.
func (u *ui) pathWords(r *network.PathReport, f finding.Finding) string {
	tr, args, of := u.tr, slices.Clone(f.Args), map[string]any{}
	for i := 0; i+1 < len(args); i += 2 {
		name, _ := args[i].(string)
		of[name] = args[i+1]
		switch v := args[i+1].(type) {
		case string:
			args[i+1] = u.dnsText(v)
		case float64:
			switch name {
			case "at":
				args[i+1] = pathClock(r, v)
			case "ms", "all", "low", "high":
				args[i+1] = msText(v) + " ms"
			case "percent":
				args[i+1] = grouped(v, v, tr.Locale())
			}
		case int:
			// What is counted; a step and a port are names, and how many there are of
			// something decides of its plural.
			if name == "lost" || name == "of" || name == "octets" {
				args[i+1] = counted(v, tr.Locale())
			}
		}
	}
	switch f.Code {
	case "path.reached":
		return tr.T("native.path.found.reached", args...)
	case "path.open":
		return tr.T("native.path.found.open", args...)
	case "path.closed":
		return tr.T("native.path.found.closed", args...)
	case "path.gone":
		return tr.T("native.path.found.gone", args...)
	case "path.refused":
		switch of["why"] {
		case network.PathNoNet:
			return tr.T("native.path.found.refusedNet", args...)
		case network.PathNoHost:
			return tr.T("native.path.found.refusedHost", args...)
		case network.PathFiltered:
			return tr.T("native.path.found.refusedFiltered", args...)
		}
		return tr.T("native.path.found.refusedBarred", args...)
	case "path.silent":
		if r.Request.Over == network.PathTCP {
			return tr.T("native.path.found.silentTcp", append(args, "port", r.Request.Port)...)
		}
		return tr.T("native.path.found.silent", args...)
	case "path.nothing":
		return tr.T("native.path.found.nothing")
	case "path.unsent":
		return tr.T("native.path.found.unsent", args...)
	case "path.other":
		return tr.T("native.path.found.other", args...)
	case "path.loss":
		return tr.T("native.path.found.loss", args...)
	case "path.lossFirst":
		return tr.T("native.path.found.lossFirst", args...)
	case "path.lossOften":
		return tr.T("native.path.found.lossOften", args...)
	case "path.lossHost":
		return tr.T("native.path.found.lossHost", args...)
	case "path.lossSomewhere":
		return tr.T("native.path.found.lossSomewhere", args...)
	case "path.limits":
		return tr.T("native.path.found.limits", args...)
	case "path.slow":
		if of["from"] == 0 {
			return tr.T("native.path.found.slowFirst", args...)
		}
		return tr.T("native.path.found.slow", args...)
	case "path.varies":
		return tr.T("native.path.found.varies", args...)
	case "path.loop":
		return tr.T("native.path.found.loop", args...)
	case "path.changed":
		return tr.T("native.path.found.changed", args...)
	case "path.shared":
		return tr.T("native.path.found.shared", args...)
	case "path.largestWhole":
		return tr.T("native.path.found.largestWhole", args...)
	case "path.largestStep":
		return tr.T("native.path.found.largestStep", args...)
	case "path.largestBy":
		return tr.T("native.path.found.largestBy", args...)
	case "path.largestLess":
		return tr.T("native.path.found.largestLess", args...)
	case "path.largestBlack":
		return tr.T("native.path.found.largestBlack", args...)
	case "path.largestBlackSomewhere":
		return tr.T("native.path.found.largestBlackSomewhere", args...)
	case "path.largestUnknown":
		return tr.T("native.path.found.largestUnknown")
	case "path.largestUnsent":
		return tr.T("native.path.found.largestUnsent", args...)
	}
	return f.Code
}

// pathSaid is what the Assistant is told of it.
func (u *ui) pathSaid(s *screenSaid) {
	r := u.network.trace.ask.report
	if r == nil {
		return
	}
	s.say("followed over %s, %d rounds, of which the host answered %d", r.Request.Over, r.Rounds, r.Reached)
	for _, f := range r.Found {
		s.say("  found: %s %v", f.Code, f.Args)
	}
	for i := range r.Hops {
		h := &r.Hops[i]
		who := "no answer"
		if len(h.Seen) > 0 {
			who = h.Seen[0].Address
			for _, o := range h.Seen[1:] {
				who += ", " + o.Address
			}
		}
		if h.Answered == 0 {
			s.say("  hop %d: %s", h.Hop, who)
			continue
		}
		s.say("  hop %d: %s, %s lost of %d, %s ms on average", h.Hop, who, pathShare(h.Loss()), h.Sent, msText(h.Avg))
	}
}
