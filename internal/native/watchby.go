package native

import (
	"cmp"
	"image"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/watch"
)

// The same devices by what is watched of them: every disk of the network, the fullest
// first, and those ticked on one chart.

// answers is the family of what every device has: whether it answers.
const answers watch.Family = ""

// byWhat is the state of the page while it is listed so.
type byWhat struct {
	table  kit.Table
	open   watch.Family
	any    bool // one is open
	rows   []whatRow
	rev    int
	made   madeOf
	of     watch.Family
	anyWas bool
	// order is the place of each part, kept while what is wrong is the same and for a
	// while, or the lines would move under the pointer at every reading.
	order map[string]int
	wrong string
	at    time.Time

	compare paneChart
	period  int
	periods []widget.Clickable
	limit   widget.Clickable
	keep    widget.Clickable
	none    widget.Clickable
}

// whatRow is a row of it: the title of a family, or a part of a device.
type whatRow struct {
	family *watchFamily
	device *watchedDevice
	part   *watchedPart // nil for a device among those that answer
}

func (r whatRow) key() string {
	switch {
	case r.family != nil:
		return "f " + string(r.family.of)
	case r.part == nil:
		return "d " + r.device.address
	}
	return "p " + r.device.address + " " + r.part.key
}

type watchFamily struct {
	of      watch.Family
	devices int
	parts   []whatRow
	conds   [watch.Silent + 1]int
	worst   *whatRow
}

// familiesOf gathers the parts of every device by what they are.
func (u *ui) familiesOf(searched string) []*watchFamily {
	p := &u.watching
	out := []*watchFamily{{of: answers}}
	by := map[watch.Family]*watchFamily{}
	for _, f := range watch.Families {
		by[f] = &watchFamily{of: f}
		out = append(out, by[f])
	}
	labels := targetLabels(u.known.book)
	for _, d := range p.book.devices {
		name := strings.ToLower(u.anon.shownTarget(labels, d.address))
		whole := searched == "" || strings.Contains(name, searched) || strings.Contains(u.anon.shownAddr(d.address), searched)
		cond := watch.Normal
		if d.cond == watch.Silent || d.cond == watch.Paused || d.at.IsZero() {
			cond = max(d.cond, watch.Paused)
		}
		if whole {
			f := out[0]
			f.devices++
			f.parts = append(f.parts, whatRow{device: d})
			f.conds[cond]++
		}
		last := map[watch.Family]bool{}
		for _, part := range d.parts {
			if !whole && !strings.Contains(strings.ToLower(u.anon.shownText(part.name)), searched) {
				continue
			}
			f := by[part.family]
			if !last[part.family] {
				last[part.family] = true
				f.devices++
			}
			f.parts = append(f.parts, whatRow{device: d, part: part})
			f.conds[max(part.cond, watch.Paused)]++
		}
	}
	return slices.DeleteFunc(out, func(f *watchFamily) bool { return len(f.parts) == 0 })
}

// before says that a row comes before another: what is wrong, then what is nearest its
// limit.
func (r whatRow) before(o whatRow) bool {
	if r.part == nil {
		return r.device.cond == watch.Silent && o.device.cond != watch.Silent
	}
	return r.part.before(o.part)
}

func (u *ui) makeWhat(gtx C) {
	w := &u.watching.what
	p := &u.watching
	now := madeOf{book: p.book.version, by: watchByWhat, searched: p.searched, locale: u.tr.Locale(), labels: u.known.book, anon: u.anon.on}
	if now == w.made && w.of == w.open && w.anyWas == w.any {
		return
	}
	switched := w.of != w.open || w.anyWas != w.any
	w.made, w.of, w.anyWas = now, w.open, w.any
	w.rev++
	w.rows = w.rows[:0]
	for _, f := range u.familiesOf(p.searched) {
		var wrong []string
		for i, r := range f.parts {
			if f.worst == nil || r.before(*f.worst) {
				f.worst = &f.parts[i]
			}
			if r.part != nil && r.part.cond >= watch.Attention {
				wrong = append(wrong, r.key())
			}
		}
		w.rows = append(w.rows, whatRow{family: f})
		if !w.any || f.of != w.open {
			continue
		}
		if is := strings.Join(wrong, "\n"); switched || w.order == nil || is != w.wrong || gtx.Now.Sub(w.at) > time.Minute {
			list := slices.Clone(f.parts)
			slices.SortStableFunc(list, func(a, b whatRow) int {
				switch {
				case a.before(b):
					return -1
				case b.before(a):
					return 1
				}
				return kit.NaturalCompare(u.deviceName(a.device.address), u.deviceName(b.device.address))
			})
			w.order, w.wrong, w.at = make(map[string]int, len(list)), is, gtx.Now
			for i, r := range list {
				w.order[r.key()] = i
			}
		}
		slices.SortStableFunc(f.parts, func(a, b whatRow) int { return cmp.Compare(w.order[a.key()], w.order[b.key()]) })
		w.rows = append(w.rows, f.parts...)
	}
}

// ticked are the parts chosen, in their order.
func (w *byWhat) ticked() (out []whatRow) {
	for _, r := range w.rows {
		if r.part != nil && w.table.Ticked(r.key()) {
			out = append(out, r)
		}
	}
	return out
}

func (u *ui) whatUpdate(gtx C) {
	p := &u.watching
	w := &p.what
	if w.periods == nil {
		w.periods, w.period, w.compare.scope = make([]widget.Clickable, len(paneSpans)), 1, scope{follow: true}
	}
	for _, ev := range w.table.Update(gtx) {
		if ev.Row < 0 || ev.Row >= len(w.rows) || ev.Kind != kit.TableClick {
			continue
		}
		switch r := w.rows[ev.Row]; {
		case r.family != nil:
			w.any = !w.any || w.open != r.family.of
			w.open = r.family.of
			w.table.Forget()
			w.table.GoTo(r.key())
			w.table.Sort = kit.TableSort{}
		case ev.Col > 0 || r.part == nil:
			u.openWatched(r.device.address, r.part)
		}
	}
	for i := range w.periods {
		if w.periods[i].Clicked(gtx) {
			w.period, w.compare.scope = i, scope{follow: true}
		}
	}
	if w.compare.live.Clicked(gtx) {
		w.compare.scope = scope{follow: true}
	}
	if w.none.Clicked(gtx) {
		w.table.Forget()
	}
	u.makeWhat(gtx)
	if w.limit.Clicked(gtx) {
		if values, _ := sameChart(w.ticked()); len(values) > 0 {
			u.setLimits(u.tr.T("native.watch.compared", "count", len(values)), values)
		}
	}
	if w.keep.Clicked(gtx) {
		if values, _ := sameChart(w.ticked()); len(values) > 0 {
			u.keepCompared(w.ticked(), values)
		}
	}
}

// keepCompared puts what is compared on a dashboard, as one chart of several devices: the
// one being arranged when it takes others, or a new one, which is nowhere until it is saved.
func (u *ui) keepCompared(rows []whatRow, values []*watchedValue) {
	values = values[:min(len(values), maxSeries)]
	named := map[*watchedValue]string{}
	for _, r := range rows {
		named[r.part.head] = r.part.name
	}
	band := quietly(values)
	of := map[string]*boundWidget{}
	last := map[string]map[string]point{}
	var devices []string
	for _, v := range values {
		b := of[v.target]
		if b == nil {
			b = &boundWidget{widget: preset.Widget{Kind: preset.KindChart, Title: u.tr.T(familyNames[v.place.Family]), Unit: v.unit,
				OIDLabels: map[string]string{}, Threshold: band}}
			of[v.target], last[v.target], devices = b, map[string]point{}, append(devices, v.target)
		}
		b.widget.OIDs = append(b.widget.OIDs, v.reading)
		b.widget.OIDLabels[v.reading] = named[v]
		if c, ok := v.session.Calc(v.reading); ok {
			b.calcs = append(b.calcs, c)
		}
		if v.last != nil {
			last[v.target][v.reading] = *v.last
		}
	}
	d := u.dash.draft
	if d == nil || !d.open || d.saving {
		if d != nil {
			u.m.tell(message{key: "native.watch.boardOpen"}, kit.StateWarn)
			u.tab.Selected = indexOf(tabDashboard)
			return
		}
		every := values[0].session.IntervalMs
		u.startBoard(devices[0], engine.Board{Name: u.tr.T("native.watch.comparison"), IntervalMs: every}, nil)
		d = u.dash.draft
	}
	at := make([]int, len(devices))
	for i, target := range devices {
		at[i] = d.join(target)
	}
	ws, calcs := make([]preset.Widget, len(d.sessions)), make([][]calc.Value, len(d.sessions))
	for k := range ws {
		ws[k] = elsewhere(of[devices[0]].widget)
	}
	for i, target := range devices {
		k := at[i]
		ws[k], calcs[k] = of[target].widget, of[target].calcs
		maps.Copy(d.read[k], last[target])
	}
	d.lastOf = devices
	d.insert(ws, calcs, preset.LayoutColumns, 2)
	u.tab.Selected = indexOf(tabDashboard)
}

// quietly is the limit values share, to be drawn and to raise nothing: what is watched of
// each does it already.
func quietly(values []*watchedValue) *preset.Threshold {
	same := func(a, b *float64) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }
	l := values[0].limits
	if l.Min == nil && l.Max == nil {
		return nil
	}
	for _, v := range values[1:] {
		if !same(l.Min, v.limits.Min) || !same(l.Max, v.limits.Max) {
			return nil
		}
	}
	return &preset.Threshold{Min: l.Min, Max: l.Max, AlertEnabled: new(bool)}
}

// sameChart are the values of several parts that go on one chart: those that say what the
// first one says, and how many do not.
func sameChart(rows []whatRow) (values []*watchedValue, others int) {
	for _, r := range rows {
		v := r.part.head
		if v == nil || v.states != nil || len(values) > 0 && !alike(values[0], v) {
			others++
			continue
		}
		values = append(values, v)
	}
	return values, others
}

// whatSpan is how far back the curves of a family go: a disk fills up in weeks.
func whatSpan(f watch.Family) time.Duration {
	if f == watch.Disk {
		return paneSpans[len(paneSpans)-1]
	}
	return 24 * time.Hour
}

func (u *ui) whatView(gtx C) D {
	w := &u.watching.what
	rows := w.ticked()
	if len(rows) == 0 {
		return u.whatTable(gtx)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, u.whatTable),
		layout.Rigid(layout.Spacer{Height: 12}.Layout),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, min(gtx.Dp(300), gtx.Constraints.Max.Y/2)))
			return u.compareCard(gtx, rows)
		}))
}

// The columns of a family's parts.
const (
	whatTick = iota
	whatDevice
	whatPart
	whatValue
	whatLeft
	whatCurve
	whatLimit
)

func (u *ui) whatTable(gtx C) D {
	p := &u.watching
	w := &p.what
	th, tr := u.th, u.tr
	c := th.C
	if len(w.rows) == 0 {
		return th.Card(gtx, 24, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Center.Layout(gtx, th.Label(13, c.Muted, tr.T("common.noResults")).Layout)
		})
	}
	span := whatSpan(w.open)
	cols := []kit.TableColumn{{ID: "tick", Width: 34, Tick: true, NoSort: true}, {Title: tr.T("native.watch.col.device"), ID: "device", Width: 140, Grow: 1.2}}
	kinds := []int{whatTick, whatDevice}
	if w.any && w.open != answers {
		cols = append(cols, kit.TableColumn{Title: tr.T(familyWords[w.open]), ID: "part", Width: 130, Grow: 1.2})
		kinds = append(kinds, whatPart)
	} else {
		cols, kinds = cols[1:], kinds[1:]
	}
	cols = append(cols, kit.TableColumn{Title: tr.T("native.watch.col.value"), ID: "value", Width: 190, Grow: 1})
	kinds = append(kinds, whatValue)
	if w.any && w.open == watch.Disk {
		cols = append(cols, kit.TableColumn{Title: tr.T("native.watch.of.left"), ID: "left", Width: 80, End: true})
		kinds = append(kinds, whatLeft)
	}
	cols = append(cols, kit.TableColumn{Title: tr.T("native.watch.col.last", "period", u.periodText(span)), ID: "curve", Width: 170, NoSort: true})
	kinds = append(kinds, whatCurve)
	if w.any && w.open != answers && gtx.Metric.PxToDp(gtx.Constraints.Max.X) >= 800 {
		cols = append(cols, kit.TableColumn{Title: tr.T("native.watch.col.limit"), ID: "limit", Width: 160, Grow: 1})
		kinds = append(kinds, whatLimit)
	}
	left := func(part *watchedPart) *watchedValue {
		if i := slices.IndexFunc(part.values, func(v *watchedValue) bool { return v.place.Quantity == watch.Left }); i >= 0 {
			return part.values[i]
		}
		return nil
	}
	said := func(row, col int) string {
		r := w.rows[row]
		if r.device == nil {
			return ""
		}
		switch kinds[col] {
		case whatDevice:
			return u.deviceName(r.device.address)
		case whatPart:
			return u.anon.shownText(r.part.name)
		case whatValue:
			switch {
			case r.part == nil && r.device.cond == watch.Silent:
				return tr.T(condWords[watch.Silent])
			case r.part == nil:
				return durationText(r.device.took.Milliseconds())
			case r.part.head != nil:
				return u.valueNow(r.part.head)
			}
		case whatLeft:
			if v := left(r.part); v != nil {
				return u.valueNow(v)
			}
		case whatLimit:
			if r.part.head != nil {
				return u.limitSays(r.part.head)
			}
		}
		return ""
	}
	raw := func(v *watchedValue) string {
		if v == nil {
			return ""
		}
		if f := v.figure(); f != nil {
			return strconv.FormatFloat(*f, 'f', 4, 64)
		}
		return ""
	}
	return th.Table(&w.table, kit.TableModel{
		Columns: cols, Rows: len(w.rows), Version: w.rev,
		Key:  func(row int) any { return w.rows[row].key() },
		Text: said,
		SortKey: func(row, col int) string {
			r := w.rows[row]
			switch {
			case r.device == nil:
				return ""
			case kinds[col] == whatValue && r.part == nil:
				return strconv.FormatInt(r.device.took.Milliseconds(), 10)
			case kinds[col] == whatValue:
				return raw(r.part.head)
			case kinds[col] == whatLeft:
				return raw(left(r.part))
			}
			return said(row, col)
		},
		Across:  func(row int) bool { return w.rows[row].family != nil },
		Heading: func(gtx C, row int) D { return u.familyHeading(gtx, w.rows[row].family) },
		Open:    func(row int) (bool, bool) { return w.any && w.open == w.rows[row].family.of, true },
		Titled:  func(row int) bool { f := w.rows[row].family; return w.any && f != nil && f.of == w.open },
		Cell: func(gtx C, row, col int) D {
			r := w.rows[row]
			switch kinds[col] {
			case whatDevice:
				return th.Label(13, c.Text, said(row, col)).Bold().Layout(gtx)
			case whatPart:
				return th.Label(13, c.TextLight, said(row, col)).Layout(gtx)
			case whatValue:
				if r.part == nil {
					return th.Code(13, condColour(c, max(r.device.cond, watch.Normal)), said(row, col)).Layout(gtx)
				}
				return u.valueBar(gtx, r.part, said(row, col))
			case whatCurve:
				return u.whatCurve(gtx, r, span)
			case whatLeft:
				return th.Code(13, c.TextLight, said(row, col)).Layout(gtx)
			}
			return th.Label(12, c.Muted, said(row, col)).Layout(gtx)
		},
	}).Layout(gtx)
}

// valueBar is a share as a bar beside its figure, or the figure alone.
func (u *ui) valueBar(gtx C, part *watchedPart, value string) D {
	th := u.th
	c := th.C
	v := part.head
	ink, fill := c.Text, c.Accent
	if part.cond >= watch.Attention {
		ink, fill = condColour(c, part.cond), condColour(c, part.cond)
	}
	parts := []layout.FlexChild{}
	if v != nil && v.place.Quantity.Fills() && v.last != nil && v.last.err == "" && v.last.value != nil {
		parts = append(parts, layout.Rigid(func(gtx C) D {
			size := image.Pt(gtx.Dp(96), gtx.Dp(7))
			kit.Fill(gtx, c.Cell, image.Rectangle{Max: size}, size.Y/2)
			if w := int(float64(size.X) * min(max(*v.last.value/100, 0), 1)); w > 0 {
				kit.Fill(gtx, fill, image.Rectangle{Max: image.Pt(max(w, size.Y), size.Y)}, size.Y/2)
			}
			return D{Size: size}
		}), layout.Rigid(layout.Spacer{Width: 8}.Layout))
	}
	parts = append(parts, layout.Rigid(th.Code(13, ink, value).Layout))
	if part.cond >= watch.Attention {
		parts = append(parts, layout.Rigid(layout.Spacer{Width: 8}.Layout), layout.Rigid(func(gtx C) D { return icon.Layout(gtx, condIcons[part.cond], 13, ink) }))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, parts...)
}

func (u *ui) whatCurve(gtx C, r whatRow, span time.Duration) D {
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(18))
	v, latency := (*watchedValue)(nil), r.part == nil
	if latency && len(r.device.parts) > 0 {
		v = r.device.parts[0].values[0]
	} else if !latency {
		v = r.part.head
	}
	if v == nil || v.states != nil && !latency {
		return D{Size: size}
	}
	values, _ := u.curveOver(gtx, v, lastFor(span), latency)
	cond := v.cond
	if latency {
		cond = watch.Normal
	}
	return u.drawCurve(gtx, size, values, v.limits, span, curveColour(u.th.C, cond), cond >= watch.Attention && !latency)
}

// familyHeading is a family on one line: how many, how they are, and which is wrong.
func (u *ui) familyHeading(gtx C, f *watchFamily) D {
	w := &u.watching.what
	th, tr := u.th, u.tr
	c := th.C
	mark, name, picture := "chevron-right", tr.T("native.watch.all.answers"), "wifi"
	if w.any && w.open == f.of {
		mark = "chevron-down"
	}
	count := tr.T("native.watch.devices", "count", f.devices)
	if f.of != answers {
		name, picture = tr.T(familyNames[f.of]), familyIcons[f.of]
		if n := len(f.parts); n != f.devices {
			count += " · " + tr.T(familyCounts[f.of], "count", n)
		}
	}
	bad := f.conds[watch.Silent] + f.conds[watch.Alert]
	said := ""
	switch {
	case f.of == answers && bad > 0:
		said = tr.T("native.watch.count.silent", "count", bad)
	case bad > 0:
		said = tr.T("native.watch.count.alert", "count", bad)
	case f.conds[watch.Attention] > 0:
		said = tr.T("native.watch.count.attention", "count", f.conds[watch.Attention])
	case f.conds[watch.Normal] > 0:
		said = tr.T("native.watch.allNormal")
	}
	if f.worst != nil && (bad == 1 || bad == 0 && f.conds[watch.Attention] == 1) {
		said += " · " + u.deviceName(f.worst.device.address)
		if f.worst.part != nil && f.worst.part.row != "" {
			said += " " + u.anon.shownText(f.worst.part.name)
		}
	}
	return layout.Inset{Left: 10, Right: 10, Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
		space := layout.Rigid(layout.Spacer{Width: 10}.Layout)
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, mark, 14, c.Muted) }), space,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, picture, 14, c.TextLight) }), space,
			column(gtx.Dp(130), th.Label(13, c.Text, name).Bold().Layout), space,
			column(gtx.Dp(210), th.Label(12, c.Muted, count).Layout), space,
			layout.Rigid(func(gtx C) D { return u.condsBar(gtx, f.conds) }), space,
			layout.Flexed(1, th.Label(12, c.Muted, said).Layout))
	})
}

// compareCard is what was ticked, on one chart.
func (u *ui) compareCard(gtx C, rows []whatRow) D {
	w := &u.watching.what
	th, tr := u.th, u.tr
	c := th.C
	values, others := sameChart(rows)
	if len(values) == 0 {
		return th.Card(gtx, 14, func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			return layout.Center.Layout(gtx, th.Label(13, c.Muted, tr.T("native.watch.notCompared", "count", others)).Layout)
		})
	}
	named := map[*watchedValue]string{}
	for _, r := range rows {
		named[r.part.head] = u.deviceName(r.device.address) + " " + u.anon.shownText(r.part.name)
	}
	ch := u.chartLines(gtx, &w.compare, values, paneSpans[w.period], func(v *watchedValue) string { return named[v] })
	return th.Card(gtx, 14, func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				items := []func(C) D{}
				for i, span := range paneSpans {
					items = append(items, th.Chip(&w.periods[i], u.spanText(span)).On(i == w.period).Layout)
				}
				if u.may(accounts.Operator) {
					items = append(items, th.Button(&w.limit, kit.Tertiary, tr.T("native.watch.limit.change")).WithIcon("sliders-horizontal").Smaller().Layout,
						th.Button(&w.keep, kit.Tertiary, tr.T("native.watch.toBoard")).WithIcon("layers").Smaller().Layout)
				}
				items = append(items, th.Button(&w.none, kit.Tertiary, tr.T("native.watch.untick")).WithIcon("x").Smaller().Layout)
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, th.Label(14, c.Text, tr.T("native.watch.compared", "count", len(values))).Bold().Layout),
					layout.Rigid(func(gtx C) D { return kit.Flow(gtx, 6, items...) }))
			}),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(func(gtx C) D { return u.chartHead(gtx, &w.compare, ch, values, "") }),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Flexed(1, func(gtx C) D {
				gtx.Constraints = layout.Exact(gtx.Constraints.Max)
				u.plotWith(gtx, &w.compare.st, ch.lines, ch.spec)
				return D{Size: gtx.Constraints.Max}
			}),
			layout.Rigid(func(gtx C) D {
				if others == 0 {
					return D{}
				}
				return th.Label(11, c.Muted, tr.T("native.watch.notCompared", "count", others)).Layout(gtx)
			}))
	})
}
