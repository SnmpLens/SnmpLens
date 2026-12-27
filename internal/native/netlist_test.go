package native

import (
	"slices"
	"strings"
	"testing"

	"gioui.org/io/key"
)

// Every tool is in the list once, with an id of its own, and has its place on the page.
func TestEveryToolIsInTheList(t *testing.T) {
	seen, ids := map[int]bool{}, map[string]bool{}
	for _, k := range netKinds {
		for _, tool := range k.tools {
			if seen[tool.view] || ids[tool.id] || tool.id == "" {
				t.Errorf("%q is there twice, or has no name", tool.id)
			}
			seen[tool.view], ids[tool.id] = true, true
			if v, ok := viewOf(tool.id); !ok || v != tool.view || toolOf(tool.view).id != tool.id {
				t.Errorf("%q is found as %d", tool.id, v)
			}
		}
	}
	for v := netDiscovery; v <= netAll; v++ {
		if !seen[v] {
			t.Errorf("the view %d is in no part of the list", v)
		}
	}
	// Each kind stays whole, whatever the number of columns.
	for n := 1; n <= 5; n++ {
		tools := 0
		for _, col := range netColumns(netKinds, n) {
			if len(col) == 0 || col[0].head == nil {
				t.Errorf("%d columns: one begins with no title", n)
			}
			for _, cell := range col {
				if cell.tool != nil {
					tools++
				}
			}
		}
		if tools != len(seen) {
			t.Errorf("%d columns hold %d tools of %d", n, tools, len(seen))
		}
	}
}

func (s *shell) pressTab(id tabID) {
	s.push(s.u.tab.Option(indexOf(id)))
	s.frame()
}

// The list opens by itself the first time, then when the tab is pressed again; the tool
// under it stays, and it closes on a choice, on Escape and on a press beside it.
func TestTheNetworkTabShowsItsTools(t *testing.T) {
	s := newShell(t, 1500)
	l := &s.u.network.list
	s.pressTab(tabNetwork)
	if !l.open {
		t.Fatal("closed the first time the tab is opened")
	}
	s.wants("See the network", "Handy", "Port map", "What is plugged into each port", "Time servers")
	s.push(l.clicks[netPing])
	s.frame()
	if l.open || s.u.network.view != netPing {
		t.Fatalf("after a choice: open %v on %d", l.open, s.u.network.view)
	}
	s.pressTab(tabTraps)
	s.pressTab(tabNetwork)
	if l.open || s.u.network.view != netPing {
		t.Errorf("back on the tab: open %v on %d", l.open, s.u.network.view)
	}
	s.pressTab(tabNetwork)
	if !l.open || s.u.network.view != netPing {
		t.Fatalf("pressed again: open %v on %d", l.open, s.u.network.view)
	}
	s.pressTab(tabNetwork)
	if l.open {
		t.Error("a third press left it open")
	}
	s.push(&l.opener)
	s.frame()
	if !l.open {
		t.Fatal("the tool's name does not open it")
	}
	s.press(key.NameEscape, 0)
	s.frame()
	if l.open {
		t.Error("Escape left it open")
	}
	s.press("5", key.ModShortcut)
	s.frame()
	if !l.open {
		t.Error("Ctrl+5 on the tab does not open it")
	}
	size := s.gtx.Constraints.Max
	s.click(size.X-20, size.Y-60)
	s.frame()
	if l.open || s.u.network.view != netPing {
		t.Errorf("a press beside it: open %v on %d", l.open, s.u.network.view)
	}
	s.push(&l.opener)
	s.frame()
	s.pressTab(tabEvents)
	s.pressTab(tabNetwork)
	if l.open {
		t.Error("open again after another tab")
	}
}

// What is typed finds a tool by its name or by what it does; the arrows and Enter open one.
func TestAToolIsFoundByWhatIsTyped(t *testing.T) {
	s := newShell(t, 1500)
	l := &s.u.network.list
	s.pressTab(tabNetwork)
	s.frame()
	if !s.gtx.Focused(&l.find) {
		t.Fatal("the field has not the keyboard")
	}
	l.find.SetText("mask")
	s.frame()
	if !slices.Equal(l.order, []int{netSubnet}) {
		t.Fatalf("masks: %v", l.order)
	}
	s.press(key.NameReturn, 0)
	s.frame()
	if l.open || s.u.network.view != netSubnet {
		t.Fatalf("Enter: open %v on %d", l.open, s.u.network.view)
	}
	if got := s.u.network.tools.subnet.in.Text(); strings.Contains(got, "mask") {
		t.Errorf("a tool's name was given to it: %q", got)
	}

	s.pressTab(tabNetwork)
	s.frame()
	if l.find.Text() != "" || l.at != netSubnet {
		t.Errorf("open again on %d, with %q", l.at, l.find.Text())
	}
	first := l.order[0]
	l.at = first
	s.press(key.NameDownArrow, 0)
	s.press(key.NameDownArrow, 0)
	s.press(key.NameUpArrow, 0)
	s.frame()
	if l.at != l.order[1] {
		t.Errorf("the arrows went to %d of %v", l.at, l.order)
	}
	l.find.SetText("no such tool, surely")
	s.frame()
	s.wants("No tool of this name.")
	s.press(key.NameReturn, 0)
	s.frame()
	if !l.open {
		t.Error("Enter chose something among nothing")
	}
}

// An address typed goes to the tool chosen, which asks nothing of anybody by itself; only
// those that have a use for it are offered.
func TestAnAddressTypedGoesToTheToolChosen(t *testing.T) {
	s := newShell(t, 1500)
	p := &s.u.network
	l := &p.list
	give := func(text string, view int) {
		t.Helper()
		s.u.tab.Selected = indexOf(tabNetwork)
		s.u.openNetList()
		s.frame()
		l.find.SetText(text)
		s.frame()
		if !slices.Contains(l.order, view) {
			t.Fatalf("%q is not offered to %s, only to %v", text, toolOf(view).id, l.order)
		}
		s.push(l.clicks[view])
		s.frame()
		if p.view != view || l.open {
			t.Fatalf("%q: on %d, open %v", text, p.view, l.open)
		}
	}
	for _, c := range []struct {
		text string
		view int
		got  func() string
	}{
		{"10.0.0.7", netPing, func() string { return p.ping.target.Text() }},
		{"www.example.com", netTraceroute, func() string { return p.trace.target.Text() }},
		{"www.example.com", netDNS, func() string { return p.pages.dns.name.Text() }},
		{"time.example.com", netTime, func() string { return p.tools.time.server.Text() }},
		{"10.1.0.0/20", netDiscovery, func() string { return p.cidr.Text() }},
		{"10.1.0.0/20", netIPScan, func() string { return p.ips.addresses.Text() }},
		{"10.1.2.3", netSubnet, func() string { return p.tools.subnet.in.Text() }},
		{"00:11:22:33:44:55", netWake, func() string { return p.tools.wake.mac.Text() }},
		{"00:11:22:33:44:55", netPorts, func() string { return p.ports.query.Text() }},
		{"10.0.0.7", netRoutes, func() string { return p.routes.find.Text() }},
		{"10.0.0.7", netTopology, func() string { return p.topo.find.Text() }},
	} {
		give(c.text, c.view)
		if got := c.got(); got != c.text {
			t.Errorf("%s was given %q, not %q", toolOf(c.view).id, got, c.text)
		}
	}
	if calls := s.app.netCalls(); len(calls) != 0 {
		t.Errorf("asked %q", calls)
	}
	s.u.openNetList()
	s.frame()
	l.find.SetText("nas-01")
	s.frame()
	s.wants("No tool is called nas-01.")
	if slices.Contains(l.order, netWake) || slices.Contains(l.order, netDiscovery) || !slices.Contains(l.order, netPing) {
		t.Errorf("a name is offered to %v", l.order)
	}
}

// unfoldTree puts the tree beside the Network tab's page, as somebody who unfolds it there.
func (s *shell) unfoldTree() {
	open := true
	s.u.panel.there = &open
	s.frame()
}

// The tree is folded on this tab, unless it is unfolded there; elsewhere it stays as it was.
func TestTheTreeIsFoldedOnTheNetworkTab(t *testing.T) {
	s := newShell(t, 1500)
	p := &s.u.panel
	s.frame()
	if p.view(wide) != panelDocked {
		t.Fatal("folded at first")
	}
	s.pressTab(tabNetwork)
	if p.view(wide) != panelRail {
		t.Error("not folded on the Network tab")
	}
	p.switchIt(wide)
	s.pressTab(tabTraps)
	p.switchIt(wide)
	s.frame()
	if p.view(wide) != panelRail {
		t.Error("folded by hand on another tab, it is there")
	}
	s.pressTab(tabNetwork)
	if p.view(wide) != panelDocked {
		t.Error("unfolded on the Network tab, it did not stay so")
	}
}

// The tool the tab was left on is kept with the window's sizes, and one nobody knows is not.
func TestTheToolTheTabWasLeftOnIsKept(t *testing.T) {
	s := newShell(t, 1500)
	s.u.adoptLayout(readNativeLayout(`{"networkTool":"clocks"}`))
	s.pressTab(tabNetwork)
	if s.u.network.view != netClocks || s.u.network.list.open {
		t.Errorf("on %d, the list open %v", s.u.network.view, s.u.network.list.open)
	}
	if l := readNativeLayout(`{"networkTool":"teapot"}`); l.NetworkTool != "" {
		t.Errorf("kept %q", l.NetworkTool)
	}
	other := newShell(t, 1500)
	other.u.adoptLayout(nativeLayout{})
	other.pressTab(tabNetwork)
	if !other.u.network.list.open {
		t.Error("with nothing kept the list does not open")
	}
}
