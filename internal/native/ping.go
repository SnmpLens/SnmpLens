package native

import (
	"context"
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/network"
	"SnmpLens/pkg/preset"
)

// The ping sends ICMP echoes, or times TCP connections to a port when ICMP
// is filtered, and shows each echo as its fate is known: a count of them or
// until stopped, at an interval, each waiting its timeout, of a size and
// with DF set for an MTU test (pkg/network). The webview's ping is a count
// and the statistics at the end; the rest is this window's.

// pingCounts are how many echoes a ping sends; 0 is until it is stopped.
var pingCounts = []int{4, 8, 16, 32, 100, 0}

// pingIntervals are the times from one echo to the next, 1 s first chosen.
var pingIntervals = []time.Duration{200 * time.Millisecond, 500 * time.Millisecond, time.Second, 2 * time.Second, 5 * time.Second}

// pingTimeouts are how long an echo waits, 2 s first chosen.
var pingTimeouts = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second}

// The modes, in the order the form offers them.
const (
	pingICMP = iota
	pingTCP
)

// pingRowsKept is how many replies the table keeps: a ping until stopped
// runs for hours, and the statistics count every reply all the same.
const pingRowsKept = 1000

// defaultPingPort is SSH, which a managed device and a server both answer.
const defaultPingPort = "22"

// pingPage is the ping's form, its run and what it has said.
type pingPage struct {
	init               bool
	target, port, size widget.Editor
	mode, count        kit.Select
	interval, timeout  kit.Select
	df                 widget.Bool
	run, stop          widget.Clickable
	gen                int
	running            bool
	cancel             context.CancelFunc
	// from is the computer the replies came to, and target0 what was pinged.
	from    int
	target0 string
	tcp     bool
	tally   network.PingTally
	replies []network.PingReply
	hidden  int
	table   kit.Table
	version int
	// began and every say when each echo left, for the chart.
	began   time.Time
	every   time.Duration
	chartSt chartState
	// biggest is the search of the largest echo that goes through, to sized.
	biggest toolRun[network.PathLargest]
	sized   string
}

func (p *pingPage) ensure() {
	if p.init {
		return
	}
	p.init = true
	for _, ed := range []*widget.Editor{&p.target, &p.port, &p.size} {
		ed.SingleLine, ed.Submit = true, true
	}
	p.port.SetText(defaultPingPort)
	p.size.SetText(strconv.Itoa(network.DefaultPingSize))
	p.interval.Selected, p.timeout.Selected = 2, 2
	p.table.Follow(true)
}

func (u *ui) pingUpdate(gtx C) {
	p := &u.network.ping
	p.ensure()
	if (submitted(gtx, &p.target, &p.port, &p.size) || p.run.Clicked(gtx)) && !p.running && strings.TrimSpace(p.target.Text()) != "" {
		u.startPing()
	}
	if p.stop.Clicked(gtx) && p.cancel != nil {
		p.cancel()
	}
	if p.biggest.wants(gtx) {
		u.findPingSize()
	}
}

// findPingSize looks for the largest echo that gets to the host without being cut in pieces.
func (u *ui) findPingSize() {
	p := &u.network.ping
	target := strings.TrimSpace(p.target.Text())
	if target == "" || p.biggest.cancel != nil {
		return
	}
	if why := u.notTo(target, false); why != "" {
		u.m.tell(message{text: why}, kit.StateBad)
		return
	}
	p.sized = target
	begin(u, &p.biggest, func(ctx context.Context, tools app.NetTools, said func(network.PathLargest)) (network.PathLargest, error) {
		return tools.Largest(ctx, target, said)
	})
}

// pingSizeLine is where that search is, and what came of it: nil when there is nothing to say.
func (u *ui) pingSizeLine() layout.Widget {
	p := &u.network.ping
	th, tr := u.th, u.tr
	l := p.biggest.report
	switch {
	case p.biggest.failed != "":
		return th.Label(13, th.C.Bad, tr.T("native.tool.failed", "error", u.anon.shownSaid(p.biggest.failed))).Wrapped(3).Layout
	case l != nil && l.Trying > 0 && p.biggest.cancel != nil:
		return th.Label(13, th.C.Muted, tr.T("native.path.trying", "octets", counted(l.Trying, tr.Locale()))).Layout
	case p.biggest.cancel != nil:
		return th.Label(13, th.C.Muted, tr.T("native.tool.asking")).Layout
	case l == nil || l.Trying > 0 || l.Octets == 0 && !l.Unknown && l.Err == "":
		return nil // stopped before it knew
	}
	f := l.Finding()
	text := u.dnsText(p.sized) + " – " + u.pathWords(&network.PathReport{}, f)
	if n := l.Data(strings.Contains(l.By, ":")); l.Octets > 0 {
		text += " " + tr.T("native.path.sizeData", "octets", counted(n, tr.Locale()))
	}
	return func(gtx C) D { return u.foundLine(gtx, toolFound{gradeOf(f.Grade), text}) }
}

// pingOptions reads the form, or says what in it cannot be sent.
func (u *ui) pingOptions() (network.PingOptions, bool) {
	p := &u.network.ping
	o := network.PingOptions{
		Target:   strings.TrimSpace(p.target.Text()),
		Count:    pingCounts[p.count.Selected],
		Interval: pingIntervals[p.interval.Selected],
		Timeout:  pingTimeouts[p.timeout.Selected],
	}
	if p.mode.Selected == pingTCP {
		port, err := strconv.Atoi(strings.TrimSpace(p.port.Text()))
		if err != nil || port < 1 || port > 65535 {
			u.m.tell(message{key: "network.pingBadPort"}, kit.StateBad)
			return o, false
		}
		o.Port = port
		return o, true
	}
	size, err := strconv.Atoi(strings.TrimSpace(p.size.Text()))
	if err != nil || size < network.MinPingSize || size > network.MaxPingSize {
		u.m.tell(message{key: "network.pingBadSize", args: []any{"min", network.MinPingSize, "max", network.MaxPingSize}}, kit.StateBad)
		return o, false
	}
	o.Size = size
	from, _ := u.toolsComputer()
	o.DontFragment = p.df.Value && from.DontFragment
	return o, true
}

// notPinged says why whoever is here may not ping an address the way the form says.
func (u *ui) notPinged(target string) string {
	why := u.notTo(target, false)
	if why == "" && u.network.ping.mode.Selected == pingTCP && u.leaves() != fromHere && !u.may(accounts.Operator) {
		return u.say(roleOnly[accounts.Operator])
	}
	return why
}

// startPing pings as the form says. Each reply comes back through the frame,
// in the order it was given; one of an earlier ping is not taken for this
// one's.
func (u *ui) startPing() {
	p := &u.network.ping
	o, ok := u.pingOptions()
	if !ok {
		return
	}
	if why := u.notPinged(o.Target); why != "" {
		u.m.tell(message{text: why}, kit.StateBad)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.gen++
	gen := p.gen
	p.running, p.cancel, p.from, p.target0, p.tcp = true, cancel, u.leaves(), o.Target, o.Port > 0
	p.tally, p.replies, p.hidden = network.PingTally{}, nil, 0
	p.began, p.every, p.chartSt = time.Now(), o.Interval, chartState{}
	p.version++
	tools := u.netTools()
	go func() {
		defer cancel()
		err := tools.Ping(ctx, o, func(r network.PingReply) {
			u.m.post(func() {
				if p.gen == gen {
					p.add(r)
				}
			})
		})
		if err != nil {
			u.m.tell(message{key: "network.pingFailedWith", args: []any{"error", u.anon.shownSaid(u.reason(err))}}, kit.StateBad)
		}
		u.m.post(func() {
			if p.gen == gen {
				p.running, p.cancel = false, nil
				p.version++
			}
		})
	}()
}

// add counts a reply and lists it in its echo's place: a loss is said when
// its timeout passes, after a later echo may have been answered.
func (p *pingPage) add(r network.PingReply) {
	p.tally.Add(r)
	i := len(p.replies)
	for i > 0 && p.replies[i-1].Seq > r.Seq {
		i--
	}
	p.replies = slices.Insert(p.replies, i, r)
	if n := len(p.replies) - pingRowsKept; n > 0 {
		p.replies = slices.Delete(p.replies, 0, n)
		p.hidden += n
	}
	p.version++
}

// pingView is the ping's section: the form, then the statistics and every
// echo once the ping has begun.
func (u *ui) pingView(gtx C) D {
	p := &u.network.ping
	th, tr := u.th, u.tr
	c := th.C
	form := []layout.FlexChild{layout.Rigid(u.pingFirstRow), gapped(10, u.pingSecondRow)}
	if line := u.pingSizeLine(); line != nil {
		form = append(form, gapped(10, line))
	}
	parts := []layout.FlexChild{layout.Rigid(func(gtx C) D {
		return th.Card(gtx, 14, func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, form...) })
	})}
	if !p.running && len(p.replies) == 0 && p.hidden == 0 {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
	}
	stats := p.tally.Result(p.target0)
	parts = append(parts, layout.Rigid(layout.Spacer{Height: 12}.Layout), layout.Rigid(func(gtx C) D {
		return th.Card(gtx, 12, func(gtx C) D { return u.pingStats(gtx, stats) })
	}))
	if p.hidden > 0 {
		parts = append(parts, layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Rigid(th.Label(12, c.Muted, tr.T("network.pingOlderHidden", "count", p.hidden)).Wrapped(2).Layout))
	}
	if len(p.replies) > 1 && p.tally.Result("").Received > 0 && gtx.Constraints.Max.Y > gtx.Dp(480) {
		parts = append(parts, layout.Rigid(layout.Spacer{Height: 12}.Layout), layout.Rigid(u.pingChart))
	}
	if len(p.replies) > 0 {
		parts = append(parts, layout.Rigid(layout.Spacer{Height: 12}.Layout), layout.Flexed(1, u.pingTable))
	} else {
		parts = append(parts, layout.Rigid(func(gtx C) D {
			return layout.UniformInset(10).Layout(gtx, th.Label(13, c.Muted, tr.T("network.pingRunning")).Layout)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
}

// pingFirstRow is what is pinged and how many times, and Ping or Stop.
func (u *ui) pingFirstRow(gtx C) D {
	p := &u.network.ping
	th, tr := u.th, u.tr
	counts := make([]string, len(pingCounts))
	for i, n := range pingCounts {
		counts[i] = strconv.Itoa(n)
		if n == 0 {
			counts[i] = tr.T("network.pingUntilStopped")
		}
	}
	target := strings.TrimSpace(p.target.Text())
	action := u.toolButton(&p.run, u.notPinged(target),
		th.Button(&p.run, kit.Primary, tr.T("network.pingRun")).WithIcon("activity").Off(target == ""))
	if p.running {
		action = th.Button(&p.stop, kit.Secondary, tr.T("common.stop")).WithIcon("square").Layout
	}
	items := []func(C) D{
		u.toolField(tr.T("network.pingTarget"), &p.target, "192.168.1.1"),
		u.toolSelect(tr.T("network.pingMode"), &p.mode, 150, tr.T("network.pingModeIcmp"), tr.T("network.pingModeTcp")),
	}
	if p.mode.Selected == pingTCP {
		items = append(items, u.toolFieldWide(tr.T("network.pingPort"), &p.port, defaultPingPort, 70))
	}
	items = append(items, u.toolSelect(tr.T("network.pingCount"), &p.count, 120, counts...), action)
	return kit.Flow(gtx, 12, u.withFrom(items...)...)
}

// pingSecondRow is how the echoes are sent: the interval, the timeout and,
// for ICMP, the size and DF.
func (u *ui) pingSecondRow(gtx C) D {
	p := &u.network.ping
	th, tr := u.th, u.tr
	items := []func(C) D{
		u.toolSelect(tr.T("network.pingInterval"), &p.interval, 90, durations(pingIntervals)...),
		u.toolSelect(tr.T("network.pingTimeout"), &p.timeout, 90, durations(pingTimeouts)...),
	}
	if p.mode.Selected == pingICMP {
		items = append(items, u.toolFieldWide(tr.T("network.pingSize"), &p.size, strconv.Itoa(network.DefaultPingSize), 80))
		if from, _ := u.toolsComputer(); from.DontFragment {
			items = append(items, th.Checkbox(&p.df, tr.T("network.pingDontFragment")).Layout)
		}
		if from, _ := u.toolsComputer(); from.Path.Largest {
			find := u.toolButton(&p.biggest.run, u.notTo(strings.TrimSpace(p.target.Text()), false),
				th.Button(&p.biggest.run, kit.Tertiary, tr.T("native.path.findSize")).WithIcon("search").Off(strings.TrimSpace(p.target.Text()) == ""))
			if p.biggest.cancel != nil {
				find = th.Button(&p.biggest.stop, kit.Tertiary, tr.T("common.stop")).WithIcon("square").Layout
			}
			items = append(items, find)
		}
	}
	return kit.Flow(gtx, 12, items...)
}

// pingChart is the round trips of the echoes the table keeps, what was lost shaded.
func (u *ui) pingChart(gtx C) D {
	p := &u.network.ping
	l := line{colour: seriesColour(0, u.m.dark()), points: make([]sample, len(p.replies))}
	var lost []time.Time
	for i := range p.replies {
		r := &p.replies[i]
		l.points[i].at = p.began.Add(time.Duration(r.Seq-1) * p.every)
		if r.Answered() {
			l.points[i].v = &r.RttMs
		} else {
			lost = append(lost, l.points[i].at)
		}
	}
	return u.th.Card(gtx, 10, func(gtx C) D { return u.roundTrips(gtx, &p.chartSt, l, lost, p.every, 120) })
}

// roundTrips draws what a host's answers took, one every so often, what was lost shaded.
func (u *ui) roundTrips(gtx C, st *chartState, l line, lost []time.Time, every time.Duration, height unit.Dp) D {
	l.label = u.tr.T("native.path.roundTrip")
	l.format = func(v float64) string { return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64) + " ms" }
	half := every / 2
	var shaded [][2]time.Time
	for _, t := range lost {
		if n := len(shaded); n > 0 && !shaded[n-1][1].Before(t.Add(-half-every/10)) {
			shaded[n-1][1] = t.Add(half)
		} else {
			shaded = append(shaded, [2]time.Time{t.Add(-half), t.Add(half)})
		}
	}
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(height))
	gtx.Constraints = layout.Exact(size)
	whole := max(l.points[len(l.points)-1].at.Sub(l.points[0].at), 5*time.Second)
	u.plotWith(gtx, st, []line{l}, plotSpec{window: whole, style: preset.StyleLine, zero: true, outages: shaded})
	return D{Size: size}
}

// durations writes each as the form shows it: 500 ms, 2 s.
func durations(ds []time.Duration) []string {
	out := make([]string, len(ds))
	for i, d := range ds {
		if d < time.Second {
			out[i] = strconv.FormatInt(d.Milliseconds(), 10) + " ms"
		} else {
			out[i] = strconv.Itoa(int(d/time.Second)) + " s"
		}
	}
	return out
}

// pingTable is every echo kept, in the order they were sent, following the
// newest unless the list was scrolled away from it.
func (u *ui) pingTable(gtx C) D {
	p := &u.network.ping
	th, tr := u.th, u.tr
	c := th.C
	rows := p.replies
	cols := []kit.TableColumn{
		{Title: "#", Width: 60, Mono: true, NoSort: true},
		{Title: tr.T("network.pingStatus"), Width: 220, NoSort: true},
		{Title: tr.T("network.pingTime"), Width: 100, Mono: true, NoSort: true},
	}
	if !p.tcp {
		cols = append(cols,
			kit.TableColumn{Title: tr.T("network.pingTtl"), Width: 60, Mono: true, NoSort: true},
			kit.TableColumn{Title: tr.T("network.pingBytes"), Width: 70, Mono: true, NoSort: true})
	}
	cols = append(cols, kit.TableColumn{Title: tr.T("network.pingFrom"), Width: 160, Grow: 1, Mono: true, NoSort: true})
	text := func(r network.PingReply, col int) string {
		if p.tcp && col >= 3 {
			col += 2
		}
		switch col {
		case 0:
			return strconv.Itoa(r.Seq)
		case 1:
			return u.pingStatus(r, p.tcp)
		case 2:
			if r.Answered() {
				return msText(r.RttMs) + " ms"
			}
		case 3:
			if r.TTL > 0 {
				return strconv.Itoa(r.TTL)
			}
		case 4:
			if r.Bytes > 0 {
				return strconv.Itoa(r.Bytes)
			}
		case 5:
			if r.From != "" {
				return u.anon.shownAddr(r.From)
			}
		}
		return "-"
	}
	m := kit.TableModel{
		Columns: cols,
		Rows:    len(rows),
		Version: p.version,
		Key:     func(i int) any { return rows[i].Seq },
		Text:    func(i, col int) string { return text(rows[i], col) },
		Tint: func(i int) (color.NRGBA, bool) {
			switch rows[i].Status {
			case network.PingLost, network.PingFailed:
				return kit.Mix(c.Bad, c.Bg, 0.1), true
			case network.PingRefused:
				return kit.Mix(c.Warn, c.Bg, 0.1), true
			}
			return color.NRGBA{}, false
		},
	}
	return th.Table(&p.table, m).Layout(gtx)
}

// pingStatus says what became of an echo.
func (u *ui) pingStatus(r network.PingReply, tcp bool) string {
	tr := u.tr
	switch r.Status {
	case network.PingAnswered:
		if tcp {
			return tr.T("network.pingOpen")
		}
		return tr.T("network.pingAnswered")
	case network.PingRefused:
		return tr.T("network.pingRefused")
	case network.PingLost:
		return tr.T("network.pingLost")
	}
	if r.TooBig {
		return tr.T("network.pingTooBig")
	}
	return tr.T("network.pingNotSent", "error", r.Err)
}

// msText is a round trip as ping writes it: three decimals below a
// millisecond, two above.
func msText(ms float64) string {
	if ms < 1 {
		return strconv.FormatFloat(ms, 'f', 3, 64)
	}
	return strconv.FormatFloat(ms, 'f', 2, 64)
}

// toolSelect is a .form-group of the tools: its label beside a list.
func (u *ui) toolSelect(label string, s *kit.Select, width unit.Dp, options ...string) func(C) D {
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(u.th.Label(13, u.th.C.TextLight, label).Layout),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(u.th.Select(s, options...).Wide(width).Layout),
		)
	}
}
