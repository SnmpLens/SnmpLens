package native

import (
	"slices"
	"strings"

	"SnmpLens/pkg/mib"
)

// The tree as it was left when the window was closed: what was unfolded and the node chosen,
// in the layout document (layoutdoc.go).

// maxKeptOpen is how much of what is unfolded is written. Everything unfolded over a
// vendor's folder is tens of thousands of nodes, which nobody unfolded one by one.
const maxKeptOpen = 500

// keptOpen is what is unfolded, as it is written: past maxKeptOpen, the way to the node
// chosen alone.
func (t *mibTree) keptOpen() []string {
	if len(t.whole) == 0 {
		return t.kept // nothing is loaded yet, or no more: what was kept stays
	}
	if len(t.open) <= maxKeptOpen {
		out := make([]string, 0, len(t.open))
		for key := range t.open {
			out = append(out, key)
		}
		slices.Sort(out)
		return out
	}
	var out []string
	if t.sel != nil {
		for p := t.parent[t.sel]; p != nil; p = t.parent[p] {
			if key := t.openKey(p); t.open[key] {
				out = append(out, key)
			}
		}
	}
	slices.Sort(out)
	return out
}

// keptAt is the node chosen, as it is written.
func (t *mibTree) keptAt() string {
	if t.sel == nil {
		return t.at
	}
	return t.openKey(t.sel)
}

// takeUp has the tree as it was left, once the MIBs are loaded if they are not yet.
func (t *mibTree) takeUp(open []string, at string) {
	t.at, t.kept = at, open
	for _, key := range open {
		t.open[key] = true
	}
	t.dirty = true
	t.goBack()
}

// goBack chooses the node that was chosen, as soon as a load has it, unless the person has
// chosen another since.
func (t *mibTree) goBack() {
	if t.at == "" || t.sel != nil {
		return
	}
	module, oid, divided := strings.Cut(t.at, "|")
	if !divided {
		module, oid = "", t.at
	}
	n := t.byOID[oid]
	if n == nil {
		return
	}
	if module != "" {
		n = t.inModule(module, n)
	}
	t.at = ""
	t.choose(n, true)
	t.back = t.sel
}

// wentBack says that n is the node the tree went back to, chosen by nobody.
func (t *mibTree) wentBack(n *mib.Node) bool { return n != nil && n == t.back }
