package native

import (
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/layers"
)

// What the page of a plan draws over a map's: its squared sheet, its tools, and all that
// says that it is a plan and not how the network is.

// planLook is how a cable of a plan is drawn: dashed until it is there, wider when it is
// fibre, dotted when it is a radio.
func planLook(c *planCable, th kit.Colours) lineLook {
	k := lineLook{first: 2, last: 2, col: kit.Mix(th.Accent, th.Muted, 0.6), dash: 8, gap: 5}
	if c == nil {
		return k
	}
	if c.There {
		k.col, k.dash, k.gap = th.Muted, 0, 0
	}
	switch c.Media {
	case string(layers.Fibre):
		k.first, k.last = 3.6, 3.6
	case mediumRadio:
		k.dash, k.gap = 2, 5
	}
	return k
}

// planSheet draws the squares the devices are put on, over all that is seen: the sheet
// has no edge for whoever draws on it.
func (u *ui) planSheet(gtx C) {
	p := &u.network.topo
	if p.shown().Picture != "" {
		return
	}
	c := u.th.C
	k := float64(p.fit) * p.view.scale
	x0, y0 := float64(p.origin.X)+float64(p.fit)*p.view.x, float64(p.origin.Y)+float64(p.fit)*p.view.y
	size := gtx.Constraints.Max
	line := func(step float64, col color.NRGBA) {
		by := step * k
		if by < 7*float64(p.dp) {
			return // a grey wash, and hundreds of lines
		}
		wide := max(gtx.Dp(1), 1)
		for x := math.Mod(x0, by); x < float64(size.X); x += by {
			if at := int(x); at >= 0 {
				kit.Fill(gtx, col, image.Rect(at, 0, at+wide, size.Y), 0)
			}
		}
		for y := math.Mod(y0, by); y < float64(size.Y); y += by {
			if at := int(y); at >= 0 {
				kit.Fill(gtx, col, image.Rect(0, at, size.X, at+wide), 0)
			}
		}
	}
	line(planGrid, kit.Mix(c.Border, c.Bg, 0.35))
	line(5*planGrid, kit.Mix(c.Border, c.Bg, 0.8))
}

// planSays is what is written small under a device's name: its address, and that it is
// there or that its target was made.
func (u *ui) planSays(d *planDevice, state mapState) string {
	tr := u.tr
	at := d.Address
	if d.Target != "" {
		at = d.Target
	}
	parts := []string{u.anon.shownAddr(at)}
	switch {
	case state == mapCreated:
		parts = append(parts, tr.T("native.plan.created"))
	case state == mapExisting:
		parts = append(parts, tr.T("native.plan.existing"))
	}
	return joinWords(parts)
}

// planOver draws, over the sheet, what the tool taken up would do where the pointer is.
func (u *ui) planOver(gtx C) {
	p := &u.network.topo
	pl := &p.plan
	c := u.th.C
	if pl.over == nil || p.place.unit <= 0 {
		return
	}
	unit := p.place.unit
	switch {
	case pl.tool == toolPlace:
		at := onGrid(p.placeAt(p.unitAt(*pl.over)))
		ring, inside := ringColours(mapPlanned, c)
		r := float32(endRadius) * unit
		if pl.kind == "switch" || pl.kind == "router" || pl.kind == kindFirewall {
			r = 22 * unit
		}
		p.looks.draw(gtx, p.place.at(at), shapeOf(pl.kind), r, 2*unit, 3*unit, r*iconPart, topoKindIcon(pl.kind), ring, inside, c.Text, 0.55)
	case pl.tool == toolCable && p.pos[pl.from] != nil:
		look := planLook(nil, c)
		topoLine(gtx, p.place.at(*p.pos[pl.from]), *pl.over, 2.5*unit, c.Accent, float32(look.dash)*unit, float32(look.gap)*unit)
	}
}

// planPorts writes the ports of every cable, those of the one chosen first.
func (u *ui) planPorts(gtx C, unit float32, chosen []int, taken []image.Rectangle) []image.Rectangle {
	p := &u.network.topo
	order := slices.Clone(chosen)
	for i := range p.graph.Links {
		if !slices.Contains(chosen, i) {
			order = append(order, i)
		}
	}
	for _, i := range order {
		if l := &p.graph.Links[i]; l.APort != "" || l.BPort != "" {
			taken = u.drawPorts(gtx, i, p.place.at, unit, taken)
		}
	}
	return taken
}

// planBand says over the sheet that it is a plan.
func (u *ui) planBand(gtx C, size image.Point) {
	p := &u.network.topo
	if len(p.falls) > 0 {
		return // which is said there
	}
	th, tr := u.th, u.tr
	c := th.C
	text := tr.T("native.plan.band")
	if !u.mayPlan() {
		text = tr.T("native.plan.band") + " " + u.whyNoPlan()
	}
	room := size.X - 2*gtx.Dp(mapInset)
	if p.described() {
		room -= gtx.Dp(mapDetails + mapInset)
	}
	gtx.Constraints = layout.Constraints{Max: image.Pt(max(room, gtx.Dp(120)), size.Y)}
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 5, Bottom: 5, Left: 10, Right: 12}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "pencil", 14, c.Accent) }),
			layout.Rigid(layout.Spacer{Width: 7}.Layout),
			layout.Rigid(th.Label(12, c.Accent, tr.T("native.plan.word")).Bold().Layout),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, func(gtx C) D {
				gtx.Constraints.Min.X = 0
				return th.Label(12, c.TextLight, text).Wrapped(2).Layout(gtx)
			}))
	})
	call := m.Stop()
	defer op.Offset(image.Pt(gtx.Dp(mapInset), gtx.Dp(mapInset))).Push(gtx.Ops).Pop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, kit.Mix(c.Accent, c.Card, 0.1), r, gtx.Dp(6))
	kit.Outline(gtx, kit.Mix(c.Accent, c.Card, 0.6), r, gtx.Dp(6), gtx.Dp(1))
	call.Add(gtx.Ops)
}

// whyNoPlan is why whoever is here cannot change the plans.
func (u *ui) whyNoPlan() string {
	switch {
	case u.operatesAll():
		return u.reason(team.Earlier)
	case u.may(accounts.Operator):
		return u.tr.T("native.plan.onlyWhole")
	}
	return u.say(roleOnly[accounts.Operator])
}

// planToolButton is one of the tools under the sheet.
type planToolButton struct {
	tool  planTool
	kind  string
	click widget.Clickable
	tip   kit.Tip
}

// stripKinds are the kinds that have a button of their own: the others are given in the
// device's form.
var stripKinds = []string{"switch", "router", kindFirewall, "ap", "host", "printer", "ups", ""}

func (u *ui) toolWord(b *planToolButton) (glyph, word string) {
	tr := u.tr
	switch b.tool {
	case toolChoose:
		return "mouse-pointer-2", tr.T("native.plan.tool.choose")
	case toolCable:
		return "cable", tr.T("native.plan.tool.cable")
	case toolExisting:
		return "target", tr.T("native.plan.tool.existing")
	}
	return topoKindIcon(b.kind), u.planKindWord(b.kind)
}

// toolHint says what is to be done with the tool taken up.
func (u *ui) toolHint() string {
	p, tr := &u.network.topo, u.tr
	switch pl := &p.plan; {
	case pl.tool == toolPlace:
		return tr.T("native.plan.hint.place")
	case pl.tool == toolCable && pl.from != "":
		return tr.T("native.plan.hint.cableTo", "device", p.label(pl.from, &u.anon))
	case pl.tool == toolCable:
		return tr.T("native.plan.hint.cable")
	case len(p.all.Nodes) == 0:
		return tr.T("native.plan.hint.empty")
	}
	return ""
}

// planStrip is the tools, at the foot of the sheet, with what to do with the one taken.
func (u *ui) planStrip(gtx C, size image.Point) {
	p := &u.network.topo
	pl := &p.plan
	if !u.mayPlan() {
		return
	}
	if pl.tools == nil {
		pl.tools = []planToolButton{{tool: toolChoose}, {tool: toolCable}}
		for _, kind := range stripKinds {
			pl.tools = append(pl.tools, planToolButton{tool: toolPlace, kind: kind})
		}
		pl.tools = append(pl.tools, planToolButton{tool: toolExisting})
	}
	th := u.th
	c := th.C
	button := func(b *planToolButton, wide unit.Dp, words bool) layout.Widget {
		glyph, word := u.toolWord(b)
		on := pl.tool == b.tool && pl.kind == b.kind
		draw := func(gtx C) D {
			return th.Among(gtx, &pl.tools, &b.click, "", on, func(gtx C) D {
				box := image.Pt(gtx.Dp(wide), gtx.Dp(34))
				if words {
					box.Y = gtx.Dp(50)
				}
				fg := c.Text
				r := image.Rectangle{Max: box}
				switch {
				case on:
					fg = c.Accent
					kit.Fill(gtx, kit.Mix(c.Accent, c.Card, 0.16), r, gtx.Dp(6))
				case b.click.Hovered():
					kit.Fill(gtx, c.Hover(), r, gtx.Dp(6))
				}
				if gtx.Focused(&b.click) {
					kit.Outline(gtx, c.Accent, r, gtx.Dp(6), gtx.Dp(1))
				}
				pointer.CursorPointer.Add(gtx.Ops)
				gtx.Constraints = layout.Exact(box)
				return layout.Center.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 18, fg) }),
						layout.Rigid(func(gtx C) D {
							if !words {
								return D{}
							}
							return layout.Inset{Top: 3}.Layout(gtx, th.Label(11, fg, word).Medium().Layout)
						}))
				})
			})
		}
		if words {
			return draw
		}
		return func(gtx C) D { return th.Tip(&b.tip, word).Layout(gtx, draw) }
	}
	strip := func(words bool) layout.Widget {
		var wides []unit.Dp
		for i := range pl.tools {
			wide := unit.Dp(38)
			if words {
				_, word := u.toolWord(&pl.tools[i])
				m := op.Record(gtx.Ops)
				g := gtx
				g.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
				wide = max(52, unit.Dp(float32(th.Label(11, c.Text, word).Medium().Layout(g).Size.X)/gtx.Metric.PxPerDp)+12)
				m.Stop()
			}
			wides = append(wides, wide)
		}
		return func(gtx C) D {
			var row []layout.FlexChild
			for i := range pl.tools {
				if t := pl.tools[i].tool; i > 0 && (t != pl.tools[i-1].tool) && t != toolCable {
					row = append(row, layout.Rigid(func(gtx C) D {
						size := image.Pt(gtx.Dp(9), gtx.Dp(34))
						if words {
							size.Y = gtx.Dp(50)
						}
						kit.Fill(gtx, c.Border, image.Rect(gtx.Dp(4), gtx.Dp(6), gtx.Dp(5), size.Y-gtx.Dp(6)), 0)
						return D{Size: size}
					}))
				}
				row = append(row, layout.Rigid(button(&pl.tools[i], wides[i], words)))
			}
			return layout.UniformInset(4).Layout(gtx, func(gtx C) D { return layout.Flex{Alignment: layout.Middle}.Layout(gtx, row...) })
		}
	}
	gtx.Constraints = layout.Constraints{Max: size}
	record := func(w layout.Widget) (op.CallOp, D) {
		m := op.Record(gtx.Ops)
		d := w(gtx)
		return m.Stop(), d
	}
	inset := gtx.Dp(mapInset)
	// Beside what is described, and over the canvas's own buttons where there is no
	// room next to them.
	room := size.X - 2*inset
	if p.described() {
		room -= gtx.Dp(mapDetails + mapInset)
	}
	call, dims := record(strip(true))
	if dims.Size.X > room {
		call, dims = record(strip(false))
	}
	beside := gtx.Dp(190) // the canvas's own buttons
	x := inset + max((room-dims.Size.X)/2, 0)
	y := size.Y - inset - dims.Size.Y
	if x < beside {
		if beside+dims.Size.X <= inset+room {
			x = beside
		} else {
			y -= gtx.Dp(38)
		}
	}
	func() {
		defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
		r := image.Rectangle{Max: dims.Size}
		kit.Fill(gtx, c.Card, r, gtx.Dp(8))
		kit.Outline(gtx, c.Border, r, gtx.Dp(8), gtx.Dp(1))
		// Its own handler, so that a press on it is not one on the sheet beneath.
		area := clip.Rect(r).Push(gtx.Ops)
		event.Op(gtx.Ops, &pl.tools)
		for {
			if _, ok := gtx.Event(pointer.Filter{Target: &pl.tools, Kinds: pointer.Press}); !ok {
				break
			}
		}
		call.Add(gtx.Ops)
		area.Pop()
	}()
	hint := u.toolHint()
	if hint == "" {
		return
	}
	gtx.Constraints.Max.X = room
	call, d := record(func(gtx C) D {
		return layout.Inset{Top: 6, Bottom: 6, Left: 12, Right: 12}.Layout(gtx, th.Label(13, c.Bg, hint).Wrapped(3).Layout)
	})
	defer op.Offset(image.Pt(inset+max((room-d.Size.X)/2, 0), y-d.Size.Y-gtx.Dp(8))).Push(gtx.Ops).Pop()
	kit.Fill(gtx, kit.Mix(c.Text, c.Bg, 0.9), image.Rectangle{Max: d.Size}, gtx.Dp(6))
	call.Add(gtx.Ops)
}

// mapPicker is the list of the maps, then of the plans, and what makes another of each.
func (u *ui) mapPicker(wide unit.Dp) layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	names := make([]string, len(p.doc.Maps))
	for i, m := range p.doc.Maps {
		names[i] = u.mapName(m)
		if p.choice.Open() {
			names[i] = strings.Repeat("    ", len(p.lineage(m))-1) + names[i] // under the one it is a part of
		}
	}
	glyph := "map-pin"
	if p.planned() {
		glyph = "pencil"
	}
	s := th.Select(&p.choice, names...).WithIcon(glyph).Tall().Wide(wide).Called(tr.T("native.watch.map"))
	if n := p.readMapsCount(); n < len(names) {
		s = s.Under(0, tr.T("native.plan.maps")).Under(n, tr.T("native.plan.plans"))
	}
	if u.may(accounts.Operator) {
		var acts []kit.SelectAct
		if p.readMapsCount() < maxMaps {
			acts = append(acts, kit.SelectAct{Click: &p.plan.fresh.newMap, Icon: "plus", Label: tr.T("native.map.new")})
		}
		if u.operatesAll() && p.plans() < maxPlans {
			acts = append(acts, kit.SelectAct{Click: &p.plan.fresh.open, Icon: "pencil", Label: tr.T("native.plan.newPlan")})
		}
		s = s.Ending(acts...)
	}
	return s.Layout
}

func (n *planPage) tip(id string) *kit.Tip {
	if n.tips == nil {
		n.tips = map[string]*kit.Tip{}
	}
	if n.tips[id] == nil {
		n.tips[id] = new(kit.Tip)
	}
	return n.tips[id]
}

// planToolbar is the bar over a plan: which it is, how it is looked at, going back on
// what was done, finding a device, and making the targets of what is there at last.
func (u *ui) planToolbar(gtx C) D {
	p := &u.network.topo
	b, pl := &p.bar, &p.plan
	th, tr := u.th, u.tr
	width, high, gap := gtx.Constraints.Max.X, gtx.Dp(th.Bar()), gtx.Dp(barGap)
	m, steps := p.shown(), pl.of(p.shown().ID)
	tipped := func(id, hint string, w layout.Widget) layout.Widget {
		return func(gtx C) D {
			if b.pop.IsOpen() {
				return w(gtx)
			}
			return th.Tip(pl.tip(id), hint).Layout(gtx, w)
		}
	}
	bar := func(fit barFit) (left, right []layout.Widget) {
		if !u.aside.open {
			left = append(left, u.netOpener(fit.words).Layout)
		}
		look := tr.T("native.map.bar.look")
		if !fit.words {
			look = ""
		}
		view := th.PanelButton(&b.opens[panelLook], "eye", look).On(p.panelOpen(panelLook))
		if fit.chosen {
			view = view.Saying(u.gatherWords()[max(0, slices.Index(mapGatherings, m.Group))])
		}
		left = append(left, u.mapPicker(fit.maps), tipped("look", tr.T("native.plan.lookTip"), view.Layout))
		if u.mayPlan() {
			left = append(left, func(gtx C) D {
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(tipped("undo", tr.T("mibEditor.undo")+" (Ctrl+Z)", th.Button(&pl.undo, kit.Tertiary, "").WithIcon("undo-2").Tall().Off(len(steps.back) == 0).Layout)),
					layout.Rigid(tipped("redo", tr.T("mibEditor.redo")+" (Ctrl+Y)", th.Button(&pl.redo, kit.Tertiary, "").WithIcon("redo-2").Tall().Off(len(steps.forth) == 0).Layout)))
			})
		}
		text, found := u.lookedFor()
		field := th.Field(&p.find, tr.T("native.map.find")).WithIcon("search").Tall().Wide(fit.find)
		if text != "" {
			field = field.Saying(strconv.Itoa(len(found) + len(u.cablesFound())))
		}
		right = append(right, field.Layout)
		label := ""
		if len(m.Plan.Devices) > 0 {
			hint, known := tr.T("native.plan.beside.tip"), len(p.seen) > 0
			if !known {
				hint = tr.T("native.plan.beside.none")
			}
			if fit.read {
				label = tr.T("native.plan.beside.open")
			}
			right = append(right, tipped("beside", hint, th.Button(&pl.beside.open, kit.Secondary, label).WithIcon("clipboard-list").Tall().On(pl.beside.on).Off(!known).Layout))
		}
		if fit.read {
			label = tr.T("native.plan.createTargets")
		}
		make := th.Button(&pl.create, kit.Secondary, label).WithIcon("target").Tall()
		right = append(right, tipped("create", tr.T("native.plan.createTip"), u.forRole(&pl.create, accounts.Admin, make.Off(len(u.toCreate()) == 0))))
		right = append(right, tipped("more", tr.T("native.map.bar.moreTip"), th.Button(&b.opens[panelMore], kit.Tertiary, "").WithIcon("settings").Tall().On(p.panelOpen(panelMore)).Layout))
		return left, right
	}
	measured := func(list []layout.Widget) (wides []int, whole int) {
		for i, w := range list {
			m := op.Record(gtx.Ops)
			g := gtx
			g.Constraints = layout.Constraints{Max: image.Pt(width, high)}
			x := w(g).Size.X
			m.Stop()
			if wides = append(wides, x); i > 0 {
				whole += gap
			}
			whole += x
		}
		return wides, whole
	}
	var left, right []layout.Widget
	var leftAt, rightAt []int
	var leftWide, rightWide int
	for _, fit := range barFits {
		left, right = bar(fit)
		leftAt, leftWide = measured(left)
		if rightAt, rightWide = measured(right); leftWide+2*gap+rightWide <= width {
			break
		}
	}
	size, y := image.Pt(width, high), 0
	if leftWide+2*gap+rightWide > width {
		y = high + gap
		size.Y += y
	}
	at := map[barPanel]int{}
	put := func(list []layout.Widget, wides []int, x, y int) {
		for i, w := range list {
			off := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
			g := gtx
			g.Constraints = layout.Constraints{Max: image.Pt(max(width-x, 0), high)}
			w(g)
			off.Pop()
			x += wides[i] + gap
		}
	}
	at[panelLook], at[panelMore] = 0, width
	if n := len(left); n > 1 {
		for i := range left[:min(n, 2)] {
			at[panelLook] += leftAt[i] + gap
		}
		if u.aside.open {
			at[panelLook] = leftAt[0] + gap
		}
	}
	put(left, leftAt, 0, 0)
	put(right, rightAt, max(width-rightWide, 0), y)
	if b.pop.IsOpen() && (b.which == panelLook || b.which == panelMore) {
		rows, wide := u.planLookRows(), unit.Dp(456)
		if b.which == panelMore {
			rows, wide = u.moreRows(), 300
		}
		under := size.Y + gtx.Dp(6)
		room := 0
		if b.room > 0 {
			room = max(b.room-under, gtx.Dp(200))
		}
		th.Popover(&b.pop, wide).Under(image.Rectangle{Max: size}).High(room).Layout(gtx, image.Pt(at[b.which], under), rows...)
	}
	return D{Size: size}
}

// planLookRows is how a plan is drawn: what its outlines are around, and laying it out.
func (u *ui) planLookRows() []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	rows := []layout.Widget{
		th.PanelTitle(tr.T("native.map.bar.group")),
		kit.PanelPart(th.Chips(&p.by, u.gatherWords()...)),
		layout.Spacer{Height: 6}.Layout,
		kit.PanelPart(th.Label(12, th.C.Muted, tr.T("native.plan.byHint")).Wrapped(4).Layout),
	}
	if !u.mayPlan() {
		return append(rows, layout.Spacer{Height: 6}.Layout)
	}
	return append(rows,
		th.PanelRule,
		th.PanelTitle(tr.T("native.plan.arrange")),
		kit.PanelPart(th.Chips(&p.shape, u.shapeWords()...)),
		layout.Spacer{Height: 8}.Layout,
		kit.PanelPart(func(gtx C) D {
			return kit.Flow(gtx, 8, th.Button(&p.relayout, kit.Tertiary, tr.T("topology.relayout")).WithIcon("workflow").Off(len(p.all.Nodes) == 0).Smaller().Layout)
		}),
		layout.Spacer{Height: 6}.Layout,
		kit.PanelPart(th.Label(12, th.C.Muted, tr.T("native.plan.arrangeHint")).Wrapped(4).Layout),
		layout.Spacer{Height: 6}.Layout)
}

// planParts are what the line under a plan says: what is on it, and how much of it is
// still to come.
func (u *ui) planParts(legend func(mark func(gtx C) D, text string) func(C) D) []func(C) D {
	p := &u.network.topo
	th, tr := u.th, u.tr
	n := p.shown().Plan
	count := map[mapState]int{}
	for i := range n.Devices {
		count[p.planState(&n.Devices[i])]++
	}
	parts := []func(C) D{th.Label(13, th.C.Text, tr.T("native.plan.summary", "devices", len(n.Devices), "cables", len(n.Cables))).Bold().Layout}
	for _, s := range []struct {
		state mapState
		word  string
	}{
		{mapPlanned, tr.T("native.plan.plannedCount", "count", count[mapPlanned])},
		{mapExisting, tr.T("native.plan.existingCount", "count", count[mapExisting])},
		{mapCreated, tr.T("native.plan.createdCount", "count", count[mapCreated])},
	} {
		if count[s.state] > 0 {
			parts = append(parts, legend(u.stateMark(s.state), s.word))
		}
	}
	return parts
}

// planCableMarks are the ways a cable is drawn, of those there are on the plan.
func (u *ui) planCableMarks(legend func(mark func(gtx C) D, text string) func(C) D) []func(C) D {
	tr, c := u.tr, u.th.C
	var out []func(C) D
	line := func(of planCable, word string) {
		out = append(out, legend(func(gtx C) D {
			w, h, k := gtx.Dp(26), gtx.Dp(16), float32(gtx.Dp(1))
			look := planLook(&of, c)
			topoLine(gtx, f32.Pt(k, float32(h)/2), f32.Pt(float32(w)-k, float32(h)/2), float32(look.first)*k, look.col, float32(look.dash)*k*0.7, float32(look.gap)*k*0.7)
			return D{Size: image.Pt(w, h)}
		}, word))
	}
	cables := u.network.topo.shown().Plan.Cables
	any := func(is func(planCable) bool) bool { return slices.ContainsFunc(cables, is) }
	if any(func(c planCable) bool { return !c.There && c.Media != mediumRadio }) {
		line(planCable{}, tr.T("native.plan.cable.planned"))
	}
	if any(func(c planCable) bool { return c.There && c.Media != mediumRadio }) {
		line(planCable{There: true}, tr.T("native.plan.cable.there"))
	}
	if any(func(c planCable) bool { return c.Media == string(layers.Fibre) }) {
		line(planCable{Media: string(layers.Fibre), There: true}, tr.T("native.plan.media.fibre"))
	}
	if any(func(c planCable) bool { return c.Media == mediumRadio }) {
		line(planCable{Media: mediumRadio}, tr.T("native.plan.media.wireless"))
	}
	return out
}
