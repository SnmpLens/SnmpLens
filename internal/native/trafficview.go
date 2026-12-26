package native

import (
	"fmt"
	"image"
	"image/color"
	"strconv"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/traffic"
)

// trafficView is the device and the period, then its ports and what goes
// through each.
func (u *ui) trafficView(gtx C) D {
	p := &u.network.traffic
	th, tr := u.th, u.tr
	c := th.C
	if len(p.targets) == 0 {
		return th.Card(gtx, 28, func(gtx C) D {
			return layout.Center.Layout(gtx, th.Label(14, c.TextLight, tr.T("portmap.noTargets")).Layout)
		})
	}
	gap := layout.Rigid(layout.Spacer{Height: 12}.Layout)
	small := layout.Rigid(layout.Spacer{Height: 8}.Layout)
	parts := []layout.FlexChild{layout.Rigid(u.trafficSetup)}
	if p.failed != "" {
		parts = append(parts, small, layout.Rigid(u.note(p.failed, true)))
	}
	if p.now == nil {
		if p.failed == "" && !p.on {
			parts = append(parts, gap, layout.Rigid(func(gtx C) D {
				return th.Card(gtx, 28, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(th.Label(14, c.TextLight, tr.T("native.traffic.empty")).Wrapped(2).Layout),
						layout.Rigid(layout.Spacer{Height: 6}.Layout),
						layout.Rigid(th.Label(12, c.Muted, tr.T("native.traffic.emptyHint")).Wrapped(3).Layout),
					)
				})
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
	}
	if len(p.now.Ports) == 0 {
		parts = append(parts, small, layout.Rigid(u.note(tr.T("native.traffic.noPorts"), false)))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
	}
	if p.now.More {
		parts = append(parts, small, layout.Rigid(u.note(tr.T("native.traffic.more", "max", len(p.now.Ports)), false)))
	}
	if p.tooFast() {
		parts = append(parts, small, layout.Rigid(u.note(tr.T("native.traffic.tooFast"), true)))
	}
	parts = append(parts, gap, layout.Rigid(u.trafficToolbar), small, layout.Flexed(1, u.trafficTable))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
}

func (u *ui) trafficSetup(gtx C) D {
	p := &u.network.traffic
	th, tr := u.th, u.tr
	names := make([]string, len(p.targets))
	for i, t := range p.targets {
		names[i] = u.anon.shownTarget(p.labels, t)
	}
	run := th.Button(&p.run, kit.Primary, tr.T("common.start")).WithIcon("play")
	if p.on {
		run = th.Button(&p.run, kit.Secondary, tr.T("common.stop")).WithIcon("square")
	}
	return th.Card(gtx, 14, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return kit.Flow(gtx, 14,
			u.toolSelect(tr.T("native.traffic.device"), &p.device, 220, names...),
			u.toolSelect(tr.T("native.traffic.every"), &p.every, 90, durations(trafficPeriods)...),
			run.Layout,
			func(gtx C) D {
				if !p.reading || p.now != nil {
					return D{}
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "loader-circle", 14, th.C.Muted) }),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(th.Label(13, th.C.Muted, tr.T("common.loading")).Layout),
				)
			},
		)
	})
}

// trafficToolbar says what was read and when, narrows the table, and offers to
// go on watching the ports ticked.
func (u *ui) trafficToolbar(gtx C) D {
	p := &u.network.traffic
	th, tr := u.th, u.tr
	c := th.C
	said := tr.T("native.traffic.read", "ports", len(p.now.Ports), "time", p.now.At.Local().Format("15:04:05"))
	keep := tr.T("native.traffic.watch")
	if n := len(p.ticked); n > 0 {
		keep = tr.T("native.traffic.watchCount", "count", n)
	}
	parts := []func(C) D{
		th.Label(13, c.Text, said).Bold().Layout,
		func(gtx C) D {
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(240), gtx.Dp(240)
			return th.Field(&p.table.Search, tr.T("native.traffic.filter")).WithIcon("search").Layout(gtx)
		},
		th.Checkbox(&p.upOnly, tr.T("native.traffic.upOnly")).Layout,
		u.forRole(&p.keep, accounts.Operator, th.Button(&p.keep, kit.Secondary, keep).WithIcon("activity").Smaller().Off(len(p.ticked) == 0)),
	}
	if len(p.ticked) > 0 {
		parts = append(parts, th.Button(&p.untick, kit.Tertiary, tr.T("native.traffic.untick")).Smaller().Layout)
	}
	parts = append(parts, th.Button(&p.csv, kit.Tertiary, "CSV").WithIcon("download").Smaller().Layout)
	if p.on && !anyRate(p.rates) {
		parts = append(parts, th.Label(12, c.Muted, tr.T("native.traffic.waiting")).Layout)
	}
	return kit.Flow(gtx, 14, parts...)
}

func anyRate(rates []traffic.Rate) bool {
	for _, r := range rates {
		if r.In.Bits != nil || r.Out.Bits != nil {
			return true
		}
	}
	return false
}

// useColour is what a share of the speed is drawn in, and whether it is marked.
func (u *ui) useColour(use float64) (color.NRGBA, bool) {
	switch {
	case use >= fullFrom:
		return u.th.C.Bad, true
	case use >= busyFrom:
		return u.th.C.Warn, true
	}
	return u.th.C.Accent, false
}

// useBar is a bar as long as a share.
func (u *ui) useBar(gtx C, size image.Point, use float64, col color.NRGBA) D {
	kit.Fill(gtx, u.th.C.Border, image.Rectangle{Max: size}, size.Y/2)
	if w := int(float64(size.X) * min(max(use, 0), 100) / 100); w > 0 {
		kit.Fill(gtx, col, image.Rectangle{Max: image.Pt(max(w, size.Y), size.Y)}, size.Y/2)
	}
	return D{Size: size}
}

// useCell is a share of the port's speed: a bar as long as it is, and the
// figure, marked from 70 and 90 %.
func (u *ui) useCell(gtx C, use *float64, fg color.NRGBA) D {
	if use == nil {
		return u.th.Label(13, u.th.C.Muted, "—").Layout(gtx)
	}
	col, marked := u.useColour(*use)
	label := u.th.Label(13, fg, percent(*use))
	if marked {
		label = u.th.Label(13, col, percent(*use)).Bold()
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return u.useBar(gtx, image.Pt(gtx.Dp(54), gtx.Dp(5)), *use, col) }),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(label.Layout),
	)
}

// The table's columns.
const (
	trafficTick = iota
	trafficPort
	trafficAlias
	trafficState
	trafficSpeed
	trafficIn
	trafficInUse
	trafficOut
	trafficOutUse
	trafficInErrors
	trafficOutErrors
)

func (u *ui) trafficTable(gtx C) D {
	p := &u.network.traffic
	th, tr := u.th, u.tr
	c := th.C
	rows := p.shown
	states := []string{tr.T("native.traffic.up"), tr.T("native.traffic.down"), tr.T("native.traffic.off")}
	bits := inUnit("bit/s")
	figure := func(v *float64, write func(float64) string) string {
		if v == nil {
			return "—"
		}
		return write(*v)
	}
	number := func(r traffic.Rate, col int) *float64 {
		switch col {
		case trafficSpeed:
			if r.Speed > 0 {
				return &r.Speed
			}
		case trafficIn:
			return r.In.Bits
		case trafficInUse:
			return r.In.Use
		case trafficOut:
			return r.Out.Bits
		case trafficOutUse:
			return r.Out.Use
		case trafficInErrors:
			return r.In.Errors
		case trafficOutErrors:
			return r.Out.Errors
		}
		return nil
	}
	text := func(r traffic.Rate, col int) string {
		switch col {
		case trafficTick:
			return ""
		case trafficPort:
			return r.Name
		case trafficAlias:
			return u.anon.shownText(r.Alias)
		case trafficState:
			return states[stateOfPort(r.Port)]
		case trafficSpeed, trafficIn, trafficOut:
			return figure(number(r, col), bits)
		}
		return figure(number(r, col), percent)
	}
	m := kit.TableModel{
		Columns: []kit.TableColumn{
			{Title: "", Width: 36, NoSort: true},
			{Title: tr.T("native.traffic.port"), Width: 120, Grow: 1},
			{Title: tr.T("native.traffic.alias"), Width: 120, Grow: 2},
			{Title: tr.T("native.traffic.state"), Width: 85},
			{Title: tr.T("native.traffic.speed"), Width: 90, End: true},
			{Title: tr.T("native.traffic.in"), Width: 100, End: true},
			{Title: tr.T("native.traffic.inUse"), Width: 140},
			{Title: tr.T("native.traffic.out"), Width: 100, End: true},
			{Title: tr.T("native.traffic.outUse"), Width: 140},
			{Title: tr.T("native.traffic.inErrors"), Width: 95, End: true},
			{Title: tr.T("native.traffic.outErrors"), Width: 95, End: true},
		},
		Rows:    len(rows),
		Version: p.version,
		Key:     func(i int) any { return portKey(rows[i].Port) },
		Text:    func(i, col int) string { return text(rows[i], col) },
		SortKey: func(i, col int) string {
			if col == trafficPort {
				return fmt.Sprintf("%010d", rows[i].Index)
			}
			if col < trafficSpeed {
				return text(rows[i], col)
			}
			if v := number(rows[i], col); v != nil {
				return fmt.Sprintf("%030.6f", *v)
			}
			return "" // unknown comes last when the largest are asked for
		},
		Cell: func(gtx C, i, col int) D {
			r := rows[i]
			fg := c.Text
			if !r.Up {
				fg = c.Muted
			}
			switch col {
			case trafficTick:
				k := portKey(r.Port)
				return u.checkBox(gtx, clickOf(p.ticks, k), p.ticked[k])
			case trafficPort:
				return th.Label(13, fg, r.Name).Bold().Layout(gtx)
			case trafficState:
				state := kit.StateUnknown
				if r.Up {
					state = kit.StateGood
				}
				return th.Stated(gtx, state, text(r, col), 13)
			case trafficInUse:
				return u.useCell(gtx, r.In.Use, fg)
			case trafficOutUse:
				return u.useCell(gtx, r.Out.Use, fg)
			case trafficInErrors, trafficOutErrors:
				if v := number(r, col); v != nil && *v >= 1 {
					return th.Label(13, c.Bad, text(r, col)).Bold().Layout(gtx)
				}
			}
			return th.Label(13, fg, text(r, col)).Layout(gtx)
		},
	}
	return th.Table(&p.table, m).Layout(gtx)
}

// watchHere says that the dialog is open, in this window and on what is shown of it.
func (u *ui) watchHere() bool {
	w := u.network.traffic.watch
	if w == nil || w.aside && u.aside.open {
		return false
	}
	v := u.network.view.Selected
	return tabs[u.tab.Selected].id == tabNetwork && (v == netTraffic || v == netTopology)
}

// watchView draws the dialog that makes a session of the ports ticked.
func (u *ui) watchView(gtx C) {
	p := &u.network.traffic
	d := p.watch
	if d == nil {
		return
	}
	th, tr := u.th, u.tr
	c := th.C
	field := func(ed *widget.Editor, w unit.Dp) layout.Widget {
		return func(gtx C) D {
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(w), gtx.Dp(w)
			return th.Field(ed, "").Layout(gtx)
		}
	}
	said := func(s string) layout.Widget { return th.Label(13, c.TextLight, s).Layout }
	values, _ := u.watchValues(d)
	port, longest := d.cannotFollow()
	gap := layout.Rigid(layout.Spacer{Height: 12}.Layout)
	th.Dialog(&d.dlg, tr.T("native.traffic.watchCount", "count", len(d.ports))).WithIcon("activity").Wide(620).Fitted().Layout(gtx,
		func(gtx C) D {
			rows := []layout.FlexChild{
				layout.Rigid(th.Label(13, c.TextLight, tr.T("native.traffic.watchHint")).Wrapped(3).Layout), gap,
				layout.Rigid(func(gtx C) D {
					line := []func(C) D{said(tr.T("native.traffic.limitUse")), field(&d.use, 64), said(tr.T("native.traffic.ofSpeed"))}
					// What none of the ports counts is not asked about.
					if d.counts(func(p traffic.Port) string { return p.ErrorsFormula(false) }) {
						line = append(line, said(tr.T("native.traffic.limitErrors")), field(&d.errors, 64), said(tr.T("native.traffic.ofErrors")))
					}
					if d.counts(func(p traffic.Port) string { return p.DroppedFormula(false) + p.DroppedFormula(true) }) {
						line = append(line, said(tr.T("native.traffic.limitDropped")), field(&d.dropped, 64), said(tr.T("native.traffic.ofDropped")))
					}
					return kit.Flow(gtx, 8, append(line, said(tr.T("native.traffic.for")), field(&d.forSeconds, 64), said("s"))...)
				}), gap,
				layout.Rigid(func(gtx C) D {
					return kit.Flow(gtx, 14, u.toolSelect(tr.T("native.traffic.every"), &d.every, 90, durations(watchPeriods)...),
						th.Label(12, c.Muted, tr.T("native.traffic.cost", "objects", objectsRead(values))).Layout)
				}),
			}
			if port != nil {
				why := tr.T("native.traffic.followsNot", "port", port.Name)
				if longest > 0 {
					why = tr.T("native.traffic.follows", "port", port.Name, "max", strconv.Itoa(int(longest/time.Second))+" s")
				}
				rows = append(rows, layout.Rigid(layout.Spacer{Height: 8}.Layout), layout.Rigid(u.note(why, true)))
			}
			return layout.UniformInset(16).Layout(gtx, func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...) })
		},
		func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(th.Button(&d.cancel, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(&d.save, kit.Primary, tr.T("common.start")).WithIcon("play").Off(port != nil).Layout),
			)
		})
}
