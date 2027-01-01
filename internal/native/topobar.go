package native

import (
	"image"
	"image/color"
	"slices"
	"strconv"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/vpn"
)

// The toolbar of a map is one line, always the same (design/map-toolbar.md): the map,
// three panels that each answer one question — how it is drawn, what is drawn over the
// links, what is wrong with it — then what finds a device, what reads the map again, and
// the rest. Nothing in it comes and goes, and what counts is said under the map, on a
// line that has its place whatever it says.

// barPanel is one of the panels.
type barPanel int

const (
	panelLook   barPanel = iota // the views, what gathers the devices, the shape
	panelLayers                 // what is drawn over the links, and what its colours mean
	panelStudy                  // the way to an address, the problems, the weak points
	panelMore                   // the file, the window, the settings
	barPanels
)

// mapBar is what the page keeps of its toolbar.
type mapBar struct {
	opens [barPanels]widget.Clickable
	tips  [barPanels]kit.Tip
	which barPanel
	pop   kit.Popover
	// room is what is left of the page under where the bar begins, in pixels.
	room    int
	foldAll widget.Clickable
	// tipOf are the tips of what the panels hold, by what it is.
	tipOf      map[string]*kit.Tip
	refreshTip kit.Tip
	// found opens what a layer found, from its colours, and wrong from what the line
	// under the map says of it.
	found, wrong map[string]*widget.Clickable
}

func (b *mapBar) tip(id string) *kit.Tip {
	if b.tipOf == nil {
		b.tipOf = map[string]*kit.Tip{}
	}
	t := b.tipOf[id]
	if t == nil {
		t = new(kit.Tip)
		b.tipOf[id] = t
	}
	return t
}

// openPanel opens one of the panels, in the place of the one there may be.
func (p *topoPage) openPanel(which barPanel) {
	p.bar.which = which
	p.bar.pop.Open()
}

func (p *topoPage) panelOpen(which barPanel) bool { return p.bar.pop.IsOpen() && p.bar.which == which }

func (u *ui) barUpdate(gtx C) {
	p := &u.network.topo
	b := &p.bar
	if b.found == nil {
		b.found, b.wrong = map[string]*widget.Clickable{}, map[string]*widget.Clickable{}
	}
	for i := range b.opens {
		if !b.opens[i].Clicked(gtx) {
			continue
		}
		if p.panelOpen(barPanel(i)) {
			b.pop.Close()
		} else {
			p.openPanel(barPanel(i))
		}
	}
	if s := u.mainShows(); p.modal() || p.choice.Open() || p.every.Open() || p.out.open || s.sheet || s.targets || s.settings || s.simulator || u.network.list.open {
		b.pop.Close() // what is over the map, or a list of the bar
	}
	if b.foldAll.Clicked(gtx) {
		if keys := p.foldWhich(true, false); len(keys) > 0 {
			p.fold(true, keys...)
		} else {
			p.fold(false, p.foldWhich(false, false)...)
		}
	}
	for _, clicks := range []map[string]*widget.Clickable{b.found, b.wrong} {
		for id, click := range clicks {
			if click.Clicked(gtx) {
				p.openFound(id)
			}
		}
	}
}

// openFound opens the list of what a layer found, the others' folded.
func (p *topoPage) openFound(id string) {
	if id == barTraffic {
		p.openBoard(boardLoad)
		return
	}
	p.layers.ensure()
	for _, y := range mapLayerList {
		p.layers.folded[y.id] = y.id != id
	}
	p.openBoard(boardLayers)
	p.details.ScrollTo(0)
}

// barTraffic stands for the traffic among the layers, though it is read otherwise.
const barTraffic = "traffic"

// barFit is what a bar as wide as it is has room for.
type barFit struct {
	maps, find          unit.Dp
	chosen, read, words bool
}

// barFits are from the widest to the narrowest.
var barFits = []barFit{
	{maps: 170, find: 210, chosen: true, read: true, words: true},
	{maps: 150, find: 160, chosen: true, read: true, words: true},
	{maps: 150, find: 150, read: true, words: true},
	{maps: 140, find: 140, words: true},
	{maps: 130, find: 130},
	{maps: 100, find: 92},
}

const barGap, everyWide = unit.Dp(10), unit.Dp(84)

// panelButtons are the three that open a panel on the left.
func (u *ui) panelButtons(fit barFit) [panelMore]kit.PanelButtonStyle {
	p := &u.network.topo
	b := &p.bar
	th, tr := u.th, u.tr
	m := p.shown()
	names := [panelMore]string{tr.T("native.map.bar.look"), tr.T("native.map.layers"), tr.T("native.map.bar.study")}
	if !fit.words {
		names = [panelMore]string{}
	}
	var out [panelMore]kit.PanelButtonStyle
	for i, glyph := range [panelMore]string{"eye", "layers", "search"} {
		out[i] = th.PanelButton(&b.opens[i], glyph, names[i]).On(p.panelOpen(barPanel(i)))
	}
	if fit.chosen {
		out[panelLook] = out[panelLook].Saying(u.gatherWords()[max(0, slices.Index(mapGatherings, m.Group))] + " · " +
			u.shapeWords()[max(0, slices.Index(mapShapes, m.Shape))])
	}
	on := 0
	for _, y := range m.offered() {
		if m.layer(y.id) {
			on++
		}
	}
	if m.Traffic {
		on++
	}
	out[panelLayers] = out[panelLayers].Counting(on)
	wrong := 0
	for i := range p.all.Nodes {
		if n := &p.all.Nodes[i]; p.stateOf(n) >= mapAlerted && p.drawnAs(n.ID) != "" {
			wrong++
		}
	}
	out[panelStudy] = out[panelStudy].Alarming(wrong)
	return out
}

// periodWords are how often the map can be read again, in the order of mapPeriods.
func (u *ui) periodWords() []string {
	words := []string{u.tr.T("native.operations.refreshOff")}
	for _, d := range mapPeriods[1:] {
		if d < time.Minute {
			words = append(words, strconv.Itoa(int(d/time.Second))+" s")
		} else {
			words = append(words, strconv.Itoa(int(d/time.Minute))+" min")
		}
	}
	return words
}

// mapToolbar is the bar, and the panel that is open under it.
func (u *ui) mapToolbar(gtx C) D {
	p := &u.network.topo
	b := &p.bar
	th, tr := u.th, u.tr
	c := th.C
	width, high, gap := gtx.Constraints.Max.X, gtx.Dp(th.Bar()), gtx.Dp(barGap)

	// One button whatever is being read, and where it was: what is read is said on the
	// map (mapBusy).
	again := func(fit barFit) kit.ButtonStyle {
		kind, glyph, label := kit.Secondary, "refresh-cw", ""
		if p.ended[p.shown().ID].IsZero() {
			kind = kit.Primary
		}
		if p.reading != nil {
			glyph = "loader-circle"
		}
		if fit.read {
			label = tr.T("native.map.refresh")
		}
		return th.Button(&p.refresh, kind, label).WithIcon(glyph).Tall().Half().
			Off(len(p.devicesOf(p.shown())) == 0 || p.reading != nil && p.byHand)
	}
	measured := func(w layout.Widget) int {
		m := op.Record(gtx.Ops)
		defer m.Stop()
		g := gtx
		g.Constraints.Min = image.Point{}
		return w(g).Size.X
	}
	// The name of the tool begins the bar, but for the map in a window of its own.
	first := func(fit barFit) int { return 0 }
	if !u.aside.open {
		first = func(fit barFit) int { return u.netOpener(fit.words).Width(gtx) + gap }
	}
	var fit barFit
	var left, right int
	var buttons [panelMore]kit.PanelButtonStyle
	for _, fit = range barFits {
		buttons = u.panelButtons(fit)
		left = first(fit) + gtx.Dp(fit.maps) + gap + gtx.Dp(1)
		for i := range buttons {
			left += gap + buttons[i].Width(gtx)
		}
		right = gtx.Dp(fit.find) + gap + measured(again(fit).Off(true).Layout) + gtx.Dp(everyWide) + gap + high
		if left+2*gap+right <= width {
			break
		}
	}
	size := image.Pt(width, high)
	second := left+2*gap+right > width
	if second {
		size.Y += gap + high
	}

	put := func(x, y int, w layout.Widget) int {
		defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
		g := gtx
		g.Constraints = layout.Constraints{Max: image.Pt(max(width-x, 0), high)}
		return x + w(g).Size.X
	}
	x := first(fit)
	if x > 0 {
		put(0, 0, u.netOpener(fit.words).Layout)
	}
	x = put(x, 0, u.mapPicker(fit.maps))
	x += gap
	kit.Fill(gtx, c.Border, image.Rect(x, high/5, x+gtx.Dp(1), high-high/5), 0)
	x += gtx.Dp(1) + gap
	var at [barPanels]int
	hints := [barPanels]string{tr.T("native.map.bar.lookTip"), tr.T("native.map.layersTip"), tr.T("native.map.bar.studyTip"), tr.T("native.map.bar.moreTip")}
	tipped := func(which barPanel, w layout.Widget) layout.Widget {
		return func(gtx C) D {
			if b.pop.IsOpen() {
				return w(gtx)
			}
			return th.Tip(&b.tips[which], hints[which]).Layout(gtx, w)
		}
	}
	for i := range buttons {
		at[i] = x
		x = put(x, 0, tipped(barPanel(i), buttons[i].Layout)) + gap
	}
	y := 0
	if second {
		y = high + gap
	}
	x = max(width-right, 0)
	text, found := u.lookedFor()
	field := th.Field(&p.find, tr.T("native.map.find")).WithIcon("search").Tall().Wide(fit.find)
	if text != "" {
		field = field.Saying(strconv.Itoa(len(found) + len(u.cablesFound())))
	}
	x = put(x, y, field.Layout) + gap
	x = put(x, y, func(gtx C) D {
		if fit.read {
			return again(fit).Layout(gtx)
		}
		return th.Tip(&b.refreshTip, tr.T("native.map.refresh")).Layout(gtx, again(fit).Layout)
	})
	x = put(x, y, func(gtx C) D {
		every := th.Select(&p.every, u.periodWords()...).Tall().Half().Wide(everyWide).Called(u.tr.T("native.operations.refreshEvery"))
		if !u.may(accounts.Operator) {
			return u.notFor(&p.every, u.say(roleOnly[accounts.Operator]), every.Off(true).Layout)(gtx)
		}
		return th.Tip(&p.everyTip, tr.T("native.map.everyHint")).Layout(gtx, every.Layout)
	}) + gap
	at[panelMore] = x
	put(x, y, tipped(panelMore, th.Button(&b.opens[panelMore], kit.Tertiary, "").WithIcon("settings").Tall().On(p.panelOpen(panelMore)).Layout))

	if b.pop.IsOpen() {
		rows, wide := u.panelRows(b.which)
		under := size.Y + gtx.Dp(6)
		room := 0
		if b.room > 0 {
			room = max(b.room-under, gtx.Dp(200))
		}
		th.Popover(&b.pop, wide).Under(image.Rectangle{Max: size}).High(room).Layout(gtx, image.Pt(at[b.which], under), rows...)
	}
	return D{Size: size}
}

// panelRows is what a panel holds, and how wide it is.
func (u *ui) panelRows(which barPanel) ([]layout.Widget, unit.Dp) {
	switch which {
	case panelLook:
		return u.lookRows(), 456
	case panelLayers:
		return u.layersRows(), 350
	case panelStudy:
		return u.studyRows(), 340
	}
	return u.moreRows(), 300
}

// lookRows is how the map is drawn: the ready answers first, then each choice they are
// made of.
func (u *ui) lookRows() []layout.Widget {
	p := &u.network.topo
	b, w := &p.bar, &p.views
	th, tr := u.th, u.tr
	m, now := p.shown(), p.viewNow()
	var views []func(C) D
	for _, v := range readyViews {
		name, hint := u.viewWords(v.ready)
		views = append(views, func(gtx C) D {
			return th.Tip(b.tip("view "+v.ready), hint).Layout(gtx, th.Chip(&w.row(v.ready).open, name).On(v.is(now)).Layout)
		})
	}
	for _, v := range p.doc.Views {
		r, on := w.row("own "+v.Name), v.is(now)
		views = append(views, func(gtx C) D {
			return th.Tip(b.tip("own "+v.Name), u.viewSays(v)).Layout(gtx, th.Chip(&r.open, v.Name).WithIcon("star").On(on).Layout)
		})
		if on && u.may(accounts.Operator) {
			views = append(views, func(gtx C) D {
				return th.Tip(b.tip("rename "+v.Name), tr.T("native.map.view.rename")).Layout(gtx, th.IconButton(&r.rename, "pencil").Smaller().Layout)
			}, func(gtx C) D {
				return th.Tip(b.tip("remove "+v.Name), tr.T("common.delete")).Layout(gtx, th.IconButton(&r.remove, "trash-2").Smaller().Layout)
			})
		}
	}
	rows := []layout.Widget{
		th.PanelTitle(tr.T("native.map.view.title")),
		kit.PanelPart(func(gtx C) D { return kit.Flow(gtx, 6, views...) }),
		layout.Spacer{Height: 8}.Layout,
		func(gtx C) D {
			return th.Tip(&p.byTip, tr.T("native.map.byHint")).Layout(gtx, th.PanelTitle(tr.T("native.map.bar.group")))
		},
		kit.PanelPart(th.Chips(&p.by, u.gatherWords()...)),
	}
	if note, col := u.gatherNote(); note != "" {
		rows = append(rows, layout.Spacer{Height: 6}.Layout, kit.PanelPart(th.Label(12, col, note).Wrapped(3).Layout))
	}
	folded := len(p.folds) > 0 && len(p.foldWhich(true, false)) == 0
	rows = append(rows, layout.Spacer{Height: 8}.Layout,
		th.PanelTitle(tr.T("native.map.bar.shape")),
		kit.PanelPart(th.Chips(&p.shape, u.shapeWords()...)),
		th.PanelRule,
		func(gtx C) D {
			return th.Tip(&p.coreTip, tr.T("native.map.coreHint")).Layout(gtx,
				th.Entry(&p.coreOnly, "", tr.T("native.map.bar.core")).Saying(tr.T("native.map.bar.coreHint")).Switched(m.Core).Layout)
		},
		func(gtx C) D {
			// Nothing to join when no outline is drawn.
			return th.Tip(&p.joinTip, tr.T("native.map.joinHint")).Layout(gtx,
				th.Entry(&p.join, "", tr.T("native.map.join")).Saying(tr.T("native.map.bar.joinHint")).Switched(m.Joined && m.gathered()).Off(!m.gathered()).Layout)
		},
		func(gtx C) D {
			return th.Tip(&p.foldTip, tr.T("native.map.foldHint")).Layout(gtx,
				th.Entry(&b.foldAll, "", tr.T("native.map.bar.fold")).Saying(tr.T("native.map.bar.foldHint")).Switched(folded).Off(!m.gathered() || len(p.groups) == 0).Layout)
		},
		th.PanelRule,
		layout.Spacer{Height: 4}.Layout)
	if w.adding {
		for _, row := range u.viewForm() {
			rows = append(rows, kit.PanelPart(row))
		}
		return append(rows, layout.Spacer{Height: 6}.Layout)
	}
	rows = append(rows, kit.PanelPart(func(gtx C) D {
		return kit.Flow(gtx, 8,
			th.Button(&p.relayout, kit.Tertiary, tr.T("topology.relayout")).WithIcon("workflow").Smaller().Layout,
			th.Button(&p.undo, kit.Tertiary, tr.T("mibEditor.undo")).WithIcon("undo-2").Off(p.before == nil).Smaller().Layout,
			u.forRole(&w.add, accounts.Operator, th.Button(&w.add, kit.Tertiary, tr.T("native.map.view.keep")).WithIcon("star").Smaller()))
	}), layout.Spacer{Height: 6}.Layout)
	return rows
}

// legendOf is one mark and what it means, kept together.
func (u *ui) legendOf(size unit.Sp) func(mark func(gtx C) D, text string) func(C) D {
	return func(mark func(gtx C) D, text string) func(C) D {
		return func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(mark), layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(u.timed(u.th.Label(size, u.th.C.Muted, text))))
		}
	}
}

// legendOfLayer is what the marks of a layer mean, of those there are.
func (u *ui) legendOfLayer(id string, legend func(mark func(gtx C) D, text string) func(C) D) []func(C) D {
	p := &u.network.topo
	switch id {
	case layerNets:
		if !p.netsDrawn() || len(p.nets) == 0 {
			return nil
		}
		return []func(C) D{legend(func(gtx C) D { return u.th.Mark(gtx, p.netTint(p.nets[0].Prefix, u.th.C), 14) }, u.tr.T("native.map.networksHalo"))}
	case layers.Links:
		return append(u.cableLegend(legend), u.faultLegend(legend)...)
	case layers.Vlans:
		return u.vlanLegend(legend)
	case layers.Tree:
		return u.treeLegend(legend)
	case layers.Routes:
		return u.routingLegend(legend)
	case layers.Served:
		return u.serviceLegend(legend)
	case layers.Plugged:
		return u.machineLegend(legend)
	case layers.VPN:
		return u.vpnLegend(legend)
	case barTraffic:
		return u.trafficLegend(legend)
	}
	return nil
}

// layersRows are the layers, each with what its colours mean while it is on.
func (u *ui) layersRows() []layout.Widget {
	p := &u.network.topo
	b, l := &p.bar, &p.layers
	th, tr := u.th, u.tr
	c := th.C
	m := p.shown()
	l.ensure()
	legend := u.legendOf(12)
	var rows []layout.Widget
	under := func(id string, parts []func(C) D) {
		if len(parts) == 0 {
			return
		}
		parts = append(parts, th.Button(clickOf(b.found, id), kit.Tertiary, tr.T("native.map.bar.details")).WithIcon("chevron-right").Smaller().Layout)
		rows = append(rows, func(gtx C) D {
			return layout.Inset{Left: 34, Right: 8, Bottom: 6}.Layout(gtx, func(gtx C) D { return kit.Flow(gtx, 10, parts...) })
		})
	}
	for _, y := range m.offered() {
		name, hint, none := u.layerWords(y.id)
		rows = append(rows, func(gtx C) D {
			return th.Tip(l.tips[y.id], hint).Layout(gtx, th.Entry(l.on[y.id], y.icon, name).Switched(m.layer(y.id)).Layout)
		})
		if !m.layer(y.id) {
			continue
		}
		parts := u.legendOfLayer(y.id, legend)
		if asked, having := p.layerAnswers(y.id); asked > 0 && having == 0 {
			parts = nil
			rows = append(rows, func(gtx C) D {
				return layout.Inset{Left: 34, Right: 8, Bottom: 6}.Layout(gtx, th.Label(12, c.Muted, none).Wrapped(4).Layout)
			})
		}
		under(y.id, parts)
	}
	rows = append(rows, func(gtx C) D {
		return th.Tip(&p.flow.tip, tr.T("native.map.trafficHint")).Layout(gtx,
			th.Entry(&p.flow.toggle, "activity", tr.T("native.map.traffic")).Switched(m.Traffic).Layout)
	})
	if m.Traffic {
		under(barTraffic, u.legendOfLayer(barTraffic, legend))
	}
	if plain := u.linkMarks(legend); len(plain) > 0 {
		rows = append(rows, th.PanelRule, kit.PanelPart(func(gtx C) D { return kit.Flow(gtx, 12, plain...) }), layout.Spacer{Height: 6}.Layout)
	}
	if note := u.unreadNote(); note != "" {
		rows = append(rows, kit.PanelPart(th.Label(12, c.Warn, note).Wrapped(4).Layout), layout.Spacer{Height: 6}.Layout)
	}
	return rows
}

// studyRows is what can be asked of the map.
func (u *ui) studyRows() []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	wrong := len(u.mapProblems())
	problems := th.Entry(&p.tour, "triangle-alert", tr.T("native.map.problems")).Saying(tr.T("native.map.bar.problemsHint"))
	if wrong > 0 {
		problems = problems.Ending(th.Badge(strconv.Itoa(wrong)).WithState(kit.StateBad).Layout)
	}
	rows := []layout.Widget{
		th.Entry(&p.trace.toggle, "route", tr.T("native.map.bar.path")).Saying(tr.T("native.map.bar.pathHint")).Layout,
		problems.Layout,
		th.Entry(&p.weakest, "circle-alert", tr.T("native.map.weak")).Saying(tr.T("native.map.weakTip")).Layout,
		th.Entry(&p.flow.hot, "trending-up", tr.T("native.map.hot")).Saying(tr.T("native.map.bar.hotHint")).Layout,
	}
	if u.m.assist.found {
		rows = append(rows, th.Entry(&p.askMap, "message-square", tr.T("native.assistant.ask")).Saying(tr.T("native.map.bar.askHint")).Layout)
	}
	return rows
}

// moreRows is what is done with the map itself, and how it is handled.
func (u *ui) moreRows() []layout.Widget {
	p := &u.network.topo
	a := &u.aside
	th, tr := u.th, u.tr
	rows := []layout.Widget{th.Entry(&p.out.toggle, "download", tr.T("native.map.export.menu")).Saying(tr.T("native.map.export.hint")).Off(p.pos == nil).Layout}
	if a.begin != nil && !a.open {
		rows = append(rows, th.Entry(&a.detach, "monitor", tr.T("native.map.window.detach")).Saying(tr.T("native.map.bar.windowHint")).Layout)
	}
	setup, help := th.Entry(&p.setup, "settings", tr.T("native.map.setup")).Saying(tr.T("native.map.bar.setupHint")), tr.T("native.map.help")
	if p.planned() {
		rows = append(rows, th.Entry(&p.weakest, "circle-alert", tr.T("native.map.weak")).Saying(tr.T("native.plan.weakHint")).Layout)
		setup, help = th.Entry(&p.setup, "settings", tr.T("native.plan.setup")).Saying(tr.T("native.plan.setupHint")), tr.T("native.plan.help")
	}
	if p.planned() && !u.mayPlan() {
		setup = setup.Saying(u.whyNoPlan()).Off(true)
	} else if !u.may(accounts.Operator) {
		setup = setup.Saying(u.say(roleOnly[accounts.Operator])).Off(true)
	}
	return append(rows,
		setup.Layout,
		th.PanelRule,
		kit.PanelPart(th.Label(12, th.C.Muted, help).Wrapped(14).Layout),
		layout.Spacer{Height: 6}.Layout)
}

// statusHeight is that of the line under the map, whatever it says.
const statusHeight = unit.Dp(30)

// mapStatus is what there is on the map and what is wrong with it, on one line: what
// has no room on it is left out, the last said first.
func (u *ui) mapStatus(gtx C) D {
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(statusHeight))
	draw := func(w layout.Widget, x, room int) (int, bool) {
		g := gtx
		g.Constraints = layout.Constraints{Max: image.Pt(1<<20, size.Y)}
		m := op.Record(gtx.Ops)
		d := w(g)
		call := m.Stop()
		if x < 0 {
			x = room - d.Size.X
		}
		if x+d.Size.X > room {
			return 0, false
		}
		defer op.Offset(image.Pt(x, (size.Y-d.Size.Y)/2)).Push(gtx.Ops).Pop()
		call.Add(gtx.Ops)
		return d.Size.X, true
	}
	parts, read := u.statusParts()
	room := size.X
	if w, ok := draw(u.keptMark, -1, room); ok && w > 0 {
		room -= w + gtx.Dp(18)
	}
	if w, ok := draw(read, -1, room); ok {
		room -= w + gtx.Dp(18)
	}
	x, gap := 0, gtx.Dp(18)
	for i, w := range parts {
		last := room
		if i < len(parts)-1 {
			last -= gap // for what says that there is more
		}
		wide, ok := draw(w, x, last)
		if !ok {
			draw(u.th.Label(13, u.th.C.Muted, "…").Layout, x, room)
			break
		}
		x += wide + gap
	}
	return D{Size: size}
}

// mapCount is what there is on a map.
type mapCount struct {
	devices, drawn, links    int
	lost, oneSided, supposed int
	states                   map[mapState]int
	tunnelsDown, tunnelsPart int
	sessionsDown, linksToSee int
}

func (u *ui) countMap() mapCount {
	p := &u.network.topo
	n := mapCount{states: map[mapState]int{}, drawn: p.standing(func(kind string) bool { return !topology.FarEnd(kind) })}
	for i := range p.all.Nodes {
		if o := &p.all.Nodes[i]; !topology.FarEnd(o.Kind) {
			n.devices++
			n.states[p.stateOf(o)]++
		}
	}
	for i := range p.all.Links {
		l := &p.all.Links[i]
		if harmOf(u.faultsOf(l)) > harmless {
			n.linksToSee++
		}
		switch {
		case l.Tunnel != nil && l.Tunnel.Health == vpn.Stopped:
			n.tunnelsDown++
		case l.Tunnel != nil && l.Tunnel.Health == vpn.Partly:
			n.tunnelsPart++
		case l.Session != nil && l.Session.Is == layers.SessionDown:
			n.sessionsDown++
		}
		if !l.Wired() {
			continue
		}
		n.links++
		switch {
		case l.Lost:
			n.lost++
		case l.Supposed:
			n.supposed++
		case !l.Both:
			n.oneSided++
		}
	}
	return n
}

// stateMark is how a device in a state is drawn, small.
func (u *ui) stateMark(state mapState) func(gtx C) D {
	return func(gtx C) D {
		s := gtx.Dp(16)
		k := float32(gtx.Dp(1))
		topoRing(gtx, f32.Pt(float32(s)/2, float32(s)/2), 6*k, 2*k, state, u.th.C, 2.5*k, 2*k, 1)
		return D{Size: image.Pt(s, s)}
	}
}

// linkMarks are the ways a link itself is drawn, of those there are: which say how it
// is known.
func (u *ui) linkMarks(legend func(mark func(gtx C) D, text string) func(C) D) []func(C) D {
	tr, c := u.tr, u.th.C
	line := func(l topology.Link) func(gtx C) D {
		return func(gtx C) D {
			w, h := gtx.Dp(22), gtx.Dp(16)
			k := float32(gtx.Dp(1))
			col, dash, gap := linkStyle(l, c)
			topoLine(gtx, f32.Pt(k, float32(h)/2), f32.Pt(float32(w)-k, float32(h)/2), 2*k, col, dash*k, gap*k)
			return D{Size: image.Pt(w, h)}
		}
	}
	n := u.countMap()
	var out []func(C) D
	if n.oneSided > 0 {
		out = append(out, legend(line(topology.Link{}), tr.T("topology.oneSided")))
	}
	if n.supposed > 0 {
		out = append(out, legend(line(topology.Link{Supposed: true}), tr.T("native.map.supposed")))
	}
	if n.lost > 0 {
		out = append(out, legend(line(topology.Link{Lost: true}), tr.T("native.map.lost")))
	}
	return out
}

// gatherNote is what is to be said of how the devices are gathered: that nothing says
// it, or that most of them are not drawn.
func (u *ui) gatherNote() (string, color.NRGBA) {
	p, tr, c := &u.network.topo, u.tr, u.th.C
	switch by := p.shown().Group; {
	case len(p.all.Nodes) == 0 || by == byNetwork || by == byNothing:
	case p.shown().Core && (by == bySwitch || by == byVLAN):
		return tr.T("native.map.byEnds"), c.Muted
	case p.nothingSaid() && !p.layers.unheard:
		return tr.T("native.map.byNone"), c.Warn
	}
	return "", c.Muted
}

// countParts are how many devices there are, and in each state: rest is how many of them
// nothing is known of, which matters least.
func (u *ui) countParts(n mapCount, legend func(mark func(gtx C) D, text string) func(C) D) (parts, rest []func(C) D) {
	th, tr := u.th, u.tr
	c := th.C
	parts = append(parts, th.Label(13, c.Text, tr.T("topology.summary", "nodes", n.devices, "links", n.links)).Bold().Layout)
	if n.drawn < n.devices {
		parts = append(parts, th.Label(13, c.Accent, tr.T("native.map.drawn", "count", n.drawn)).Layout)
	}
	of := func(to *[]func(C) D, state mapState, word string) {
		if n.states[state] > 0 {
			*to = append(*to, legend(u.stateMark(state), word))
		}
	}
	of(&parts, mapSilent, tr.T("native.map.silent", "count", n.states[mapSilent]))
	of(&parts, mapAlerted, tr.T("native.map.alerted", "count", n.states[mapAlerted]))
	of(&parts, mapAnswers, tr.T("native.map.answers", "count", n.states[mapAnswers]))
	of(&rest, mapUnasked, tr.T("native.map.unasked", "count", n.states[mapUnasked]))
	of(&rest, mapHeard, tr.T("native.map.heard", "count", n.states[mapHeard]))
	return parts, rest
}

// readWords are when the map was read, or that it never was.
func (u *ui) readWords(n mapCount) func(C) D {
	p, th, tr := &u.network.topo, u.th, u.tr
	// Another map may have asked these devices, and this one none yet.
	if at := p.ended[p.shown().ID]; !at.IsZero() {
		return u.timed(th.Label(13, th.C.Muted, tr.T("native.operations.readAt", "time", at.Format("15:04:05"))))
	} else if n.states[mapAnswers]+n.states[mapAlerted]+n.states[mapSilent] == 0 {
		return th.Label(13, th.C.Muted, tr.T("native.map.never")).Layout
	}
	return func(C) D { return D{} }
}

// statusParts are what the line says, what matters most first, and at its end when the
// map was read.
func (u *ui) statusParts() ([]func(C) D, func(C) D) {
	p := &u.network.topo
	b := &p.bar
	th, tr := u.th, u.tr
	c := th.C
	legend := u.legendOf(13)
	if p.planned() {
		if p.beside() != nil {
			return u.besideParts(legend), func(C) D { return D{} }
		}
		parts := u.planParts(legend)
		if p.shown().gathered() && len(p.all.Nodes) > 0 && len(p.groups) == 0 {
			parts = append(parts, th.Label(13, c.Muted, tr.T("native.map.byNone")).Layout)
		}
		return append(parts, u.planCableMarks(legend)...), func(C) D { return D{} }
	}
	n := u.countMap()
	parts, rest := u.countParts(n, legend)
	// What a layer found wrong opens the list of it.
	opens := func(click *widget.Clickable, w func(C) D) {
		parts = append(parts, func(gtx C) D {
			return click.Layout(gtx, func(gtx C) D {
				m := op.Record(gtx.Ops)
				d := layout.Inset{Left: 6, Right: 6, Top: 3, Bottom: 3}.Layout(gtx, w)
				call := m.Stop()
				if r := (image.Rectangle{Max: d.Size}); click.Hovered() || gtx.Focused(click) {
					kit.Fill(gtx, c.Hover(), r, gtx.Dp(4))
				}
				call.Add(gtx.Ops)
				return d
			})
		})
	}
	wrong := func(id string, w func(C) D) { opens(clickOf(b.wrong, id), w) }
	bad := func(glyph, text string, col color.NRGBA) func(C) D {
		return legend(func(gtx C) D { return icon.Layout(gtx, glyph, 14, col) }, text)
	}
	if n.tunnelsDown > 0 {
		wrong(layers.VPN, bad("shield", tr.T("native.map.vpnCountDown", "count", n.tunnelsDown), c.Bad))
	} else if n.tunnelsPart > 0 {
		wrong(layers.VPN, bad("shield", tr.T("native.map.vpnCountPartly", "count", n.tunnelsPart), c.Warn))
	}
	if n.sessionsDown > 0 {
		wrong(layers.Routes, bad("route", tr.T("native.map.sessionDownCount", "count", n.sessionsDown), c.Bad))
	}
	if n.linksToSee > 0 {
		wrong(layers.Links, bad("triangle-alert", tr.T("native.map.linksWrong", "count", n.linksToSee), c.Warn))
	}
	if n := p.unserved(); n > 0 && p.shown().layer(layers.Served) {
		wrong(layers.Served, bad("server", tr.T("native.map.servicesMissing", "count", n), c.Bad))
	}
	if p.shown().Traffic {
		load := p.loads()
		if load.losing > 0 {
			wrong(barTraffic, bad("activity", tr.T("native.map.trafficDrops", "count", load.losing), c.Bad))
		}
		if load.full > 0 {
			wrong(barTraffic, bad("activity", tr.T("native.map.trafficFull", "count", load.full), c.Bad))
		}
	}
	parts = append(parts, rest...)
	if n := len(u.unwatched()); n > 0 {
		opens(&p.watch.missing, bad("eye-off", tr.T("native.map.unwatched.count", "count", n), c.Muted))
	}
	if note, col := u.gatherNote(); note != "" {
		parts = append(parts, th.Label(13, col, note).Layout)
	}
	if n := len(p.unanswered[p.shown().ID]); n > 0 {
		parts = append(parts, func(gtx C) D {
			return th.Tip(&p.mutedTip, tr.T("native.map.mutedHint")).Layout(gtx, th.Label(13, c.Muted, tr.T("native.map.muted", "count", n)).Layout)
		})
	}
	if n := p.toFollow(); n > 0 {
		parts = append(parts, func(gtx C) D {
			return th.Tip(&p.followTip, tr.T("native.map.followHint")).Layout(gtx,
				th.Button(&p.follow, kit.Tertiary, tr.T("native.map.follow", "count", n)).WithIcon("workflow").Off(p.reading != nil && p.byHand).Smaller().Layout)
		})
	}
	if u.aside.drawing && u.aside.bare {
		// No panel says what the colours mean on a wall.
		parts = append(parts, u.wholeLegend(legend)...)
	}
	return parts, u.readWords(n)
}

// wholeLegend is what every mark of the map means, of those there are.
func (u *ui) wholeLegend(legend func(mark func(gtx C) D, text string) func(C) D) []func(C) D {
	m := u.network.topo.shown()
	out := u.linkMarks(legend)
	for _, y := range m.offered() {
		if m.layer(y.id) {
			out = append(out, u.legendOfLayer(y.id, legend)...)
		}
	}
	if m.Traffic {
		out = append(out, u.legendOfLayer(barTraffic, legend)...)
	}
	return out
}

// pictureLegend is what goes with a picture of the map: there is nothing to press on
// it.
func (u *ui) pictureLegend() []func(C) D {
	legend := u.legendOf(13)
	if u.network.topo.beside() != nil {
		return u.besideParts(legend)
	}
	if u.network.topo.planned() {
		return append(u.planParts(legend), u.planCableMarks(legend)...)
	}
	n := u.countMap()
	parts, rest := u.countParts(n, legend)
	return slices.Concat(parts, rest, []func(C) D{u.readWords(n)}, u.wholeLegend(legend))
}
