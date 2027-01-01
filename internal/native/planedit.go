package native

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
)

// Drawing a plan: what a press on its sheet does, what is changed of it, and going back
// on that. A plan is drawn and not laid out: nothing on it moves but what is moved.

const (
	// planGrid is what devices are put on, in units.
	planGrid = 20.0
	// planEdge is how near the edge of the sheet something may be before the sheet is
	// made larger, and planMore by how much more than that.
	planEdge, planMore = 60.0, 200.0
	// planBack is how many changes can be undone.
	planBack = 60
)

// planTool is what a press on the sheet does.
type planTool int

const (
	toolChoose planTool = iota
	toolCable
	toolPlace    // puts a device of a kind
	toolExisting // puts targets there are
)

// planPage is what the page keeps of the plans beside the documents.
type planPage struct {
	steps map[string]*planSteps // of each plan drawn on since the window opened

	tool planTool
	kind string // of what toolPlace puts
	from string // the device a cable begins at
	// over is where the pointer is, on the canvas, while a tool shows what it would do.
	over  *f32.Point
	held  map[string]topoPoint // the devices dragged, and where each was
	moved bool

	// grown is how far what is on the sheet went from its corner when the sheet was
	// last made larger, or as it was again; same says that it is the sheet shown before,
	// whose view stays.
	grown topoPoint
	same  bool

	tools      []planToolButton
	undo, redo widget.Clickable
	create     widget.Clickable
	beside     planBeside
	tips       map[string]*kit.Tip
	// pressed is where the menu was asked for, on the canvas.
	pressed f32.Point
	form    planForm
	fresh   planNew
	making  planTargets
	picking planPick
	// wanted has a plan be shown, the last there is, or the first be begun.
	wanted bool
	// proposed draws what an agent proposed, once the maps are read (deeds.go).
	proposed func()
}

type planStep struct {
	plan  *netPlan
	spots map[string]mapSpot
	w, h  float64
	shape string
	at    topoPoint
}

// planSteps are the changes made to a plan.
type planSteps struct {
	back, forth []planStep
	// as is what the last change was of: what is typed in one field is one.
	as string
	// at is how far the sheet's corner is from where it was at first.
	at topoPoint
}

func (n *planPage) of(id string) *planSteps {
	if n.steps == nil {
		n.steps = map[string]*planSteps{}
	}
	if n.steps[id] == nil {
		n.steps[id] = &planSteps{}
	}
	return n.steps[id]
}

// forget drops what could be undone of a plan, or of them all.
func (n *planPage) forget(id string) {
	if id == "" {
		n.steps = nil
		return
	}
	delete(n.steps, id)
}

// letGo puts away what a tool was in the middle of.
func (n *planPage) letGo() {
	n.tool, n.from, n.over, n.held = toolChoose, "", nil, nil
}

func (m *netMap) step(at topoPoint) planStep {
	spots := make(map[string]mapSpot, len(m.Spots))
	for id, s := range m.Spots {
		spots[id] = s
	}
	return planStep{m.Plan.clone(), spots, m.W, m.H, m.Shape, at}
}

// editPlan changes the plan shown, as one change that can be undone. as is what is
// being typed, for the letters of a word to be one; "" is a change of its own.
func (p *topoPage) editPlan(as string, do func(m *netMap)) {
	m := p.shown()
	if m.Plan == nil {
		return
	}
	s := p.plan.of(m.ID)
	if as == "" || s.as != as || len(s.back) == 0 {
		if s.back = append(s.back, m.step(s.at)); len(s.back) > planBack {
			s.back = s.back[1:]
		}
	}
	s.as, s.forth = as, nil
	if m.Spots == nil {
		m.Spots = map[string]mapSpot{}
	}
	do(m)
	p.stale, p.fresh = true, true
	if as == "" {
		p.touch(0)
	} else {
		p.touch(nameSettles)
	}
}

// stepPlan goes back on the last change, or forth again.
func (p *topoPage) stepPlan(forth bool) {
	m := p.shown()
	if m.Plan == nil {
		return
	}
	s := p.plan.of(m.ID)
	from, to := &s.back, &s.forth
	if forth {
		from, to = to, from
	}
	if len(*from) == 0 {
		return
	}
	is := (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	*to = append(*to, m.step(s.at))
	p.plan.grown = topoPoint{p.plan.grown.X + is.at.X - s.at.X, p.plan.grown.Y + is.at.Y - s.at.Y}
	m.Plan, m.Spots, m.W, m.H, m.Shape = is.plan, is.spots, is.w, is.h, is.shape
	s.at, s.as = is.at, ""
	p.shape.Selected = max(0, slices.Index(mapShapes, m.Shape))
	p.plan.from, p.plan.held = "", nil
	p.chooseLeft()
	p.stale, p.fresh = true, true
	p.touch(0)
}

// chooseLeft lets go of what was chosen and is not on the plan any more.
func (p *topoPage) chooseLeft() {
	n := p.shown().Plan
	switch {
	case p.selected != "" && n.device(p.selected) == nil, p.link != "" && n.cable(p.cableOf(p.link)) == nil:
		p.choose(chosen{})
	}
}

// cableOf is the ID of the cable of a plan a link is known by.
func (p *topoPage) cableOf(key string) string {
	id, _ := strings.CutPrefix(key, "k:")
	return id
}

func cableKey(id string) string { return "k:" + id }

// mayPlan says that whoever is here may change the plans: an operator who sees every
// target. What somebody held to some groups drew would be in none, and gone from their
// sight.
func (u *ui) mayPlan() bool { return u.operatesAll() && u.team.now.KeepsPlans() }

func onGrid(q topoPoint) topoPoint {
	return topoPoint{math.Round(q.X/planGrid) * planGrid, math.Round(q.Y/planGrid) * planGrid}
}

// nextName is a name with the number after the largest there is of the same: "Switch 3"
// after "Switch 1" and "Switch 2", "sw-lyon-04" after "sw-lyon-03".
func nextName(name string, taken func(yield func(string) bool)) string {
	split := func(s string) (stem string, n, digits int) {
		stem = strings.TrimRightFunc(s, unicode.IsDigit)
		if digits = len(s) - len(stem); digits == 0 || digits > 6 {
			return s, 0, 0
		}
		n, _ = strconv.Atoi(s[len(stem):])
		return stem, n, digits
	}
	stem, last, digits := split(name)
	if digits == 0 {
		stem += " "
	}
	for other := range taken {
		if s, n, d := split(other); d > 0 && strings.EqualFold(s, stem) {
			last = max(last, n)
			digits = max(digits, d)
		}
	}
	n := strconv.Itoa(last + 1)
	return stem + strings.Repeat("0", max(digits-len(n), 0)) + n
}

func (n *netPlan) names(yield func(string) bool) {
	for i := range n.Devices {
		if !yield(n.Devices[i].Name) {
			return
		}
	}
}

// planFull says, once, that a plan holds no more.
func (u *ui) planFull(m *netMap, devices, cables int) bool {
	if len(m.Plan.Devices)+devices <= maxPlanDevices && len(m.Plan.Cables)+cables <= maxPlanCables {
		return false
	}
	u.m.tell(message{key: "native.plan.full", args: []any{"devices", maxPlanDevices, "cables", maxPlanCables}}, kit.StateWarn)
	return true
}

// placeDevice puts a device to come on the sheet, and has its name be typed.
func (u *ui) placeDevice(kind string, at topoPoint) {
	p := &u.network.topo
	m := p.shown()
	if u.planFull(m, 1, 0) {
		return
	}
	d := planDevice{ID: newPlanID(), Kind: kind, Name: nextName(u.planKindWord(kind), m.Plan.names)}
	p.editPlan("", func(m *netMap) {
		m.Plan.Devices = append(m.Plan.Devices, d)
		at = onGrid(at)
		m.Spots[d.ID] = mapSpot{X: at.X, Y: at.Y, Hand: true}
	})
	p.choose(chosen{node: d.ID})
	p.plan.form.focus = true
}

// joinDevices draws a cable.
func (u *ui) joinDevices(a, b string) {
	p := &u.network.topo
	if a == b || u.planFull(p.shown(), 0, 1) {
		return
	}
	cable := planCable{ID: newPlanID(), A: a, B: b}
	n := p.shown().Plan
	if x, y := n.device(a), n.device(b); x == nil || y == nil {
		return
	}
	p.editPlan("", func(m *netMap) { m.Plan.Cables = append(m.Plan.Cables, cable) })
	p.choose(chosen{link: cableKey(cable.ID)})
}

// copyDevice puts another device like one beside it.
func (u *ui) copyDevice(id string) {
	p := &u.network.topo
	m := p.shown()
	d := m.Plan.device(id)
	if d == nil || u.planFull(m, 1, 0) {
		return
	}
	next := *d
	next.ID, next.Target, next.Created, next.Address = newPlanID(), "", false, ""
	next.Place.Unit, next.Asset = "", "" // two are not in one place of a rack, nor one asset
	next.Name = nextName(p.planName(d), m.Plan.names)
	p.editPlan("", func(m *netMap) {
		m.Plan.Devices = append(m.Plan.Devices, next)
		at := m.Spots[id]
		taken := func(x, y float64) bool {
			for _, s := range m.Spots {
				if math.Abs(s.X-x) < 3*planGrid && math.Abs(s.Y-y) < 3*planGrid {
					return true
				}
			}
			return false
		}
		x := at.X + 5*planGrid
		for taken(x, at.Y) {
			x += 5 * planGrid
		}
		m.Spots[next.ID] = mapSpot{X: x, Y: at.Y, Hand: true}
	})
	p.choose(chosen{node: next.ID})
	p.plan.form.focus = true
}

// takeOff takes a device off the plan, with its cables, or a cable alone.
func (p *topoPage) takeOff(c chosen) {
	n := p.shown().Plan
	cable := p.cableOf(c.link)
	if n.device(c.node) == nil && n.cable(cable) == nil {
		return
	}
	p.editPlan("", func(m *netMap) {
		n := m.Plan
		n.Devices = slices.DeleteFunc(n.Devices, func(d planDevice) bool { return d.ID == c.node })
		n.Cables = slices.DeleteFunc(n.Cables, func(k planCable) bool { return k.ID == cable || c.node != "" && (k.A == c.node || k.B == c.node) })
		delete(m.Spots, c.node)
	})
	p.choose(chosen{})
}

// planPointer is topoPointer on a plan: the sheet moves and is zoomed as a map is, and
// what is pressed on it is drawn.
func (u *ui) planPointer(gtx C) {
	p := &u.network.topo
	pl := &p.plan
	may := u.mayPlan()
	if !may {
		pl.letGo()
	}
	f := pointer.Filter{Target: p, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Scroll,
		ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}}
	if pl.tool == toolChoose {
		pl.over = nil
	} else {
		f.Kinds |= pointer.Move | pointer.Enter | pointer.Leave // which is a frame each time
	}
	for {
		ev, ok := gtx.Event(f)
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		at := p.unitAt(e.Position)
		switch e.Kind {
		case pointer.Move, pointer.Enter:
			pl.over = &e.Position
		case pointer.Leave:
			if p.drag == nil {
				pl.over = nil
			}
		case pointer.Scroll:
			p.wheel(gtx, at, e)
		case pointer.Press:
			p.motion.flight, p.views.refit = nil, false
			gtx.Execute(key.FocusCmd{Tag: p})
			u.planPress(gtx, e, at)
		case pointer.Drag:
			if pl.tool != toolChoose {
				pl.over = &e.Position
			}
			u.planDrag(e, at)
		case pointer.Release:
			d := p.drag
			p.drag = nil
			if d != nil {
				u.planRelease(gtx, e, d, at)
			}
		case pointer.Cancel:
			p.drag = nil
			for id, was := range pl.held {
				if q := p.pos[id]; q != nil {
					*q = was
				}
			}
			pl.held, pl.moved = nil, false
		}
	}
	if p.stale || p.fresh {
		gtx.Execute(op.InvalidateCmd{}) // what was drawn is on the next one
	}
}

// wheel zooms by a notch of the wheel. One is about ten units and zooms by a tenth, as a
// wheel event does in the webview; down zooms out. The point under the pointer stays
// under it.
func (p *topoPage) wheel(gtx C, at topoPoint, e pointer.Event) {
	if e.Scroll.Y != 0 {
		p.zoomBy(gtx, at, math.Pow(1.1, -math.Max(-3, math.Min(3, float64(e.Scroll.Y)/10))))
	}
}

func (u *ui) planPress(gtx C, e pointer.Event, at topoPoint) {
	p := &u.network.topo
	pl := &p.plan
	if e.Buttons != pointer.ButtonPrimary {
		if e.Buttons == pointer.ButtonSecondary || e.Buttons == pointer.ButtonTertiary {
			p.drag = &topoDrag{from: at, view: p.view, pan: true, menu: e.Buttons == pointer.ButtonSecondary, press: e.Position}
		}
		return
	}
	id, to := p.nodeAt(at), p.placeAt(at)
	keep := e.Modifiers.Contain(key.ModShift)
	switch {
	case pl.tool == toolPlace && id == "":
		if u.placeDevice(pl.kind, to); !keep {
			pl.letGo()
		} else {
			pl.form.focus = false // the next press is another device
		}
		return
	case pl.tool == toolExisting:
		pl.letGo()
		u.openPick(to)
		return
	case pl.tool == toolCable && id != "":
		if pl.from != "" && pl.from != id {
			u.joinDevices(pl.from, id)
			pl.from = ""
			return
		}
		// Or dragged from there to the other.
		pl.from = id
		p.drag = &topoDrag{node: id, from: at, press: e.Position}
		return
	}
	pl.from = ""
	d := &topoDrag{from: at, view: p.view, press: e.Position}
	p.drag = d
	switch {
	case id != "":
		d.node = id
	case p.tagAt(e.Position) != "":
		d.net = p.tagAt(e.Position)
	default:
		d.link = p.linkUnder(gtx, p.fit*float32(p.view.scale), to)
		if net := p.netUnder(to, gtx.Now); net != "" && !p.fills(net, gtx.Now) {
			d.net = net
		} else if d.link == "" {
			p.choose(chosen{})
		}
	}
}

func (u *ui) planDrag(e pointer.Event, at topoPoint) {
	p := &u.network.topo
	pl, d := &p.plan, p.drag
	if d == nil {
		return
	}
	if !d.moved && length(e.Position.Sub(d.press)) < 4*p.dp {
		return // a hand that shakes chooses all the same
	}
	d.moved = true
	switch {
	case pl.tool == toolCable && d.node != "":
		return
	case d.node == "" && d.net == "" || !u.mayPlan():
		p.view.x, p.view.y = d.view.x+at.X-d.from.X, d.view.y+at.Y-d.from.Y
		return
	}
	if pl.held == nil {
		ids := []string{d.node}
		if d.node == "" {
			ids = p.nodesOf(d.net)
		}
		pl.held = make(map[string]topoPoint, len(ids))
		for _, id := range ids {
			if q := p.pos[id]; q != nil {
				pl.held[id] = *q
			}
		}
	}
	by := topoPoint{(at.X - d.from.X) / p.view.scale, (at.Y - d.from.Y) / p.view.scale}
	if was, ok := pl.held[d.node]; ok {
		to := onGrid(topoPoint{was.X + by.X, was.Y + by.Y})
		by = topoPoint{to.X - was.X, to.Y - was.Y}
	} else {
		by = onGrid(by)
	}
	pl.moved = by != topoPoint{}
	for id, was := range pl.held {
		*p.pos[id] = topoPoint{was.X + by.X, was.Y + by.Y}
	}
}

func (u *ui) planRelease(gtx C, e pointer.Event, d *topoDrag, at topoPoint) {
	p := &u.network.topo
	pl := &p.plan
	held, moved := pl.held, pl.moved
	pl.held, pl.moved = nil, false
	switch {
	case d.menu && !d.moved:
		pl.pressed = e.Position
		u.openMapMenu(p.under(gtx, e.Position))
	case pl.tool == toolCable && d.node != "":
		if id := p.nodeAt(at); d.moved && id != "" && id != d.node {
			u.joinDevices(d.node, id)
			pl.from = ""
		} else if d.moved {
			pl.from = ""
		}
	case moved:
		p.editPlan("", func(m *netMap) {
			for id := range held {
				m.Spots[id] = mapSpot{X: p.pos[id].X, Y: p.pos[id].Y, Hand: true}
			}
		})
	case d.moved || d.pan:
	case d.node != "":
		p.choose(chosen{node: d.node})
		p.uncover(gtx.Now, d.node)
	case d.link != "":
		p.choose(chosen{link: d.link})
	case d.net != "":
		p.chooseGroup(d.net)
	default:
		if net := p.netUnder(p.placeAt(at), gtx.Now); net != "" {
			p.chooseGroup(net)
		}
	}
}

// planKeys reads the keys of the sheet, once it was pressed.
func (u *ui) planKeys(gtx C) {
	p := &u.network.topo
	pl := &p.plan
	filters := []event.Filter{
		key.FocusFilter{Target: p},
		key.Filter{Focus: p, Name: key.NameDeleteBackward}, key.Filter{Focus: p, Name: key.NameDeleteForward},
		key.Filter{Focus: p, Name: "Z", Required: key.ModShortcut, Optional: key.ModShift}, key.Filter{Focus: p, Name: "Y", Required: key.ModShortcut},
		key.Filter{Focus: p, Name: "D", Required: key.ModShortcut},
	}
	if pl.tool != toolChoose || p.described() {
		filters = append(filters, key.Filter{Focus: p, Name: key.NameEscape})
	}
	if p.selected != "" {
		for _, name := range []key.Name{key.NameLeftArrow, key.NameRightArrow, key.NameUpArrow, key.NameDownArrow} {
			filters = append(filters, key.Filter{Focus: p, Name: name})
		}
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		if e.Name == key.NameEscape {
			if pl.tool != toolChoose {
				pl.letGo()
			} else {
				p.choose(chosen{})
			}
			continue
		}
		if !u.mayPlan() {
			continue
		}
		switch e.Name {
		case key.NameDeleteBackward, key.NameDeleteForward:
			p.takeOff(p.chosenNow())
		case "Z":
			p.stepPlan(e.Modifiers.Contain(key.ModShift))
		case "Y":
			p.stepPlan(true)
		case "D":
			u.copyDevice(p.selected)
		default:
			by := map[key.Name]topoPoint{key.NameLeftArrow: {X: -planGrid}, key.NameRightArrow: {X: planGrid},
				key.NameUpArrow: {Y: -planGrid}, key.NameDownArrow: {Y: planGrid}}[e.Name]
			if s, ok := p.shown().Spots[p.selected]; ok {
				id := p.selected
				p.editPlan("move "+id, func(m *netMap) { m.Spots[id] = mapSpot{X: s.X + by.X, Y: s.Y + by.Y, Hand: true} })
			}
		}
	}
}

// settlePlan gives the devices of a plan their places: where they were put. The sheet is
// made larger for what is near its edge, but over a picture, whose size it has.
func (p *topoPage) settlePlan(m *netMap, w, h float64) {
	pl := &p.plan
	pl.same = m.W > 0
	if m.W == 0 {
		m.W, m.H = w, h
	}
	for id, s := range placeDevices(*p.graph, m.Spots, nil, m.W, m.H) {
		if _, ok := m.Spots[id]; !ok {
			at := onGrid(topoPoint{s.X, s.Y})
			m.Spots[id] = mapSpot{X: at.X, Y: at.Y, Hand: true}
			p.touch(0)
		}
	}
	var left, top, right, bottom float64
	for id, s := range m.Spots {
		if m.Picture != "" {
			if in := (mapSpot{X: min(max(s.X, 0), m.W), Y: min(max(s.Y, 0), m.H), Hand: s.Hand}); in != s {
				m.Spots[id] = in
			}
			continue
		}
		left, top = max(left, planEdge-s.X), max(top, planEdge-s.Y)
		right, bottom = max(right, s.X-m.W+planEdge), max(bottom, s.Y-m.H+planEdge)
	}
	more := func(by float64) float64 {
		if by <= 0 {
			return 0
		}
		return math.Ceil((by+planMore)/planGrid) * planGrid
	}
	if left, top, right, bottom = more(left), more(top), more(right), more(bottom); left+top+right+bottom > 0 {
		for id, s := range m.Spots {
			s.X, s.Y = s.X+left, s.Y+top
			m.Spots[id] = s
		}
		m.W, m.H = m.W+left+right, m.H+top+bottom
		steps := pl.of(m.ID)
		steps.at = topoPoint{steps.at.X + left, steps.at.Y + top}
		pl.grown = topoPoint{pl.grown.X + left, pl.grown.Y + top}
		p.touch(0)
	}
	p.putPlan(m)
}

// putPlan has the devices be drawn where the plan says.
func (p *topoPage) putPlan(m *netMap) {
	p.placedIn, p.opening = p.groupOf, false
	p.findStarts()
	p.w, p.h, p.pos = m.W, m.H, make(map[string]*topoPoint, len(p.graph.Nodes))
	for _, n := range p.graph.Nodes {
		s := m.Spots[n.ID]
		p.pos[n.ID] = &topoPoint{s.X, s.Y}
	}
	p.colourGroups()
}

// layPlan lays a plan out whole, as a map is, for one made from a list or when it is
// asked for.
func (p *topoPage) layPlan(m *netMap, w, h float64) {
	p.plan.same = false
	g, of := *p.graph, p.groupOf
	if !m.gathered() {
		of = nil
	}
	var places map[string]mapSpot
	if of != nil || m.Shape != shapeOrganic || len(g.Nodes) > crowded {
		l := layOutNetworks(g, linkedTo(g), of, m.Shape, nil, p.racked(), w, h)
		places, m.W, m.H = l.places, w*l.k, h*l.k
	} else {
		m.W, m.H = mapSize(len(g.Nodes), w, h)
		places = layOut(g, linkedTo(g), m.W, m.H)
	}
	m.Spots, p.hues = make(map[string]mapSpot, len(places)), nil
	for id, s := range places {
		at := topoPoint{s.X, s.Y}
		if m.Group != byRack { // which has rows closer than the grid
			at = onGrid(at)
		}
		m.Spots[id] = mapSpot{X: at.X, Y: at.Y, Hand: true}
	}
	p.touch(0)
	p.settlePlan(m, w, h)
	p.plan.same = false
}

// arrangePlan has the plan shown laid out again.
func (p *topoPage) arrangePlan() {
	shape := mapShapes[p.shape.Selected]
	p.editPlan("", func(m *netMap) { m.Shape, m.W, m.H, m.Spots = shape, 0, 0, nil })
	p.toFit = true
}

// middle is the place of the sheet in the middle of what the window shows of it.
func (p *topoPage) middle() topoPoint {
	if p.fit <= 0 {
		return topoPoint{p.w / 2, p.h / 2}
	}
	return p.placeAt(p.unitAt(f32.Pt(float32(p.freeWidth())/2, float32(p.canvas.Y)/2)))
}

// stayPut has what is drawn stay where it was in the window when the sheet was made
// larger, or is as it was again: it is fitted to the canvas otherwise.
func (p *topoPage) stayPut(origin f32.Point, fit float64, view topoView) {
	k, now := fit*view.scale, float64(p.fit)
	p.motion.flight = nil
	p.view = topoView{
		x:     (float64(origin.X)+fit*view.x-float64(p.origin.X))/now - p.plan.grown.X*k/now,
		y:     (float64(origin.Y)+fit*view.y-float64(p.origin.Y))/now - p.plan.grown.Y*k/now,
		scale: k / now,
	}
}

func (p *topoPage) planCursor() pointer.Cursor {
	switch {
	case p.plan.tool != toolChoose:
		return pointer.CursorCrosshair
	case p.drag != nil && p.drag.node == "" && p.drag.net == "":
		return pointer.CursorGrabbing
	}
	return pointer.CursorGrab
}

// planUpdate reads what the page of a plan has of its own.
func (u *ui) planUpdate(gtx C) {
	p := &u.network.topo
	pl := &p.plan
	if !p.planned() {
		pl.letGo()
		return
	}
	u.planKeys(gtx)
	u.planFormUpdate(gtx)
	for i := range pl.tools {
		if b := &pl.tools[i]; b.click.Clicked(gtx) && u.mayPlan() {
			on := pl.tool == b.tool && pl.kind == b.kind
			pl.letGo()
			if b.tool == toolExisting {
				u.openPick(p.middle())
			} else if !on {
				pl.tool, pl.kind = b.tool, b.kind
			}
			gtx.Execute(key.FocusCmd{Tag: p}) // for Escape, and what undoes it
		}
	}
	if pl.undo.Clicked(gtx) && u.mayPlan() {
		p.stepPlan(false)
	}
	if pl.redo.Clicked(gtx) && u.mayPlan() {
		p.stepPlan(true)
	}
	if pl.create.Clicked(gtx) {
		u.openCreate(nil)
	}
	u.besideUpdate(gtx)
	if p.by.Update(gtx) {
		p.showView(false, mapGatherings[p.by.Selected])
	}
	if shaped := p.shape.Update(gtx); (shaped || p.relayout.Clicked(gtx)) && u.mayPlan() {
		p.arrangePlan()
	}
}

// planKindWord is what a kind is called.
func (u *ui) planKindWord(kind string) string {
	switch kind {
	case "":
		return u.tr.T("native.plan.kind.other")
	case "host":
		return u.tr.T("native.plan.kind.host") // what is drawn, where a map only knows that something is at the end
	}
	return u.tr.T(topoKindKey(kind))
}
