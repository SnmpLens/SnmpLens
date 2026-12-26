package native

import (
	"context"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/network"
)

// The traceroute: the routers on the way to a host, each shown as it is found, until the
// host answers, the way ends or it is stopped.
type tracePage struct {
	target    widget.Editor
	run, stop widget.Clickable
	// gen numbers the runs, so that nothing of one is taken for another's.
	gen     int
	running bool
	cancel  context.CancelFunc
	// from is the computer the hops were found from.
	from    int
	hops    []network.TracerouteHop
	table   kit.Table
	version int
}

func (u *ui) traceUpdate(gtx C) {
	p := &u.network.trace
	p.target.SingleLine, p.target.Submit = true, true
	if (submitted(gtx, &p.target) || p.run.Clicked(gtx)) && !p.running {
		u.startTrace()
	}
	if p.stop.Clicked(gtx) && p.cancel != nil {
		p.cancel()
	}
}

func (u *ui) startTrace() {
	p := &u.network.trace
	target := strings.TrimSpace(p.target.Text())
	if target == "" {
		return
	}
	if why := u.notTo(target, true); why != "" {
		u.m.tell(message{text: why}, kit.StateBad)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.gen++
	gen := p.gen
	p.running, p.cancel, p.from, p.hops = true, cancel, u.leaves(), nil
	p.version++
	tools := u.netTools()
	go func() {
		defer cancel()
		err := tools.Trace(ctx, target, func(h network.TracerouteHop) {
			u.m.post(func() {
				if p.gen == gen {
					p.hops = append(p.hops, h)
					p.version++
				}
			})
		})
		u.m.post(func() {
			if p.gen == gen {
				p.running, p.cancel = false, nil
			}
		})
		if err != nil {
			u.m.tell(message{key: "network.tracerouteFailedWith", args: []any{"error", u.reason(err)}}, kit.StateBad)
		}
	}()
}

// traceView is the traceroute's section: the target, the run, and the hops as they come.
func (u *ui) traceView(gtx C) D {
	p := &u.network.trace
	th, tr := u.th, u.tr
	c := th.C
	target := strings.TrimSpace(p.target.Text())
	action := u.toolButton(&p.run, u.notTo(target, true),
		th.Button(&p.run, kit.Primary, tr.T("network.tracerouteRun")).WithIcon("route").Off(target == ""))
	if p.running {
		action = th.Button(&p.stop, kit.Secondary, tr.T("common.stop")).WithIcon("square").Layout
	}
	form := func(gtx C) D {
		return kit.Flow(gtx, 12, u.withFrom(u.toolField(tr.T("network.tracerouteTarget"), &p.target, "8.8.8.8"), action)...)
	}
	var said []func(C) D
	if p.running {
		said = append(said, th.Label(13, c.Muted, tr.T("network.tracerouteRunning")).Layout)
	}
	if p.running || len(p.hops) > 0 {
		said = u.saysFrom(p.from, said...)
	}
	var rest []layout.FlexChild
	if len(said) > 0 {
		rest = append(rest, gapped(12, func(gtx C) D { return kit.Flow(gtx, 14, said...) }))
	}
	if len(p.hops) > 0 {
		rest = append(rest, layout.Rigid(layout.Spacer{Height: 12}.Layout), layout.Flexed(1, u.traceTable))
	}
	return u.toolCard(gtx, form, rest...)
}

func (u *ui) traceTable(gtx C) D {
	p := &u.network.trace
	th, tr := u.th, u.tr
	c := th.C
	hops := p.hops
	text := func(h network.TracerouteHop, col int) string {
		switch col {
		case 0:
			return strconv.Itoa(h.Hop)
		case 1:
			return h.RTT1
		case 2:
			return h.RTT2
		case 3:
			return h.RTT3
		}
		if h.IP == "" {
			return "*"
		}
		return u.anon.shownAddr(h.IP)
	}
	return th.Table(&p.table, kit.TableModel{
		Columns: []kit.TableColumn{
			{Title: tr.T("network.hopNumber"), Width: 50, Mono: true, NoSort: true},
			{Title: tr.T("network.hopRtt1"), Width: 90, Mono: true, NoSort: true},
			{Title: tr.T("network.hopRtt2"), Width: 90, Mono: true, NoSort: true},
			{Title: tr.T("network.hopRtt3"), Width: 90, Mono: true, NoSort: true},
			{Title: tr.T("network.hopIp"), Width: 160, Grow: 1, Mono: true, NoSort: true},
		},
		Rows:    len(hops),
		Version: p.version,
		Key:     func(i int) any { return i },
		Text:    func(i, col int) string { return text(hops[i], col) },
		Cell: func(gtx C, i, col int) D {
			col2 := c.Text
			if hops[i].Timeout {
				col2 = c.Muted
			}
			return th.Code(13, col2, text(hops[i], col)).Layout(gtx)
		},
	}).Layout(gtx)
}
