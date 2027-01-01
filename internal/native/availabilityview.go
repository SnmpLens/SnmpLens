package native

import (
	"image"
	"image/color"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/availability"
	"SnmpLens/pkg/watch"
)

// The columns of the list over a period.
const (
	availState = iota
	availName
	availShare
	availBars
	availDown
	availSeen
)

// percentText is a percentage as it is written anywhere here.
func percentText(v float64) string { return percentTyped(v) + " %" }

// shareOf is how much of a time a device answered, in two decimals and never rounded up to
// what it did not reach.
func (u *ui) shareOf(s availability.Sums) string {
	share, known := s.Share()
	if !known {
		return "—"
	}
	shown := u.watching.avail.goal.Shown(share)
	if shown == 100 {
		return "100 %"
	}
	return strconv.FormatFloat(shown, 'f', 2, 64) + " %"
}

// measuredOf is how much of it is known, with what is missing never rounded away.
func measuredOf(s availability.Sums) string {
	v := s.Measured()
	shown := strconv.FormatFloat(v, 'f', 1, 64)
	switch {
	case v == 100 || v == 0:
		return percentText(v)
	case shown == "100.0":
		shown = "99.9"
	case shown == "0.0":
		shown = "0.1"
	}
	return shown + " %"
}

// lengthText is how long something lasted, in milliseconds: two units at most, days past
// two of them.
func (u *ui) lengthText(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	switch {
	case d >= 48*time.Hour:
		d = d.Round(time.Hour)
		said := u.tr.T("native.watch.days", "count", int(d/(24*time.Hour)))
		if h := int(d % (24 * time.Hour) / time.Hour); h > 0 {
			said += " " + strconv.Itoa(h) + " h"
		}
		return said
	case d >= 10*time.Minute:
		d = d.Round(time.Minute)
	case d > 0 && d < time.Second:
		d = time.Second
	}
	return lastingText(d)
}

// cutText is how long it did not answer, and how many times.
func (u *ui) cutText(s availability.Sums) string {
	if s.Outages == 0 {
		return "—"
	}
	return u.tr.T("native.avail.times", "length", u.lengthText(s.Down), "count", s.Outages)
}

// barsSay is what the bars show, in words: for who hears the page, and for a copy.
func (u *ui) barsSay(s availability.Sums) string {
	tr := u.tr
	if _, known := s.Share(); !known {
		return tr.T("native.avail.nothing")
	}
	said := []string{tr.T("native.avail.share") + " " + u.shareOf(s)}
	for _, p := range []struct {
		key string
		ms  int64
	}{{"native.avail.cut", s.Down}, {"native.avail.unknown", s.Unknown}, {"native.avail.maintenance", s.Maintenance}} {
		if p.ms > 0 {
			said = append(said, tr.T(p.key)+" "+u.lengthText(p.ms))
		}
	}
	return strings.Join(said, ", ")
}

// periodTitle is the period as the head of a column has it.
func (u *ui) periodTitle(span time.Duration) string {
	if span <= 24*time.Hour {
		return u.tr.T("native.avail.lastHours", "count", int(span/time.Hour))
	}
	return u.tr.T("native.avail.lastDays", "count", int(span/(24*time.Hour)))
}

// watchFind is the line the list is chosen on: what is looked for, when, and what the
// devices are gathered by.
func (u *ui) watchFind(gtx C) D {
	p := &u.watching
	th, tr := u.th, u.tr
	words := []string{tr.T("native.watch.by.site"), tr.T("native.watch.by.group"), tr.T("native.watch.by.kind"), tr.T("native.watch.by.what"), tr.T("native.watch.by.none")}
	by := &p.by
	if p.overPeriod() {
		words, by = append(words[:3:3], words[4]), &p.avail.by
	}
	spans := []string{tr.T("native.avail.now")}
	for _, d := range availSpans[1:] {
		spans = append(spans, u.spanText(d))
	}
	pick := th.Select(by, words...).Wide(210).Called(tr.T("native.map.bar.group"))
	when := th.Segmented(&p.avail.nav, spans...).Called(tr.T("native.avail.period"))
	search := th.Field(&p.search, tr.T("native.watch.search")).WithIcon("search").Layout
	space := layout.Rigid(layout.Spacer{Width: 8}.Layout)
	if gtx.Constraints.Max.X < gtx.Dp(640) { // on two lines beside a device's panel
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(search), layout.Rigid(layout.Spacer{Height: 8}.Layout), layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx, layout.Rigid(when.Layout), space, layout.Rigid(pick.Layout))
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Flexed(1, search), space, layout.Rigid(when.Layout), space, layout.Rigid(pick.Layout))
}

// availView is the list over a period, under that line.
func (u *ui) availView(gtx C) D {
	a := &u.watching.avail
	th, tr := u.th, u.tr
	c := th.C
	gap := layout.Rigid(layout.Spacer{Height: 10}.Layout)
	parts := []layout.FlexChild{layout.Rigid(u.availLine), gap}
	say := func(ink color.NRGBA, text string) {
		parts = append(parts, layout.Rigid(th.Label(12, ink, text).Wrapped(3).Layout), gap)
	}
	switch {
	case a.all.err != nil && a.all.known:
		say(c.Bad, tr.T("native.avail.staleSince", "time", time.UnixMilli(a.all.now).Local().Format("15:04"), "reason", u.reason(a.all.err)))
	case a.all.filling:
		say(c.Muted, tr.T("native.avail.filling"))
	}
	parts = append(parts, layout.Flexed(1, func(gtx C) D {
		switch {
		case !a.all.known && a.all.err != nil:
			return u.availInstead(gtx, c.Bad, u.reason(a.all.err))
		case !a.all.known:
			return u.availInstead(gtx, c.Muted, tr.T("common.loading"))
		case len(a.rows) == 0:
			return u.availInstead(gtx, c.Muted, tr.T("common.noResults"))
		}
		return u.availTable(gtx)
	}))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
}

// availInstead is a sentence in the place of the list.
func (u *ui) availInstead(gtx C, ink color.NRGBA, text string) D {
	return u.th.Card(gtx, 24, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Center.Layout(gtx, u.th.Label(13, ink, text).Wrapped(4).Layout)
	})
}

// availLine is what narrows the list and, at its right, the goal and the exports, each with
// its panel under it.
func (u *ui) availLine(gtx C) D {
	a := &u.watching.avail
	th, tr := u.th, u.tr
	c := th.C
	wide := gtx.Constraints.Max.X
	goalW, exportW := 0, 0
	space := gtx.Dp(4)
	dims := layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			if !a.all.known {
				return D{Size: image.Pt(gtx.Constraints.Max.X, 0)}
			}
			var items []func(C) D
			for i, chip := range []struct {
				key string
				ink color.NRGBA
			}{{"native.watch.any", c.Muted}, {"native.avail.below", c.Bad}, {"native.avail.withCut", c.TextLight}, {"native.avail.little", c.Muted}} {
				if on := a.only == i; on || i == availAll || a.counts[i] > 0 {
					items = append(items, func(gtx C) D {
						return u.chip(gtx, &a.chips[i], tr.T(chip.key), on, color.NRGBA{}, false, th.Label(12, chip.ink, strconv.Itoa(a.counts[i])).Bold().Layout)
					})
				}
			}
			d := kit.Flow(gtx, 6, items...)
			d.Size.X = gtx.Constraints.Max.X // what is after it is at the right
			return d
		}),
		layout.Rigid(func(gtx C) D {
			b := th.Button(&a.aim, kit.Ghost, tr.T("native.avail.goal", "share", percentText(a.goal.Share))).WithIcon("target").Smaller().On(a.goalPop.IsOpen())
			d := b.Off(!a.goalKnown).Layout(gtx)
			goalW = d.Size.X
			return d
		}),
		layout.Rigid(func(gtx C) D { return D{Size: image.Pt(space, 0)} }),
		layout.Rigid(func(gtx C) D {
			d := th.Button(&a.export, kit.Ghost, tr.T("common.export")).WithIcon("download").Smaller().On(a.exportPop.IsOpen()).Off(!a.all.known).Layout(gtx)
			exportW = d.Size.X
			return d
		}))
	bar := image.Rectangle{Min: image.Pt(wide-goalW-space-exportW, 0), Max: dims.Size}
	// A panel's right is its button's.
	under := func(right int, pop *kit.Popover, width unit.Dp, rows ...layout.Widget) {
		if !pop.IsOpen() {
			return
		}
		g := gtx
		g.Constraints = layout.Constraints{Max: image.Pt(wide, gtx.Dp(560))}
		th.Popover(pop, width).Under(bar).Layout(g, image.Pt(right-gtx.Dp(width), dims.Size.Y+gtx.Dp(4)), rows...)
	}
	under(wide-exportW-space, &a.goalPop, 330, u.goalRows()...)
	under(wide, &a.exportPop, 270, u.exportRows()...)
	return dims
}

// goalRows are the two fields of the goal, each with what it comes to.
func (u *ui) goalRows() []layout.Widget {
	a := &u.watching.avail
	f := &a.goalForm
	th, tr := u.th, u.tr
	c := th.C
	field := func(ed *widget.Editor, title, hint string) layout.Widget {
		return kit.PanelPart(func(gtx C) D {
			return layout.Inset{Top: 4, Bottom: 6}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, th.Label(13, c.Text, title).Wrapped(2).Layout),
							layout.Rigid(layout.Spacer{Width: 8}.Layout),
							layout.Rigid(func(gtx C) D {
								gtx.Constraints.Max.X = gtx.Dp(72)
								gtx.Constraints.Min.X = gtx.Constraints.Max.X
								return th.Field(ed, "").Called(title).Fixed(!u.may(accounts.Admin)).Layout(gtx)
							}),
							layout.Rigid(layout.Spacer{Width: 6}.Layout),
							layout.Rigid(th.Label(13, c.Muted, "%").Layout))
					}),
					layout.Rigid(layout.Spacer{Height: 4}.Layout),
					layout.Rigid(th.Label(12, c.Muted, hint).Wrapped(3).Layout))
			})
		})
	}
	goal := a.goal
	if typed, ok := f.typed(); ok {
		goal = typed
	}
	span := availSpans[a.span]
	spare := int64(float64(span.Milliseconds()) * (100 - goal.Share) / 100)
	rows := []layout.Widget{
		field(&f.share, tr.T("native.avail.atLeast"), tr.T("native.avail.spare", "length", u.lengthText(spare), "period", u.spanText(span))),
		th.PanelRule,
		field(&f.measured, tr.T("native.avail.measuredAtLeast"), tr.T("native.avail.measuredHint")),
	}
	if !u.may(accounts.Admin) {
		rows = append(rows, kit.PanelPart(th.Label(12, c.Muted, u.say(roleOnly[accounts.Admin])).Wrapped(3).Layout))
	}
	return rows
}

func (u *ui) availTable(gtx C) D {
	p := &u.watching
	a := &p.avail
	th, tr := u.th, u.tr
	cols := []kit.TableColumn{
		{Title: tr.T("native.watch.col.state"), ID: "state", Width: 138},
		{Title: tr.T("native.watch.col.device"), ID: "device", Width: 120, Grow: 0.5},
		{Title: tr.T("native.avail.share"), ID: "share", Width: 104, End: true},
		{Title: u.periodTitle(availSpans[a.span]), ID: "bars", Width: 200, Grow: 2.4, NoSort: true},
	}
	if gtx.Metric.PxToDp(gtx.Constraints.Max.X) >= 900 {
		cols = append(cols, kit.TableColumn{Title: tr.T("native.avail.cut"), ID: "cut", Width: 160, Grow: 0.3},
			kit.TableColumn{Title: tr.T("native.avail.measured"), ID: "measured", Width: 90, End: true})
	}
	beside := ""
	if p.pane != nil {
		beside = "d " + p.pane.address
	}
	if beside != a.beside {
		if a.beside = beside; beside != "" {
			a.list.Select(beside)
		} else {
			a.list.Select()
		}
	}
	return th.Table(&a.list, u.availModel(cols, true)).Layout(gtx)
}

// availModel is the list, as a table of the page or of a picture, where nothing is pointed at.
func (u *ui) availModel(cols []kit.TableColumn, live bool) kit.TableModel {
	p := &u.watching
	a := &p.avail
	th, tr := u.th, u.tr
	c := th.C
	sums := func(row int) availability.Sums { return a.all.device(a.rows[row].device.address).Sums }
	said := func(row, col int) string {
		d := a.rows[row].device
		if d == nil {
			return ""
		}
		switch col {
		case availState:
			return tr.T(condWords[d.cond])
		case availName:
			return u.deviceName(d.address)
		case availShare:
			return u.shareOf(sums(row))
		case availBars:
			return u.barsSay(sums(row))
		case availDown:
			return u.cutText(sums(row))
		case availSeen:
			return measuredOf(sums(row))
		}
		return ""
	}
	figure := func(v float64) string { return strconv.FormatInt(int64(v*1e6), 10) }
	return kit.TableModel{
		Columns: cols, Rows: len(a.rows), Version: a.rev,
		Key: func(row int) any {
			if r := a.rows[row]; r.group == nil {
				return "d " + r.device.address
			}
			return "g " + p.availGrouping() + " " + a.rows[row].group.key
		},
		Text: said,
		SortKey: func(row, col int) string {
			d := a.rows[row].device
			switch {
			case d == nil:
				return ""
			case col == availState:
				return strconv.Itoa(int(watch.Silent - d.cond))
			case col == availShare:
				share, _ := sums(row).Share()
				return figure(share)
			case col == availDown:
				return strconv.FormatInt(sums(row).Down, 10)
			case col == availSeen:
				return figure(sums(row).Measured())
			}
			return said(row, col)
		},
		Blank: func(row, col int) bool {
			if a.rows[row].device == nil || col != availShare {
				return false
			}
			_, known := sums(row).Share()
			return !known
		},
		Across:  func(row int) bool { return a.rows[row].group != nil },
		Heading: func(gtx C, row int) D { return u.availHeading(gtx, a.rows[row].group) },
		Open:    func(row int) (bool, bool) { g := a.rows[row].group; return g.open, !g.wrong },
		Cell: func(gtx C, row, col int) D {
			d := a.rows[row].device
			s := sums(row)
			judged := a.goal.Judge(s)
			switch col {
			case availState:
				return u.condMark(gtx, d.cond)
			case availName:
				name := th.Label(13, c.Text, said(row, col)).Bold().Layout
				if !live {
					return name(gtx)
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Rigid(name),
					layout.Rigid(func(gtx C) D { return u.maintenanceMark(gtx, "available", d.address) }))
			case availShare:
				return th.Label(13, goalInk(c, judged), said(row, col)).Medium().Layout(gtx)
			case availBars:
				of := a.all.device(d.address)
				var at *availStrip
				if live {
					at = a.strip(d.address)
				}
				return u.availStripOf(gtx, at, u.deviceName(d.address), of, &a.all, gtx.Dp(18))
			}
			ink := c.TextLight
			switch {
			case col == availSeen && judged == availability.Little:
				ink = c.Warn
			case col == availSeen || s.Outages == 0:
				ink = c.Muted
			}
			return th.Label(13, ink, said(row, col)).Layout(gtx)
		},
	}
}

// goalInk is the colour of a figure by what the goal makes of it.
func goalInk(c kit.Colours, judged int) color.NRGBA {
	switch judged {
	case availability.Below:
		return c.Bad
	case availability.Met:
		return c.Good
	}
	return c.Muted
}

// availHeading is the title of a group: those under the goal, or a site with how many of its
// devices hold it.
func (u *ui) availHeading(gtx C, g *watchGroup) D {
	a := &u.watching.avail
	th, tr := u.th, u.tr
	c := th.C
	return layout.Inset{Left: 10, Right: 10, Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
		space := layout.Rigid(layout.Spacer{Width: 10}.Layout)
		if g.wrong {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Label(13, c.Text, tr.T("native.avail.below")).Bold().Layout), space,
				layout.Flexed(1, th.Label(12, c.Muted, tr.T("native.avail.belowFirst", "count", len(g.devices))).Layout))
		}
		var n [availability.Little + 1]int
		for _, d := range g.devices {
			n[a.goal.Judge(a.all.device(d.address).Sums)]++
		}
		mark := "chevron-right"
		if g.open {
			mark = "chevron-down"
		}
		says := tr.T("native.avail.holding", "count", n[availability.Met], "all", len(g.devices))
		if little := n[availability.Little]; little > 0 {
			says += " · " + tr.T("native.avail.littleCount", "count", little)
		}
		nameW, countW := gtx.Dp(200), gtx.Dp(110)
		if gtx.Constraints.Max.X < gtx.Dp(740) {
			nameW, countW = gtx.Dp(120), gtx.Dp(90)
		}
		parts := []layout.FlexChild{layout.Rigid(func(gtx C) D { return icon.Layout(gtx, mark, 14, c.Muted) }), space}
		if g.icon != "" {
			parts = append(parts, layout.Rigid(func(gtx C) D { return icon.Layout(gtx, g.icon, 14, c.TextLight) }), layout.Rigid(layout.Spacer{Width: 6}.Layout))
		}
		parts = append(parts, column(nameW, th.Label(13, c.Text, u.watchGroupName(g, u.watching.availGrouping())).Bold().Layout), space,
			column(countW, th.Label(12, c.Muted, tr.T("native.watch.devices", "count", len(g.devices))).Layout), space,
			layout.Rigid(func(gtx C) D {
				var of [watch.Silent + 1]int
				of[watch.Alert], of[watch.Normal], of[watch.Paused] = n[availability.Below], n[availability.Met], n[availability.Little]
				return u.condsBar(gtx, of)
			}), space,
			layout.Flexed(1, th.Label(12, c.Muted, says).Layout))
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, parts...)
	})
}
