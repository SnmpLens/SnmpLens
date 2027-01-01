package native

import (
	"math"
	"slices"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/topology"
)

// The map's context menu: what can be done with the device, the link or the
// network under the pointer, or with the map when nothing is.

// mapMenu is the menu, with what it offered when it was opened: a round that
// ends while it is open does not move what is about to be chosen.
type mapMenu struct {
	kit.Menu
	items []kit.MenuItem
	acts  []func(gtx C)
}

func (m *mapMenu) add(glyph, label string, do func(gtx C)) {
	m.items, m.acts = append(m.items, kit.MenuItem{Label: label, Icon: glyph, Off: do == nil}), append(m.acts, do)
}

// rule separates two groups, and is not drawn at the top or twice.
func (m *mapMenu) rule() {
	if n := len(m.items); n > 0 && !m.items[n-1].Line {
		m.items, m.acts = append(m.items, kit.MenuItem{Line: true}), append(m.acts, nil)
	}
}

// openMapMenu offers what can be done with what was pressed; about nothing, it
// is with the map.
func (u *ui) openMapMenu(about chosen) {
	p := &u.network.topo
	m := &p.menu
	m.items, m.acts = nil, nil
	switch {
	case p.planned():
		u.planMenu(about)
	case about.node != "":
		u.deviceMenu(p.byID[about.node])
	case about.net != "":
		u.groupMenu(about.net)
	case about.thread != "":
		u.threadMenu(about.thread)
	case about.link != "":
		u.linkMenu(about.link)
	default:
		u.backgroundMenu()
	}
	if len(m.items) > 0 && about.thread == "" {
		u.askEntry(about)
	}
	if n := len(m.items); n > 0 && m.items[n-1].Line {
		m.items, m.acts = m.items[:n-1], m.acts[:n-1]
	}
	if len(m.items) > 0 {
		m.Open(u.th)
	}
}

// mapMenuOverlay draws the menu. It is the window that does and not the page:
// a menu opens where the pointer pressed in the window.
func (u *ui) mapMenuOverlay(gtx C) {
	m := &u.network.topo.menu
	if !u.mapHere() {
		if !u.aside.open {
			m.Close()
		}
		return
	}
	u.th.Menu(&m.Menu, m.items).Layout(gtx)
}

// keys has an open menu read its keys, before the buttons of the page: the one that has the
// keyboard would be pressed by the Return that chooses in the menu.
func (m *mapMenu) keys(gtx C) {
	if m.IsOpen() {
		m.Update(gtx, m.items)
	}
}

// mapMenuUpdate does what was chosen in the menu.
func (u *ui) mapMenuUpdate(gtx C) {
	m := &u.network.topo.menu
	if i, ok := m.Chosen(); ok && i < len(m.acts) && m.acts[i] != nil {
		m.acts[i](gtx)
	}
}

func (u *ui) deviceMenu(n *topology.Node) {
	p := &u.network.topo
	m, tr := &p.menu, u.tr
	if n == nil {
		return
	}
	id := n.ID
	m.add(topoKindIcon(n.Kind), p.nameOf(n, &u.anon), nil)
	m.rule()
	m.add("target", tr.T("native.map.centre"), func(gtx C) { p.flyToDevice(gtx.Now, id) })
	if n.Kind == topology.KindSelf {
		return
	}
	m.add("eye", tr.T("native.map.isolateLinks"), func(gtx C) { p.isolate(isolation{kind: aloneLinks, id: id}) })
	if behind := len(p.tree.under(id)) - 1; behind > 0 && p.tree.up[id] != "" {
		m.add("eye", tr.T("native.map.isolateBehind", "count", behind), func(gtx C) { p.isolate(isolation{kind: aloneBehind, id: id}) })
		u.partEntry(partBehind, id)
	}
	if p.only != nil {
		m.add("maximize", tr.T("native.map.showAll"), func(gtx C) { p.showAll(gtx.Now) })
	}
	if part, o := p.farPart(id); part != nil {
		m.add("arrow-right-to-line", u.farWord(part, o), func(gtx C) { u.goFar(id) })
	}
	u.startEntry(id)
	if held := len(p.holds[id]); held > 0 {
		m.add("plus", tr.T("native.map.unfold", "count", held), func(gtx C) { p.unfold(id, true) })
	} else if p.opened[id] {
		m.add("minimize", tr.T("native.map.fold"), func(gtx C) { p.unfold(id, false) })
	}
	m.rule()
	if len(p.asked[id]) > 0 {
		m.add("route", tr.T("native.map.pathFromHere"), func(gtx C) { u.pathBy(&p.trace.from, id) })
	}
	if p.addressOf(n).IsValid() {
		m.add("route", tr.T("native.map.pathToHere"), func(gtx C) { u.pathBy(&p.trace.to, id) })
	}
	m.add("circle-x", tr.T("native.map.ifItStops"), func(gtx C) { p.fell(id) })
	if n.Address == "" {
		return
	}
	address := n.Address
	m.rule()
	m.add("circle-check", tr.T("native.all.run"), func(gtx C) { u.testAll(address) })
	if n.Kind == topology.KindGateway || n.Kind == topology.KindPeer || n.Kind == topology.KindServer {
		m.add("activity", tr.T("native.map.ping"), func(gtx C) { u.pingDevice(address) })
		return
	}
	m.add(sheetIcon, tr.T("native.sheet.open"), func(gtx C) { u.openSheet(address, "") })
	m.add("activity", tr.T("native.map.ping"), func(gtx C) { u.pingDevice(address) })
	m.add("bell", tr.T("native.map.events"), func(gtx C) { u.showEventsOf(address) })
	if target, on := u.targetOf(id); on {
		m.add("eye", tr.T("native.map.unwatched.see"), func(gtx C) { u.followWatched(); u.seeWatched(target, nil) })
	}
	if target, _ := u.targetOf(id); target != "" && u.may(accounts.Operator) {
		m.add("activity", tr.T("native.watch.add"), func(gtx C) { u.watchDevices(id) })
		u.maintenanceEntry(id)
	}
}

func (u *ui) linkMenu(key string) {
	p := &u.network.topo
	m, tr := &p.menu, u.tr
	i, ok := p.linkAt[key]
	if !ok {
		return
	}
	l := p.graph.Links[i]
	m.add("network", p.label(l.A, &u.anon)+" — "+p.label(l.B, &u.anon), nil)
	m.rule()
	m.add("target", tr.T("native.map.centre"), func(gtx C) { p.flyToLink(gtx.Now, key) })
	m.add("eye", tr.T("native.map.isolate"), func(gtx C) { p.isolate(isolation{kind: aloneLink, id: key}) })
	if p.only != nil {
		m.add("maximize", tr.T("native.map.showAll"), func(gtx C) { p.showAll(gtx.Now) })
	}
	m.rule()
	if l.Tunnel != nil {
		m.add("shield", tr.T("native.map.vpnOpen"), func(gtx C) { u.showVPNOf(l) })
		m.add("layers", tr.T("native.map.layers"), func(gtx C) { p.openBoard(boardLayers) })
		return
	}
	if l.Session != nil {
		m.add("route", tr.T("native.map.linkMore"), func(gtx C) { p.choose(chosen{link: key}) })
		m.add("layers", tr.T("native.map.layers"), func(gtx C) { p.openBoard(boardLayers) })
		return
	}
	m.add("settings", tr.T("native.map.linkMore"), func(gtx C) { p.choose(chosen{link: key}) })
	u.followWatched()
	if u.offersWatch(l) {
		m.add("activity", tr.T("native.traffic.watch"), func(gtx C) { u.watchLink(l) })
	}
	for _, part := range u.portsWatched(l) {
		if part != nil {
			m.add("activity", tr.T("native.map.unwatched.see"), func(gtx C) { u.seeWatched(part.head.target, part) })
			break
		}
	}
}

func (u *ui) threadMenu(key string) {
	p := &u.network.topo
	m, tr := &p.menu, u.tr
	i := slices.IndexFunc(p.threads, func(t mapThread) bool { return t.key() == key })
	if i < 0 {
		return
	}
	t := p.threads[i]
	var ends []string
	for _, j := range t.links {
		ends = append(ends, p.graph.Links[j].A, p.graph.Links[j].B)
	}
	m.add("network", tr.T("native.map.linkCount", "count", len(t.links)), nil)
	m.rule()
	m.add("target", tr.T("native.map.centre"), func(gtx C) {
		p.flyToDevices(gtx.Now, ends)
		p.show(gtx.Now, chosen{thread: key})
	})
	m.add("eye", tr.T("native.map.isolate"), func(gtx C) { p.isolate(isolation{kind: aloneThread, a: t.a, b: t.b}) })
	if p.only != nil {
		m.add("maximize", tr.T("native.map.showAll"), func(gtx C) { p.showAll(gtx.Now) })
	}
}

func (u *ui) groupMenu(key string) {
	p := &u.network.topo
	m, tr := &p.menu, u.tr
	if p.groupAt[key] == nil {
		return
	}
	by, _ := cutKey(key)
	m.add(gatherIcon(by), u.groupTitle(key), nil)
	m.rule()
	m.add("target", tr.T("native.map.centre"), func(gtx C) { p.flyToGroup(gtx.Now, key) })
	m.add("eye", tr.T("native.map.isolate"), func(gtx C) { p.isolate(isolation{kind: aloneNet, id: key}) })
	if p.only != nil {
		m.add("maximize", tr.T("native.map.showAll"), func(gtx C) { p.showAll(gtx.Now) })
	}
	u.partEntry(partGroup, key)
	u.startEntry(key)
	u.foldEntry(m, key)
	m.rule()
	if !u.anon.on && u.may(accounts.Operator) {
		m.add("tag", tr.T("native.map.rename"), func(gtx C) {
			p.chooseGroup(key)
			p.toName = true
		})
	}
	if on := u.targetsAmong(p.groupAt[key].nodes); len(on) > 0 && u.may(accounts.Operator) {
		m.add("activity", tr.T("native.watch.add"), func(gtx C) { u.watchDevices(on...) })
		u.maintenanceEntry(on...)
	}
	if scannable(key) && u.may(accounts.Admin) {
		m.add("search", tr.T("native.map.netSearch"), func(gtx C) { u.discoverIn(key) })
	}
}

func (u *ui) backgroundMenu() {
	p := &u.network.topo
	m, tr := &p.menu, u.tr
	if p.only != nil || p.falls != "" {
		m.add("maximize", tr.T("native.map.showAll"), func(gtx C) { p.showAll(gtx.Now) })
		m.rule()
	}
	if to := p.backTo(); to != nil {
		m.add("chevron-left", tr.T("native.map.backTo", "map", u.mapName(to)), func(gtx C) { p.goBack() })
		m.rule()
	}
	if p.shown().Core {
		m.add("network", tr.T("native.map.coreOff"), func(gtx C) { p.showView(false, p.shown().Group) })
	} else {
		m.add("network", tr.T("native.map.coreOn"), func(gtx C) { p.showView(true, p.shown().Group) })
	}
	m.add("sliders-horizontal", tr.T("native.map.view.title"), func(gtx C) { p.openPanel(panelLook) })
	m.add("triangle-alert", tr.T("native.map.problems"), func(gtx C) { p.openBoard(boardProblems) })
	m.add("circle-alert", tr.T("native.map.weak"), func(gtx C) { p.openBoard(boardWeak) })
	if n := len(u.unwatched()); n > 0 {
		m.add("eye-off", tr.T("native.map.unwatched.count", "count", n), func(gtx C) { p.openBoard(boardUnwatched) })
	}
	m.add("layers", tr.T("native.map.layers"), func(gtx C) { p.openPanel(panelLayers) })
	if p.shown().Traffic {
		m.add("trending-up", tr.T("native.map.hot"), func(gtx C) { p.openBoard(boardLoad) })
	}
	if p.shown().gathered() && len(p.groups) > 0 {
		m.rule()
		u.foldEntries(m)
	}
	m.rule()
	m.add("maximize", tr.T("native.map.whole"), func(gtx C) { p.fitWhole(gtx.Now) })
	m.add("refresh-cw", tr.T("topology.relayout"), func(gtx C) { p.layAnew() })
	m.add("download", tr.T("native.map.export.menu"), func(gtx C) { u.openExport() })
	if u.aside.begin != nil && !u.aside.open {
		m.add("monitor", tr.T("native.map.window.detach"), func(gtx C) { u.detachMap() })
	}
}

// unfold draws what a device holds, or puts it back in.
func (p *topoPage) unfold(id string, on bool) {
	if p.opened == nil {
		p.opened = map[string]bool{}
	}
	if p.opened[id] = on; !on {
		delete(p.opened, id)
	}
	p.stale, p.flow.soon = true, true
	if on {
		p.makeRoom = id
	}
}

// pathBy has a path leave from a device, or go to it, and follows it once both
// ends are known.
func (u *ui) pathBy(end *traceEnd, id string) {
	p := &u.network.topo
	t := &p.trace
	n := p.byID[id]
	if n == nil {
		return
	}
	t.open, t.wrong = true, ""
	end.set(id, p.nameOf(n, &u.anon))
	if t.from.text() != "" && t.to.text() != "" {
		u.tracePath()
	}
}

// pingDevice goes to the ping, and starts it.
func (u *ui) pingDevice(address string) {
	p := &u.network.ping
	p.ensure()
	if p.running && p.cancel != nil {
		p.cancel()
	}
	host, _ := netaddr.SplitTarget(address, 0)
	p.target.SetText(host)
	u.network.view = netPing
	u.startPing()
}

// discoverIn goes to the discovery, to look for the other devices of a network.
func (u *ui) discoverIn(prefix string) {
	u.network.cidr.SetText(prefix)
	u.network.view = netDiscovery
}

// fitWhole brings all there is to see into the canvas: the whole drawing, or
// what is seen alone of it.
func (p *topoPage) fitWhole(now time.Time) {
	if p.only != nil {
		p.fitDrawn(now)
		return
	}
	// What was pushed to the edge has its network's name past it.
	const room = areaPad + areaDrop + 14
	minX, minY, maxX, maxY := 0.0, 0.0, p.w, p.h
	for _, q := range p.pos {
		minX, minY, maxX, maxY = min(minX, q.X-room), min(minY, q.Y-room), max(maxX, q.X+room), max(maxY, q.Y+room)
	}
	p.flyTo(now, minX, minY, maxX, maxY, 1)
}

// flyToDevices brings several devices into the canvas.
func (p *topoPage) flyToDevices(now time.Time, ids []string) {
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, id := range ids {
		if q := p.pos[p.drawnAs(id)]; q != nil {
			minX, minY, maxX, maxY = min(minX, q.X), min(minY, q.Y), max(maxX, q.X), max(maxY, q.Y)
		}
	}
	if minX <= maxX {
		p.flyTo(now, minX-spotRoom, minY-spotRoom, maxX+spotRoom, maxY+spotRoom, 1.6*p.readable())
	}
}

// linkUnder is the link drawn at a point of the canvas.
func (p *topoPage) linkUnder(gtx C, unit float32, pos topoPoint) string {
	best, near := "", 6*float64(p.dp)/float64(max(unit, 1e-6))
	for i, l := range p.graph.Links {
		from, to, ok := p.ends(&l, gtx.Now)
		if !ok || p.threaded[i] {
			continue
		}
		line := p.lineOf(i, from, to)
		for j := 1; j < len(line); j++ {
			a, b := line[j-1], line[j]
			dx, dy := b.X-a.X, b.Y-a.Y
			t := 0.0
			if whole := dx*dx + dy*dy; whole > 0 {
				t = min(max(((pos.X-a.X)*dx+(pos.Y-a.Y)*dy)/whole, 0), 1)
			}
			if away := math.Hypot(pos.X-a.X-dx*t, pos.Y-a.Y-dy*t); away < near {
				best, near = linkKey(l), away
			}
		}
	}
	return best
}
