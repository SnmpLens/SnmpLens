package native

import (
	"image"
	"slices"
	"strings"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/network"
)

// The list of the Network tab's tools (design/network-list.md). It drops over the page,
// so that no tool gives it any of its room.

// netTyped is what was typed in the list when it is no tool's name.
type netTyped int

const (
	typedAddress netTyped = 1 << iota
	typedName
	typedRange
	typedMAC
)

// netTool is a tool as the list has it. Its id is what is kept of it from one start to
// the next.
type netTool struct {
	view int
	id   string
	icon string
	name message
	what message
	// takes is what it can be given, from what is typed in the list.
	takes netTyped
}

// netKind is what several tools are for.
type netKind struct {
	name  message
	tools []netTool
}

var netKinds = []netKind{
	{message{key: "native.netlist.see"}, []netTool{
		{netTopology, "topology", "workflow", message{key: "network.topology"}, message{key: "native.netlist.topology"}, typedAddress | typedName},
		{netPorts, "ports", "plug", message{key: "network.ports"}, message{key: "native.netlist.ports"}, typedAddress | typedMAC},
		{netTraffic, "traffic", "activity", message{key: "network.traffic"}, message{key: "native.netlist.traffic"}, 0},
		{netRoutes, "routes", "route", message{key: "network.routes"}, message{key: "native.netlist.routes"}, typedAddress},
		{netVPN, "vpn", "shield", message{key: "network.vpn"}, message{key: "native.netlist.vpn"}, 0},
		{netClocks, "clocks", "timer", message{key: "network.clocks"}, message{key: "native.netlist.clocks"}, 0},
	}},
	{message{key: "native.netlist.test"}, []netTool{
		{netAll, "all", "circle-check", message{key: "native.all.tool"}, message{key: "native.netlist.all"}, typedAddress | typedName},
		{netPing, "ping", "radio", message{key: "network.ping"}, message{key: "native.netlist.ping"}, typedAddress | typedName},
		{netTraceroute, "traceroute", "footprints", message{key: "network.traceroute"}, message{key: "native.netlist.traceroute"}, typedAddress | typedName},
		{netSNMP, "snmp", "stethoscope", message{key: "native.snmpdiag.name"}, message{key: "native.netlist.snmp"}, typedAddress | typedName},
		{netDNS, "dns", "globe", message{key: "netTools.dns"}, message{key: "native.netlist.dns"}, typedAddress | typedName},
		{netTime, "time", "history", message{key: "native.time.servers"}, message{key: "native.netlist.time"}, typedAddress | typedName},
		{netTLS, "tls", "lock", message{key: "native.tls.name"}, message{key: "native.netlist.tls"}, typedAddress | typedName},
		{netRADIUS, "radius", "key-round", message{key: "native.radius.name"}, message{key: "native.netlist.radius"}, typedAddress | typedName},
		{netSyslog, "syslog", "scroll-text", message{key: "native.syslog.name"}, message{key: "native.netlist.syslog"}, typedAddress | typedName},
	}},
	{message{key: "native.netlist.find"}, []netTool{
		{netDiscovery, "discovery", "search", message{key: "network.discovery"}, message{key: "native.netlist.discovery"}, typedAddress | typedRange},
		{netIPScan, "ipscan", "list-filter", message{key: "network.ipScanner"}, message{key: "native.netlist.ipScanner"}, typedAddress | typedRange},
		{netDHCP, "dhcp", "ethernet-port", message{key: "native.dhcp.name"}, message{key: "native.netlist.dhcp"}, 0},
	}},
	{message{key: "native.netlist.handy"}, []netTool{
		{netSubnet, "subnet", "network", message{key: "netTools.subnet"}, message{key: "native.netlist.subnet"}, typedAddress | typedRange},
		{netWake, "wake", "zap", message{key: "netTools.wake"}, message{key: "native.netlist.wake"}, typedMAC},
	}},
}

// toolOf is the tool of a view.
func toolOf(view int) netTool {
	for _, k := range netKinds {
		for _, t := range k.tools {
			if t.view == view {
				return t
			}
		}
	}
	return netTool{}
}

// viewOf is the view of the tool kept under an id, and whether there is one.
func viewOf(id string) (int, bool) {
	for _, k := range netKinds {
		for _, t := range k.tools {
			if t.id == id {
				return t.view, true
			}
		}
	}
	return netDiscovery, false
}

// netList is the state of the list.
type netList struct {
	open bool
	// known says that it opened by itself, or that a tool was chosen, once.
	known bool
	// from is the tool that was shown when it opened, and focus that the field is still
	// to be given the keyboard.
	from  int
	focus bool

	find   widget.Editor
	scrim  widget.Clickable
	opener widget.Clickable
	clicks map[int]*widget.Clickable
	list   widget.List

	// at is the tool the arrows are on, among those laid out: order is theirs, and line
	// where each is.
	at    int
	typed string // what the field held when it was last drawn
	moved bool   // the line lit was gone to, by an arrow or by what is typed
	order []int
	line  map[int]int
}

func (u *ui) openNetList() {
	l := &u.network.list
	l.open, l.known, l.focus, l.from, l.at = true, true, true, u.network.view, u.network.view
	l.typed, l.moved = "", false
	l.find.SetText("")
	l.list.Position = layout.Position{}
	u.network.topo.bar.pop.Close()
	u.network.topo.menu.Close()
}

// tabPressed is a tab chosen, or the one shown pressed again: the Network tab shows its
// list the first time it is opened, then each time it is pressed while it is shown.
func (u *ui) tabPressed(again bool) {
	l := &u.network.list
	switch {
	case tabs[u.tab.Selected].id != tabNetwork:
	case again && l.open:
		l.open = false
	case again, !l.known && u.network.view == netDiscovery:
		u.openNetList()
	}
}

func (u *ui) netListUpdate(gtx C) {
	p := &u.network
	l := &p.list
	if l.clicks == nil {
		l.clicks, l.line = map[int]*widget.Clickable{}, map[int]int{}
		for _, k := range netKinds {
			for _, t := range k.tools {
				l.clicks[t.view] = new(widget.Clickable)
			}
		}
		l.find.SingleLine, l.find.Submit = true, true
		l.list.Axis = layout.Vertical
	}
	if l.opener.Clicked(gtx) && !l.open {
		u.openNetList()
	}
	if !l.open {
		return
	}
	if l.scrim.Clicked(gtx) || p.view != l.from {
		l.open = false
		return
	}
	// The arrows before the field, which reads them too.
	for {
		ev, ok := gtx.Event(key.Filter{Focus: &l.find, Name: key.NameDownArrow}, key.Filter{Focus: &l.find, Name: key.NameUpArrow})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press && len(l.order) > 0 {
			step := 1
			if e.Name == key.NameUpArrow {
				step = -1
			}
			l.at = l.order[min(max(slices.Index(l.order, l.at)+step, 0), len(l.order)-1)]
			l.list.ScrollTo(l.line[l.at])
			l.moved = true
		}
	}
	if submitted(gtx, &l.find) && slices.Contains(l.order, l.at) {
		u.takeTool(l.at)
		gtx.Execute(key.FocusCmd{Tag: &l.opener}) // the tool's name, which its page begins with
		return
	}
	for view, click := range l.clicks {
		if click.Clicked(gtx) {
			u.takeTool(view)
			return
		}
	}
	if l.focus {
		l.focus = false
		gtx.Execute(key.FocusCmd{Tag: &l.find})
	}
}

// takeTool opens a tool from the list, with what was typed there when it is something
// the tool can be given. Nothing is asked of anybody yet.
func (u *ui) takeTool(view int) {
	p := &u.network
	text := strings.TrimSpace(p.list.find.Text())
	kinds, typed := u.netFound(text)
	if view != netTLS {
		text = pasted(text) // which reads a page's address itself, its protocol included
	}
	p.view, p.list.open = view, false
	if typed == 0 || toolOf(view).takes&typed == 0 || len(kinds) == 0 {
		return
	}
	u.giveTool(view, text)
}

// takeTo opens a tool on what another found.
func (u *ui) takeTo(view int, text string) {
	u.network.view, u.network.list.open = view, false
	u.giveTool(view, text)
}

func (u *ui) giveTool(view int, text string) {
	u.fillTool(view, text)
	if view == netAll { // which has nothing else to be told, and is asked at once
		u.network.pages.all.look(u)
	}
}

// fillTool puts a text where a tool is given what it is asked about, and asks nothing.
func (u *ui) fillTool(view int, text string) {
	p := &u.network
	switch view {
	case netDiscovery:
		p.cidr.SetText(text)
	case netIPScan:
		u.ipScanEnsure()
		p.ips.addresses.SetText(text)
	case netPorts:
		p.ports.query.SetText(text)
	case netTopology:
		p.topo.find.SetText(text)
	case netRoutes:
		p.routes.find.SetText(text)
	case netPing:
		p.ping.ensure()
		p.ping.target.SetText(text)
	case netTraceroute:
		p.trace.target.SetText(text)
	case netTime:
		p.tools.ensure()
		p.tools.time.ensure()
		p.tools.time.server.SetText(text)
	case netSubnet:
		p.tools.ensure()
		p.tools.subnet.in.SetText(text)
	case netWake:
		p.tools.ensure()
		p.tools.wake.mac.SetText(text)
	default:
		if page := u.pageOf(view); page != nil {
			page.take(u, text)
		}
	}
}

var typedKinds = map[string]netTyped{network.KindAddress: typedAddress, network.KindName: typedName, network.KindRange: typedRange, network.KindMAC: typedMAC}

// typedAs is what a text is, when it is no tool's name.
func typedAs(text string) netTyped { return typedKinds[network.KindOf(text)] }

// netFound is the tools that are what the text says, by their name or what they do. When
// none is, the text may be something to give one of them: typed says what.
func (u *ui) netFound(text string) (kinds []netKind, typed netTyped) {
	keep := func(yes func(netTool) bool) (out []netKind) {
		for _, k := range netKinds {
			k.tools = slices.DeleteFunc(slices.Clone(k.tools), func(t netTool) bool { return !yes(t) })
			if len(k.tools) > 0 {
				out = append(out, k)
			}
		}
		return out
	}
	words := strings.Fields(fold(text))
	if len(words) == 0 {
		return netKinds, 0
	}
	kinds = keep(func(t netTool) bool {
		of := fold(u.say(t.name) + " " + u.say(t.what))
		return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(of, w) })
	})
	if len(kinds) > 0 {
		return kinds, 0
	}
	typed = typedAs(pasted(text))
	return keep(func(t netTool) bool { return t.takes&typed != 0 }), typed
}

// netCell is a place of the list: what the tools under it are for, or a tool.
type netCell struct {
	head *message
	tool *netTool
}

// netColumns shares the tools between n columns, each kind whole, in the shortest one.
func netColumns(kinds []netKind, n int) [][]netCell {
	cols := make([][]netCell, min(n, len(kinds)))
	for i := range kinds {
		to := 0
		for j := range cols {
			if len(cols[j]) < len(cols[to]) {
				to = j
			}
		}
		cols[to] = append(cols[to], netCell{head: &kinds[i].name})
		for j := range kinds[i].tools {
			cols[to] = append(cols[to], netCell{tool: &kinds[i].tools[j]})
		}
	}
	return cols
}

// netRunning is what is said beside a tool: that something of it is going on, or what
// it holds.
func (u *ui) netRunning(view int) string {
	p := &u.network
	running := false
	switch view {
	case netDiscovery:
		running = p.scanning
	case netIPScan:
		running = p.ips.scanning
	case netPorts:
		running = p.ports.scanning
	case netPing:
		running = p.ping.running
	case netTraceroute:
		running = p.trace.ask.cancel != nil
	case netTime:
		t := &p.tools.time
		running = t.ask.cancel != nil || t.load.cancel != nil
	case netTopology:
		if p.topo.all != nil && len(p.topo.all.Nodes) > 0 {
			return u.tr.T("native.netlist.devices", "count", len(p.topo.all.Nodes))
		}
	default:
		if page := u.pageOf(view); page != nil {
			running = page.running()
		}
	}
	if running {
		return u.tr.T("native.netlist.running")
	}
	return ""
}

// netOpener is the name of the tool shown, which opens the list.
func (u *ui) netOpener(words bool) kit.PanelButtonStyle {
	t := toolOf(u.network.view)
	name := ""
	if words {
		name = u.say(t.name)
	}
	return u.th.PanelButton(&u.network.list.opener, t.icon, name).On(u.network.list.open).Called(u.say(t.name))
}

const (
	netColumnLeast = unit.Dp(270)
	netColumnMost  = unit.Dp(360)
	netColumnGap   = unit.Dp(20)
	netListPad     = unit.Dp(18)
)

// netListView draws the list over the page, whose room gtx has.
func (u *ui) netListView(gtx C) {
	l := &u.network.list
	if !l.open {
		return
	}
	th, tr := u.th, u.tr
	c := th.C
	size := gtx.Constraints.Max
	th.Scrim(gtx, &l.scrim, kit.Wash(kit.RGB(0), 0.4))

	text := strings.TrimSpace(l.find.Text())
	kinds, typed := u.netFound(text)
	if typed&(typedAddress|typedName) != 0 && l.typed != text {
		l.at = netAll // what most want to know of an address: all of it
	}
	l.moved = l.moved || l.typed != text
	l.typed = text
	gap, pad := gtx.Dp(netColumnGap), gtx.Dp(netListPad)
	room := max(size.X-2*pad-gtx.Dp(12), 1) // the last is the scroll bar's
	n := min(max((room+gap)/(gtx.Dp(netColumnLeast)+gap), 1), len(netKinds))
	wide := min((room-gap*(n-1))/n, gtx.Dp(netColumnMost))
	cols := netColumns(kinds, n)
	l.order = l.order[:0]
	clear(l.line)
	lines := 0
	for _, col := range cols {
		for i, cell := range col {
			if cell.tool != nil {
				l.order = append(l.order, cell.tool.view)
				l.line[cell.tool.view] = i
			}
		}
		lines = max(lines, len(col))
	}
	if len(l.order) > 0 && !slices.Contains(l.order, l.at) {
		l.at = l.order[0]
	}
	said := ""
	switch {
	case len(kinds) == 0:
		said = tr.T("native.netlist.none")
	case typed == typedName:
		said = tr.T("native.netlist.giveName", "text", text)
	case typed != 0:
		said = tr.T("native.netlist.give", "text", text)
	}

	m := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Min: image.Pt(size.X, 0), Max: image.Pt(size.X, max(size.Y-gtx.Dp(24), 0))}
	dims := layout.UniformInset(netListPad).Layout(g, func(gtx C) D {
		gtx.Constraints.Min.Y = 0
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(th.Field(&l.find, tr.T("native.netlist.search")).WithIcon("search").Tall().Wide(420).Layout),
			layout.Rigid(func(gtx C) D {
				if said == "" {
					return D{}
				}
				return layout.Inset{Top: 12}.Layout(gtx, th.Label(13, c.TextLight, said).Wrapped(2).Layout)
			}),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(func(gtx C) D {
				list := material.List(th.Material(), &l.list)
				list.AnchorStrategy = material.Overlay
				return list.Layout(gtx, lines, func(gtx C, i int) D {
					row := make([]layout.FlexChild, 0, 2*len(cols))
					for j, col := range cols {
						if j > 0 {
							row = append(row, layout.Rigid(layout.Spacer{Width: netColumnGap}.Layout))
						}
						row = append(row, layout.Rigid(func(gtx C) D {
							gtx.Constraints.Min.X, gtx.Constraints.Max.X = wide, wide
							if i >= len(col) {
								return D{Size: image.Pt(wide, 0)}
							}
							return u.netCellView(gtx, col[i])
						}))
					}
					return layout.Flex{Alignment: layout.End}.Layout(gtx, row...)
				})
			}),
		)
	})
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, kit.Wash(kit.RGB(0), 0.2), r.Add(image.Pt(0, gtx.Dp(3))), 0)
	paint.FillShape(gtx.Ops, c.Card, clip.Rect(r).Op())
	paint.FillShape(gtx.Ops, c.Border, clip.Rect{Min: image.Pt(0, r.Max.Y-gtx.Dp(1)), Max: r.Max}.Op())
	// It takes the pointer over what closes it.
	area := clip.Rect(r).Push(gtx.Ops)
	event.Op(gtx.Ops, l)
	area.Pop()
	call.Add(gtx.Ops)
}

func (u *ui) netCellView(gtx C, cell netCell) D {
	th := u.th
	if cell.head != nil {
		return layout.Inset{Left: 8, Top: 14, Bottom: 6}.Layout(gtx, th.Label(12, th.C.Muted, u.say(*cell.head)).Bold().Layout)
	}
	t := cell.tool
	l := &u.network.list
	entry := th.Entry(l.clicks[t.view], t.icon, u.say(t.name)).Saying(u.say(t.what)).
		Here(t.view == u.network.view).Lit(t.view == l.at).From(&l.find, l.moved)
	if said := u.netRunning(t.view); said != "" {
		entry = entry.Ending(th.Label(12, th.C.Muted, said).Layout)
	}
	return entry.Layout(gtx)
}
