package native

import (
	"cmp"
	"slices"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/topology"
)

// A plan beside the network, once what it draws is being put in place (design/planned-map.md).
// It is worked out of what the maps last read, and sends nothing: a plan asks nobody.

// planBeside is that, for the plan shown.
type planBeside struct {
	on               bool
	open, mark, take widget.Clickable
	rows             map[string]*widget.Clickable

	built topology.Built
	net   *topology.Remembered // what it was worked out of
	// device and cable are where each is in built, by its ID.
	device, cable map[string]int
}

// beside is what the plan shown is compared with, nil when it is not.
func (p *topoPage) beside() *planBeside {
	if b := &p.plan.beside; b.on && b.net != nil && p.planned() {
		return b
	}
	return nil
}

// compare works it out again, after the plan or what is known of the network changed.
func (p *topoPage) compare(n *netPlan) {
	b := &p.plan.beside
	if !b.on {
		return
	}
	b.net = p.readNetwork()
	b.built = b.net.Compare((&app.Plan{Devices: n.Devices, Cables: n.Cables}).Wanted())
	b.device, b.cable = map[string]int{}, map[string]int{}
	for i := range n.Devices {
		b.device[n.Devices[i].ID] = i
	}
	for i := range n.Cables {
		b.cable[n.Cables[i].ID] = i
	}
}

// showBeside begins it, or ends it.
func (p *topoPage) showBeside(on bool) {
	b := &p.plan.beside
	if b.on, b.net, b.rows = on, nil, map[string]*widget.Clickable{}; on {
		p.openBoard(boardBeside)
	} else if p.board == boardBeside {
		p.openBoard(boardNone)
	}
	p.stale = true
}

func (b *planBeside) deviceOf(id string) *topology.BuiltDevice {
	if i, ok := b.device[id]; ok && i < len(b.built.Devices) {
		return &b.built.Devices[i]
	}
	return &topology.BuiltDevice{State: topology.BuiltMissing}
}

func (b *planBeside) cableOf(id string) *topology.BuiltCable {
	if i, ok := b.cable[id]; ok && i < len(b.built.Cables) {
		return &b.built.Cables[i]
	}
	return &topology.BuiltCable{State: topology.CableUnknown}
}

// planMark is how a device of a plan is drawn: as the plan has it, or as it was found.
func (p *topoPage) planMark(d *planDevice) mapState {
	b := p.beside()
	if b == nil {
		return p.planState(d)
	}
	switch is := b.deviceOf(d.ID); {
	case is.State == topology.BuiltHeard:
		return mapAnswers // it is there, which is what is asked
	case is.State != topology.BuiltThere:
		return mapPlanned
	case p.fellSilent(is.Node):
		return mapSilent
	case is.Elsewhere != "" || is.Name != "" || is.Kind != "":
		return mapAlerted
	}
	return mapAnswers
}

// fellSilent says that a device of the network did not answer at the last round of any of its
// addresses.
func (p *topoPage) fellSilent(node string) bool {
	silent := false
	for _, address := range p.plan.beside.net.Asked[node] {
		switch why, asked := p.answers[address]; {
		case !asked, unasked(why):
		case why == "":
			return false
		default:
			silent = true
		}
	}
	return silent
}

// besideLook is how a cable of a plan is drawn once it was looked for.
func besideLook(c *planCable, is *topology.BuiltCable, th kit.Colours) lineLook {
	k := planLook(c, th)
	switch is.State {
	case topology.CableAsDrawn:
		if k.col = th.Good; c == nil || c.Media != mediumRadio {
			k.dash, k.gap = 0, 0
		}
	case topology.CableOtherPorts:
		k.col, k.dash, k.gap = th.Warn, 0, 0
	case topology.CableUnknown:
		k.col, k.dash, k.gap = th.Muted, 2, 6
	default:
		k.col, k.dash, k.gap = th.Warn, 8, 5
	}
	return k
}

// besideName is what a device of the network that is on no plan is called.
func (u *ui) besideName(node string) string {
	b := u.network.topo.beside()
	for i := range b.net.Graph.Nodes {
		if n := &b.net.Graph.Nodes[i]; n.ID == node {
			for _, address := range b.net.Asked[node] {
				if label := u.network.topo.labels[address]; label != "" {
					return u.anon.shownAs(address, label)
				}
			}
			return u.anon.shownHost(cmp.Or(n.Name, n.Address))
		}
	}
	return ""
}

func (u *ui) drawnName(id string) string {
	p := &u.network.topo
	if n := p.byID[id]; n != nil {
		return cmp.Or(p.nameOf(n, &u.anon), u.tr.T("native.plan.beside.noName"))
	}
	return ""
}

// besideDevice says how a device of the plan was found, a sentence a thing, and whether there
// is something to look at.
func (u *ui) besideDevice(d *planDevice) (says []string, state kit.State) {
	p, tr := &u.network.topo, u.tr
	b := p.beside()
	is := b.deviceOf(d.ID)
	switch is.State {
	case topology.BuiltUnnamed:
		return []string{tr.T("native.plan.beside.unnamed")}, kit.StateUnknown
	case topology.BuiltMissing:
		if p.listed(d) {
			return []string{tr.T("native.plan.beside.unread")}, kit.StateUnknown
		}
		return []string{tr.T("native.plan.beside.missing")}, kit.StateUnknown
	case topology.BuiltHeard:
		return []string{tr.T("native.plan.beside.heard")}, kit.StateGood
	}
	if p.fellSilent(is.Node) {
		says, state = append(says, tr.T("native.plan.beside.silent")), kit.StateBad
	}
	if is.Elsewhere != "" {
		says = append(says, tr.T("native.plan.beside.elsewhere", "found", u.anon.shownAddr(is.Elsewhere), "written", u.anon.shownAddr(d.Address)))
	}
	if is.Name != "" {
		says = append(says, tr.T("native.plan.beside.named", "name", u.anon.shownHost(is.Name)))
	}
	if is.Kind != "" {
		says = append(says, tr.T("native.plan.beside.kind", "kind", u.planKindWord(is.Kind)))
	}
	switch {
	case len(says) == 0:
		return []string{tr.T("native.plan.beside.there")}, kit.StateGood
	case state == kit.StateUnknown:
		state = kit.StateWarn
	}
	return says, state
}

// bothPorts are the ports of a cable, or the one that is known.
func bothPorts(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	return a + " — " + b
}

// besideCable says how a cable of the plan was found.
func (u *ui) besideCable(c *planCable) (says string, state kit.State) {
	tr := u.tr
	is := u.network.topo.beside().cableOf(c.ID)
	ports := bothPorts(is.APort, is.BPort)
	switch is.State {
	case topology.CableAsDrawn:
		if is.Supposed {
			return tr.T("native.plan.beside.cable.supposed"), kit.StateGood
		}
		if ports == "" {
			return tr.T("native.plan.beside.cable.there"), kit.StateGood
		}
		return tr.T("native.plan.beside.cable.asDrawn", "ports", ports), kit.StateGood
	case topology.CableOtherPorts:
		return tr.T("native.plan.beside.cable.otherPorts", "ports", ports, "written", bothPorts(c.APort, c.BPort)), kit.StateWarn
	case topology.CableElsewhere:
		return tr.T("native.plan.beside.cable.elsewhere", "port", is.Port, "device", u.drawnName(is.At), "other", u.besideName(is.Leads)), kit.StateWarn
	case topology.CableThrough:
		return tr.T("native.plan.beside.cable.through", "device", u.besideName(is.Leads)), kit.StateWarn
	case topology.CableMissing:
		return tr.T("native.plan.beside.cable.missing"), kit.StateWarn
	}
	names := make([]string, len(is.Mute))
	for i, id := range is.Mute {
		names[i] = u.drawnName(id)
	}
	return tr.T("native.plan.beside.cable.unknown", "devices", strings.Join(names, ", ")), kit.StateUnknown
}

// besideCount is how much of a plan is in place.
type besideCount struct {
	there, check, toCome int // the devices
	cables, asDrawn      int
	wrong, unknown       int // of the cables
	toMark               []string
}

func (u *ui) countBeside() (n besideCount) {
	p := &u.network.topo
	plan, b := p.shown().Plan, p.beside()
	for i := range plan.Devices {
		switch p.planMark(&plan.Devices[i]) {
		case mapAnswers:
			n.there++
		case mapPlanned:
			n.toCome++
		default:
			n.check++
		}
	}
	n.cables = len(plan.Cables)
	for i := range plan.Cables {
		c := &plan.Cables[i]
		switch b.cableOf(c.ID).State {
		case topology.CableAsDrawn:
			if n.asDrawn++; !c.There {
				n.toMark = append(n.toMark, c.ID)
			}
		case topology.CableUnknown:
			n.unknown++
		default:
			n.wrong++
		}
	}
	return n
}

// besideParts are what the line under a plan says of it beside the network.
func (u *ui) besideParts(legend func(mark func(gtx C) D, text string) func(C) D) []func(C) D {
	th, tr := u.th, u.tr
	n := u.countBeside()
	var parts []func(C) D
	for _, s := range []struct {
		state mapState
		count int
		word  string
	}{
		{mapAnswers, n.there, tr.T("native.plan.beside.thereCount", "count", n.there)},
		{mapAlerted, n.check, tr.T("native.plan.beside.checkCount", "count", n.check)},
		{mapPlanned, n.toCome, tr.T("native.plan.plannedCount", "count", n.toCome)},
	} {
		if s.count > 0 {
			parts = append(parts, legend(u.stateMark(s.state), s.word))
		}
	}
	if n.cables > 0 {
		parts = append(parts, th.Label(13, th.C.Text, tr.T("native.plan.beside.cablesCount", "count", n.asDrawn, "total", n.cables)).Layout)
	}
	return parts
}

// besideRows is the list of what is not as it was drawn, what is to be looked at first.
func (u *ui) besideRows() []layout.Widget {
	p := &u.network.topo
	b, plan := p.beside(), p.shown().Plan
	th, tr := u.th, u.tr
	c := th.C
	rows := []layout.Widget{
		u.boardTitle("clipboard-list", tr.T("native.plan.beside.title")),
		layout.Spacer{Height: 8}.Layout,
		th.Label(12, c.Muted, tr.T("native.plan.beside.hint")).Wrapped(5).Layout,
	}
	if b == nil {
		return rows
	}
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	const listed = 60
	left := 0
	line := func(id string, about chosen, glyph, name string, state kit.State, says ...string) {
		if len(rows) > 3*listed {
			left++
			return
		}
		click := clickOf(b.rows, id)
		add(2, func(gtx C) D {
			return click.Layout(gtx, func(gtx C) D {
				return u.mapRow(gtx, click, about, func(gtx C) D {
					said := []layout.FlexChild{layout.Rigid(th.Label(13, c.Text, name).Wrapped(2).Layout)}
					for _, s := range says {
						said = append(said, layout.Rigid(func(gtx C) D { return u.statedLines(gtx, state, s) }))
					}
					return layout.Flex{}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return layout.Inset{Top: 2, Right: 8}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, glyph, 14, c.Muted) })
						}),
						layout.Flexed(1, func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, said...) }))
				})
			})
		})
	}
	part := func(title string, fill func()) {
		at := len(rows)
		if fill(); len(rows) > at {
			rows = slices.Insert(rows, at, layout.Widget(layout.Spacer{Height: 12}.Layout), th.Label(12, c.Muted, title).Bold().Layout)
		}
	}
	device := func(d *planDevice, says []string, state kit.State) {
		line("d:"+d.ID, chosen{node: d.ID}, topoKindIcon(d.Kind), u.drawnName(d.ID), state, says...)
	}
	part(tr.T("native.plan.beside.check"), func() {
		for i := range plan.Devices {
			if says, state := u.besideDevice(&plan.Devices[i]); state == kit.StateWarn || state == kit.StateBad {
				device(&plan.Devices[i], says, state)
			}
		}
		for i := range plan.Cables {
			cable := &plan.Cables[i]
			if says, state := u.besideCable(cable); state == kit.StateWarn {
				line("c:"+cable.ID, chosen{link: cableKey(cable.ID)}, "cable", u.drawnName(cable.A)+" — "+u.drawnName(cable.B), state, says)
			}
		}
		for _, i := range b.built.Extra {
			l := &b.net.Graph.Links[i]
			end := func(id, port string) string { return strings.TrimSpace(u.besideName(id) + " " + port) }
			line("x:"+linkKey(*l), chosen{}, "cable", end(l.A, l.APort)+" — "+end(l.B, l.BPort), kit.StateWarn, tr.T("native.plan.beside.cable.extra"))
		}
	})
	if len(rows) == 3 {
		add(12, func(gtx C) D { return u.statedLines(gtx, kit.StateGood, tr.T("native.plan.beside.fine")) })
	}
	part(tr.T("native.plan.beside.toCome"), func() {
		for i := range plan.Devices {
			if says, state := u.besideDevice(&plan.Devices[i]); state == kit.StateUnknown {
				device(&plan.Devices[i], says, state)
			}
		}
	})
	if left > 0 {
		add(6, th.Label(12, c.Muted, tr.T("native.map.more", "count", left)).Layout)
	}
	n := u.countBeside()
	if n.unknown > 0 {
		add(12, th.Label(12, c.Muted, tr.T("native.plan.beside.unknownCount", "count", n.unknown)).Wrapped(5).Layout)
	}
	if len(n.toMark) > 0 && u.mayPlan() {
		add(14, th.Button(&b.mark, kit.Secondary, tr.T("native.plan.beside.mark", "count", len(n.toMark))).WithIcon("check").Smaller().Layout)
	}
	return rows
}

// besideUpdate reads what is pressed of it.
func (u *ui) besideUpdate(gtx C) {
	p := &u.network.topo
	b := &p.plan.beside
	if b.open.Clicked(gtx) {
		p.showBeside(!b.on)
	}
	if p.beside() == nil {
		return
	}
	if b.mark.Clicked(gtx) && u.mayPlan() {
		u.markBuilt()
	}
	if c := p.shown().Plan.cable(p.cableOf(p.link)); b.take.Clicked(gtx) && c != nil && u.mayPlan() {
		p.takePorts(c.ID)
	}
	for id, click := range b.rows {
		if !click.Clicked(gtx) {
			continue
		}
		if device, ok := strings.CutPrefix(id, "d:"); ok {
			p.flyToDevice(gtx.Now, device)
		} else if cable, ok := strings.CutPrefix(id, "c:"); ok {
			p.flyToLink(gtx.Now, cableKey(cable))
		} else if key, ok := strings.CutPrefix(id, "x:"); ok {
			for _, i := range b.built.Extra {
				if l := &b.net.Graph.Links[i]; linkKey(*l) == key {
					p.flyToDevices(gtx.Now, b.drawnAt(p.shown().Plan, l.A, l.B))
				}
			}
		}
	}
}

// drawnAt are the devices of the plan that some of the network are.
func (b *planBeside) drawnAt(n *netPlan, nodes ...string) (out []string) {
	for i := range b.built.Devices {
		if slices.Contains(nodes, b.built.Devices[i].Node) && i < len(n.Devices) {
			out = append(out, n.Devices[i].ID)
		}
	}
	return out
}

// takePorts has a cable of the plan be in the ports it was found in.
func (p *topoPage) takePorts(id string) {
	is := p.beside().cableOf(id)
	if is.State != topology.CableOtherPorts {
		return
	}
	p.editPlan("", func(m *netMap) {
		c := m.Plan.cable(id)
		c.There, c.APort, c.BPort = true, cmp.Or(app.PlanText(is.APort), c.APort), cmp.Or(app.PlanText(is.BPort), c.BPort)
	})
}

// markBuilt says of the cables that are as they were drawn that they are in place, in the ports
// they were found in when none was written. It is one change, that can be gone back on.
func (u *ui) markBuilt() {
	p := &u.network.topo
	ids := u.countBeside().toMark
	b := p.beside()
	p.editPlan("", func(m *netMap) {
		for _, id := range ids {
			c, is := m.Plan.cable(id), b.cableOf(id)
			c.There = true
			if c.Media != mediumRadio {
				c.APort, c.BPort = cmp.Or(c.APort, app.PlanText(is.APort)), cmp.Or(c.BPort, app.PlanText(is.BPort))
			}
		}
	})
}
