package native

import (
	"context"
	"image"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/traffic"
	"SnmpLens/pkg/watch"
)

// What of the map is watched. The devices nobody asked to follow are counted under it and
// listed, to begin with them all; a device and a link say what is read of them, and a link
// that is followed at one end says that following the other would count the same twice.
// A dashed ring is already a device that was only heard of, so nothing more is drawn.

// mapWatch is what the page keeps of it.
type mapWatch struct {
	missing, all, begin, see widget.Clickable
	limits                   [2]widget.Clickable
	sees                     [2]widget.Clickable
	// left are the devices nothing is read of, and of what they were worked out.
	left   []string
	leftOf unwatchedOf
	// asking is a link whose port is being read before it is watched, and now when this is
	// drawn.
	asking string
	now    time.Time
}

type unwatchedOf struct {
	node      *topology.Node
	nodes     int
	rev, list int
	masked    bool
}

// followWatched brings what is watched up to date, for a page that says it of a device.
func (u *ui) followWatched() {
	u.m.mu.Lock()
	f := frame{monitor: u.m.sessions, running: u.m.running}
	f.watch = u.m.watchedLocked()
	u.m.mu.Unlock()
	u.watching.ensure()
	u.watching.book.follow(f, u.names.rev(u.tr.Locale()), naming{of: u.names.of, say: u.tr.T, word: u.word})
}

// targetOf is the target a device of the map is, and whether something is read of it; ""
// for one that is none.
func (u *ui) targetOf(id string) (address string, watched bool) {
	p := &u.network.topo
	for _, a := range p.asked[id] {
		if u.drawn.on[a] {
			return a, true
		}
	}
	for _, a := range p.asked[id] {
		if slices.Contains(p.known, a) {
			return a, false
		}
	}
	return "", false
}

// unwatched are the targets of the map nothing is read of, by name.
func (u *ui) unwatched() []string {
	p := &u.network.topo
	w := &p.watch
	if len(p.all.Nodes) == 0 {
		return nil
	}
	now := unwatchedOf{&p.all.Nodes[0], len(p.all.Nodes), u.drawn.rev, len(p.targets), u.anon.on}
	if w.leftOf == now {
		return w.left
	}
	w.left, w.leftOf = nil, now
	ours := make(map[string]bool, len(p.targets)) // one that is switched off is nobody's to follow
	for _, a := range p.targets {
		ours[a] = true
	}
	for i := range p.all.Nodes {
		n := &p.all.Nodes[i]
		asked := p.asked[n.ID]
		if topology.FarEnd(n.Kind) || slices.ContainsFunc(asked, func(a string) bool { return u.drawn.on[a] }) || !slices.ContainsFunc(asked, func(a string) bool { return ours[a] }) {
			continue
		}
		w.left = append(w.left, n.ID)
	}
	slices.SortStableFunc(w.left, func(a, b string) int { return naturalCompare(p.label(a, &u.anon), p.label(b, &u.anon)) })
	return w.left
}

// targetsAmong are those of some devices that can be watched: those nothing is read of, or
// all that are targets when each is already followed.
func (u *ui) targetsAmong(nodes []string) []string {
	var left, all []string
	for _, id := range nodes {
		if a, on := u.targetOf(id); a != "" {
			if all = append(all, id); !on {
				left = append(left, id)
			}
		}
	}
	if len(left) > 0 {
		return left
	}
	return all
}

// watchDevices opens "Watch…" on devices of the map.
func (u *ui) watchDevices(ids ...string) {
	var on []string
	for _, id := range ids {
		if a, _ := u.targetOf(id); a != "" {
			on = append(on, a)
		}
	}
	if len(on) == 0 {
		return
	}
	if a := u.openWatch(on...); len(on) > pickShown {
		a.of.chosen = []deviceSet{{key: mapDevices, name: u.mapName(u.network.topo.shown()), devices: on}}
	}
}

// maintenanceEntry has the map's menu put devices in maintenance, those that are targets.
func (u *ui) maintenanceEntry(ids ...string) {
	if !u.canMaintain() {
		return
	}
	u.network.topo.menu.add(maintenanceIcon, u.tr.T("native.maint.put")+"…", func(C) {
		var on []string
		for _, id := range ids {
			if a, _ := u.targetOf(id); a != "" {
				on = append(on, a)
			}
		}
		u.planMaintenance(false, on...)
	})
}

// maintenanceBadge says on the map that a device is in one.
func (u *ui) maintenanceBadge(n *topology.Node) []mapBadge {
	if len(u.maint.until) == 0 {
		return nil
	}
	in, is := u.maint.until[n.Address]
	if !is {
		return nil
	}
	if in.cut {
		return []mapBadge{{u.tr.T("native.outage.onMapCut"), u.th.C.Muted}}
	}
	return []mapBadge{{u.tr.T("native.maint.onMap"), u.th.C.Accent}}
}

// seeWatched goes to a device on the Monitoring page.
func (u *ui) seeWatched(address string, part *watchedPart) {
	u.watching.pane = nil
	u.openWatched(address, part)
	u.tab.Selected = indexOf(tabMonitor)
}

// mapWatchUpdate reads what is asked of all this.
func (u *ui) mapWatchUpdate(gtx C) {
	p := &u.network.topo
	w := &p.watch
	if w.missing.Clicked(gtx) {
		p.showBoard(boardUnwatched)
	}
	if w.all.Clicked(gtx) {
		u.watchDevices(u.unwatched()...)
	}
	if w.begin.Clicked(gtx) && p.selected != "" {
		u.watchDevices(p.selected)
	}
	if w.see.Clicked(gtx) && p.selected != "" {
		if a, on := u.targetOf(p.selected); on {
			u.seeWatched(a, nil)
		}
	}
	if l, _, ok := p.linkNow(); ok {
		for i, part := range u.portsWatched(l) {
			if w.sees[i].Clicked(gtx) && part != nil {
				u.seeWatched(part.head.target, part)
			}
			if w.limits[i].Clicked(gtx) && part != nil {
				u.setLimitsOf(part, part.head)
			}
		}
	}
}

// boardUnwatchedRows is the list of the devices nothing is read of.
func (u *ui) boardUnwatchedRows() []layout.Widget {
	w := &u.network.topo.watch
	th, tr := u.th, u.tr
	c := th.C
	left := u.unwatched()
	rows := []layout.Widget{u.boardTitle("eye-off", tr.T("native.map.unwatched.title")), layout.Spacer{Height: 8}.Layout}
	if len(left) == 0 {
		return append(rows, th.Label(13, c.Text, tr.T("native.map.unwatched.none")).Wrapped(3).Layout)
	}
	rows = append(rows, th.Label(12, c.Muted, tr.T("native.map.unwatched.hint")).Wrapped(6).Layout, layout.Spacer{Height: 10}.Layout,
		func(gtx C) D {
			return kit.Flow(gtx, 8, u.forRole(&w.all, accounts.Operator,
				th.Button(&w.all, kit.Primary, tr.T("native.watch.new.go", "count", len(left))).WithIcon("activity").Smaller()))
		}, layout.Spacer{Height: 8}.Layout)
	const listed = 60
	for _, id := range left[:min(len(left), listed)] {
		rows = append(rows, u.mapDeviceRow(id))
	}
	if more := len(left) - listed; more > 0 {
		rows = append(rows, layout.Spacer{Height: 6}.Layout, th.Label(12, c.Muted, tr.T("native.map.more", "count", more)).Layout)
	}
	return rows
}

// watchedOfDevice says what is read of a device, or offers to begin.
func (u *ui) watchedOfDevice(n *topology.Node) []layout.Widget {
	address, on := u.targetOf(n.ID)
	if address == "" {
		return nil
	}
	w := &u.network.topo.watch
	th, tr := u.th, u.tr
	c := th.C
	rows := []layout.Widget{layout.Spacer{Height: 10}.Layout, func(gtx C) D { return th.Rule(gtx) }, layout.Spacer{Height: 8}.Layout,
		th.Label(13, c.Text, tr.T("app.tabs.monitor")).Bold().Layout, layout.Spacer{Height: 4}.Layout}
	d := u.watching.book.of[address]
	if !on || d == nil {
		rows = append(rows, th.Label(12, c.Muted, tr.T("native.map.unwatched.one")).Wrapped(3).Layout)
		if u.may(accounts.Operator) {
			rows = append(rows, layout.Spacer{Height: 8}.Layout, func(gtx C) D {
				return kit.Flow(gtx, 8, th.Button(&w.begin, kit.Tertiary, tr.T("native.watch.add")).WithIcon("activity").Smaller().Layout)
			})
		}
		return rows
	}
	return append(rows, u.condLine(d.cond, u.deviceLine(d, w.now)), layout.Spacer{Height: 4}.Layout,
		th.Label(12, c.Muted, u.watchesWhat(d)).Wrapped(3).Layout, layout.Spacer{Height: 8}.Layout,
		func(gtx C) D {
			return kit.Flow(gtx, 8, th.Button(&w.see, kit.Tertiary, tr.T("native.map.unwatched.see")).WithIcon("activity").Smaller().Layout)
		})
}

// condLine is a condition and what is said of it.
func (u *ui) condLine(cond watch.Condition, said string) layout.Widget {
	ink := condColour(u.th.C, cond)
	return func(gtx C) D {
		return layout.Flex{}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 2}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, condIcons[cond], 13, ink) })
			}),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Flexed(1, u.th.Label(12, u.th.C.Text, said).Wrapped(3).Layout))
	}
}

// portsWatched are the ports of a link that are watched, at its first end and at the other.
func (u *ui) portsWatched(l topology.Link) (out [2]*watchedPart) {
	if !l.Wired() {
		return out
	}
	for i, end := range []struct {
		id    string
		index int
	}{{l.A, l.AIndex}, {l.B, l.BIndex}} {
		address, on := u.targetOf(end.id)
		if d := u.watching.book.of[address]; on && end.index > 0 && d != nil {
			out[i] = d.port(end.index)
		}
	}
	return out
}

// watchedOfLink says which ends of a link are followed, and how they are.
func (u *ui) watchedOfLink(l topology.Link) []layout.Widget {
	p := &u.network.topo
	w := &p.watch
	th, tr := u.th, u.tr
	c := th.C
	parts := u.portsWatched(l)
	if parts[0] == nil && parts[1] == nil {
		return nil
	}
	rows := []layout.Widget{layout.Spacer{Height: 10}.Layout, func(gtx C) D { return th.Rule(gtx) }, layout.Spacer{Height: 8}.Layout,
		th.Label(13, c.Text, tr.T("app.tabs.monitor")).Bold().Layout}
	for i, part := range parts {
		if part == nil {
			continue
		}
		rows = append(rows, layout.Spacer{Height: 6}.Layout,
			th.Label(12, c.TextLight, u.deviceName(part.head.target)+" · "+u.anon.shownText(part.name)).Layout, layout.Spacer{Height: 3}.Layout,
			u.condLine(part.cond, u.partFigures(part)))
		if v := part.head; v.states == nil {
			rows = append(rows, layout.Spacer{Height: 4}.Layout, func(gtx C) D {
				values, _ := u.curveOver(gtx, v, lastFor(time.Hour), false)
				size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(44))
				return u.drawCurve(gtx, size, values, v.limits, time.Hour, curveColour(c, v.cond), v.cond >= watch.Attention)
			})
		}
		if said := u.limitSays(part.head); said != "" {
			rows = append(rows, layout.Spacer{Height: 2}.Layout, th.Label(12, c.Muted, said).Wrapped(3).Layout)
		}
		rows = append(rows, layout.Spacer{Height: 6}.Layout, func(gtx C) D {
			offers := []func(C) D{th.Button(&w.sees[i], kit.Tertiary, tr.T("native.map.unwatched.see")).WithIcon("activity").Smaller().Layout}
			if u.may(accounts.Operator) {
				offers = append(offers, th.Button(&w.limits[i], kit.Tertiary, tr.T("native.watch.limit.change")).WithIcon("sliders-horizontal").Smaller().Layout)
			}
			return kit.Flow(gtx, 8, offers...)
		})
	}
	if parts[0] == nil || parts[1] == nil {
		rows = append(rows, layout.Spacer{Height: 6}.Layout, th.Label(12, c.Muted, tr.T("native.map.unwatched.otherEnd")).Wrapped(3).Layout)
	}
	return rows
}

// partFigures are the figures of a part: "In 94 % · Out 31 %".
func (u *ui) partFigures(part *watchedPart) string {
	var words []string
	for _, v := range part.values {
		if len(words) == 3 {
			break
		}
		if v.figure() != nil {
			words = append(words, strings.TrimSpace(u.shownOwn(part, v)+" "+u.valueNow(v)))
		}
	}
	if len(words) == 0 {
		return u.tr.T("native.watch.say.unread")
	}
	return strings.Join(words, " · ")
}

// port is a port watched, by its ifIndex.
func (d *watchedDevice) port(index int) *watchedPart {
	for _, part := range d.parts {
		if part.family == watch.Port && part.row == strconv.Itoa(index) {
			return part
		}
	}
	return nil
}

// linkEnd is the end of a link that can be watched though its traffic was not read: one that
// is a target and gave the number of its port, the one with the most links first.
func (u *ui) linkEnd(l topology.Link) (device string, index int, from, ok bool) {
	p := &u.network.topo
	if l.Lost || !l.Wired() {
		return "", 0, false, false
	}
	links := func(id string) int { return len(topoLinksOf(p.all, id)) }
	a, _ := u.targetOf(l.A)
	b, _ := u.targetOf(l.B)
	okA, okB := a != "" && l.AIndex > 0, b != "" && l.BIndex > 0
	switch {
	case okA && (!okB || links(l.A) >= links(l.B)):
		return a, l.AIndex, true, true
	case okB:
		return b, l.BIndex, false, true
	}
	return "", 0, false, false
}

// watchReads is how long a port may take to be read.
const watchReads = 20 * time.Second

// watchUnread asks a device for the port of a link, then what of it is to be watched.
func (u *ui) watchUnread(l topology.Link) {
	p := &u.network.topo
	device, index, from, ok := u.linkEnd(l)
	if !ok || p.watch.asking != "" {
		return
	}
	p.watch.asking = linkKey(l)
	src, aside := u.app, u.aside.drawing
	go func() {
		ctx, stop := context.WithTimeout(context.Background(), watchReads)
		defer stop()
		r, err := src.ReadTraffic(ctx, device, nil)
		u.m.post(func() {
			p.watch.asking = ""
			if err != nil {
				u.failed(err)
				return
			}
			i := slices.IndexFunc(r.Ports, func(o traffic.Port) bool { return o.Index == index })
			if i < 0 {
				u.m.tell(message{key: "native.map.unwatched.noPort"}, kit.StateWarn)
				return
			}
			u.watchPort(l, device, r.Ports[i], from, aside)
		})
	}()
}
