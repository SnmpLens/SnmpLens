package native

import (
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
)

// moduleTree is testTree as two modules define it: IF-MIB the interfaces,
// RFC1213-MIB the system group and ifNumber over again, under the path the
// SMI defines.
func moduleTree() []*mib.Node {
	tree := testTree()
	var walk func(ns []*mib.Node)
	walk = func(ns []*mib.Node) {
		for _, n := range ns {
			switch {
			case n.Oid == "1.3.6.1.2.1.2" || n.Oid == "1.3.6.1.2.1.2.1":
				n.Modules = []string{"IF-MIB", "RFC1213-MIB"}
			case strings.HasPrefix(n.Oid, "1.3.6.1.2.1.2."):
				n.Modules = []string{"IF-MIB"}
			case strings.HasPrefix(n.Oid, "1.3.6.1.2.1.1"):
				n.Modules = []string{"RFC1213-MIB"}
			default:
				n.Modules = []string{"SNMPv2-SMI"}
			}
			walk(n.Children)
		}
	}
	walk(tree)
	return tree
}

// dividedTree is moduleTree divided by module.
func dividedTree() *mibTree {
	var t mibTree
	t.init()
	t.byModule = true
	t.load(mib.MibLoadResponse{Tree: moduleTree()})
	t.flatten()
	return &t
}

// openAll toggles the rows named, in order.
func openAll(t *testing.T, tr *mibTree, names ...string) {
	t.Helper()
	for _, name := range names {
		i := rowNamed(tr, name)
		if i < 0 {
			t.Fatalf("no row %s in %q", name, labels(tr))
		}
		tr.toggle(i)
		tr.flatten()
	}
}

// A module holds what it defines and the path to it, from internet when it
// does not define what is above; plain nodes alone are folded together, so a
// table and its row are rows of their own.
func TestTheTreeIsDividedByModule(t *testing.T) {
	tr := dividedTree()
	if got := labels(tr); !slices.Equal(got, []string{"IF-MIB", "RFC1213-MIB", "SNMPv2-SMI"}) {
		t.Fatalf("closed: %q", got)
	}
	openAll(t, tr, "IF-MIB", "ifTable")
	want := []string{"IF-MIB", "  internet.mgmt.mib-2", "    interfaces", "      ifNumber", "      ifTable",
		"        ifEntry", "          ifIndex", "          ifType", "RFC1213-MIB", "SNMPv2-SMI"}
	if got := labels(tr); !slices.Equal(got, want) {
		t.Errorf("IF-MIB open:\n%q\nwant\n%q", got, want)
	}
	// The other module's own children, and a fold of its own.
	openAll(t, tr, "IF-MIB", "RFC1213-MIB")
	got := labels(tr)
	if !slices.Contains(got, "    system") || !slices.Contains(got, "    interfaces") || slices.Contains(got, "      ifNumber") {
		t.Errorf("RFC1213-MIB open: %q", got)
	}
	// The SMI defines iso itself.
	openAll(t, tr, "RFC1213-MIB", "SNMPv2-SMI")
	if got := labels(tr); got[len(got)-1] != "  iso.org.dod.internet.mgmt.mib-2" {
		t.Errorf("SNMPv2-SMI open: %q", got)
	}
}

// A node looked up by its OID is chosen under the module whose definition is
// in use, or under the one asked for; a load keeps the choice where it was.
func TestANodeIsChosenUnderItsModule(t *testing.T) {
	tr := dividedTree()
	ifNumber := tr.byOID["1.3.6.1.2.1.2.1"]
	tr.choose(ifNumber, true)
	tr.flatten()
	if tr.owner[tr.sel] != "IF-MIB" || tr.rowOf(tr.sel) < 0 {
		t.Errorf("chosen under %q, row %d", tr.owner[tr.sel], tr.rowOf(tr.sel))
	}
	tr.choose(tr.inModule("RFC1213-MIB", ifNumber), true)
	tr.load(mib.MibLoadResponse{Tree: moduleTree()})
	tr.flatten()
	if tr.sel == nil || tr.owner[tr.sel] != "RFC1213-MIB" || tr.rowOf(tr.sel) < 0 {
		t.Errorf("after a load, chosen %+v under %q", tr.sel, tr.owner[tr.sel])
	}
	selected := 0
	for _, r := range tr.rows {
		if r.Selected {
			selected++
		}
	}
	if selected != 1 {
		t.Errorf("%d rows are the one chosen", selected)
	}
	if got := tr.pathOf(tr.sel); got != "iso › org › dod › internet › mgmt › mib-2 › interfaces › ifNumber" {
		t.Errorf("its path is %q", got)
	}
	// A module that is gone leaves the node where it still is.
	alone := moduleTree()
	for _, n := range nodesUnder(alone) {
		n.Modules = slices.DeleteFunc(n.Modules, func(m string) bool { return m == "RFC1213-MIB" })
	}
	tr.load(mib.MibLoadResponse{Tree: alone})
	if tr.sel == nil || tr.owner[tr.sel] != "IF-MIB" {
		t.Errorf("without its module, chosen %+v", tr.sel)
	}
}

func nodesUnder(ns []*mib.Node) []*mib.Node {
	var out []*mib.Node
	for _, n := range ns {
		out = append(append(out, n), nodesUnder(n.Children)...)
	}
	return out
}

func TestASearchNamesAModuleOrWhatItDefines(t *testing.T) {
	tr := dividedTree()
	tr.term = "if-mib"
	tr.refilter()
	tr.flatten()
	if got := labels(tr); !slices.Equal(got, []string{"IF-MIB"}) || !tr.rows[0].Branch {
		t.Errorf("a module: %q", got)
	}
	tr.term = "ifnumber"
	tr.refilter()
	tr.flatten()
	if got := labels(tr); !slices.Equal(got, []string{"IF-MIB", "RFC1213-MIB"}) {
		t.Errorf("an object of two: %q", got)
	}
}

// One tree of every module until asked otherwise, with no copy of it made.
// Divided and back, the node chosen is the same object, and Operations is not
// filled again, which would send Auto GET's request for a change of view.
func TestTheTreeIsDividedOnlyWhenAsked(t *testing.T) {
	s := newShell(t, 1400)
	u := s.u
	u.mib.load(mib.MibLoadResponse{Tree: moduleTree()})
	u.mib.flatten()
	if got := labels(&u.mib); len(got) != 1 || got[0] != "iso.org.dod.internet.mgmt.mib-2(2)" || u.mib.copies != nil {
		t.Fatalf("not asked for: %q, %d copies", got, len(u.mib.copies))
	}
	u.operate(u.mib.byOID["1.3.6.1.2.1.2.1"], opGet)
	u.ops.oid[opGet].SetText("1.2.3")
	for _, on := range []bool{true, false} {
		u.setByModule(on)
		u.mib.flatten()
		u.follow(u.mib.sel)
		if u.mib.sel == nil || u.mib.sel.Oid != "1.3.6.1.2.1.2.1" || u.mib.rowOf(u.mib.sel) < 0 || (u.mib.owner[u.mib.sel] != "") != on {
			t.Errorf("by module %v: chosen %+v", on, u.mib.sel)
		}
		if got := u.ops.oid[opGet].Text(); got != "1.2.3" {
			t.Errorf("by module %v: the field was filled again: %s", on, got)
		}
	}
	// A module is in the divided tree alone.
	u.setByModule(true)
	u.mib.choose(u.mib.modules[0], false)
	u.setByModule(false)
	if u.mib.sel != nil {
		t.Errorf("the whole tree has %+v chosen", u.mib.sel)
	}
}

// A menu's request on a node of the whole tree is on the node the tree
// chooses, or the next frame fills the fields a second time.
func TestAnOperationIsOnTheNodeTheTreeChooses(t *testing.T) {
	u := newShell(t, 1400).u
	u.setByModule(true)
	u.mib.load(mib.MibLoadResponse{Tree: moduleTree()})
	u.operate(u.mib.byOID["1.3.6.1.2.1.2.1"], opGet)
	if u.ops.node != u.mib.sel || u.mib.owner[u.mib.sel] != "IF-MIB" {
		t.Errorf("Operations on %+v, the tree on %+v", u.ops.node, u.mib.sel)
	}
}

// A module is nothing to ask a device about: chosen, it leaves Operations as
// it was, and its menu offers the Library.
func TestAModuleIsNotAnObject(t *testing.T) {
	s := newShell(t, 1400)
	u := s.u
	u.setByModule(true)
	u.mib.load(mib.MibLoadResponse{Tree: moduleTree()})
	u.mib.flatten()
	u.operate(u.mib.byOID["1.3.6.1.2.1.2.1"], opGet)
	was := u.ops.oid[opGet].Text()
	u.treeEvent(s.gtx, kit.TreeEvent{Key: u.mib.modules[0], Kind: kit.TreeDouble})
	u.mib.choose(u.mib.modules[0], false)
	u.follow(u.mib.sel)
	if got := u.ops.oid[opGet].Text(); got != was {
		t.Errorf("a module filled the OID with %q", got)
	}
	_, acts := u.menuItems(u.mib.modules[0])
	if !slices.Equal(acts, []menuAction{actCopyName, actLine, actLibrary}) {
		t.Errorf("a module offers %v", acts)
	}
	for _, r := range u.detailRows(u.mib.modules[0]) {
		if r.oid {
			t.Error("a module's details have an OID to copy")
		}
	}
}

func TestEachKindHasItsIcon(t *testing.T) {
	for _, c := range []struct {
		n    mib.Node
		open bool
		icon string
		hue  kit.Hue
	}{
		{mib.Node{MibType: moduleKind}, false, "package", kit.HueViolet},
		{mib.Node{MibType: "Column", IsIndex: true, Access: "not-accessible"}, false, "key-round", kit.HueRed},
		{mib.Node{MibType: "Column", Access: "read-only"}, false, "columns-3", kit.HueNone},
		{mib.Node{MibType: "Scalar", Access: "read-only"}, false, "circle-dot", kit.HueNone},
		{mib.Node{MibType: "Column", Access: "not-accessible"}, false, "eye-off", kit.HueNone},
		{mib.Node{MibType: "Scalar", Access: "read-write"}, false, "pencil", kit.HueGreen},
		{mib.Node{MibType: "Scalar"}, false, "circle-dot", kit.HueNone},
		{mib.Node{MibType: "Table"}, true, "table", kit.HueBlue},
		{mib.Node{MibType: "Row"}, true, "rows-3", kit.HueBlue},
		{mib.Node{MibType: "Notification"}, false, "bell", kit.HueOrange},
		{mib.Node{MibType: "Node"}, false, "folder", kit.HueYellow},
		{mib.Node{MibType: "Node"}, true, "folder-open", kit.HueYellow},
	} {
		if icon, hue := rowIcon(&c.n, c.open); icon != c.icon || hue != c.hue {
			t.Errorf("%+v is drawn with %s %d, want %s %d", c.n, icon, hue, c.icon, c.hue)
		}
	}
}
