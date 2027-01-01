package native

import (
	"image"
	"image/color"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/widget"

	"SnmpLens/internal/native/a11y"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/availability"
)

// The availability of one device, in its panel: first when it was opened from a list over a
// period, last when it was not.

// availLines is how many of the lines are shown until all are asked for.
const availLines = 8

// availCard is its state.
type availCard struct {
	read  availRead
	strip availStrip
	more  widget.Clickable
	whole bool
	leads map[string]*widget.Clickable
}

// availLine is one: an outage, an incident, a maintenance or a time nobody measured.
type availLine struct {
	glyph              string
	ink                color.NRGBA
	what, length, then string
	key                string
	lead               func()
}

// availLinesOf are those of a device, an incident being said once whatever it holds.
func (u *ui) availLinesOf(d *availability.Device, now time.Time) []availLine {
	tr, c := u.tr, u.th.C
	var cuts, incidents, works, unknown []availLine
	told := map[int64]bool{}
	for _, l := range d.Listed {
		line := availLine{what: u.fromTo(l, now), length: u.lengthText(l.To - l.From), key: l.Kind + " " + time.UnixMilli(l.From).String()}
		switch l.Kind {
		case availability.Down:
			line.glyph, line.ink, line.then = "circle-x", c.Bad, tr.T("native.avail.why.down")
			if l.Goes {
				line.then = tr.T("native.avail.why.still")
			}
			if l.Event != "" {
				line.lead = func() { u.showEventsOf(d.Target) }
			}
			cuts = append(cuts, line)
			if n := l.Incident; n > 0 && !told[n] {
				told[n] = true
				incidents = append(incidents, availLine{glyph: "clipboard-list", ink: c.TextLight, key: "incident " + numbered(n),
					what: tr.T("native.avail.incidentNumber", "number", numbered(n)), then: tr.T("native.avail.why.incident"),
					lead: func() {
						u.tab.Selected = indexOf(tabEvents)
						u.openIncident(n)
					}})
			}
		case availability.Maintenance:
			line.glyph, line.ink, line.then = "wrench", c.Accent, u.maintenanceReason(l.Reason)
			key := maintenanceKey{l.Number, l.From / 1000}
			line.lead = func() {
				u.tab.Selected = indexOf(tabEvents)
				u.allMaintenances()
				u.showMaintenance(key)
			}
			works = append(works, line)
		default:
			line.glyph, line.ink = "circle-help", c.Muted
			switch l.Why {
			case availability.Off:
				line.then = tr.T("native.avail.why.off")
			case availability.Stopped:
				line.then = tr.T("native.avail.why.stopped")
			case availability.First:
				line.then = tr.T("native.avail.why.first")
			default:
				line.then = tr.T("native.avail.why.unknown")
			}
			unknown = append(unknown, line)
		}
	}
	return append(append(append(cuts, incidents...), works...), unknown...)
}

// fromTo is from when to when one was.
func (u *ui) fromTo(l availability.Listed, now time.Time) string {
	from, to := time.UnixMilli(l.From).Local(), time.UnixMilli(l.To).Local()
	said := from.Format("02/01 15:04") + " → "
	switch {
	case l.Goes:
		return said + u.tr.T("native.avail.untilNow")
	case from.Format(time.DateOnly) == to.Format(time.DateOnly):
		return said + to.Format("15:04")
	}
	return said + to.Format("02/01 15:04")
}

// availCardUpdate reads its presses.
func (u *ui) availCardUpdate(gtx C, d *watchedDevice) {
	card := &u.watching.pane.avail
	if card.more.Clicked(gtx) {
		card.whole = !card.whole
	}
	if !card.read.known {
		return
	}
	for _, l := range u.availLinesOf(card.read.device(d.address), gtx.Now) {
		if click := card.leads[l.key]; click != nil && click.Clicked(gtx) && l.lead != nil {
			l.lead()
		}
	}
}

// availItems are the pieces of the card, which the panel lays out as its own.
func (u *ui) availItems(d *watchedDevice) []layout.Widget {
	p := u.watching.pane
	card := &p.avail
	th, tr := u.th, u.tr
	c := th.C
	span := paneSpans[p.period]
	part := func(piece kit.CardPiece, w layout.Widget) layout.Widget {
		return func(gtx C) D {
			return th.CardPart(gtx, 10, piece, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return w(gtx)
			})
		}
	}
	r := &card.read
	known := r.known && r.span == span
	head := func(gtx C) D {
		u.askAvailability(gtx, r, span, []string{d.address}, true)
		since := ""
		if known {
			since = tr.T("native.avail.since", "from", time.UnixMilli(r.edges[0]).Local().Format("02/01 15:04"))
		}
		return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
			layout.Rigid(th.Label(13, c.Text, tr.T("native.avail.title")).Bold().Layout),
			layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Max.X, 0)} }),
			layout.Rigid(th.Label(12, c.Muted, since).Layout))
	}
	if !known {
		said, ink := tr.T("common.loading"), c.Muted
		if r.err != nil {
			said, ink = u.reason(r.err), c.Bad
		}
		return []layout.Widget{part(kit.CardTop, head), part(kit.CardBottom, func(gtx C) D {
			return layout.Inset{Top: 6}.Layout(gtx, th.Label(12, ink, said).Wrapped(3).Layout)
		})}
	}
	of := r.device(d.address)
	goal := u.watching.avail.goal
	judged := goal.Judge(of.Sums)
	figure := func(gtx C) D {
		says, share := tr.T("native.avail.holds", "share", percentText(goal.Share)), u.shareOf(of.Sums)
		switch _, any := of.Share(); {
		case !any:
			says, share = tr.T("native.avail.nothing"), "—"
		case judged == availability.Below:
			says = tr.T("native.avail.misses", "share", percentText(goal.Share))
		case judged == availability.Little:
			says = tr.T("native.avail.tooLittle", "measured", measuredOf(of.Sums))
		}
		ink := goalInk(c, judged)
		if judged == availability.Little {
			ink = c.TextLight
		}
		return layout.Inset{Top: 8, Bottom: 10}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
				layout.Rigid(th.Label(26, ink, share).Bold().Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, th.Label(13, c.TextLight, says).Wrapped(2).Layout))
		})
	}
	calendar := func(gtx C) D {
		return th.As(gtx, a11y.Said{Role: a11y.Image, Name: tr.T("native.avail.title") + ": " + u.barsSay(of.Sums)},
			func(gtx C) D { return u.availCalendar(gtx, &card.strip, u.deviceName(d.address), of, r) })
	}
	figures := func(gtx C) D { return u.availFigures(gtx, of.Sums) }
	items := []layout.Widget{part(kit.CardTop, head), part(kit.CardMiddle, figure), part(kit.CardMiddle, calendar), part(kit.CardMiddle, figures)}
	lines := u.availLinesOf(of, time.Now())
	shown := lines
	if !card.whole && len(lines) > availLines+1 {
		shown = lines[:availLines]
	}
	if len(lines) > 0 {
		items = append(items, part(kit.CardMiddle, func(gtx C) D { return layout.Inset{Top: 6, Bottom: 4}.Layout(gtx, th.Rule) }))
	}
	for _, l := range shown {
		items = append(items, part(kit.CardMiddle, func(gtx C) D { return u.availRow(gtx, card, l) }))
	}
	if len(lines) > availLines+1 {
		items = append(items, part(kit.CardMiddle, func(gtx C) D {
			said := tr.T("native.watch.fewer")
			if !card.whole {
				said = tr.T("native.watch.moreCount", "count", len(lines)-len(shown)+of.More)
			}
			gtx.Constraints.Min.X = 0
			return layout.Inset{Top: 4}.Layout(gtx, th.Button(&card.more, kit.Ghost, said).Smaller().Layout)
		}))
	}
	if card.whole && of.More > 0 {
		items = append(items, part(kit.CardMiddle, th.Label(12, c.Muted, tr.T("native.avail.notListed", "count", of.More)).Wrapped(2).Layout))
	}
	return append(items, part(kit.CardBottom, func(gtx C) D {
		return layout.Inset{Top: 6, Bottom: 2}.Layout(gtx, th.Label(12, c.Muted, tr.T("native.avail.meaning")).Wrapped(3).Layout)
	}))
}

// availCalendar is the bars, larger, with a mark under those an incident was opened for and
// the days at both ends.
func (u *ui) availCalendar(gtx C, at *availStrip, name string, d *availability.Device, r *availRead) D {
	c := u.th.C
	high, wide := gtx.Dp(46), gtx.Constraints.Max.X
	bars := barsOf(d, r)
	for i, b := range bars {
		for _, l := range d.Listed {
			if l.Incident == 0 || l.From >= b.to || l.To <= b.from {
				continue
			}
			x0, x1 := barAt(gtx, i, len(bars), wide)
			x, y, s := float32(x0+x1)/2, float32(high+gtx.Dp(8)), float32(gtx.Dp(4))
			var p clip.Path
			p.Begin(gtx.Ops)
			p.MoveTo(f32.Pt(x, y-s))
			p.LineTo(f32.Pt(x+s, y))
			p.LineTo(f32.Pt(x, y+s))
			p.LineTo(f32.Pt(x-s, y))
			p.Close()
			paint.FillShape(gtx.Ops, c.TextLight, clip.Stroke{Path: p.End(), Width: float32(gtx.Dp(1)) * 1.3}.Op())
			break
		}
	}
	y := high + gtx.Dp(17)
	first, last := time.UnixMilli(r.edges[0]), time.UnixMilli(r.edges[len(r.edges)-1])
	format := "02/01"
	if r.span <= 24*time.Hour {
		format = "15:04"
	}
	u.labelAt(gtx, 0, y, wide, 11, c.Muted, first.Local().Format(format), font.Normal, text.Start)
	u.labelAt(gtx, 0, y, wide, 11, c.Muted, first.Add(last.Sub(first)/2).Local().Format(format), font.Normal, text.Middle)
	u.labelAt(gtx, 0, y, wide, 11, c.Muted, u.tr.T("native.avail.untilNow"), font.Normal, text.End)
	u.availStripOf(gtx, at, name, d, r, high)
	return D{Size: image.Pt(wide, y+gtx.Dp(16))}
}

// availFigures are the four lengths the time is made of, each beside what its bar looks like.
func (u *ui) availFigures(gtx C, s availability.Sums) D {
	th, tr := u.th, u.tr
	c := th.C
	one := func(as availability.Sums, what string, ms int64) layout.FlexChild {
		length := "—"
		if ms > 0 {
			length = u.lengthText(ms)
		}
		return layout.Flexed(1, func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					size := image.Pt(gtx.Dp(8), gtx.Dp(14))
					defer op.Offset(image.Pt(0, gtx.Dp(2))).Push(gtx.Ops).Pop()
					u.drawAvailBars(gtx, image.Rectangle{Max: size}, []availBar{{Sums: as}}, -1)
					return D{Size: size}
				}),
				layout.Rigid(layout.Spacer{Width: 7}.Layout),
				layout.Flexed(1, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(th.Label(13, c.Text, length).Medium().Layout),
						layout.Rigid(th.Label(11, c.Muted, what).Wrapped(2).Layout))
				}))
		})
	}
	return layout.Inset{Top: 12, Bottom: 6}.Layout(gtx, func(gtx C) D {
		return layout.Flex{}.Layout(gtx,
			one(availability.Sums{Up: 1}, tr.T("native.avail.answered"), s.Up),
			one(availability.Sums{Down: 1}, tr.T("native.avail.silent"), s.Down),
			one(availability.Sums{Unknown: 1}, tr.T("native.avail.unknownLong"), s.Unknown),
			one(availability.Sums{Maintenance: 1}, tr.T("native.avail.maintenanceLong"), s.Maintenance))
	})
}

func (u *ui) availRow(gtx C, card *availCard, l availLine) D {
	th := u.th
	c := th.C
	whenW, lengthW := gtx.Dp(200), gtx.Dp(92)
	if gtx.Constraints.Max.X < gtx.Dp(480) {
		whenW, lengthW = gtx.Dp(168), gtx.Dp(80)
	}
	return layout.Inset{Top: 5, Bottom: 5}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, l.glyph, 14, l.ink) }),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			column(whenW, th.Label(13, c.Text, l.what).Layout),
			column(lengthW, th.Label(13, c.Text, l.length).Medium().Layout),
			layout.Flexed(1, th.Label(12, c.Muted, l.then).Layout),
			layout.Rigid(func(gtx C) D {
				if l.lead == nil {
					return D{}
				}
				if card.leads == nil {
					card.leads = map[string]*widget.Clickable{}
				}
				return th.Button(clickFor(card.leads, l.key), kit.Ghost, u.tr.T("native.avail.see")).Smaller().Layout(gtx)
			}))
	})
}
