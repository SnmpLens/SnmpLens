package native

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/network"
)

// The small tools of the Network tab: Wake-on-LAN, a subnet calculator and the time
// servers' (timetool.go), what an administrator otherwise opens another program for
// (design/network-tools.md). This window's alone.

// wakeKey is the document of the machines woken: one that sleeps answers no
// scan, so its address has to have been kept while it was awake.
const wakeKey = "snmplens_native_wol"

// maxWakeMachines bounds the list, and maxSubnetParts what a division draws.
const (
	maxWakeMachines = 500
	maxSubnetParts  = 1024
)

// wakeMachine is a machine kept to be woken. To is "" for every network of the
// computer that wakes it.
type wakeMachine struct {
	Name string `json:"name,omitempty"`
	MAC  string `json:"mac"`
	To   string `json:"address,omitempty"`
}

type toolsPage struct {
	init bool

	wake struct {
		name, mac, to widget.Editor
		send, keep    widget.Clickable
		list          []wakeMachine
		wakes, drops  map[string]*widget.Clickable
		table         kit.Table
		version       int
	}
	subnet toolsSubnet
	time   timeTool
}

// toolsSubnet is the calculator: the network typed, and its division.
type toolsSubnet struct {
	in                   widget.Editor
	split                kit.Select
	copy, discover, scan widget.Clickable
	// read is the text the network was read from: it is worked out again
	// only when it changes.
	read    string
	net     *netaddr.Subnet
	failed  string
	parts   []netaddr.Subnet
	total   *big.Int
	splitAt int
	table   kit.Table
	version int
}

func (p *toolsPage) ensure() {
	if p.init {
		return
	}
	p.init = true
	for _, ed := range []*widget.Editor{&p.wake.name, &p.wake.mac, &p.wake.to, &p.subnet.in} {
		ed.SingleLine, ed.Submit = true, true
	}
	p.subnet.in.SetText("192.168.1.0/24")
	p.wake.wakes, p.wake.drops = map[string]*widget.Clickable{}, map[string]*widget.Clickable{}
}

// readWakeMachines reads the document, each entry a MAC that can be woken.
func readWakeMachines(raw string) []wakeMachine {
	var list []wakeMachine
	if raw == "" || json.Unmarshal([]byte(raw), &list) != nil {
		return nil
	}
	list = slices.DeleteFunc(list, func(m wakeMachine) bool { _, err := network.ParseMAC(m.MAC); return err != nil })
	return list[:min(len(list), maxWakeMachines)]
}

func (u *ui) saveWakeMachines() {
	list := u.network.tools.wake.list
	if list == nil {
		list = []wakeMachine{}
	}
	body, err := json.Marshal(list)
	if err == nil {
		err = u.app.StateSave(wakeKey, string(body))
	}
	if err != nil {
		u.failed(err)
	}
}

func (u *ui) toolsUpdate(gtx C, tool int) {
	p := &u.network.tools
	p.ensure()
	switch tool {
	case netWake:
		u.wakeUpdate(gtx)
	case netSubnet:
		u.subnetUpdate(gtx)
	case netTime:
		u.timeUpdate(gtx)
	}
}

func (u *ui) wakeUpdate(gtx C) {
	w := &u.network.tools.wake
	form := wakeMachine{Name: strings.TrimSpace(w.name.Text()), MAC: strings.TrimSpace(w.mac.Text()), To: strings.TrimSpace(w.to.Text())}
	if submitted(gtx, &w.name, &w.mac, &w.to) || w.send.Clicked(gtx) {
		u.wake(form)
	}
	if w.keep.Clicked(gtx) {
		u.keepMachine(form)
	}
	for i, m := range w.list {
		if b := w.wakes[m.MAC]; b != nil && b.Clicked(gtx) {
			u.wake(m)
		}
		if b := w.drops[m.MAC]; b != nil && b.Clicked(gtx) {
			w.list = slices.Delete(slices.Clone(w.list), i, i+1)
			w.version++
			u.saveWakeMachines()
			break
		}
	}
}

// wake sends m's magic packet. Nothing answers one: what is said is where it
// was sent, never that the machine woke.
func (u *ui) wake(m wakeMachine) {
	if why := u.notFromServer(); why != "" {
		u.m.tell(message{text: why}, kit.StateBad)
		return
	}
	tools := u.netTools()
	name := u.wakeName(m)
	go func() {
		sent, err := tools.Wake(context.Background(), m.MAC, m.To)
		if err != nil {
			u.m.tell(message{key: "netTools.wakeFailed", args: []any{"error", u.reason(err)}}, kit.StateBad)
			return
		}
		u.m.tell(message{key: "netTools.wakeSent", args: []any{"name", name, "addresses", strings.Join(sent, ", ")}}, kit.StateGood)
	}()
}

func (u *ui) wakeName(m wakeMachine) string {
	if m.Name != "" {
		return u.anon.shownHost(m.Name)
	}
	return u.anon.shownMac(m.MAC)
}

// keepMachine adds m to the list, or replaces the one that has its MAC.
func (u *ui) keepMachine(m wakeMachine) {
	w := &u.network.tools.wake
	mac, err := network.ParseMAC(m.MAC)
	if err != nil {
		u.failed(err)
		return
	}
	m.MAC = mac.String()
	list := slices.Clone(w.list)
	if i := slices.IndexFunc(list, func(o wakeMachine) bool { return o.MAC == m.MAC }); i >= 0 {
		list[i] = m
	} else if len(list) >= maxWakeMachines {
		u.m.tell(message{key: "netTools.wakeFull", args: []any{"max", maxWakeMachines}}, kit.StateBad)
		return
	} else {
		list = append(list, m)
	}
	w.list = list
	w.version++
	u.saveWakeMachines()
	u.m.tell(message{key: "netTools.wakeKept", args: []any{"name", u.wakeName(m)}}, kit.StateGood)
}

func (u *ui) subnetUpdate(gtx C) {
	s := &u.network.tools.subnet
	submitted(gtx, &s.in)
	if text := s.in.Text(); text != s.read {
		s.read, s.net, s.failed = text, nil, ""
		n, err := netaddr.ParseSubnet(text)
		switch {
		case err == nil:
			s.net = &n
		case errors.Is(err, netaddr.ErrNoSubnetSize):
			s.failed = u.tr.T("netTools.subnetNoSize")
		default:
			s.failed = u.tr.T("netTools.subnetWrong")
		}
		s.split.Selected, s.splitAt = 0, -1
	}
	if s.net == nil {
		return
	}
	if lengths := s.lengths(); s.split.Selected != s.splitAt && s.split.Selected <= len(lengths) {
		s.splitAt, s.parts, s.total = s.split.Selected, nil, nil
		s.version++
		if s.splitAt > 0 {
			prefixes, total, err := s.net.Split(lengths[s.splitAt-1], maxSubnetParts)
			if err == nil {
				s.total = total
				for _, p := range prefixes {
					if n, err := netaddr.ParseSubnet(p.String()); err == nil {
						s.parts = append(s.parts, n)
					}
				}
			}
		}
	}
	if s.copy.Clicked(gtx) {
		var lines []string
		for _, r := range u.subnetRows(*s.net) {
			lines = append(lines, r[0]+"\t"+r[1])
		}
		u.copyAs(gtx, strings.Join(lines, "\n"), u.tr.T("netTools.subnet"))
	}
	if s.discover.Clicked(gtx) {
		u.network.cidr.SetText(s.net.Network.String())
		u.network.view = netDiscovery
	}
	if s.scan.Clicked(gtx) {
		u.ipScanEnsure()
		u.network.ips.addresses.SetText(s.net.Network.String())
		u.network.view = netIPScan
	}
}

// lengths are the sizes the network can be divided into, 32 at most.
func (s *toolsSubnet) lengths() []int {
	var out []int
	for b := s.net.Network.Bits() + 1; b <= s.net.Address.BitLen() && len(out) < 32; b++ {
		out = append(out, b)
	}
	return out
}

// subnetRows is what a network is, a label and its value a line.
func (u *ui) subnetRows(n netaddr.Subnet) [][2]string {
	tr := u.tr
	rows := [][2]string{
		{tr.T("netTools.network"), n.Network.String()},
		{tr.T("netTools.firstHost"), n.First.String()},
		{tr.T("netTools.lastHost"), n.Last.String()},
	}
	if n.Broadcast.IsValid() {
		rows = append(rows, [2]string{tr.T("netTools.broadcast"), n.Broadcast.String()})
	}
	rows = append(rows, [2]string{tr.T("netTools.hosts"), grouped(n.Hosts, 0, u.tr.Locale())})
	if n.Mask != "" {
		rows = append(rows, [2]string{tr.T("netTools.mask"), n.Mask}, [2]string{tr.T("netTools.wildcard"), n.Wildcard})
	}
	if scope := u.scopeText(n.Scope); scope != "" {
		rows = append(rows, [2]string{tr.T("netTools.scope"), scope})
	}
	return rows
}

// scopeText is a scope in the window's language.
func (u *ui) scopeText(scope string) string {
	switch scope {
	case netaddr.ScopePublic:
		return u.tr.T("netTools.scopePublic")
	case netaddr.ScopePrivate:
		return u.tr.T("netTools.scopePrivate")
	case netaddr.ScopeShared:
		return u.tr.T("netTools.scopeShared")
	case netaddr.ScopeLoopback:
		return u.tr.T("netTools.scopeLoopback")
	case netaddr.ScopeLinkLocal:
		return u.tr.T("netTools.scopeLinkLocal")
	case netaddr.ScopeMulticast:
		return u.tr.T("netTools.scopeMulticast")
	case netaddr.ScopeDocumentation:
		return u.tr.T("netTools.scopeDocumentation")
	case netaddr.ScopeBenchmark:
		return u.tr.T("netTools.scopeBenchmark")
	case netaddr.ScopeThisNetwork:
		return u.tr.T("netTools.scopeThisNetwork")
	case netaddr.ScopeReserved:
		return u.tr.T("netTools.scopeReserved")
	}
	return ""
}

// toolCard is a tool's form in its card, what it says under it, and the rest.
func (u *ui) toolCard(gtx C, form layout.Widget, rest ...layout.FlexChild) D {
	parts := append([]layout.FlexChild{layout.Rigid(func(gtx C) D { return u.th.Card(gtx, 14, form) })}, rest...)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
}

func gapped(h unit.Dp, w layout.Widget) layout.FlexChild {
	return layout.Rigid(func(gtx C) D { return layout.Inset{Top: h}.Layout(gtx, w) })
}

// wakeEverywhere is where a packet goes that is sent to no address in particular.
func (u *ui) wakeEverywhere() string {
	if u.leaves() == fromServer {
		return u.tr.T("native.tools.wakeEverywhere")
	}
	return u.tr.T("netTools.wakeEverywhere")
}

func (u *ui) wakeView(gtx C) D {
	w := &u.network.tools.wake
	th, tr := u.th, u.tr
	c := th.C
	_, err := network.ParseMAC(w.mac.Text())
	form := func(gtx C) D {
		return kit.Flow(gtx, 12, u.withFrom(
			u.toolFieldWide(tr.T("netTools.mac"), &w.mac, "00:11:22:33:44:55", 170),
			u.toolFieldWide(tr.T("netTools.wakeName"), &w.name, tr.T("netTools.wakeNameHint"), 150),
			u.toolFieldWide(tr.T("netTools.wakeTo"), &w.to, u.wakeEverywhere(), 220),
			u.toolButton(&w.send, u.notFromServer(), th.Button(&w.send, kit.Primary, tr.T("netTools.wakeUp")).WithIcon("zap").Off(err != nil)),
			th.Button(&w.keep, kit.Secondary, tr.T("netTools.wakeKeep")).WithIcon("plus").Off(err != nil).Layout,
		)...)
	}
	words := tr.T("netTools.wakeHint")
	if u.leaves() == fromServer {
		words = tr.T("native.tools.wakeHint")
	}
	hint := gapped(10, th.Label(12, c.Muted, words).Wrapped(4).Layout)
	if len(w.list) == 0 {
		return u.toolCard(gtx, form, hint)
	}
	return u.toolCard(gtx, form, hint, layout.Rigid(layout.Spacer{Height: 12}.Layout), layout.Flexed(1, u.wakeTable))
}

func (u *ui) wakeTable(gtx C) D {
	w := &u.network.tools.wake
	th, tr := u.th, u.tr
	c := th.C
	rows := w.list
	for _, m := range rows {
		if w.wakes[m.MAC] == nil {
			w.wakes[m.MAC], w.drops[m.MAC] = new(widget.Clickable), new(widget.Clickable)
		}
	}
	text := func(m wakeMachine, col int) string {
		switch col {
		case 0:
			return dashed(u.anon.shownHost(m.Name))
		case 1:
			return u.anon.shownMac(m.MAC)
		case 2:
			if m.To == "" {
				return u.wakeEverywhere()
			}
			return u.anon.shownText(m.To)
		}
		return ""
	}
	return th.Table(&w.table, kit.TableModel{
		Columns: []kit.TableColumn{
			{Title: tr.T("common.name"), Width: 180, Grow: 2},
			{Title: tr.T("ipScanner.colMac"), Width: 160, Mono: true},
			{Title: tr.T("netTools.wakeSentTo"), Width: 200, Grow: 1},
			{Title: "", Width: 170, NoSort: true},
		},
		Rows:    len(rows),
		Version: w.version,
		Key:     func(i int) any { return rows[i].MAC },
		Text:    func(i, col int) string { return text(rows[i], col) },
		Cell: func(gtx C, i, col int) D {
			m := rows[i]
			switch col {
			case 1:
				return th.Code(13, c.Text, text(m, col)).Layout(gtx)
			case 3:
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					only(u.notFromServer() == "", layout.Rigid(th.Button(w.wakes[m.MAC], kit.Ghost, tr.T("netTools.wakeUp")).WithIcon("zap").Smaller().Layout)),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(th.IconButton(w.drops[m.MAC], "trash-2").Smaller().Layout),
				)
			}
			return th.Label(13, c.Text, text(m, col)).Layout(gtx)
		},
	}).Layout(gtx)
}

func (u *ui) subnetView(gtx C) D {
	s := &u.network.tools.subnet
	th, tr := u.th, u.tr
	c := th.C
	form := func(gtx C) D {
		items := []func(C) D{u.toolFieldWide(tr.T("netTools.subnetIn"), &s.in, "10.1.2.3/20", 280)}
		if s.net != nil {
			divide := []string{tr.T("netTools.notDivided")}
			for _, b := range s.lengths() {
				divide = append(divide, "/"+strconv.Itoa(b))
			}
			items = append(items,
				u.toolSelect(tr.T("netTools.divideInto"), &s.split, 130, divide...),
				th.Button(&s.copy, kit.Tertiary, tr.T("common.copy")).WithIcon("copy").Layout,
				th.Button(&s.discover, kit.Tertiary, tr.T("network.discovery")).WithIcon("search").Layout,
				th.Button(&s.scan, kit.Tertiary, tr.T("network.ipScanner")).WithIcon("search").Layout,
			)
		}
		return kit.Flow(gtx, 12, items...)
	}
	if s.net == nil {
		return u.toolCard(gtx, form, gapped(12, th.Label(13, c.Bad, s.failed).Wrapped(3).Layout))
	}
	rest := []layout.FlexChild{gapped(12, func(gtx C) D {
		var facts []func(C) D
		for _, r := range u.subnetRows(*s.net) {
			facts = append(facts, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(th.Label(11, c.Muted, r[0]).Layout),
					layout.Rigid(layout.Spacer{Height: 2}.Layout),
					layout.Rigid(th.Code(15, c.Text, r[1]).Bold().Layout),
				)
			})
		}
		return th.Card(gtx, 14, func(gtx C) D { return kit.Flow(gtx, 24, facts...) })
	})}
	if len(s.parts) > 0 {
		text := tr.T("netTools.divided", "count", grouped(s.total, 0, u.tr.Locale()))
		if len(s.parts) >= maxSubnetParts {
			text = tr.T("netTools.dividedFirst", "count", grouped(s.total, 0, u.tr.Locale()), "shown", len(s.parts))
		}
		rest = append(rest, gapped(12, th.Label(13, c.TextLight, text).Layout),
			layout.Rigid(layout.Spacer{Height: 8}.Layout), layout.Flexed(1, u.subnetTable))
	}
	return u.toolCard(gtx, form, rest...)
}

func (u *ui) subnetTable(gtx C) D {
	s := &u.network.tools.subnet
	th, tr := u.th, u.tr
	rows := s.parts
	v4 := s.net.Address.Is4()
	text := func(n netaddr.Subnet, col int) string {
		if !v4 && col >= 3 {
			col++
		}
		switch col {
		case 0:
			return n.Network.String()
		case 1:
			return n.First.String()
		case 2:
			return n.Last.String()
		case 3:
			if !n.Broadcast.IsValid() {
				return "-"
			}
			return n.Broadcast.String()
		}
		return grouped(n.Hosts, 0, u.tr.Locale())
	}
	width := unit.Dp(150)
	if !v4 {
		width = 260
	}
	cols := []kit.TableColumn{
		{Title: tr.T("netTools.network"), Width: width, Grow: 1, Mono: true, NoSort: true},
		{Title: tr.T("netTools.firstHost"), Width: width, Grow: 1, Mono: true, NoSort: true},
		{Title: tr.T("netTools.lastHost"), Width: width, Grow: 1, Mono: true, NoSort: true},
	}
	if v4 {
		cols = append(cols, kit.TableColumn{Title: tr.T("netTools.broadcast"), Width: width, Grow: 1, Mono: true, NoSort: true})
	}
	cols = append(cols, kit.TableColumn{Title: tr.T("netTools.hosts"), Width: 110, End: true, Mono: true, NoSort: true})
	return th.Table(&s.table, kit.TableModel{
		Columns: cols,
		Rows:    len(rows),
		Version: s.version,
		Key:     func(i int) any { return rows[i].Network },
		Text:    func(i, col int) string { return text(rows[i], col) },
		Cell:    func(gtx C, i, col int) D { return th.Code(13, th.C.Text, text(rows[i], col)).Layout(gtx) },
	}).Layout(gtx)
}
