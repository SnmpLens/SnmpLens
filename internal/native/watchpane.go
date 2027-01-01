package native

import (
	"cmp"
	"image"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/watch"
)

// The device beside the list: all that is watched of it, by the part it is of. What is
// wrong is first, and a chart is drawn once its line is opened.

// paneSpans are how far back it looks.
var paneSpans = []time.Duration{time.Hour, 24 * time.Hour, 7 * 24 * time.Hour, 30 * 24 * time.Hour, 90 * 24 * time.Hour}

// watchCards are the cards of the panel, in their order: the families each gathers.
var watchCards = []struct {
	key      string
	families []watch.Family
}{
	{"native.watch.card.port", []watch.Family{watch.Port}},
	{"native.watch.card.disk", []watch.Family{watch.Disk}},
	{"native.watch.card.system", []watch.Family{watch.Processor, watch.Memory, watch.Sensor, watch.System}},
	{"native.watch.card.power", []watch.Family{watch.Power}},
	{"native.watch.card.wireless", []watch.Family{watch.Wireless}},
	{"native.watch.card.routing", []watch.Family{watch.Routing}},
	{"native.watch.card.printer", []watch.Family{watch.Printer}},
	{"native.watch.card.other", []watch.Family{watch.Other}},
}

// linesShown is how many lines a card shows of what is as it should be, until all are
// asked for.
const linesShown = 5

type watchPane struct {
	address string
	period  int

	close                widget.Clickable
	sheet, toMap, boards widget.Clickable
	pause, add, dots     widget.Clickable
	menu                 kit.Menu
	accept               map[string]*widget.Clickable
	tips                 map[string]*kit.Tip
	periods              []widget.Clickable
	scroll               widget.List

	lines map[string]*paneLine
	// first is the card that comes before the others: that of what was wrong when the
	// panel opened.
	first int
	all   map[int]bool
	more  map[int]*widget.Clickable
	// order is each part's place, worked out when the panel opens and again when what is
	// wrong is no longer the same.
	order map[string]int
	wrong string

	// avail is the card of its availability, which answered has come first: the panel was
	// opened from the list over a period.
	avail    availCard
	answered bool

	// full is the chart drawn over the whole page.
	full *paneChart
	// removing asks before the device is watched no more.
	removing *watchRemoval
}

// paneLine is a line of the panel: a part of the device.
type paneLine struct {
	click  widget.Clickable
	open   bool
	charts map[string]*paneChart
	limits map[string]*widget.Clickable
	forget map[string]*widget.Clickable
}

// paneChart is one of a line's charts.
type paneChart struct {
	key  string
	part string
	st   chartState
	// scope is the window it shows.
	scope                   scope
	enlarge, live, png, csv widget.Clickable
	fullTip                 kit.Tip
	table                   kit.Table
	list                    []sampleRow
	made                    int
}

// openWatched opens a device's panel, on one of its parts when it was found by it.
func (u *ui) openWatched(address string, part *watchedPart) {
	p := &u.watching
	d := p.book.of[address]
	if d == nil {
		return
	}
	p.library = nil
	if p.pane != nil && p.pane.address == address && part == nil {
		p.pane = nil
		return
	}
	period := 0
	if p.pane != nil {
		period = p.pane.period
	}
	p.pane = &watchPane{address: address, period: period, lines: map[string]*paneLine{}, all: map[int]bool{}, more: map[int]*widget.Clickable{},
		periods: make([]widget.Clickable, len(paneSpans)), accept: map[string]*widget.Clickable{}, tips: map[string]*kit.Tip{}}
	p.pane.scroll.Axis = layout.Vertical
	if part == nil {
		part = d.worst
	}
	if part != nil {
		p.pane.first = cardOf(part.family)
		if d.cond >= watch.Attention || part != d.worst {
			p.pane.line(part.key).open = true
		}
	}
}

func cardOf(f watch.Family) int {
	for i, c := range watchCards {
		if slices.Contains(c.families, f) {
			return i
		}
	}
	return len(watchCards) - 1
}

func (p *watchPane) line(key string) *paneLine {
	l := p.lines[key]
	if l == nil {
		l = &paneLine{charts: map[string]*paneChart{}, limits: map[string]*widget.Clickable{}, forget: map[string]*widget.Clickable{}}
		p.lines[key] = l
	}
	return l
}

func clickFor(of map[string]*widget.Clickable, key string) *widget.Clickable {
	if of[key] == nil {
		of[key] = &widget.Clickable{}
	}
	return of[key]
}

// ordered puts the parts in their place: what is wrong, then what is nearest its limit.
// They keep it as long as what is wrong is the same, or the lines would change places
// under the pointer at every reading.
func (p *watchPane) ordered(d *watchedDevice) {
	var wrong []string
	for _, part := range d.parts {
		if part.cond >= watch.Attention {
			wrong = append(wrong, part.key)
		}
	}
	now := strings.Join(wrong, "\n") + "\n" + strconv.Itoa(len(d.parts))
	if p.order != nil && now == p.wrong {
		return
	}
	list := slices.Clone(d.parts)
	slices.SortStableFunc(list, func(a, b *watchedPart) int {
		switch {
		case a.before(b):
			return -1
		case b.before(a):
			return 1
		}
		return 0
	})
	p.order, p.wrong = make(map[string]int, len(list)), now
	for i, part := range list {
		p.order[part.key] = i
	}
}

// showSpan has the panel look back over one of its periods.
func (p *watchPane) showSpan(i int) {
	p.period = i
	for _, l := range p.lines {
		for _, c := range l.charts {
			c.scope = scope{follow: true}
		}
	}
}

func (u *ui) watchPaneUpdate(gtx C, d *watchedDevice) {
	p := u.watching.pane
	for i := range p.periods {
		if p.periods[i].Clicked(gtx) {
			p.showSpan(i)
		}
	}
	u.availCardUpdate(gtx, d)
	for i, c := range p.more {
		if c.Clicked(gtx) {
			p.all[i] = !p.all[i]
		}
	}
	if p.sheet.Clicked(gtx) {
		u.openSheet(d.address, "")
	}
	if p.toMap.Clicked(gtx) {
		u.toMapOf(d.address)
	}
	if p.boards.Clicked(gtx) {
		u.toBoardOf(d)
	}
	if p.add.Clicked(gtx) {
		u.openWatch(d.address)
	}
	if p.pause.Clicked(gtx) {
		u.pauseSessions(d.sessions, d.running)
	}
	for id, c := range p.accept {
		if c.Clicked(gtx) {
			go u.app.MonitorAcceptSlow(id)
		}
	}
	for _, part := range d.parts {
		l := p.lines[part.key]
		if l == nil {
			continue
		}
		if l.click.Clicked(gtx) {
			l.open = !l.open
		}
		for _, v := range part.values {
			if c := l.limits[v.reading]; c != nil && c.Clicked(gtx) {
				u.setLimitsOf(part, v)
			}
			if c := l.forget[v.reading]; c != nil && c.Clicked(gtx) {
				u.forgetValue(v)
			}
		}
		for _, c := range l.charts {
			if c.enlarge.Clicked(gtx) {
				if p.full == nil {
					p.full = c
				} else {
					p.full = nil
				}
			}
			if c.live.Clicked(gtx) {
				c.scope = scope{follow: true}
			}
		}
	}
	if p.close.Clicked(gtx) {
		u.watching.pane = nil
	}
}

// pauseSessions stops what polls, or starts it again.
func (u *ui) pauseSessions(sessions []*storage.Session, stop bool) {
	sessions = slices.Clone(sessions)
	go func() {
		for _, s := range sessions {
			do := u.app.MonitorStart
			if stop {
				do = u.app.MonitorStop
			}
			if err := do(s.ID); err != nil {
				u.failed(err)
				return
			}
		}
	}()
}

// toBoardOf shows the dashboard of a device.
func (u *ui) toBoardOf(d *watchedDevice) {
	for _, s := range d.sessions {
		if s.Drawn() {
			u.dash.sel = u.dash.keyOf(s.Preset)
			u.tab.Selected = indexOf(tabDashboard)
			return
		}
	}
}

// forgetValue has a value that was asked for by hand no longer read.
func (u *ui) forgetValue(v *watchedValue) {
	session, reading, last := v.session.ID, v.reading, len(v.session.Series()) == 1
	go func() {
		if last {
			if err := u.app.MonitorStop(session); err != nil {
				u.failed(err)
				return
			}
			if err := u.app.MonitorDeleteSession(session); err != nil {
				u.failed(err)
				return
			}
			u.m.reloadSoon(false)
			return
		}
		s, err := u.app.Forget(session, []string{reading})
		if err != nil {
			u.failed(err)
			return
		}
		u.m.putSession(s)
	}()
}

func (u *ui) watchPaneView(gtx C) D {
	p := u.watching.pane
	d := u.watching.book.of[p.address]
	if d == nil {
		u.watching.pane = nil // it is watched no more
		return D{Size: gtx.Constraints.Min}
	}
	if u.watchPaneUpdate(gtx, d); u.watching.pane != p {
		return D{Size: gtx.Constraints.Min} // it was closed just now
	}
	p.ordered(d)
	th := u.th
	gtx.Constraints.Min = gtx.Constraints.Max
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return u.watchPaneHead(gtx, d) }),
		layout.Rigid(layout.Spacer{Height: 10}.Layout),
		layout.Flexed(1, func(gtx C) D {
			items := u.watchPaneItems(d)
			return material.List(th.Material(), &p.scroll).Layout(gtx, len(items), func(gtx C, i int) D {
				return layout.Inset{Right: 8}.Layout(gtx, items[i])
			})
		}),
		layout.Rigid(layout.Spacer{Height: 8}.Layout),
		layout.Rigid(func(gtx C) D { return u.watchPaneFoot(gtx, d) }))
}

// watchPaneHead says which device it is, and leads elsewhere.
func (u *ui) watchPaneHead(gtx C, d *watchedDevice) D {
	p := u.watching.pane
	th, tr := u.th, u.tr
	c := th.C
	about := []string{}
	if where := u.watching.where[d.address]; where.kind != "" {
		about = append(about, tr.T(topoKindKey(where.kind)))
		if where.site != "" {
			about = append(about, u.anon.shownText(where.site))
		}
	}
	if name := u.deviceName(d.address); name != d.address {
		about = append(about, u.anon.shownAddr(d.address))
	}
	if d.running && d.every > 0 {
		about = append(about, tr.T("native.watch.readEvery", "ago", u.readAgo(d.at, gtx.Now), "every", cadence(int(d.every.Milliseconds()))))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return u.condMark(gtx, d.cond) }),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, th.Label(17, c.Text, u.deviceName(d.address)).Bold().Layout),
				layout.Rigid(th.Button(&p.close, kit.Tertiary, tr.T("common.close")).WithIcon("x").Smaller().Layout))
		}),
		layout.Rigid(layout.Spacer{Height: 4}.Layout),
		layout.Rigid(th.Label(12, c.Muted, strings.Join(about, " · ")).Layout),
		layout.Rigid(layout.Spacer{Height: 8}.Layout),
		layout.Rigid(func(gtx C) D {
			items := []func(C) D{
				th.Button(&p.sheet, kit.Tertiary, tr.T("native.watch.sheet")).WithIcon("server").Smaller().Layout,
				th.Button(&p.toMap, kit.Tertiary, tr.T("native.watch.map")).WithIcon("network").Smaller().Layout,
			}
			if len(u.modelsOf(d)) > 0 {
				items = append(items, th.Button(&p.boards, kit.Tertiary, tr.T("native.watch.board")).WithIcon("layers").Smaller().Layout)
			}
			for i, span := range paneSpans {
				items = append(items, th.Chip(&p.periods[i], u.spanText(span)).On(i == p.period).Layout)
			}
			return kit.Flow(gtx, 6, items...)
		}))
}

// watchPaneItems are the pieces of its cards: the list lays out those on screen.
func (u *ui) watchPaneItems(d *watchedDevice) []layout.Widget {
	p := u.watching.pane
	th, tr := u.th, u.tr
	c := th.C
	of := make([][]*watchedPart, len(watchCards))
	for _, part := range d.parts {
		i := cardOf(part.family)
		of[i] = append(of[i], part)
	}
	var items []layout.Widget
	for _, s := range d.sessions {
		if o, slow := u.watching.overrun[s.ID]; slow {
			if p.accept[s.ID] == nil {
				p.accept[s.ID], p.tips[s.ID] = &widget.Clickable{}, &kit.Tip{}
			}
			items = append(items, func(gtx C) D {
				return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D { return u.overrunBanner(gtx, o, p.accept[s.ID], p.tips[s.ID]) })
			})
		}
	}
	if p.answered {
		items = append(append(items, u.availItems(d)...), layout.Spacer{Height: 12}.Layout)
	}
	banners := len(items)
	order := []int{p.first}
	for i := range watchCards {
		if i != p.first {
			order = append(order, i)
		}
	}
	for _, i := range order {
		parts := of[i]
		if len(parts) == 0 {
			continue
		}
		slices.SortStableFunc(parts, func(a, b *watchedPart) int { return cmp.Compare(p.order[a.key], p.order[b.key]) })
		shown := parts
		if !p.all[i] && len(parts) > linesShown+1 {
			n := 0
			shown = slices.DeleteFunc(slices.Clone(parts), func(part *watchedPart) bool {
				n++
				l := p.lines[part.key]
				return n > linesShown && part.cond < watch.Attention && (l == nil || !l.open)
			})
		}
		if len(items) > banners {
			items = append(items, layout.Spacer{Height: 12}.Layout)
		}
		items = append(items, func(gtx C) D {
			return th.CardPart(gtx, 10, kit.CardTop, func(gtx C) D {
				return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, th.Label(13, c.Text, u.cardTitle(i, parts)).Bold().Layout),
						layout.Rigid(th.Label(12, c.Muted, u.cardCount(i, parts)).Layout))
				})
			})
		})
		for _, part := range shown {
			items = append(items, func(gtx C) D {
				return th.CardPart(gtx, 10, kit.CardMiddle, func(gtx C) D { return u.watchLine(gtx, d, part) })
			})
		}
		items = append(items, func(gtx C) D {
			return th.CardPart(gtx, 10, kit.CardBottom, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				if len(parts) <= linesShown+1 {
					return D{Size: image.Pt(gtx.Constraints.Min.X, 0)}
				}
				if p.more[i] == nil {
					p.more[i] = &widget.Clickable{}
				}
				text := tr.T("native.watch.fewer")
				if !p.all[i] {
					text = tr.T("native.watch.moreCount", "count", len(parts)-len(shown))
				}
				return layout.Inset{Top: 4}.Layout(gtx, th.Button(p.more[i], kit.Ghost, text).Smaller().Layout)
			})
		})
	}
	if !p.answered {
		items = append(append(items, layout.Spacer{Height: 12}.Layout), u.availItems(d)...)
	}
	return items
}

func (u *ui) cardTitle(i int, parts []*watchedPart) string {
	if watchCards[i].key == "native.watch.card.other" && !slices.ContainsFunc(parts, func(p *watchedPart) bool {
		return slices.ContainsFunc(p.values, func(v *watchedValue) bool { return !v.hand })
	}) {
		return u.tr.T("native.watch.card.hand")
	}
	return u.tr.T(watchCards[i].key)
}

// cardCount is how many there are and how they are.
func (u *ui) cardCount(i int, parts []*watchedPart) string {
	tr := u.tr
	alerts, down, known, values := 0, 0, false, 0
	for _, p := range parts {
		values += len(p.values)
		if p.cond == watch.Alert {
			alerts++
		}
		if p.down() {
			down++
		}
		known = known || slices.ContainsFunc(p.values, func(v *watchedValue) bool {
			return v.place.Quantity == watch.State && v.last != nil && v.last.value != nil
		})
	}
	var words []string
	if len(watchCards[i].families) == 1 && watchCards[i].families[0] != watch.Other {
		words = append(words, tr.T(familyCounts[watchCards[i].families[0]], "count", len(parts)))
	} else {
		words = append(words, tr.T("native.watch.values", "count", values))
	}
	if alerts > 0 {
		words = append(words, tr.T("native.watch.count.alert", "count", alerts))
	}
	if watchCards[i].families[0] == watch.Port && known {
		words = append(words, tr.T("native.watch.up", "count", len(parts)-down), tr.T("native.watch.down", "count", down))
	}
	return strings.Join(words, " · ")
}

// neighbourOf is the device the map has at the other end of a port, "" for none known.
func (u *ui) neighbourOf(d *watchedDevice, part *watchedPart) string {
	if part.family != watch.Port {
		return ""
	}
	index, err := strconv.Atoi(part.row)
	seen := u.network.topo.seen[d.address]
	if err != nil || seen == nil {
		return ""
	}
	for _, h := range seen.Neighbours {
		if h.Index == index {
			return u.anon.shownHost(cmp.Or(h.Neighbour.Name, h.Neighbour.Address))
		}
	}
	return ""
}

// watchLine is a part of the device: its name, what tells the most of it and its curve;
// opened, its charts, its other values and their limits.
func (u *ui) watchLine(gtx C, d *watchedDevice, part *watchedPart) D {
	p := u.watching.pane
	th, tr := u.th, u.tr
	c := th.C
	l := p.line(part.key)
	span := paneSpans[p.period]
	row := func(gtx C) D {
		mark := "chevron-right"
		if l.open {
			mark = "chevron-down"
		}
		ink := c.Text
		if part.cond >= watch.Attention {
			ink = condColour(c, part.cond)
		}
		name := u.anon.shownText(part.name)
		beside := ""
		if to := u.neighbourOf(d, part); to != "" {
			beside = tr.T("native.watch.to", "device", to)
		} else if part.head != nil {
			beside = u.shownOwn(part, part.head)
		}
		return layout.Inset{Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, mark, 13, c.Muted) }),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Flexed(1, func(gtx C) D {
					return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
						layout.Rigid(th.Label(13, c.Text, name).Bold().Layout),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Flexed(1, th.Label(12, c.Muted, beside).Layout))
				}),
				layout.Rigid(func(gtx C) D {
					if part.head == nil {
						return D{}
					}
					gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(150))
					return th.Code(13, ink, u.valueNow(part.head)).Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(func(gtx C) D {
					size := image.Pt(gtx.Dp(110), gtx.Dp(18))
					v := part.head
					if v == nil || v.states != nil {
						return D{Size: size}
					}
					values, _ := u.curveOver(gtx, v, lastFor(span), false)
					return u.drawCurve(gtx, size, values, v.limits, span, curveColour(c, v.cond), v.cond >= watch.Attention)
				}))
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return th.Folding(gtx, &l.click, l.open, func(gtx C) D {
				pointer.CursorPointer.Add(gtx.Ops)
				return row(gtx)
			})
		}),
		layout.Rigid(func(gtx C) D {
			if !l.open {
				return D{}
			}
			return layout.Inset{Left: 21, Bottom: 10}.Layout(gtx, func(gtx C) D { return u.watchOpened(gtx, part, l) })
		}))
}

// chartsOf gathers the figures of a part by what they can be read against: both ways of a
// port's use on one chart, its errors on another.
func (u *ui) chartsOf(part *watchedPart) (keys []string, of map[string][]*watchedValue) {
	of = map[string][]*watchedValue{}
	for _, v := range part.values {
		if v.states != nil || v.place.Quantity == watch.State || v.place.Quantity == watch.Uptime || v.last != nil && v.last.err == "" && v.last.value == nil {
			continue
		}
		key := v.unit
		switch q := v.place.Quantity; q {
		case watch.InUse, watch.OutUse, watch.Used, watch.Load:
			key = "%"
		case watch.InBits, watch.OutBits:
			key = "bits"
		case watch.InErrors, watch.OutErrors, watch.InDropped, watch.OutDropped:
			key = "lost " + v.unit
		case "":
			if key == "" {
				key = v.reading
			}
		default:
			key = string(q)
		}
		if of[key] == nil {
			keys = append(keys, key)
		}
		of[key] = append(of[key], v)
	}
	return keys, of
}

// watchOpened is what a line shows once it is opened.
func (u *ui) watchOpened(gtx C, part *watchedPart, l *paneLine) D {
	th := u.th
	c := th.C
	keys, of := u.chartsOf(part)
	var rows []layout.FlexChild
	drawn := map[*watchedValue]bool{}
	for _, key := range keys {
		cv := l.charts[key]
		if cv == nil {
			cv = &paneChart{key: key, part: part.key, scope: scope{follow: true}}
			l.charts[key] = cv
		}
		for _, v := range of[key] {
			drawn[v] = true
		}
		rows = append(rows, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 2, Bottom: 8}.Layout(gtx, func(gtx C) D { return u.paneChartView(gtx, part, cv, of[key]) })
		}))
	}
	for _, v := range part.values {
		if drawn[v] {
			continue
		}
		rows = append(rows, layout.Rigid(func(gtx C) D {
			ink := c.Text
			if v.states != nil && v.last != nil {
				_, kind := stateOf(v.last, *v.states)
				ink = c.Kind(kind)
			}
			return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
					layout.Rigid(th.Label(12, c.Muted, cmp.Or(u.shownOwn(part, v), u.anon.shownText(part.name))).Layout),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, th.Code(13, ink, u.valueNow(v)).Layout))
			})
		}))
	}
	for _, v := range part.values {
		rows = append(rows, layout.Rigid(func(gtx C) D { return u.limitLine(gtx, part, v, l) }))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

// limitLine says what a value is held to, and offers to change it.
func (u *ui) limitLine(gtx C, part *watchedPart, v *watchedValue, l *paneLine) D {
	th, tr := u.th, u.tr
	c := th.C
	said := u.limitSays(v)
	if said == "" && !v.hand && (v.states != nil || !v.place.Quantity.Fills()) {
		return D{} // nothing is asked of it, and few would
	}
	name := cmp.Or(u.shownOwn(part, v), u.anon.shownText(part.name))
	if said == "" {
		said = tr.T("native.watch.limit.none")
	}
	return layout.Inset{Top: 2}.Layout(gtx, func(gtx C) D {
		parts := []layout.FlexChild{layout.Flexed(1, th.Label(12, c.Muted, name+" : "+said).Layout)}
		if u.may(accounts.Operator) {
			parts = append(parts, layout.Rigid(th.Button(clickFor(l.limits, v.reading), kit.Ghost, tr.T("native.watch.limit.change")).Smaller().Layout))
			if v.hand {
				parts = append(parts, layout.Rigid(th.Button(clickFor(l.forget, v.reading), kit.Ghost, tr.T("native.watch.forget")).Smaller().Layout))
			}
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, parts...)
	})
}

// limitSays is a band in words: "alert above 90 % for 5 min, its own".
func (u *ui) limitSays(v *watchedValue) string {
	b := v.band
	wrong := wrongStates(b, v.states)
	if b == nil || b.Min == nil && b.Max == nil && len(wrong) == 0 {
		return ""
	}
	tr, write := u.tr, u.writesLimit(v)
	var said string
	switch {
	case v.states != nil:
		words := make([]string, len(wrong))
		for i, value := range wrong {
			words[i] = u.word(v.states.Labels[value])
		}
		if len(words) == 0 {
			return ""
		}
		said = tr.T("native.watch.limit.when", "states", strings.Join(words, ", "))
	case b.Min != nil && b.Max != nil:
		said = tr.T("native.watch.limit.outside", "min", write(*b.Min), "max", write(*b.Max))
	case b.Max != nil:
		said = tr.T("native.watch.limit.above", "max", write(*b.Max))
	default:
		said = tr.T("native.watch.limit.below", "min", write(*b.Min))
	}
	if b.ForSeconds > 0 {
		said = tr.T("native.watch.limit.for", "what", said, "time", lengthShort(time.Duration(b.ForSeconds)*time.Second))
	}
	if !b.AlertEnabled {
		said = tr.T("native.watch.limit.quiet", "what", said)
	}
	if b.Own && !v.hand {
		said = tr.T("native.watch.limit.own", "what", said)
	}
	return said
}

// chartLines are the lines of a chart over the panel's period, or over what it was zoomed
// to.
func (u *ui) chartLines(gtx C, cv *paneChart, values []*watchedValue, span time.Duration, name func(*watchedValue) string) shownChart {
	over := lookback{span: span, steps: maxSteps}
	if !cv.scope.follow && cv.scope.to.After(cv.scope.from) {
		over = lookback{span: cv.scope.to.Sub(cv.scope.from).Truncate(time.Second), steps: maxSteps, end: cv.scope.to.Truncate(time.Second)}
	}
	ch := shownChart{mode: modeRaw, live: true, spec: plotSpec{window: span, scope: &cv.scope, style: preset.StyleLine}}
	zero := true
	for i, v := range values {
		if i == maxSeries {
			ch.capped = len(values) - maxSeries
			break
		}
		points, ok := u.curveOver(gtx, v, over, false)
		if !ok && !cv.scope.follow {
			points, _ = u.curveOver(gtx, v, lookback{span: span, steps: maxSteps}, false) // while the closer look is read
		}
		every := time.Duration(v.session.IntervalMs) * time.Millisecond
		ch.unit = v.unit
		if v.rate() {
			ch.mode = modeRate
		}
		ch.lines = append(ch.lines, line{label: name(v), colour: u.th.C.Series(i), format: u.writesOf(v), points: withGaps(points, max(over.step(), every))})
		if !v.rate() {
			ch.spec.limits(v.band, &preset.Threshold{WarnMin: v.limits.WarnMin, WarnMax: v.limits.WarnMax})
		}
		zero = zero && !slices.ContainsFunc(points, func(s sample) bool { return s.v != nil && *s.v < 0 })
	}
	ch.spec.zero = zero && values[0].place.Quantity != watch.Temperature
	return ch
}

// valueName is what a value is called in a legend of its part.
func (u *ui) valueName(part *watchedPart) func(*watchedValue) string {
	return func(v *watchedValue) string { return cmp.Or(u.shownOwn(part, v), u.anon.shownText(part.name)) }
}

func (u *ui) paneChartView(gtx C, part *watchedPart, cv *paneChart, values []*watchedValue) D {
	th := u.th
	ch := u.chartLines(gtx, cv, values, paneSpans[u.watching.pane.period], u.valueName(part))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return u.chartHead(gtx, cv, ch, values, "maximize") }),
		layout.Rigid(layout.Spacer{Height: 8}.Layout),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Dp(170)))
			u.plotWith(gtx, &cv.st, ch.lines, ch.spec)
			return D{Size: gtx.Constraints.Max}
		}),
		layout.Rigid(func(gtx C) D {
			if ch.capped == 0 {
				return D{}
			}
			return th.Label(11, th.C.Muted, u.tr.T("monitor.seriesCapped", "count", ch.capped, "max", maxSeries)).Layout(gtx)
		}))
}

// chartHead is the legend, each line with what it is now, and what can be done with it.
func (u *ui) chartHead(gtx C, cv *paneChart, ch shownChart, values []*watchedValue, enlarge string) D {
	th := u.th
	c := th.C
	if cv.png.Clicked(gtx) {
		u.chartPicture(gtx, &cv.st, ch)
	}
	if cv.csv.Clicked(gtx) {
		u.saveExport(export{name: "snmp-monitor-" + ch.mode + ".csv", filter: csvFilter,
			data:  []byte(visibleCSV(ch.lines, cv.st.t0, cv.st.t0.Add(cv.st.span), ch.mode, ch.unit)),
			saved: message{key: "monitor.csvExported"}})
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			var items []func(C) D
			for i, l := range ch.lines {
				items = append(items, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							size := image.Pt(gtx.Dp(14), gtx.Dp(2))
							kit.Fill(gtx, l.colour, image.Rectangle{Max: size}, 0)
							return D{Size: size}
						}),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(th.Label(12, c.TextLight, l.label+" "+u.valueNow(values[i])).Layout))
				})
			}
			dims := kit.Flow(gtx, 12, items...)
			dims.Size.X = gtx.Constraints.Max.X
			return dims
		}),
		layout.Rigid(func(gtx C) D {
			if cv.scope.follow {
				return D{}
			}
			return u.liveButton(gtx, &cv.live, false)
		}),
		layout.Rigid(layout.Spacer{Width: 6}.Layout),
		layout.Rigid(func(gtx C) D {
			if enlarge == "" {
				return D{}
			}
			return th.Tip(&cv.fullTip, u.tr.T("monitor.fullscreen")).Layout(gtx, func(gtx C) D { return u.smallIcon(gtx, &cv.enlarge, enlarge, c.Muted) })
		}))
}

// watchPaneFoot says which models the device follows, and what can be done with all of it.
func (u *ui) watchPaneFoot(gtx C, d *watchedDevice) D {
	p := u.watching.pane
	th, tr := u.th, u.tr
	c := th.C
	own := 0
	for _, part := range d.parts {
		for _, v := range part.values {
			if v.band != nil && v.band.Own && !v.hand {
				own++
			}
		}
	}
	said := tr.T("native.watch.follows.none")
	if models := u.modelsOf(d); len(models) > 0 {
		said = tr.T("native.watch.follows.some", "count", len(models), "models", u.anon.shownText(strings.Join(models, ", ")))
		if own > 0 {
			said += " · " + tr.T("native.watch.follows.own", "count", own)
		}
	}
	pause, mark := tr.T("native.watch.pause"), "pause"
	if !d.running {
		pause, mark = tr.T("native.watch.resume"), "play"
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, th.Label(12, c.Muted, said).Wrapped(2).Layout),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(u.forRole(&p.pause, accounts.Operator, th.Button(&p.pause, kit.Tertiary, pause).WithIcon(mark).Smaller())),
		layout.Rigid(layout.Spacer{Width: 6}.Layout),
		layout.Rigid(u.forRole(&p.add, accounts.Operator, th.Button(&p.add, kit.Tertiary, tr.T("native.watch.add")).WithIcon("plus").Smaller())),
		layout.Rigid(layout.Spacer{Width: 6}.Layout),
		layout.Rigid(func(gtx C) D {
			if len(u.deviceActions(d)) == 0 {
				return D{}
			}
			return u.moreButton(&p.dots, &p.menu)(gtx)
		}))
}

// spanText is a period in a few characters.
func (u *ui) spanText(d time.Duration) string {
	if d >= 48*time.Hour {
		return u.tr.T("native.watch.days", "count", int(d/(24*time.Hour)))
	}
	return trim(d.Hours()) + " h"
}

// sampleRow is a line of a chart's readings: when, and each of its values then.
type sampleRow struct {
	at time.Time
	of []*float64
}

// samplesTable lines up the readings of a chart, the newest first.
func samplesTable(lines []line, from time.Time) (out []sampleRow) {
	at := map[int64]int{}
	for i, l := range lines {
		for _, s := range l.points {
			if s.v == nil || s.at.Before(from) {
				continue
			}
			k := s.at.Unix()
			j, ok := at[k]
			if !ok {
				j = len(out)
				at[k], out = j, append(out, sampleRow{at: s.at, of: make([]*float64, len(lines))})
			}
			out[j].of[i] = s.v
		}
	}
	slices.SortFunc(out, func(a, b sampleRow) int { return b.at.Compare(a.at) })
	return out
}

// lineStats are the lowest, the mean, the highest and the 95th percentile of a line.
func lineStats(l line, from time.Time) (lo, mean, hi, p95 float64, ok bool) {
	var all []float64
	n, sum := 0, 0.0
	lo, hi = math.Inf(1), math.Inf(-1)
	for _, s := range l.points {
		if s.v == nil || s.at.Before(from) {
			continue
		}
		all = append(all, *s.v)
		lo, hi = min(lo, lowOf(s)), max(hi, highOf(s))
		k := max(s.n, 1)
		n, sum = n+k, sum+*s.v*float64(k)
	}
	if n == 0 {
		return 0, 0, 0, 0, false
	}
	slices.Sort(all)
	return lo, sum / float64(n), hi, all[min(len(all)-1, int(float64(len(all))*0.95))], true
}

// watchFull is a chart over the whole page, with what it is made of under it.
func (u *ui) watchFull(gtx C) (D, bool) {
	p := u.watching.pane
	d := u.watching.book.of[p.address]
	if d == nil {
		return D{}, false
	}
	cv := p.full
	i := slices.IndexFunc(d.parts, func(part *watchedPart) bool { return part.key == cv.part })
	if i < 0 {
		return D{}, false
	}
	part := d.parts[i]
	_, of := u.chartsOf(part)
	values := of[cv.key]
	if len(values) == 0 {
		return D{}, false
	}
	title := u.deviceName(d.address) + " · " + u.anon.shownText(part.name)
	return u.fullOf(gtx, cv, title, u.chartLines(gtx, cv, values, paneSpans[p.period], u.valueName(part)), values), true
}

func (u *ui) fullOf(gtx C, cv *paneChart, title string, ch shownChart, values []*watchedValue) D {
	th, tr := u.th, u.tr
	c := th.C
	from := gtx.Now.Add(-ch.spec.window)
	if !cv.scope.follow {
		from = cv.scope.from
	}
	cv.table.Update(gtx)
	return layout.UniformInset(14).Layout(gtx, func(gtx C) D {
		return th.Card(gtx, 14, func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			gap := layout.Rigid(layout.Spacer{Height: 8}.Layout)
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, th.Label(15, c.Text, title).Bold().Layout),
						layout.Rigid(th.Button(&cv.png, kit.Tertiary, "PNG").WithIcon("download").Smaller().Layout),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(th.Button(&cv.csv, kit.Tertiary, "CSV").WithIcon("download").Smaller().Layout))
				}), gap,
				layout.Rigid(func(gtx C) D { return u.chartHead(gtx, cv, ch, values, "minimize") }), gap,
				layout.Flexed(1, func(gtx C) D {
					gtx.Constraints = layout.Exact(gtx.Constraints.Max)
					u.plotWith(gtx, &cv.st, ch.lines, ch.spec)
					return D{Size: gtx.Constraints.Max}
				}), gap,
				layout.Rigid(func(gtx C) D {
					var rows []layout.FlexChild
					for _, l := range ch.lines {
						if lo, mean, hi, p95, ok := lineStats(l, from); ok {
							rows = append(rows, layout.Rigid(th.Label(12, c.Muted, tr.T("native.watch.stats", "name", l.label,
								"min", l.format(lo), "mean", l.format(mean), "max", l.format(hi), "p95", l.format(p95))).Layout))
						}
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
				}), gap,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, min(gtx.Dp(200), gtx.Constraints.Max.Y/3)))
					return u.chartReadings(gtx, cv, ch, from)
				}))
		})
	})
}

func (u *ui) chartReadings(gtx C, cv *paneChart, ch shownChart, from time.Time) D {
	th, tr := u.th, u.tr
	n := 0
	for _, l := range ch.lines {
		n += len(l.points)
	}
	if n != cv.made || cv.list == nil {
		cv.list, cv.made = samplesTable(ch.lines, from), n
	}
	cols := []kit.TableColumn{{Title: tr.T("monitor.tableTime"), ID: "time", Width: 170}}
	for i, l := range ch.lines {
		cols = append(cols, kit.TableColumn{Title: l.label, ID: strconv.Itoa(i), Width: 110, Grow: 1, Mono: true})
	}
	return th.Table(&cv.table, kit.TableModel{Columns: cols, Rows: len(cv.list), Version: n,
		Key: func(row int) any { return cv.list[row].at.Unix() },
		Text: func(row, col int) string {
			r := cv.list[row]
			switch {
			case col == 0:
				return r.at.Local().Format("2006-01-02 15:04:05")
			case col-1 < len(r.of) && r.of[col-1] != nil && col-1 < len(ch.lines):
				return ch.lines[col-1].format(*r.of[col-1])
			}
			return "—"
		}}).Layout(gtx)
}

// watchRemoval asks before a device is watched no more: its readings go with it.
type watchRemoval struct {
	of      string
	dlg     kit.Dialog
	yes, no widget.Clickable
}

func (u *ui) watchRemovalView(gtx C, r *watchRemoval) {
	th, tr := u.th, u.tr
	d := u.watching.book.of[r.of]
	if d == nil || r.dlg.Dismissed(gtx) || r.no.Clicked(gtx) {
		u.watching.pane.removing = nil
		return
	}
	shared := 0
	for _, s := range d.sessions {
		if len(s.Targets) > 1 {
			shared = max(shared, len(s.Targets)-1)
		}
	}
	if r.yes.Clicked(gtx) {
		sessions := slices.Clone(d.sessions)
		u.watching.pane = nil
		go u.deleteSessions(sessions)
		return
	}
	th.Dialog(&r.dlg, tr.T("native.watch.stopTitle", "device", u.deviceName(d.address))).WithIcon("trash-2").Wide(460).Fitted().Layout(gtx,
		func(gtx C) D {
			said := tr.T("native.watch.stopSure", "count", d.count)
			if shared > 0 {
				said += " " + tr.T("native.watch.stopShared", "count", shared)
			}
			return layout.UniformInset(20).Layout(gtx, th.Label(13, th.C.Text, said).Wrapped(6).Layout)
		},
		func(gtx C) D {
			return layout.Flex{Spacing: layout.SpaceStart}.Layout(gtx,
				layout.Rigid(th.Button(&r.no, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(th.Button(&r.yes, kit.Danger, tr.T("native.watch.stop")).Layout))
		})
}

func (u *ui) deleteSessions(sessions []*storage.Session) {
	for _, s := range sessions {
		_ = u.app.MonitorStop(s.ID) // one that is stopped already
		if err := u.app.MonitorDeleteSession(s.ID); err != nil {
			u.failed(err)
			break
		}
	}
	u.m.reloadSoon(false)
}
