package native

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/mib"
)

// What an OID's field proposes while something is typed in it. By its figures, what is
// directly below the node they are; by a name, a part of one or a path of them, the objects
// it may be, filed by what they are. All of it is in the tree the window holds: no device is
// asked, and nothing leaves the computer.

// oidHint is an object proposed.
type oidHint struct {
	n        *mib.Node
	from, to int    // the part of its name that was typed
	arc      string // the figure it is below its parent, where figures are what is typed
	oid      string // the very OID it stands for, instance included, when it was asked before
	rank     int    // how near its name is to what was typed, 0 for the name whole
}

// oidHints is a group of them, under the title a key says.
type oidHints struct {
	title string
	hints []oidHint
	more  int // how many are not listed
}

const (
	hintsListed = 12 // about how many are listed in all
	hintsEach   = 3  // of each group at least
	hintsUsual  = 6  // of the last asked, and of the favourites
	// hintsFew is under how many names found the descriptions are read too, for a word of
	// hintsWord letters.
	hintsFew, hintsWord = 6, 4
)

// hintKinds are the groups an operation's objects are filed in, what it is asked of most
// coming first.
var hintKinds = [5][]string{
	opGet:     {"Scalar", "Column", "Table", "Node"},
	opSet:     {"Scalar", "Column"},
	opGetNext: {"Scalar", "Column", "Table", "Node"},
	opGetBulk: {"Table", "Node", "Column", "Scalar"},
	opWalk:    {"Table", "Node", "Column", "Scalar"},
}

const hintsSaid = "native.hints.said"

var hintTitles = map[string]string{
	"Scalar": "native.hints.values", "Column": "native.hints.columns", "Table": "native.hints.tables", "Node": "native.hints.branches",
}

// hintKind files a node in one of the four, "" for what no operation reads.
func hintKind(n *mib.Node) string {
	switch n.MibType {
	case "Scalar", "Column", "Table":
		return n.MibType
	case "Notification", moduleKind:
		return ""
	}
	return "Node"
}

// hinted says whether operation k may be asked of n: a SET, of what is written alone.
func hinted(n *mib.Node, k int) bool {
	kind := hintKind(n)
	return n.Name != "" && slices.Contains(hintKinds[k], kind) && (k != opSet || normalAccess(n.Access) == "read-write")
}

// hintName is a node with its name in lower case. The list is made once for a load: names
// are looked for at each letter typed, and there may be a hundred thousand of them.
type hintName struct {
	n   *mib.Node
	low string
}

func (t *mibTree) hintNames() []hintName {
	if t.names == nil && len(t.whole) > 0 {
		t.names = make([]hintName, 0, len(t.byOID))
		var walk func([]*mib.Node)
		walk = func(nodes []*mib.Node) {
			for _, n := range nodes {
				t.names = append(t.names, hintName{n, strings.ToLower(n.Name)})
				walk(n.Children)
			}
		}
		walk(t.whole)
	}
	return t.names
}

// oidTyped is what the caret is in: a GET's field may hold several.
type oidTyped struct {
	text     string
	from, to int // in characters
	alone    bool
}

func typedAt(text string, caret int) oidTyped {
	rs := []rune(text)
	caret = min(max(caret, 0), len(rs))
	apart := func(r rune) bool { return r == ',' || r == ';' || unicode.IsSpace(r) }
	from, to := caret, caret
	for from > 0 && !apart(rs[from-1]) {
		from--
	}
	for to < len(rs) && !apart(rs[to]) {
		to++
	}
	return oidTyped{text: string(rs[from:to]), from: from, to: to, alone: strings.TrimSpace(string(rs[:from])+string(rs[to:])) == ""}
}

// hintsFor is what is proposed for a text typed, and the node it is all directly below, nil
// for a name looked for everywhere.
func (t *mibTree) hintsFor(text string, k int) (at *mib.Node, found []oidHints) {
	if text = strings.TrimPrefix(text, "."); text == "" {
		return nil, nil
	}
	if byFigures(text) {
		return t.hintsByFigure(text)
	}
	module, name := scopeOf(text)
	if path, last, ok := cutLast(name); ok {
		if at := t.atPath(module, path); at != nil {
			// Below a value there are instances, which no MIB names.
			return at, below(at, last)
		}
	}
	return nil, t.hintsNamed(module, name, k)
}

// hintsByFigure are what an OID may go on with: the figures that begin as the last one
// typed, or what is below it once it is ended by a dot, or can be no other.
func (t *mibTree) hintsByFigure(text string) (*mib.Node, []oidHints) {
	whole := strings.TrimSuffix(text, ".")
	self := t.byOID[whole]
	if before, last, ok := cutLast(whole); ok && whole == text {
		if at := t.byOID[before]; at != nil {
			if found := below(at, last); len(found) > 0 && (len(found[0].hints) > 1 || found[0].hints[0].n != self) {
				return at, found
			}
		}
	}
	if self == nil {
		return nil, nil
	}
	return self, below(self, "")
}

func byFigures(text string) bool { return text != "" && text[0] >= '0' && text[0] <= '9' }

// scopeOf is a name and the module it is asked in, "" for any: IF-MIB::ifDescr.
func scopeOf(text string) (module, name string) {
	if module, name, ok := strings.Cut(text, "::"); ok {
		return module, name
	}
	return "", text
}

func cutLast(s string) (before, after string, ok bool) {
	i := strings.LastIndexByte(s, '.')
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+1:], true
}

// objectOf is the object an OID is of and what is left of it below that, nil when the
// loaded MIBs name nothing on its path.
func (t *mibTree) objectOf(oid string) (n *mib.Node, rest string) {
	oid = strings.Trim(oid, ".")
	for before, more := oid, true; more; before, _, more = cutLast(before) {
		if n := t.byOID[before]; n != nil {
			return n, strings.TrimPrefix(oid[len(before):], ".")
		}
	}
	return nil, ""
}

// below are what is directly below at and begins as typed, by its figure or by its name.
func below(at *mib.Node, typed string) []oidHints {
	g := oidHints{title: "native.hints.below"}
	low := strings.ToLower(typed)
	for _, n := range at.Children {
		_, arc, _ := cutLast(n.Oid)
		switch {
		case strings.HasPrefix(arc, typed):
			g.hints = append(g.hints, oidHint{n: n, arc: arc})
		case strings.HasPrefix(strings.ToLower(n.Name), low):
			g.hints = append(g.hints, oidHint{n: n, arc: arc, to: len(typed)})
		}
	}
	if len(g.hints) == 0 {
		return nil
	}
	return []oidHints{g.cut(3 * hintsListed)}
}

func (g oidHints) cut(most int) oidHints {
	if len(g.hints) > most {
		g.hints, g.more = g.hints[:most], len(g.hints)-most
	}
	return g
}

// atPath is the node a path of names leads to, "system" or "mib-2.interfaces", nil when none
// does. The names are read whatever their case.
func (t *mibTree) atPath(module, path string) *mib.Node {
	names := strings.Split(strings.ToLower(path), ".")
	last := names[len(names)-1]
	for _, x := range t.hintNames() {
		if x.low != last || !inScope(x.n, module) {
			continue
		}
		at := x.n
		for i := len(names) - 2; i >= 0 && at != nil; i-- {
			if at = t.parent[at]; at != nil && !strings.EqualFold(at.Name, names[i]) {
				at = nil
			}
		}
		if at != nil {
			return x.n
		}
	}
	return nil
}

func inScope(n *mib.Node, module string) bool {
	return module == "" || slices.ContainsFunc(n.Modules, func(m string) bool { return strings.EqualFold(m, module) })
}

// hintsNamed are the objects operation k is asked of whose name has what was typed in it,
// the nearest first in each group.
func (t *mibTree) hintsNamed(module, typed string, k int) []oidHints {
	low := strings.ToLower(typed)
	if low == "" && module == "" {
		return nil
	}
	found := map[string]*oidHints{}
	for _, x := range t.hintNames() {
		i := strings.Index(x.low, low)
		if i < 0 || !hinted(x.n, k) || !inScope(x.n, module) {
			continue
		}
		h := oidHint{n: x.n, rank: nameRank(x.n.Name, i, len(low))}
		if len(x.low) == len(x.n.Name) { // or the letters are not where they were found
			h.from, h.to = i, i+len(low)
		}
		kind := hintKind(x.n)
		if found[kind] == nil {
			found[kind] = &oidHints{title: hintTitles[kind]}
		}
		found[kind].keep(h)
	}
	// A few of each group, then what room is left to the first ones.
	var out []oidHints
	room := hintsListed
	for _, g := range found {
		room -= min(len(g.hints), hintsEach)
	}
	for _, kind := range hintKinds[k] {
		g := found[kind]
		if g == nil {
			continue
		}
		most := min(len(g.hints), hintsEach+max(room, 0))
		room -= most - min(len(g.hints), hintsEach)
		cut := g.cut(most)
		cut.more += g.more
		out = append(out, cut)
	}
	return out
}

// nameRank is how near a name is to what was found of it at i.
func nameRank(name string, i, length int) int {
	switch {
	case length == len(name):
		return 0
	case i == 0:
		return 1
	case i < len(name) && (name[i] >= 'A' && name[i] <= 'Z' || name[i] >= '0' && name[i] <= '9'):
		return 2 // the beginning of a word of it
	}
	return 3
}

// keep puts h in its place among the nearest found so far, of which there are hintsListed at
// most: one letter is in the name of half of the objects.
func (g *oidHints) keep(h oidHint) {
	i, _ := slices.BinarySearchFunc(g.hints, h, func(a, b oidHint) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(len(a.n.Name), len(b.n.Name)), -1)
	})
	if i < hintsListed {
		g.hints = slices.Insert(g.hints, i, h)
	}
	if i >= hintsListed || len(g.hints) > hintsListed {
		g.hints, g.more = g.hints[:hintsListed], g.more+1
	}
}

// readsDescriptions says whether the descriptions are worth reading for a text of which so
// many names were found: a word, not a path nor an OID.
func readsDescriptions(text string, found []oidHints) bool {
	named := 0
	for _, g := range found {
		named += len(g.hints) + g.more
	}
	_, name := scopeOf(text)
	return named < hintsFew && !byFigures(text) && !strings.Contains(name, ".") && utf8.RuneCountInString(name) >= hintsWord
}

// describedAs are the objects that say it of themselves and are not called so. It reads the
// descriptions of all of them, megabytes for a vendor's folder, so it is asked away from the
// window's goroutine, and stops once nobody waits for it.
func describedAs(names []hintName, text string, k int, waited func() bool) (oidHints, bool) {
	g := oidHints{title: hintsSaid}
	module, name := scopeOf(text)
	low := strings.ToLower(name)
	for i, x := range names {
		if i%512 == 0 && !waited() {
			return g, false
		}
		if strings.Contains(x.low, low) || !hinted(x.n, k) || !inScope(x.n, module) || !strings.Contains(strings.ToLower(x.n.Description), low) {
			continue
		}
		g.keep(oidHint{n: x.n})
	}
	g.hints, g.more = g.cut(hintsUsual).hints, g.more+max(0, len(g.hints)-hintsUsual)
	return g, true
}

// hintsUsed are what a field with nothing in it proposes: what was asked last, then the
// favourites.
func (u *ui) hintsUsed(k int) []oidHints {
	t := &u.mib
	last, favs := oidHints{title: "native.hints.last"}, oidHints{title: "native.hints.favourites"}
	seen := map[string]bool{}
	for _, r := range u.ops.recent.rows {
		oid := strings.TrimPrefix(r.oid, ".")
		n, rest := t.objectOf(oid)
		if n == nil || rest != "" && !leaf(n) || !hinted(n, k) || seen[oid] || len(last.hints) == hintsUsual || strings.ContainsAny(oid, ",; ") {
			continue
		}
		seen[oid] = true
		last.hints = append(last.hints, oidHint{n: n, oid: oid})
	}
	for _, f := range t.favs {
		if n := t.byOID[strings.TrimPrefix(f.OID, ".")]; n != nil && hinted(n, k) {
			favs.hints = append(favs.hints, oidHint{n: n})
		}
	}
	return slices.DeleteFunc([]oidHints{last, favs.cut(hintsUsual)}, func(g oidHints) bool { return len(g.hints) == 0 })
}

// leaf says that what is below n are its instances.
func leaf(n *mib.Node) bool { return n.MibType == "Scalar" || n.MibType == "Column" }

// nameOfOID is what an OID is called, "" when the loaded MIBs name no object it is of.
func (t *mibTree) nameOfOID(oid string) string {
	oid = strings.TrimSpace(oid)
	if !app.IsOID(oid) {
		return ""
	}
	switch n, rest := t.objectOf(oid); {
	case n == nil, rest != "" && !leaf(n):
		return ""
	case rest != "":
		return n.Name + "." + rest
	default:
		return n.Name
	}
}

// oidNamed is the OID a name stands for in operation k, as a person writes one: a name or a
// path of them, in any case, with its module or not, and an instance after it or not. The
// node is what it names. ok is false when the loaded MIBs have no such object.
func (u *ui) oidNamed(text string, k int) (oid string, n *mib.Node, ok bool) {
	t := &u.mib
	module, path := scopeOf(strings.Trim(text, "."))
	inst := ""
	for path != "" {
		if n := t.atPath(module, path); n != nil {
			if inst != "" {
				return n.Oid + "." + inst, n, true
			}
			return instanced(n, k, cmp.Or(u.ops.inst, "0")), n, true
		}
		before, last, more := cutLast(path)
		if !more || !byFigures(last) || !app.IsOID("0."+last) {
			break
		}
		if inst != "" {
			last += "." + inst
		}
		path, inst = before, last
	}
	return "", nil, false
}
