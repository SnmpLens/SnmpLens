package native

import (
	"cmp"
	"image"
	"image/color"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/watch"
)

// The Monitoring page (design/monitoring.md): a line a device, what is wrong first and the
// others by site, by group or by kind, and the device chosen beside them.

// What the devices are gathered by, as it is kept.
const (
	watchBySite  = "site"
	watchByGroup = "group"
	watchByKind  = "kind"
	watchByWhat  = "what"
	watchByNone  = "none"
)

var watchGroupings = []string{watchBySite, watchByGroup, watchByKind, watchByWhat, watchByNone}

const (
	// The width of the device's panel, and what the list keeps beside it.
	watchPaneWidth  unit.Dp = 560
	minWatchPane    unit.Dp = 400
	maxWatchPane    unit.Dp = 1100
	listBesidePane  unit.Dp = 540
	watchFewDevices         = 25 // whose groups are open until somebody folds them
	watchPlacesKept         = 30 * time.Second
)

// watchPage is its state.
type watchPage struct {
	book watchBook
	// overrun is what the poll clock says of the sessions that cannot keep their cadence.
	overrun map[string]monitor.Overrun
	curves  smallCurves

	list     kit.Table
	beside   string // the row of the device shown beside the list
	rows     []watchRow
	rev      int
	made     madeOf
	by       kit.Select
	search   widget.Editor
	typedAt  time.Time
	searched string
	only     watch.Condition // the condition kept, Unread and any for all
	any      bool
	chips    map[watch.Condition]*widget.Clickable
	allChip  widget.Clickable
	open     map[string]bool // the groups somebody opened or folded

	models, start, more widget.Clickable
	menu                kit.Menu

	pane   *watchPane
	side   edged
	limits *limitForm
	adding *watchAdd
	what   byWhat
	// library is the page of the models, in the place of the list; nil when it is not open.
	library *modelsPage

	// where is the site, the group and the kind of each device and of each target, worked
	// out now and then.
	where   map[string]watchPlace
	whereAt time.Time
	whereOf whereFor
	// labels are the names of the targets, of labelsOf.
	labels   map[string]string
	labelsOf *app.TargetBook
}

// watchPlace is where a device goes.
type watchPlace struct{ site, group, kind string }

// whereFor is what the places were worked out for.
type whereFor struct {
	watched int
	book    *app.TargetBook
}

// madeOf is what the rows were made of: they are made again when it is no longer so.
type madeOf struct {
	book     int
	by       string
	searched string
	only     watch.Condition
	any      bool
	opened   int
	whereAt  time.Time
	locale   string
	labels   *app.TargetBook
	anon     bool
}

// watchRow is a row of the list: a device, or the title of those after it.
type watchRow struct {
	group  *watchGroup
	device *watchedDevice
	// part is the one a search found, told in the place of the device's worst.
	part *watchedPart
}

type watchGroup struct {
	key, name string
	icon      string
	devices   []*watchedDevice
	// wrong is the one of what is wrong, which does not fold.
	wrong, open bool
}

func (p *watchPage) ensure() {
	if p.chips != nil {
		return
	}
	p.chips, p.open, p.any = map[watch.Condition]*widget.Clickable{}, map[string]bool{}, true
	for _, c := range conditions {
		p.chips[c] = &widget.Clickable{}
	}
	p.search.SingleLine, p.search.Submit = true, true
}

// grouping is what the devices are gathered by.
func (p *watchPage) grouping() string { return watchGroupings[p.by.Selected] }

// deviceName is what a device is called.
func (u *ui) deviceName(address string) string {
	p := &u.watching
	if p.labels == nil || p.labelsOf != u.known.book {
		p.labels, p.labelsOf = targetLabels(u.known.book), u.known.book
	}
	return u.anon.shownTarget(p.labels, address)
}

// watchPlaces says where each device goes: written on the target, said by the device, or
// that of what it is plugged into, as on the map.
func (u *ui) watchPlaces(gtx C) {
	p := &u.watching
	book := u.known.book
	now := whereFor{len(p.book.devices), book}
	if p.where != nil && p.whereOf == now && gtx.Now.Sub(p.whereAt) < watchPlacesKept {
		return
	}
	p.where, p.whereAt, p.whereOf = make(map[string]watchPlace, len(p.book.devices)), gtx.Now, now
	var seen []topology.Sighting
	at := map[string]int{}
	add := func(address string) {
		if _, ok := at[address]; ok {
			return
		}
		var s topology.Sighting
		if k := u.network.topo.seen[address]; k != nil {
			s = k.Sighting
		}
		s.Address = address
		at[address], seen = len(seen), append(seen, s)
	}
	for _, d := range p.book.devices {
		add(d.address)
	}
	if book != nil {
		for _, t := range book.List {
			add(t.Address)
		}
	}
	ours := len(seen)
	for address := range u.network.topo.seen {
		add(address)
	}
	g, ids := topology.Draw(seen)
	written, kinds := map[string]string{}, map[string]string{}
	for _, n := range g.Nodes {
		kinds[n.ID] = n.Kind
	}
	groups := map[string]string{}
	if book != nil {
		for address, i := range at {
			place := book.Place(address)
			if site := cmp.Or(place.Site, place.Building); site != "" && ids[i] != "" {
				written[ids[i]] = site
			}
		}
		for _, o := range book.Groups {
			groups[o.ID] = o.Name
		}
	}
	sites := map[string]string{}
	found, _ := topology.Sites(&g, written)
	for _, o := range found {
		for _, id := range o.Nodes {
			sites[id] = o.Name
		}
	}
	for i, s := range seen[:ours] {
		w := watchPlace{site: sites[ids[i]], kind: kinds[ids[i]]}
		if book != nil {
			w.group = groups[book.GroupOf(s.Address)]
		}
		p.where[s.Address] = w
	}
}

// makeRows lists the devices again when something they are listed by has changed.
func (u *ui) makeRows(gtx C) {
	p := &u.watching
	u.watchPlaces(gtx)
	now := madeOf{book: p.book.version, by: p.grouping(), searched: p.searched, only: p.only, any: p.any, opened: len(p.open),
		whereAt: p.whereAt, locale: u.tr.Locale(), labels: u.known.book, anon: u.anon.on}
	if now == p.made {
		return
	}
	p.made = now
	p.rev++
	p.rows = p.rows[:0]
	labels := targetLabels(u.known.book)
	name := func(d *watchedDevice) string { return u.anon.shownTarget(labels, d.address) }
	narrowed := p.searched != "" || !p.any
	parts := map[*watchedDevice]*watchedPart{}
	var wrong, all []*watchedDevice
	for _, d := range p.book.devices {
		if !p.any && d.cond != p.only {
			continue
		}
		if p.searched != "" {
			ok, part := u.deviceMatches(d, name(d), p.searched)
			if !ok {
				continue
			}
			if part != nil {
				parts[d] = part
			}
		}
		all = append(all, d)
		if d.cond >= watch.Attention {
			wrong = append(wrong, d)
		}
	}
	byName := func(a, b *watchedDevice) int { return kit.NaturalCompare(name(a), name(b)) }
	put := func(g *watchGroup) {
		p.rows = append(p.rows, watchRow{group: g})
		if !g.open {
			return
		}
		for _, d := range g.devices {
			if !g.wrong && d.cond >= watch.Attention {
				continue // it is above, with what is wrong
			}
			p.rows = append(p.rows, watchRow{device: d, part: parts[d]})
		}
	}
	if len(wrong) > 0 {
		slices.SortStableFunc(wrong, func(a, b *watchedDevice) int {
			return cmp.Or(cmp.Compare(b.cond, a.cond), a.wrongSince().Compare(b.wrongSince()), byName(a, b))
		})
		put(&watchGroup{key: "!", devices: wrong, wrong: true, open: true})
	}
	of := map[string]*watchGroup{}
	var groups []*watchGroup
	for _, d := range all {
		where := p.where[d.address]
		g := watchGroup{}
		switch p.grouping() {
		case watchBySite:
			g.key, g.name = topology.SiteKey(where.site), where.site
		case watchByGroup:
			g.key, g.name = where.group, where.group
		case watchByKind:
			g.key, g.name, g.icon = where.kind, u.tr.T(topoKindKey(where.kind)), topoKindIcon(where.kind)
		}
		if of[g.key] == nil {
			of[g.key], groups = &g, append(groups, &g)
		}
		of[g.key].devices = append(of[g.key].devices, d)
	}
	slices.SortStableFunc(groups, func(a, b *watchGroup) int {
		// Those nobody says anything of are last.
		return cmp.Or(cmp.Compare(b2i(a.key == ""), b2i(b.key == "")), kit.NaturalCompare(a.name, b.name))
	})
	for _, g := range groups {
		slices.SortStableFunc(g.devices, byName)
		chosen, said := p.open[p.grouping()+" "+g.key]
		if g.open = len(all) <= watchFewDevices || len(groups) == 1; said {
			g.open = chosen
		}
		g.open = g.open || narrowed
		put(g)
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// wrongSince is since when a device is as it is, for what is wrong: the longest first.
func (d *watchedDevice) wrongSince() time.Time {
	switch {
	case d.cond == watch.Silent:
		return d.since
	case d.worst != nil && !d.worst.head.raised.IsZero():
		return d.worst.head.raised
	}
	return time.Unix(1<<40, 0)
}

// deviceMatches says whether a search finds a device, and by which part of it when it is
// not by its own name.
func (u *ui) deviceMatches(d *watchedDevice, name, search string) (bool, *watchedPart) {
	has := func(texts ...string) bool {
		return slices.ContainsFunc(texts, func(t string) bool { return strings.Contains(strings.ToLower(t), search) })
	}
	where := u.watching.where[d.address]
	if has(name, u.anon.shownAddr(d.address), where.site, where.group) || has(u.modelsOf(d)...) {
		return true, nil
	}
	for _, part := range d.parts {
		if has(u.anon.shownText(part.name), u.tr.T(familyNames[part.family])) {
			return true, part
		}
		for _, v := range part.values {
			object, _ := u.names.of(v.reading)
			if has(v.own, object) || strings.HasPrefix(v.reading, strings.TrimPrefix(search, ".")) && strings.Count(search, ".") > 2 {
				return true, part
			}
		}
	}
	return false, nil
}

func (u *ui) watchingUpdate(gtx C, f frame) {
	p := &u.watching
	p.ensure()
	p.overrun = f.overrun
	u.targetsNow(gtx)
	p.book.follow(f, u.names.rev(u.tr.Locale()), naming{of: u.names.of, say: u.tr.T, word: u.word})
	if p.by.Update(gtx, len(watchGroupings)) {
		p.list.Forget()
	}
	if p.start.Clicked(gtx) {
		u.openWatch()
	}
	if p.models.Clicked(gtx) {
		u.openModels("")
	}
	if p.allChip.Clicked(gtx) {
		p.any = true
	}
	for cond, chip := range p.chips {
		if chip.Clicked(gtx) {
			p.any = !p.any && p.only == cond // pressed again, it lets go
			p.only = cond
		}
	}
	for {
		ev, ok := p.search.Update(gtx)
		if !ok {
			break
		}
		switch ev.(type) {
		case widget.SubmitEvent:
			p.typedAt = time.Unix(0, 0)
		case widget.ChangeEvent:
			p.typedAt = gtx.Now
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(searchPause)})
		}
	}
	if !p.typedAt.IsZero() && gtx.Now.Sub(p.typedAt) >= searchPause {
		p.typedAt, p.searched = time.Time{}, strings.ToLower(strings.TrimSpace(p.search.Text()))
	}
	if p.grouping() == watchByWhat {
		u.whatUpdate(gtx)
		return
	}
	for _, ev := range p.list.Update(gtx) {
		if ev.Row < 0 || ev.Row >= len(p.rows) {
			continue
		}
		row := p.rows[ev.Row]
		switch {
		case ev.Kind == kit.TableClick && row.group != nil && !row.group.wrong:
			p.open[p.grouping()+" "+row.group.key] = !row.group.open
			p.made = madeOf{}
		case (ev.Kind == kit.TableClick || ev.Kind == kit.TableKey && (ev.Name == key.NameReturn || ev.Name == key.NameEnter)) && row.device != nil:
			u.openWatched(row.device.address, row.part)
		}
	}
	u.makeRows(gtx)
}

// watchingView is the page: the list, and the device chosen beside it.
func (u *ui) watchingView(gtx C, f frame) D {
	u.watchingUpdate(gtx, f)
	p := &u.watching
	defer u.readCurves(gtx)
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second)}) // when each was read
	if p.library != nil {
		return u.modelsView(gtx, f)
	}
	if p.pane != nil && p.pane.full != nil {
		if d, ok := u.watchFull(gtx); ok {
			return d
		}
		p.pane.full = nil
	}
	return layout.Inset{Top: 12, Left: 16, Right: 16, Bottom: 12}.Layout(gtx, func(gtx C) D {
		if p.pane == nil {
			return u.watchList(gtx)
		}
		return u.beside(gtx, u.watchList, u.watchPaneView)
	})
}

// beside lays a panel at the right of a list, or alone where there is no room for both.
func (u *ui) beside(gtx C, list, pane layout.Widget) D {
	side := &u.watching.side
	size := gtx.Constraints.Max
	if size.X < gtx.Dp(listBesidePane+minWatchPane) {
		return pane(gtx)
	}
	room := size.X - gtx.Dp(listBesidePane)
	side.update(gtx, watchPaneWidth, minWatchPane, maxWatchPane, gtx.Metric.PxToDp(room), true)
	right := side.widthIn(gtx, watchPaneWidth, room)
	gap := gtx.Dp(12)
	dims := layout.Flex{}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			return list(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(right-gap, size.Y))
			return pane(gtx)
		}))
	side.between(gtx, u.th, size.X-right+gap/2, size.Y, right)
	return dims
}

// watchList is the title, what narrows the list, and the list.
func (u *ui) watchList(gtx C) D {
	p := &u.watching
	th, tr := u.th, u.tr
	c := th.C
	if len(p.book.devices) == 0 {
		return u.watchNothing(gtx)
	}
	gap := layout.Rigid(layout.Spacer{Height: 10}.Layout)
	head := func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(th.Label(17, c.Text, tr.T("native.watch.title")).Bold().Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Flexed(1, th.Label(12, c.Muted, tr.T("native.watch.counted", "devices", len(p.book.devices), "values", counted(p.book.count, tr.Locale()))).Layout),
			layout.Rigid(u.moreButton(&p.more, &p.menu)),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(th.Button(&p.models, kit.Secondary, tr.T("native.models.title")).WithIcon("layers").Layout),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(u.forRole(&p.start, accounts.Operator, th.Button(&p.start, kit.Primary, tr.T("native.watch.start")).WithIcon("plus"))))
	}
	find := func(gtx C) D {
		words := []string{tr.T("native.watch.by.site"), tr.T("native.watch.by.group"), tr.T("native.watch.by.kind"), tr.T("native.watch.by.what"), tr.T("native.watch.by.none")}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, th.Field(&p.search, tr.T("native.watch.search")).WithIcon("search").Layout),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(th.Select(&p.by, words...).Wide(210).Called(tr.T("native.map.bar.group")).Layout))
	}
	chips := func(gtx C) D {
		items := []func(C) D{func(gtx C) D {
			return u.chip(gtx, &p.allChip, tr.T("native.watch.any"), p.any, color.NRGBA{}, false, th.Label(12, c.Muted, strconv.Itoa(len(p.book.devices))).Bold().Layout)
		}}
		for _, cond := range conditions {
			n := p.book.conds[cond]
			if on := !p.any && p.only == cond; n > 0 || on {
				items = append(items, func(gtx C) D {
					return u.chip(gtx, p.chips[cond], tr.T(condWords[cond]), on, color.NRGBA{}, false, th.Label(12, condColour(c, cond), strconv.Itoa(n)).Bold().Layout)
				})
			}
		}
		return kit.Flow(gtx, 6, items...)
	}
	if p.grouping() == watchByWhat {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(head), gap, layout.Rigid(find), gap, layout.Flexed(1, u.whatView))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(head), gap, layout.Rigid(find), gap, layout.Rigid(chips), gap,
		layout.Flexed(1, u.watchTable))
}

// watchNothing is the page of whoever watches nothing yet.
func (u *ui) watchNothing(gtx C) D {
	p := &u.watching
	th, tr := u.th, u.tr
	return layout.Center.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(520))
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "activity", 30, th.C.Accent) }),
			layout.Rigid(layout.Spacer{Height: 12}.Layout),
			layout.Rigid(th.Label(16, th.C.Text, tr.T("native.watch.none")).Bold().Layout),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(th.Label(13, th.C.Muted, tr.T("native.watch.noneHint")).Wrapped(4).Aligned(text.Middle).Layout),
			layout.Rigid(layout.Spacer{Height: 16}.Layout),
			layout.Rigid(u.forRole(&p.start, accounts.Operator, th.Button(&p.start, kit.Primary, tr.T("native.watch.start")).WithIcon("plus"))),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Rigid(th.Button(&p.models, kit.Ghost, tr.T("native.models.title")).Smaller().Layout))
	})
}

// The columns of the list.
const (
	watchState = iota
	watchName
	watchWorst
	watchHour
	watchWhat
	watchRead
)

func (u *ui) watchTable(gtx C) D {
	p := &u.watching
	th, tr := u.th, u.tr
	c := th.C
	if len(p.rows) == 0 {
		return th.Card(gtx, 24, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Center.Layout(gtx, th.Label(13, c.Muted, tr.T("common.noResults")).Layout)
		})
	}
	now := gtx.Now
	cols := []kit.TableColumn{
		{Title: tr.T("native.watch.col.state"), ID: "state", Width: 138},
		{Title: tr.T("native.watch.col.device"), ID: "device", Width: 124, Grow: 1},
		{Title: tr.T("native.watch.col.worst"), ID: "worst", Width: 180, Grow: 2.4},
		{Title: tr.T("native.watch.col.hour"), ID: "hour", Width: 110, Grow: 0.4, NoSort: true},
	}
	if gtx.Metric.PxToDp(gtx.Constraints.Max.X) >= 900 {
		cols = append(cols, kit.TableColumn{Title: tr.T("native.watch.col.what"), ID: "what", Width: 180, Grow: 1.8},
			kit.TableColumn{Title: tr.T("native.watch.col.read"), ID: "read", Width: 110, End: true})
	}
	said := func(row, col int) string {
		d := p.rows[row].device
		if d == nil {
			return ""
		}
		switch col {
		case watchState:
			return tr.T(condWords[d.cond])
		case watchName:
			return u.deviceName(d.address)
		case watchWorst:
			if part := p.rows[row].part; part != nil {
				return u.partSays(part, now)
			}
			return u.deviceLine(d, now)
		case watchWhat:
			return u.watchesWhat(d)
		case watchRead:
			return u.readAgo(d.at, now)
		}
		return ""
	}
	// The line of the device beside the list, until the arrows go to another.
	beside := ""
	if p.pane != nil {
		beside = "d " + p.pane.address
	}
	if beside != p.beside {
		if p.beside = beside; beside != "" {
			p.list.Select(beside)
		} else {
			p.list.Select()
		}
	}
	return th.Table(&p.list, kit.TableModel{
		Columns: cols, Rows: len(p.rows), Version: p.rev,
		Key: func(row int) any {
			if r := p.rows[row]; r.group == nil {
				return "d " + r.device.address
			}
			return "g " + p.grouping() + " " + p.rows[row].group.key
		},
		Text: said,
		SortKey: func(row, col int) string {
			d := p.rows[row].device
			switch {
			case d == nil:
				return ""
			case col == watchState:
				return strconv.Itoa(int(watch.Silent - d.cond))
			case col == watchRead:
				return strconv.FormatInt(d.at.Unix(), 10)
			}
			return said(row, col)
		},
		Across:  func(row int) bool { return p.rows[row].group != nil },
		Heading: func(gtx C, row int) D { return u.watchHeading(gtx, p.rows[row].group) },
		Open:    func(row int) (bool, bool) { g := p.rows[row].group; return g.open, !g.wrong },
		Cell: func(gtx C, row, col int) D {
			d := p.rows[row].device
			switch col {
			case watchState:
				return u.condMark(gtx, d.cond)
			case watchName:
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(th.Label(13, c.Text, said(row, col)).Bold().Layout),
					layout.Rigid(func(gtx C) D { return u.maintenanceMark(gtx, "watched", d.address) }))
			case watchWorst:
				ink := c.TextLight
				if d.cond >= watch.Attention {
					ink = c.Text
				}
				return th.Label(13, ink, said(row, col)).Layout(gtx)
			case watchHour:
				return u.hourOf(gtx, d, p.rows[row].part)
			}
			return th.Label(13, c.Muted, said(row, col)).Layout(gtx)
		},
	}).Layout(gtx)
}

// condMark is a condition: its icon and its word, in its colour.
func (u *ui) condMark(gtx C, cond watch.Condition) D {
	col := condColour(u.th.C, cond)
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return icon.Layout(gtx, condIcons[cond], 14, col) }),
		layout.Rigid(layout.Spacer{Width: 6}.Layout),
		layout.Rigid(u.th.Label(13, col, u.tr.T(condWords[cond])).Medium().Layout))
}

// hourOf is the last hour of what a device's line is about.
func (u *ui) hourOf(gtx C, d *watchedDevice, part *watchedPart) D {
	th := u.th
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(18))
	part = cmp.Or(part, d.worst)
	latency := part == nil || part.head == nil
	var v *watchedValue
	switch {
	case !latency:
		v = part.head
	case len(d.parts) > 0:
		v = d.parts[0].values[0]
	}
	if v == nil || v.states != nil {
		return D{Size: size}
	}
	values, ok := u.curveOver(gtx, v, lastFor(time.Hour), latency)
	if !ok {
		return D{Size: size}
	}
	from := gtx.Now.Add(-time.Hour)
	if !slices.ContainsFunc(values, func(s sample) bool { return s.v != nil && s.at.After(from) }) {
		return th.Label(12, th.C.Muted, u.tr.T("native.watch.noReading")).Layout(gtx)
	}
	cond := v.cond
	if latency {
		cond = watch.Normal
	}
	return u.drawCurve(gtx, size, values, v.limits, time.Hour, curveColour(th.C, cond), cond >= watch.Attention)
}

// watchHeading is the title of a group: what is wrong, or a site with how its devices are.
func (u *ui) watchHeading(gtx C, g *watchGroup) D {
	th, tr := u.th, u.tr
	c := th.C
	values := 0
	for _, d := range g.devices {
		values += d.count
	}
	return layout.Inset{Left: 10, Right: 10, Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
		space := layout.Rigid(layout.Spacer{Width: 10}.Layout)
		if g.wrong {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Label(13, c.Text, tr.T("native.watch.wrong")).Bold().Layout), space,
				layout.Flexed(1, th.Label(12, c.Muted, tr.T("native.watch.wrongFirst", "count", len(g.devices))).Layout))
		}
		mark := "chevron-right"
		if g.open {
			mark = "chevron-down"
		}
		name := u.anon.shownText(g.name)
		if g.key == "" {
			switch u.watching.grouping() {
			case watchBySite:
				name = tr.T("native.watch.noSite")
			case watchByNone:
				name = tr.T("native.watch.others")
				if g.devices != nil && len(g.devices) == len(u.watching.book.devices) {
					name = tr.T("native.watch.allDevices")
				}
			case watchByGroup:
				name = tr.T("native.watch.noGroup")
			}
		}
		parts := []layout.FlexChild{layout.Rigid(func(gtx C) D { return icon.Layout(gtx, mark, 14, c.Muted) }), space}
		if g.icon != "" {
			parts = append(parts, layout.Rigid(func(gtx C) D { return icon.Layout(gtx, g.icon, 14, c.TextLight) }), layout.Rigid(layout.Spacer{Width: 6}.Layout))
		}
		// The names, the counts and the bars of the groups are each under the others'.
		count := tr.T("native.watch.counted", "devices", len(g.devices), "values", counted(values, tr.Locale()))
		nameW, countW := gtx.Dp(200), gtx.Dp(200)
		if gtx.Constraints.Max.X < gtx.Dp(740) {
			count = tr.T("native.watch.devices", "count", len(g.devices))
			nameW, countW = gtx.Dp(120), gtx.Dp(90)
		}
		parts = append(parts, column(nameW, th.Label(13, c.Text, name).Bold().Layout), space,
			column(countW, th.Label(12, c.Muted, count).Layout), space,
			layout.Rigid(func(gtx C) D { return u.condBar(gtx, g.devices) }), space,
			layout.Flexed(1, th.Label(12, c.Muted, u.condsSay(g.devices, watch.Normal)).Layout))
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, parts...)
	})
}

// column is a part of a line of a width of its own.
func column(width int, w layout.Widget) layout.FlexChild {
	return layout.Rigid(func(gtx C) D {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, width)
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return w(gtx)
	})
}

// condBar is how the devices of a group are, each condition its share of a bar.
func (u *ui) condBar(gtx C, devices []*watchedDevice) D {
	var of [watch.Silent + 1]int
	for _, d := range devices {
		of[d.cond]++
	}
	return u.condsBar(gtx, of)
}

func (u *ui) condsBar(gtx C, of [watch.Silent + 1]int) D {
	size := image.Pt(gtx.Dp(150), gtx.Dp(8))
	all := 0
	for _, n := range of {
		all += n
	}
	of[watch.Alert] += of[watch.Silent] // one colour
	of[watch.Paused] += of[watch.Unread]
	var shown []watch.Condition
	for _, cond := range []watch.Condition{watch.Alert, watch.Attention, watch.Normal, watch.Paused} {
		if of[cond] > 0 {
			shown = append(shown, cond)
		}
	}
	gap, least := gtx.Dp(2), gtx.Dp(6)
	room := size.X - gap*(len(shown)-1) - least*len(shown)
	x := 0
	for _, cond := range shown {
		w := least + room*of[cond]/all
		kit.Fill(gtx, condColour(u.th.C, cond), image.Rectangle{Min: image.Pt(x, 0), Max: image.Pt(x+w, size.Y)}, gtx.Dp(2))
		x += w + gap
	}
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	return D{Size: size}
}
