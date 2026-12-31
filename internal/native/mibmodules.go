package native

import (
	"slices"
	"strings"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
)

// The tree divided by MIB module: under each module, what that module defines
// and the path down to it. The nodes are copies, each holding the children its
// module defines, since one node can be in several modules and under each with
// other children; the tree the load returned stays what an OID is looked up
// in (byOID). The copies are made only once asked for: over thousands of MIBs
// they are as many nodes again.

// moduleKind is the kind of the rows the modules are, which no node of a MIB
// has, nor an OID.
const moduleKind = "Module"

// internetOID is where the path shown to a node starts: iso, org and dod say
// nothing of a module that does not define them.
const internetOID = "1.3.6.1"

// divide makes the modules' trees from the one the load returned.
func (t *mibTree) divide() {
	t.modules, t.owner, t.copies = nil, map[*mib.Node]string{}, map[string]*mib.Node{}
	roots := map[string]*mib.Node{}
	root := func(module string) *mib.Node {
		r := roots[module]
		if r == nil {
			r = &mib.Node{Name: module, MibType: moduleKind}
			roots[module] = r
			t.owner[r], t.copies[copyKey(module, "")] = module, r
			t.modules = append(t.modules, r)
		}
		return r
	}
	// Each node is met after its parent and in the order of the OIDs, so the
	// children are put under theirs in that order.
	var place func(module string, n *mib.Node) *mib.Node
	place = func(module string, n *mib.Node) *mib.Node {
		if c := t.copies[copyKey(module, n.Oid)]; c != nil {
			return c
		}
		c := *n
		c.Children = nil
		under := root(module)
		if p := t.parent[n]; p != nil && (slices.Contains(p.Modules, module) || !strings.HasPrefix(internetOID, p.Oid+".")) {
			under = place(module, p)
		}
		under.Children = append(under.Children, &c)
		t.parent[&c], t.owner[&c], t.copies[copyKey(module, n.Oid)] = under, module, &c
		return &c
	}
	var walk func(nodes []*mib.Node)
	walk = func(nodes []*mib.Node) {
		for _, n := range nodes {
			for _, module := range n.Modules {
				place(module, n)
			}
			walk(n.Children)
		}
	}
	walk(t.whole)
	slices.SortFunc(t.modules, func(a, b *mib.Node) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
}

func copyKey(module, oid string) string { return module + "|" + oid }

// divided says whether the tree shown is the one divided by module.
func (t *mibTree) divided() bool { return t.byModule && len(t.modules) > 0 }

// show makes roots the tree chosen, and moves the node chosen to it.
func (t *mibTree) show() {
	t.roots = t.whole
	if t.divided() {
		t.roots = t.modules
	}
	if t.sel != nil {
		t.sel = t.inView(t.sel)
	}
	t.tree.Forget()
	t.refilter()
}

// inView is n in the tree shown. Divided, a node that several modules define
// is the one of the module whose definition is in use.
func (t *mibTree) inView(n *mib.Node) *mib.Node {
	if !t.divided() {
		if whole := t.byOID[n.Oid]; whole != nil {
			return whole
		}
		return n
	}
	if t.owner[n] != "" || len(n.Modules) == 0 {
		return n
	}
	return t.inModule(n.Modules[0], n)
}

// inModule is n under module, or n when the module does not have it or the
// tree is not divided.
func (t *mibTree) inModule(module string, n *mib.Node) *mib.Node {
	if t.divided() {
		if c := t.copies[copyKey(module, n.Oid)]; c != nil {
			return c
		}
	}
	return n
}

// openKey is what a node is unfolded by: its OID, apart in each module.
func (t *mibTree) openKey(n *mib.Node) string {
	if module := t.owner[n]; module != "" {
		return copyKey(module, n.Oid)
	}
	return n.Oid
}

// folds says whether the compact view folds n into the row of its only child:
// divided, only plain nodes into plain nodes, so that a module, a table and
// its row are always rows of their own.
func (t *mibTree) folds(n, child *mib.Node) bool {
	return !t.divided() || n.MibType == "Node" && child.MibType == "Node"
}

// setByModule divides the tree by module, or shows it in one piece again.
// Operations keeps what it was filled with: the node chosen is the same one,
// and following it anew would send Auto GET's request for a change of view.
func (u *ui) setByModule(on bool) {
	t := &u.mib
	if t.byModule == on {
		return
	}
	was := t.sel
	t.byModule = on
	if on && t.modules == nil {
		t.divide()
	}
	// A module is in no other view.
	if !on && was != nil && was.MibType == moduleKind {
		t.sel = nil
	}
	t.show()
	if u.ops.node == was {
		u.ops.node = t.sel
	}
	if t.sel != nil {
		t.choose(t.sel, true)
	}
}

// rowIcon is what a row is drawn with: each kind a glyph and a colour, and
// the values that are only read, which are most of a tree, muted. The pencil is
// for what the MIB says can be written, never for one it says nothing of.
func rowIcon(n *mib.Node, open bool) (string, kit.Hue) {
	switch n.MibType {
	case moduleKind:
		return "package", kit.HueViolet
	case "Table":
		return "table", kit.HueBlue
	case "Row":
		return "rows-3", kit.HueBlue
	case "Notification":
		return "bell", kit.HueOrange
	case "Node":
		if open {
			return "folder-open", kit.HueYellow
		}
		return "folder", kit.HueYellow
	case "Scalar", "Column":
		switch {
		case n.IsIndex:
			return "key-round", kit.HueRed
		case normalAccess(n.Access) == "read-write":
			return "pencil", kit.HueGreen
		case normalAccess(n.Access) == "not-accessible":
			return "eye-off", kit.HueNone
		}
	}
	return kindIcon(n.MibType), kit.HueNone
}
