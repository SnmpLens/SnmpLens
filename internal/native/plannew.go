package native

import (
	"encoding/csv"
	"errors"
	"io"
	"maps"
	"math"
	"net/netip"
	"slices"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/topology"
)

// Another plan: blank, begun from the map shown, or from a list somebody has already
// written in a spreadsheet.

const (
	planBlank = iota
	planOfMap
	planOfList
)

type planNew struct {
	newMap, open, card widget.Clickable

	shown    bool
	dlg      kit.Dialog
	name     widget.Editor
	from     kit.Choice
	text     widget.Editor
	file     widget.Clickable
	opening  bool
	ok, no   widget.Clickable
	rows     widget.List
	was      string // the text list was read from
	list     []planDevice
	leftOver int
}

// modal says that one of the plans' dialogs is open, and escape closes it.
func (n *planPage) modal() bool { return n.fresh.shown || n.picking.shown || n.making.shown }

func (n *planPage) escape() { n.fresh.shown, n.picking.shown, n.making.shown = false, false, false }

// planNewUpdate reads what begins a map or a plan.
func (u *ui) planNewUpdate(gtx C) {
	p := &u.network.topo
	n := &p.plan.fresh
	if n.newMap.Clicked(gtx) && u.may(accounts.Operator) {
		p.choice.Close()
		u.addPlainMap()
	}
	if n.open.Clicked(gtx) || n.card.Clicked(gtx) {
		p.choice.Close()
		u.openNewPlan(gtx)
	}
	if do := p.plan.proposed; do != nil && p.adopted {
		p.plan.proposed = nil
		do()
	}
	if p.plan.wanted && p.adopted {
		p.plan.wanted = false
		switch n := len(p.doc.Maps); {
		case p.planned():
		case p.plans() > 0:
			p.showMap(p.doc.Maps[n-1]) // they come after the maps
		default:
			u.openNewPlan(gtx)
		}
	}
}

func (u *ui) addPlainMap() {
	p := &u.network.topo
	if p.readMapsCount() >= maxMaps {
		return
	}
	m := &netMap{ID: p.nextMapID(), Name: u.tr.T("native.map.numbered", "number", p.readMapsCount()+1)}
	p.addMap(m)
	p.showMap(m)
}

func (u *ui) openNewPlan(gtx C) {
	p := &u.network.topo
	if u.operatesAll() && !u.mayPlan() {
		u.failed(team.Earlier)
	}
	if !u.mayPlan() {
		return
	}
	if p.plans() >= maxPlans {
		u.m.tell(message{key: "native.plan.tooMany", args: []any{"count", maxPlans}}, kit.StateBad)
		return
	}
	n := &p.plan.fresh
	*n = planNew{shown: true}
	n.name.SingleLine, n.name.Submit = true, true
	n.rows.Axis = layout.Vertical
	n.name.SetText(nextName(u.tr.T("native.plan.word"), func(yield func(string) bool) {
		for _, m := range p.doc.Maps {
			if m.Plan != nil && !yield(m.Name) {
				return
			}
		}
	}))
	n.name.SetCaret(n.name.Len(), 0)
	gtx.Execute(key.FocusCmd{Tag: &n.name})
}

// planOverlays draws the maps' dialogs, over the page.
func (u *ui) planOverlays(gtx C) {
	n := &u.network.topo.plan
	switch {
	case n.fresh.shown:
		u.newPlanDialog(gtx)
	case n.picking.shown:
		u.pickDialog(gtx)
	case n.making.shown:
		u.createDialog(gtx)
	case u.network.topo.cables.bringing.shown:
		u.cableImportDialog(gtx)
	}
}

// planCard is what there is where nobody has added a target: a network that is not there yet
// can be drawn all the same.
func (u *ui) planCard(gtx C) D {
	th, tr := u.th, u.tr
	return th.Card(gtx, 28, func(gtx C) D {
		return layout.Center.Layout(gtx, func(gtx C) D {
			lines := []layout.FlexChild{layout.Rigid(th.Label(14, th.C.TextLight, tr.T("topology.noTargets")).Wrapped(4).Layout)}
			if u.mayPlan() {
				lines = append(lines, layout.Rigid(layout.Spacer{Height: 14}.Layout),
					layout.Rigid(th.Label(13, th.C.Muted, tr.T("native.plan.cardHint")).Wrapped(4).Layout),
					layout.Rigid(layout.Spacer{Height: 12}.Layout),
					layout.Rigid(th.Button(&u.network.topo.plan.fresh.card, kit.Secondary, tr.T("native.plan.newPlan")).WithIcon("pencil").Layout))
			}
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx, lines...)
		})
	})
}

// planNamed is a plan's name in its settings, and what takes the plan away.
func (u *ui) planNamed(gtx C) D {
	p := &u.network.topo
	th, tr := u.th, u.tr
	if p.removing {
		return kit.Flow(gtx, 10,
			func(gtx C) D {
				return layout.Inset{Top: 7}.Layout(gtx, th.Label(13, th.C.Text, tr.T("native.plan.deleteAsk", "name", u.mapName(p.shown()))).Wrapped(3).Layout)
			},
			th.Button(&p.yes, kit.Danger, tr.T("common.delete")).Layout,
			th.Button(&p.no, kit.Secondary, tr.T("common.cancel")).Layout)
	}
	return kit.Flow(gtx, 10,
		func(gtx C) D {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(260))
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return th.Field(&p.name, tr.T("native.plan.word")).Layout(gtx)
		},
		th.Button(&p.remove, kit.Tertiary, tr.T("native.plan.delete")).WithIcon("trash-2").Layout)
}

func (u *ui) newPlanDialog(gtx C) {
	p := &u.network.topo
	n := &p.plan.fresh
	th, tr := u.th, u.tr
	c := th.C
	n.from.Update(gtx)
	if n.no.Clicked(gtx) || n.dlg.Dismissed(gtx) {
		n.shown = false
		return
	}
	if n.file.Clicked(gtx) && u.files != nil && !n.opening {
		u.openTable(&n.opening, &n.text)
	}
	if text := n.text.Text(); text != n.was {
		n.was = text
		n.list, n.leftOver = u.readPlanList(text)
	}
	ready := n.from.Selected != planOfList || len(n.list) > 0
	entered := submitted(gtx, &n.name)
	if (n.ok.Clicked(gtx) || entered) && ready {
		u.createPlan()
		n.shown = false
		gtx.Execute(key.FocusCmd{Tag: p})
		return
	}
	of, hint := tr.T("native.plan.new.ofMap"), tr.T("native.plan.new.ofMapHint", "map", u.mapName(p.shown()))
	if p.planned() {
		of, hint = tr.T("native.plan.new.ofPlan"), tr.T("native.plan.new.ofPlanHint", "map", u.mapName(p.shown()))
	}
	parts := []layout.Widget{
		u.named(tr.T("native.plan.new.name"), th.Field(&n.name, "").Layout),
		u.named(tr.T("native.plan.new.from"), th.Segmented(&n.from, tr.T("native.plan.new.blank"), of, tr.T("native.plan.new.list")).Stretched().Layout),
	}
	note := func(text string) { parts = append(parts, th.Label(13, c.Muted, text).Wrapped(6).Layout) }
	switch n.from.Selected {
	case planOfMap:
		note(hint)
	case planOfList:
		note(tr.T("native.plan.new.listHint"))
		u.anon.anonMask(&n.text)
		parts = append(parts,
			func(gtx C) D {
				gtx.Constraints.Max.Y = gtx.Dp(200)
				return th.Field(&n.text, "sw-lyon-01; switch; Lyon / 1 / Local; 10.20.0.11; 20").Code().Rows(7).Layout(gtx)
			},
			func(gtx C) D {
				said := ""
				if n.was != "" {
					said = tr.T("native.plan.new.read", "count", len(n.list))
					if n.leftOver > 0 {
						said += " · " + tr.T("native.plan.new.left", "count", n.leftOver)
					}
				}
				return kit.Flow(gtx, 12, th.Button(&n.file, kit.Secondary, tr.T("native.targets.openFile")).WithIcon("folder-open").Smaller().Off(n.opening).Layout,
					th.Label(13, c.TextLight, said).Layout)
			})
	default:
		note(tr.T("native.plan.new.blankHint"))
	}
	th.Dialog(&n.dlg, tr.T("native.plan.new.title")).WithIcon("pencil").Wide(620).Fitted().Layout(gtx,
		func(gtx C) D { return trialColumn(gtx, th, &n.rows, parts) },
		u.dialogEnd(tr.T("native.plan.note"), &n.no, th.Button(&n.ok, kit.Primary, tr.T("native.plan.new.create")).WithIcon("check").Off(!ready)))
}

// dialogEnd is what is under a dialog of the plans: what to know before doing it, then
// Cancel and doing it.
func (u *ui) dialogEnd(said string, no *widget.Clickable, ok kit.ButtonStyle) layout.Widget {
	th := u.th
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, th.Label(12, th.C.Muted, said).Wrapped(3).Layout),
			layout.Rigid(layout.Spacer{Width: 14}.Layout),
			layout.Rigid(th.Button(no, kit.Secondary, u.tr.T("common.cancel")).Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Rigid(ok.Layout))
	}
}

// openTable puts in a field what a file holds, once one is chosen.
func (u *ui) openTable(opening *bool, into *widget.Editor) {
	*opening = true
	files, title := u.files, u.tr.T("native.targets.openFile")
	go func() {
		path, err := files.OpenFile(app.FileDialog{Title: title, Filters: []app.FileFilter{{DisplayName: "CSV, TXT", Pattern: "*.csv;*.txt;*.tsv"}}})
		text := ""
		if err == nil && path != "" {
			text, err = readTargetFile(path)
		}
		u.m.post(func() {
			*opening = false
			switch {
			case err != nil:
				u.failed(err)
			case path != "":
				into.SetText(text)
			}
		})
	}()
}

// createPlan makes the plan the dialog says, and shows it.
func (u *ui) createPlan() {
	p := &u.network.topo
	n := &p.plan.fresh
	m := &netMap{Group: bySite, Shape: shapeOrganic, Plan: &netPlan{}}
	switch n.from.Selected {
	case planOfMap:
		m = u.planFrom(p.shown())
	case planOfList:
		m.Plan.Devices = slices.Clone(n.list)
		if !slices.ContainsFunc(n.list, func(d planDevice) bool { return d.Place.Site != "" || d.Place.Building != "" }) {
			m.Group = byNetwork
		}
	}
	m.ID, m.Name, m.Plan.Made = newPlanID(), cutName(n.name.Text()), time.Now().UnixMilli()
	p.doc.Maps = append(p.doc.Maps, m)
	p.showMap(m)
}

// planFrom is a plan of what a map shows: its targets are referred to, what they only
// name is there without being one, and every cable is in place. A plan is copied.
func (u *ui) planFrom(of *netMap) *netMap {
	p := &u.network.topo
	m := &netMap{Group: of.Group, Shape: of.Shape, Picture: of.Picture, W: of.W, H: of.H, Spots: maps.Clone(of.Spots)}
	if of.Plan != nil {
		m.Plan = of.Plan.clone()
		return m
	}
	if all := of.Others[viewKey(false, of.Group)]; of.Core && all != nil {
		m.W, m.H, m.Spots = all.W, all.H, all.Spots // where the whole map has them
	}
	was := m.Spots
	m.Plan, m.Spots = &netPlan{}, map[string]mapSpot{}
	ids := map[string]string{}
	for i := range p.all.Nodes {
		n := &p.all.Nodes[i]
		if topology.FarEnd(n.Kind) || len(m.Plan.Devices) == maxPlanDevices {
			continue
		}
		d := planDevice{ID: newPlanID(), Kind: n.Kind}
		for _, at := range p.asked[n.ID] {
			if _, ok := p.knownAt(at); ok {
				d.Target = at
				break
			}
		}
		if d.Target == "" {
			d.There, d.Name, d.Address, d.Vendor = true, p.nameOf(n, &anonymizer{}), n.Address, n.Vendor
		}
		if _, err := netip.ParsePrefix(p.netOf[n.ID]); err == nil {
			d.Subnet = p.netOf[n.ID]
		}
		d = d.Tidy()
		ids[n.ID] = d.ID
		m.Plan.Devices = append(m.Plan.Devices, d)
		if s, ok := was[n.ID]; ok {
			m.Spots[d.ID] = mapSpot{X: s.X, Y: s.Y, Hand: true}
		}
	}
	if len(m.Spots) == 0 {
		m.W, m.H = 0, 0
	}
	for _, l := range p.all.Links {
		a, b := ids[l.A], ids[l.B]
		if a == "" || b == "" || !l.Wired() || len(m.Plan.Cables) == maxPlanCables {
			continue
		}
		c := planCable{ID: newPlanID(), A: a, B: b, APort: l.APort, BPort: l.BPort, There: true}
		if l.Cable != nil {
			c.Media = string(l.Cable.Medium)
		}
		c.SayOf(p.cableSaid(l).CableNote)
		m.Plan.Cables = append(m.Plan.Cables, c.Tidy())
	}
	return m
}

// knownAt says whether an address is one of the targets, enabled or not.
func (p *topoPage) knownAt(address string) (string, bool) {
	return address, slices.Contains(p.known, address)
}

// planColumn is a column of a list of devices: read from one, and written in an export.
type planColumn struct {
	word message
	// en is what it is called in a list written in English, whatever the window's
	// language is.
	en []string
	at func(d *planDevice) *string
}

var planColumns = []planColumn{
	{message{key: "native.plan.col.name"}, []string{"name", "device", "hostname"}, func(d *planDevice) *string { return &d.Name }},
	{message{key: "native.plan.col.kind"}, []string{"kind", "type", "role"}, func(d *planDevice) *string { return &d.Kind }},
	{message{key: "native.targets.site"}, []string{"site"}, func(d *planDevice) *string { return &d.Place.Site }},
	{message{key: "native.targets.building"}, []string{"building"}, func(d *planDevice) *string { return &d.Place.Building }},
	{message{key: "native.targets.floor"}, []string{"floor"}, func(d *planDevice) *string { return &d.Place.Floor }},
	{message{key: "native.targets.room"}, []string{"room"}, func(d *planDevice) *string { return &d.Place.Room }},
	{message{key: "native.targets.rack"}, []string{"rack"}, func(d *planDevice) *string { return &d.Place.Rack }},
	{message{key: "native.targets.unit"}, []string{"unit", "u"}, func(d *planDevice) *string { return &d.Place.Unit }},
	{message{key: "native.targets.group"}, []string{"group"}, func(d *planDevice) *string { return &d.Group }},
	{message{key: "native.plan.col.vendor"}, []string{"vendor", "manufacturer"}, func(d *planDevice) *string { return &d.Vendor }},
	{message{key: "native.plan.col.model"}, []string{"model"}, func(d *planDevice) *string { return &d.Model }},
	{message{key: "native.targets.asset"}, []string{"asset", "asset id", "asset tag", "inventory"}, func(d *planDevice) *string { return &d.Asset }},
	{message{key: "native.plan.col.address"}, []string{"address", "ip", "ip address"}, func(d *planDevice) *string { return &d.Address }},
	{message{key: "native.plan.col.subnet"}, []string{"subnet", "network"}, func(d *planDevice) *string { return &d.Subnet }},
	{message{key: "native.plan.col.vlan"}, []string{"vlan"}, func(d *planDevice) *string { return &d.VLAN }},
	{message{key: "native.targets.notes"}, []string{"notes", "note", "comment"}, func(d *planDevice) *string { return &d.Place.Notes }},
}

// wherePlace is, in a list, the column that says the whole place in one cell.
const wherePlace = -2

// setPlace reads a place written in one cell: "Lyon / 1 / Server room / R2", with the
// building after the site when there are five.
func setPlace(p *app.TargetPlace, cell string) {
	parts := strings.FieldsFunc(cell, func(r rune) bool { return r == '/' || r == '>' || r == '›' })
	to := []*string{&p.Site, &p.Floor, &p.Room, &p.Rack, &p.Unit}
	if len(parts) >= 5 {
		to = []*string{&p.Site, &p.Building, &p.Floor, &p.Room, &p.Rack, &p.Unit}
	}
	for i, s := range parts[:min(len(parts), len(to))] {
		*to[i] = strings.TrimSpace(s)
	}
}

// readPlanList reads a list of devices, one a line, whose first line may name its columns.
// Without one they are the name, the kind, the place, the address and the VLAN. left is how
// many lines gave no device.
func (u *ui) readPlanList(text string) (list []planDevice, left int) {
	rows, left := readSheet(text)
	kinds := map[string]string{"server": "host", "pc": "host", "computer": "host", "wifi": "ap", "wi-fi": "ap", "access point": "ap", "access-point": "ap",
		"fw": kindFirewall, "sw": "switch", "telephone": "phone"}
	for _, k := range planKinds {
		if k != "" {
			kinds[k] = k
		}
		kinds[strings.ToLower(u.planKindWord(k))] = k
	}
	groups := map[string]string{}
	for _, g := range u.network.book.Groups {
		groups[strings.ToLower(g.Name)] = g.ID
	}
	at := func(i int) int {
		return slices.IndexFunc(planColumns, func(c planColumn) bool { return c.en[0] == []string{"name", "kind", "", "address", "vlan"}[i] })
	}
	columns := []int{at(0), at(1), wherePlace, at(3), at(4)}
	if len(rows) > 0 {
		if named, ok := u.planHeader(rows[0]); ok {
			columns, rows = named, rows[1:]
		}
	}
	for _, row := range rows {
		if len(list) == maxPlanDevices {
			left++
			continue
		}
		d := planDevice{ID: newPlanID()}
		for i, cell := range row[:min(len(row), len(columns))] {
			cell = strings.TrimSpace(cell)
			switch {
			case columns[i] == wherePlace:
				setPlace(&d.Place, cell)
			case columns[i] >= 0:
				*planColumns[columns[i]].at(&d) = cell
			}
		}
		d.Kind, d.Group = kinds[strings.ToLower(d.Kind)], groups[strings.ToLower(d.Group)]
		if d = d.Tidy(); d.Name == "" && d.Address == "" {
			left++
			continue
		}
		list = append(list, d)
	}
	return list, left
}

// readSheet reads what a spreadsheet writes: lines of cells, between tabs, semicolons or
// commas. An empty line and one that begins with # are none; left is how many could not be
// read.
func readSheet(text string) (rows [][]string, left int) {
	text = strings.TrimPrefix(text, "\ufeff")
	first := ""
	for line := range strings.Lines(text) {
		if first = strings.TrimSpace(line); first != "" {
			break
		}
	}
	sep, most := ';', 0
	for _, r := range "\t;," {
		if n := strings.Count(first, string(r)); n > most {
			sep, most = r, n
		}
	}
	r := csv.NewReader(strings.NewReader(text))
	r.Comma, r.LazyQuotes, r.FieldsPerRecord, r.TrimLeadingSpace = sep, true, -1, sep != '\t'
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			return rows, left
		}
		if err != nil {
			left++
			if len(row) == 0 {
				return rows, left // it reads no farther
			}
		}
		if slices.ContainsFunc(row, func(s string) bool { return strings.TrimSpace(s) != "" }) && !strings.HasPrefix(row[0], "#") {
			rows = append(rows, row)
		}
	}
}

// planHeader is the columns a line names, when it is one that does: most of its cells are
// names of columns, a device's name or its address among them.
func (u *ui) planHeader(row []string) (columns []int, ok bool) {
	named, whom := 0, false
	for _, cell := range row {
		cell = strings.ToLower(strings.TrimSpace(cell))
		i := slices.IndexFunc(planColumns, func(c planColumn) bool {
			return slices.Contains(c.en, cell) || cell == strings.ToLower(u.say(c.word))
		})
		if i < 0 && (cell == "place" || cell == "location" || cell == strings.ToLower(u.tr.T("native.plan.col.place"))) {
			i = wherePlace
		}
		if columns = append(columns, i); i != -1 {
			named++
		}
		if i >= 0 && (planColumns[i].en[0] == "name" || planColumns[i].en[0] == "address") {
			whom = true
		}
	}
	return columns, whom && 2*named > len(row)
}

// planPick is choosing among the targets those to put on a plan.
type planPick struct {
	shown bool
	dlg   kit.Dialog
	at    topoPoint
	of    []string
	on    map[string]bool
	targetChooser
	ok, no widget.Clickable
	rows   widget.List
}

// openPick offers the targets that are not on the plan, to be put around a place of it.
func (u *ui) openPick(at topoPoint) {
	p := &u.network.topo
	n := p.shown().Plan
	if n == nil || !u.mayPlan() {
		return
	}
	is := map[string]bool{}
	for i := range n.Devices {
		is[n.Devices[i].Target] = true
	}
	k := &p.plan.picking
	*k = planPick{shown: true, at: at, on: map[string]bool{}}
	for _, t := range u.network.book.List {
		if !is[t.Address] {
			k.of = append(k.of, t.Address)
		}
	}
	k.rows.Axis = layout.Vertical
}

func (u *ui) pickDialog(gtx C) {
	p := &u.network.topo
	k := &p.plan.picking
	th, tr := u.th, u.tr
	k.update(gtx, u.network.book, k.of, func(t string) bool { return k.on[t] }, func(t string, on bool) { k.on[t] = on })
	if k.no.Clicked(gtx) || k.dlg.Dismissed(gtx) || !p.planned() {
		k.shown = false
		return
	}
	var chosen []string
	for _, t := range k.of {
		if k.on[t] {
			chosen = append(chosen, t)
		}
	}
	if k.ok.Clicked(gtx) && len(chosen) > 0 {
		k.shown = false
		u.putTargets(chosen, k.at)
		return
	}
	labels := map[string]string{}
	for _, t := range u.network.book.List {
		labels[t.Address] = t.Label
	}
	parts := []layout.Widget{th.Label(13, th.C.Muted, tr.T("native.plan.pick.hint")).Wrapped(4).Layout}
	if len(k.of) == 0 {
		parts = append(parts, th.Label(13, th.C.Text, tr.T("native.plan.pick.none")).Wrapped(3).Layout)
	} else {
		parts = append(parts, func(gtx C) D {
			return u.targetChooserView(gtx, &k.targetChooser, u.network.book, k.of, func(t string) string { return u.anon.shownTarget(labels, t) }, func(t string) bool { return k.on[t] })
		})
	}
	th.Dialog(&k.dlg, tr.T("native.plan.pick.title")).WithIcon("target").Wide(720).Fitted().Layout(gtx,
		func(gtx C) D { return trialColumn(gtx, th, &k.rows, parts) },
		u.dialogEnd(tr.T("native.plan.note"), &k.no, th.Button(&k.ok, kit.Primary, tr.T("native.plan.pick.add", "count", len(chosen))).WithIcon("check").Off(len(chosen) == 0)))
}

// putTargets puts targets on the plan, in rows around a place of it.
func (u *ui) putTargets(list []string, at topoPoint) {
	p := &u.network.topo
	m := p.shown()
	if u.planFull(m, len(list), 0) {
		return
	}
	const wide, high = 7 * planGrid, 6 * planGrid
	across := int(math.Ceil(math.Sqrt(float64(len(list)))))
	down := (len(list) + across - 1) / across
	from := onGrid(topoPoint{at.X - wide*float64(across-1)/2, at.Y - high*float64(down-1)/2})
	last := ""
	p.editPlan("", func(m *netMap) {
		for i, address := range list {
			d := planDevice{ID: newPlanID(), Target: address, Kind: p.kindSeen(address)}.Tidy()
			m.Plan.Devices = append(m.Plan.Devices, d)
			m.Spots[d.ID] = mapSpot{X: from.X + wide*float64(i%across), Y: from.Y + high*float64(i/across), Hand: true}
			last = d.ID
		}
	})
	if len(list) == 1 {
		p.choose(chosen{node: last})
	}
}

// kindSeen is what a target said it was when a map last asked it.
func (p *topoPage) kindSeen(address string) string {
	if k := p.seen[address]; k != nil {
		g, _ := topology.Draw([]topology.Sighting{k.Sighting})
		if i := slices.IndexFunc(g.Nodes, func(n topology.Node) bool { return n.Managed }); i >= 0 {
			return g.Nodes[i].Kind
		}
	}
	return ""
}
