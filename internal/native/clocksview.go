package native

import (
	"image"
	"image/color"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/clocks"
	"SnmpLens/pkg/layers"
)

// clocksView is the clock that dates the events, when it is watched, over those of the
// devices.
func (u *ui) clocksView(gtx C) D {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(u.timeWatchView), layout.Flexed(1, u.clocksOfDevices))
}

// clocksOfDevices is the devices to read, how far each is, and what time they say it is.
func (u *ui) clocksOfDevices(gtx C) D {
	p := &u.network.clocks
	th, tr := u.th, u.tr
	if len(p.targets) == 0 {
		return th.Card(gtx, 28, func(gtx C) D {
			return layout.Center.Layout(gtx, th.Label(14, th.C.TextLight, tr.T("portmap.noTargets")).Layout)
		})
	}
	gap := layout.Rigid(layout.Spacer{Height: 12}.Layout)
	small := layout.Rigid(layout.Spacer{Height: 8}.Layout)
	parts := []layout.FlexChild{layout.Rigid(func(gtx C) D {
		return p.setup(gtx, u, tr.T("native.routes.devices"), tr.T("native.clocks.read"), tr.T("native.clocks.reading", "devices", p.left))
	})}
	if len(p.devices) == 0 {
		parts = append(parts, gap, layout.Rigid(func(gtx C) D {
			return u.nothingRead(gtx, tr.T("native.clocks.empty"), tr.T("native.clocks.emptyHint"))
		}))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
	}
	for _, n := range u.clocksNotes() {
		parts = append(parts, small, layout.Rigid(n))
	}
	parts = append(parts, gap, layout.Rigid(u.clocksToolbar), small, layout.Flexed(1, u.clocksBody))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
}

// clocksNotes say whose clock is wrong when it is this computer's, then what is
// missing: a device that gives no time has not failed.
func (u *ui) clocksNotes() []layout.Widget {
	p := &u.network.clocks
	tr := u.tr
	out := u.referenceNotes()
	if f := p.found; f.mine {
		by := duration(float64(f.by.Round(time.Second)) / float64(10*time.Millisecond))
		text := tr.T("native.clocks.mineBehind", "count", f.of, "by", by)
		if f.by < 0 {
			text = tr.T("native.clocks.mineAhead", "count", f.of, "by", by)
		}
		out = append(out, u.note(text, true))
	}
	out = append(out, p.failures(u)...)
	none, nowhere := p.without()
	if len(none) > 0 {
		out = append(out, u.note(tr.T("native.clocks.none", "count", len(none), "devices", u.deviceNames(p.labels, none)), false))
	}
	if len(nowhere) > 0 {
		out = append(out, u.note(tr.T("native.clocks.nowhere", "count", len(nowhere), "devices", u.deviceNames(p.labels, nowhere)), false))
	}
	return out
}

// referenceNotes say how far this computer is from the server the devices are compared
// with, or that there is none to compare them with.
func (u *ui) referenceNotes() []layout.Widget {
	p := &u.network.clocks
	r, tr := &p.reference, u.tr
	switch {
	case r.server == "":
		return nil
	case r.failed != "":
		return []layout.Widget{u.note(tr.T("native.clocks.referenceFailed", "server", u.dnsText(r.server), "error", r.failed), true)}
	case r.best == nil:
		return []layout.Widget{u.note(tr.T("native.clocks.referenceAsked", "server", u.dnsText(r.server)), false)}
	}
	// The server ahead of the computer is the computer behind it.
	said := []any{"server", u.dnsText(r.server), "stratum", int(r.best.Answer.Stratum), "time", lengthText(r.best.Offset.Abs())}
	text := tr.T("native.clocks.referenceBehind", said...)
	if r.best.Offset < 0 {
		text = tr.T("native.clocks.referenceAhead", said...)
	}
	return []layout.Widget{u.note(text, r.best.Offset.Abs() > p.limit())}
}

func (u *ui) clocksToolbar(gtx C) D {
	p := &u.network.clocks
	th, tr := u.th, u.tr
	n := p.found.counts
	limits := make([]string, len(clockLimits))
	for i, d := range clockLimits {
		limits[i] = strconv.Itoa(int(d.Seconds())) + " s"
		if d >= time.Minute {
			limits[i] = strconv.Itoa(int(d.Minutes())) + " min"
		}
	}
	items := []func(C) D{
		th.Segmented(&p.kinds, tr.T("native.vpn.all", "count", n[clocksAll]), tr.T("native.clocks.offs", "count", n[clocksOff]),
			tr.T("native.clocks.adrifts", "count", n[clocksAdrift]), tr.T("native.clocks.silents", "count", n[clocksSilent])).Layout,
		u.toolSelect(tr.T("native.clocks.most"), &p.most, 84, limits...),
	}
	if refs := u.network.refs.TimeServers(); len(refs) > 0 {
		names := []string{tr.T("native.clocks.thisComputer")}
		for _, r := range refs {
			names = append(names, u.dnsText(r))
		}
		items = append(items, u.toolSelect(tr.T("native.clocks.against"), &p.against, 170, names...))
	}
	return kit.Flow(gtx, 12, append(items,
		func(gtx C) D {
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(180), gtx.Dp(180)
			return th.Field(&p.table.Search, tr.T("native.sheet.filter")).WithIcon("search").Layout(gtx)
		},
		th.Button(&p.again, kit.Tertiary, tr.T("native.sheet.refresh")).WithIcon("refresh-cw").Smaller().Off(p.left > 0).Layout,
		th.Button(&p.csv, kit.Tertiary, "CSV").WithIcon("download").Smaller().Layout,
	)...)
}

// clocksBody is the table, with the details of the device pressed at its right, or
// under it where there is no room.
func (u *ui) clocksBody(gtx C) D {
	p := &u.network.clocks
	d := p.opened()
	if d == nil {
		return u.clocksTable(gtx)
	}
	return u.withPane(gtx, &p.side, u.clocksTable, func(gtx C) D { return u.clockDetails(gtx, d) })
}

// The table's columns.
const (
	clockDevice = iota
	clockTime
	clockApart
	clockState
	clockFollows
	clockStratum
	clockRead
)

// clockWord is how a device keeps its clock, and its colour.
func (u *ui) clockWord(c *clocks.Clock) (string, color.NRGBA) {
	switch {
	case c.State == layers.ClockSet:
		return u.tr.T("native.clocks.set"), u.th.C.Good
	case c.State == layers.ClockAdrift:
		return u.tr.T("native.clocks.adrift"), u.th.C.Bad
	}
	return u.tr.T("native.clocks.untold"), u.th.C.Muted
}

// timeServer is a server of the time by the name the device gives it, or its
// address.
func (u *ui) timeServer(s *layers.Ask) string {
	if s.Name != "" {
		return u.anon.shownHost(s.Name)
	}
	return u.anon.shownAddr(s.Server.String())
}

func (u *ui) clocksTable(gtx C) D {
	p := &u.network.clocks
	th, tr := u.th, u.tr
	c := th.C
	rows := p.found.rows
	columns := []kit.TableColumn{
		clockDevice:  {ID: "device", Title: tr.T("native.routes.device"), Width: 130, Grow: 2},
		clockTime:    {ID: "time", Title: tr.T("native.clocks.time"), Width: 268},
		clockApart:   {ID: "apart", Title: tr.T("native.clocks.apart"), Width: 100, End: true},
		clockState:   {ID: "state", Title: tr.T("native.clocks.clock"), Width: 150, Grow: 1},
		clockFollows: {ID: "follows", Title: tr.T("native.clocks.follows"), Width: 140, Grow: 1},
		clockStratum: {ID: "stratum", Title: tr.T("native.clocks.stratum"), Width: 80, End: true},
		clockRead:    {ID: "read", Title: tr.T("native.clocks.readAt"), Width: 100},
	}
	text := func(d *readOf[clocks.Clock], col int) string {
		if col == clockDevice {
			return u.anon.shownTarget(p.labels, d.device)
		}
		t := d.table
		if t == nil {
			switch {
			case col != clockTime:
				return ""
			case d.reading:
				return "…"
			case d.stopped:
				return tr.T("native.clocks.stopped")
			}
			return tr.T("native.clocks.failed")
		}
		switch col {
		case clockTime:
			if t.Date == nil {
				return tr.T("native.clocks.noTime")
			}
			if !t.Date.Zone {
				return deviceTime(t.Date) + " " + tr.T("native.clocks.noZone")
			}
			return deviceTime(t.Date)
		case clockApart:
			if t.Date != nil && t.Date.Zone {
				return apartText(t.Date)
			}
		case clockState:
			word, _ := u.clockWord(t)
			return word
		case clockFollows:
			if s := t.Follows(); s != nil {
				return u.timeServer(s)
			}
		case clockStratum:
			if t.Stratum > 0 {
				return strconv.Itoa(t.Stratum)
			}
		case clockRead:
			return d.at.Format("15:04:05")
		}
		return ""
	}
	m := kit.TableModel{
		Columns: columns,
		Rows:    len(rows),
		Version: p.version,
		Key:     func(i int) any { return rows[i].device },
		Text:    func(i, col int) string { return text(rows[i], col) },
		SortKey: func(i, col int) string {
			t := rows[i].table
			switch {
			case t == nil || t.Date == nil:
			case col == clockTime:
				return strconv.FormatInt(t.Date.At.Unix(), 10)
			case col == clockApart && t.Date.Zone:
				// The furthest are together, whichever way.
				return strconv.FormatInt(int64(t.Date.Apart.Abs()), 10)
			}
			if t != nil && col == clockFollows && t.Follows() != nil {
				return addressKey(t.Follows().Server)
			}
			return text(rows[i], col)
		},
		Cell: func(gtx C, i, col int) D {
			d := rows[i]
			t, shown := d.table, text(d, col)
			switch {
			case t == nil && col == clockTime:
				return th.Label(13, c.Muted, shown).Layout(gtx)
			case t == nil:
			case col == clockTime && t.Date != nil:
				if t.Date.Zone {
					return th.Code(13, c.Text, shown).Layout(gtx)
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(th.Code(13, c.Text, deviceTime(t.Date)).Layout),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, th.Label(12, c.Muted, tr.T("native.clocks.noZone")).Layout))
			case col == clockTime:
				return th.Label(13, c.Muted, shown).Layout(gtx)
			case col == clockApart && t.Date.Off(p.limit()):
				return th.Label(13, c.Bad, shown).Bold().Layout(gtx)
			case col == clockState:
				_, colour := u.clockWord(t)
				if t.State == layers.ClockUntold {
					return th.Label(13, colour, shown).Layout(gtx)
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						size := gtx.Dp(8)
						paint.FillShape(gtx.Ops, colour, clip.Ellipse{Max: image.Pt(size, size)}.Op(gtx.Ops))
						return D{Size: image.Pt(size, size)}
					}),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Flexed(1, th.Label(13, c.Text, shown).Layout))
			case col == clockFollows && t.Follows() != nil && t.Follows().Name == "":
				return th.Code(13, c.Text, shown).Layout(gtx)
			case col == clockRead && (d.failed != "" || d.stopped):
				// What it said before it stopped answering.
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "triangle-alert", 12, c.Warn) }),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(th.Label(13, c.Warn, shown).Layout))
			}
			return th.Label(13, c.Text, shown).Layout(gtx)
		},
	}
	return th.Table(&p.table, m).Layout(gtx)
}

// clockDetails is all a device says of its clock, and of each server it was given.
func (u *ui) clockDetails(gtx C, d *readOf[clocks.Clock]) D {
	p := &u.network.clocks
	th, tr := u.th, u.tr
	c, t := th.C, d.table
	var lines []fact
	if at := t.Date; at != nil {
		zone := deviceTime(at)
		if !at.Zone {
			zone += " " + tr.T("native.clocks.noZone")
		}
		lines = append(lines, fact{tr.T("native.clocks.time"), zone}, fact{tr.T("native.clocks.object"), at.From.String()})
		if at.Zone {
			lines = append(lines, fact{tr.T("native.clocks.apart"), apartText(at)},
				fact{tr.T("native.clocks.within"), "± " + strconv.FormatFloat(at.Within.Seconds(), 'f', 2, 64) + " s"})
		}
	}
	word, _ := u.clockWord(t)
	lines = append(lines, fact{tr.T("native.clocks.clock"), word})
	if t.Stratum > 0 {
		lines = append(lines, fact{tr.T("native.clocks.stratum"), strconv.Itoa(t.Stratum)})
	}
	lines = append(lines, fact{tr.T("native.clocks.readAt"), d.at.Format("2006-01-02 15:04:05")})
	parts := []layout.Widget{func(gtx C) D { return u.factLines(gtx, lines) }}
	switch {
	case d.failed != "":
		parts = append(parts, u.note(tr.T("native.clocks.older", "why", u.anon.shownText(d.failed)), true))
	case d.stopped:
		parts = append(parts, u.note(tr.T("native.clocks.olderStopped"), true))
	}
	switch {
	case !t.Told:
		parts = append(parts, u.note(tr.T("native.clocks.untoldWhy"), false))
	case t.State == layers.ClockAdrift:
		parts = append(parts, u.note(tr.T("native.map.clockAdriftWhy"), true))
	}
	if len(t.Servers) > 0 {
		parts = append(parts, th.Label(13, c.Text, tr.T("native.clocks.servers")).Bold().Layout)
		measured := false
		if len(p.asks) < len(t.Servers) {
			p.asks = append(p.asks, make([]widget.Clickable, len(t.Servers)-len(p.asks))...)
		}
		for i := range t.Servers {
			s := &t.Servers[i]
			measured = measured || s.Offset != nil
			parts = append(parts, func(gtx C) D { return u.timeServerLine(gtx, s, &p.asks[i]) })
		}
		if measured {
			parts = append(parts, u.note(tr.T("native.clocks.offsetWhy"), false))
		}
	}
	return u.paneCard(gtx, tr.T("native.vpn.saidBy", "device", u.anon.shownTarget(p.labels, d.device)), &p.close, &p.pane, parts)
}

// timeServerLine is one of the servers a device was given, and what it says of it.
func (u *ui) timeServerLine(gtx C, s *layers.Ask, ask *widget.Clickable) D {
	th, tr := u.th, u.tr
	c := th.C
	name, col := "circle-dot", c.Muted
	var said []string
	switch {
	case s.Used:
		name, col = "circle-check", c.Good
		said = append(said, tr.T("native.clocks.used"))
	case s.Is == layers.AnswerNo:
		name, col = "circle-x", c.Bad
		said = append(said, tr.T("native.clocks.silent"))
	case s.Is == layers.AnswerYes:
		said = append(said, tr.T("native.clocks.answers"))
	}
	if s.Stratum > 0 && s.Stratum < 16 {
		said = append(said, tr.T("native.clocks.serverStratum", "stratum", s.Stratum))
	}
	if s.Offset != nil {
		said = append(said, tr.T("native.clocks.offset", "offset", offsetText(*s.Offset)))
	}
	return layout.Flex{}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 2}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, name, 13, col) })
		}),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Flexed(1, func(gtx C) D {
			lines := []layout.FlexChild{layout.Rigid(th.Code(13, c.Text, u.anon.shownAddr(s.Server.String())).Layout)}
			if s.Name != "" {
				lines = append(lines, layout.Rigid(th.Label(13, c.TextLight, u.anon.shownHost(s.Name)).Layout))
			}
			if len(said) > 0 {
				lines = append(lines, layout.Rigid(th.Label(12, c.Muted, strings.Join(said, " · ")).Wrapped(3).Layout))
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
		}),
		layout.Rigid(func(gtx C) D {
			// 127.127.x.y is a clock of the device's own, by ntpd's way of naming one.
			if s.Server.IsLoopback() || !s.Server.IsValid() || u.notFromServer() != "" {
				return D{}
			}
			return th.Button(ask, kit.Ghost, tr.T("native.time.analyse")).WithIcon("search").Smaller().Layout(gtx)
		}))
}
