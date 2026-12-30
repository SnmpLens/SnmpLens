package native

import (
	"encoding/json"
	"strings"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"SnmpLens/pkg/mib"
)

// testTree is the start of mib-2: a chain of single children down to it, two
// groups, a table whose row is its only child.
func testTree() []*mib.Node {
	n := func(name, oid, kind string, kids ...*mib.Node) *mib.Node {
		return &mib.Node{Name: name, Oid: oid, MibType: kind, Children: kids, Access: map[bool]string{true: "read-only"}[kind == "Scalar" || kind == "Column"]}
	}
	sysDescr := n("sysDescr", "1.3.6.1.2.1.1.1", "Scalar")
	sysDescr.Description = "A textual description of the entity, the hardware type and the software."
	sysName := n("sysName", "1.3.6.1.2.1.1.5", "Scalar")
	sysName.Access = "read-write"
	ifType := n("ifType", "1.3.6.1.2.1.2.2.1.3", "Column")
	ifType.EnumValues = map[string]int64{"ethernetCsmacd": 6, "softwareLoopback": 24}
	return []*mib.Node{
		n("iso", "1", "Node", n("org", "1.3", "Node", n("dod", "1.3.6", "Node", n("internet", "1.3.6.1", "Node",
			n("mgmt", "1.3.6.1.2", "Node", n("mib-2", "1.3.6.1.2.1", "Node",
				n("system", "1.3.6.1.2.1.1", "Group", sysDescr, sysName),
				n("interfaces", "1.3.6.1.2.1.2", "Group",
					n("ifNumber", "1.3.6.1.2.1.2.1", "Scalar"),
					n("ifTable", "1.3.6.1.2.1.2.2", "Table", n("ifEntry", "1.3.6.1.2.1.2.2.1", "Row",
						n("ifIndex", "1.3.6.1.2.1.2.2.1.1", "Column"), ifType))))))))),
	}
}

func loaded() *mibTree {
	var t mibTree
	t.init()
	t.load(mib.MibLoadResponse{Tree: testTree()})
	t.flatten()
	return &t
}

func labels(t *mibTree) []string {
	var out []string
	for _, r := range t.rows {
		out = append(out, strings.Repeat("  ", r.Depth)+r.Path+r.Label+r.Hint)
	}
	return out
}

func rowNamed(t *mibTree, label string) int {
	for i, r := range t.rows {
		if r.Label == label {
			return i
		}
	}
	return -1
}

// The compact view folds a chain of single children into the row it ends on,
// and unfolding the row unfolds the chain; switched off, every node is a row.
func TestTheCompactViewFoldsTheChains(t *testing.T) {
	tr := loaded()
	if got := labels(tr); len(got) != 1 || got[0] != "iso.org.dod.internet.mgmt.mib-2(2)" {
		t.Fatalf("closed: %q", got)
	}
	tr.toggle(0)
	tr.flatten()
	tr.toggle(rowNamed(tr, "interfaces"))
	tr.flatten()
	want := []string{"iso.org.dod.internet.mgmt.mib-2(2)", "  system", "  interfaces", "    ifNumber", "    ifTable.ifEntry(2)"}
	if got := labels(tr); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("open:\n%q\nwant\n%q", got, want)
	}
	tr.compact = false
	tr.flatten()
	if got := labels(tr); len(got) != 10 || got[1] != "  org" {
		t.Errorf("not compact: %q", got)
	}
}

// A search keeps what matches with all its children and the path down to it,
// and says what matched when it is not the name; the filters narrow it. The
// path down is a chain of single children, folded into one row.
func TestTheSearchKeepsThePathToWhatMatches(t *testing.T) {
	tr := loaded()
	tr.term = "ethernet"
	tr.refilter()
	tr.setAll(true)
	tr.flatten()
	got := labels(tr)
	if len(got) != 1 || got[0] != "iso.org.dod.internet.mgmt.mib-2.interfaces.ifTable.ifEntry.ifType" || tr.rows[0].Snippet != "enum: ethernetCsmacd" {
		t.Errorf("searching an enumeration: %q, %q", got, tr.rows[len(tr.rows)-1].Snippet)
	}
	tr.term = "HARDWARE"
	tr.term = strings.ToLower(tr.term)
	tr.refilter()
	tr.setAll(true)
	tr.flatten()
	if r := tr.rows[len(tr.rows)-1]; r.Label != "sysDescr" || !strings.HasPrefix(r.Snippet, "description: ...") {
		t.Errorf("searching a description: %q %q", labels(tr), r.Snippet)
	}
	tr.term = ""
	tr.access["read-write"] = true
	tr.refilter()
	tr.setAll(true)
	tr.flatten()
	if r := tr.rows[len(tr.rows)-1]; len(tr.rows) != 1 || r.Label != "sysName" {
		t.Errorf("read-write only: %q", labels(tr))
	}
	tr.access = map[string]bool{}
	tr.types["Table"] = true
	tr.refilter()
	tr.setAll(true)
	tr.flatten()
	// A table that matches keeps its row and columns.
	if got := labels(tr); len(got) != 3 || !strings.HasSuffix(got[0], "ifTable.ifEntry(2)") || got[2] != "  ifType" {
		t.Errorf("tables: %q", got)
	}
}

func TestContainsFold(t *testing.T) {
	for _, c := range []struct {
		s, term string
		want    bool
	}{{"sysDescr", "descr", true}, {"SYSDESCR", "sysd", true}, {"sys", "sysd", false}, {"", "", true}, {"Ifé", "ifé", true}} {
		if got := containsFold(c.s, c.term); got != c.want {
			t.Errorf("%q in %q: %v", c.term, c.s, got)
		}
	}
}

// The arrows move through the rows, Right unfolds then goes in, Left folds
// then goes up, as MibPanel's keyboard does.
func TestTheArrowsWalkTheTree(t *testing.T) {
	s := newShell(t, 1400)
	u := s.u
	u.mib.load(mib.MibLoadResponse{Tree: testTree()})
	u.mib.flatten()
	tr := &u.mib
	press := func(k key.Name) {
		u.treeKey(s.gtx, k)
		if tr.dirty {
			tr.flatten()
		}
	}
	press(key.NameDownArrow)
	if tr.sel == nil || tr.sel.Name != "mib-2" {
		t.Fatalf("Down from nothing chose %v", tr.sel)
	}
	press(key.NameRightArrow)
	press(key.NameRightArrow)
	if tr.sel.Name != "system" {
		t.Errorf("Right twice chose %s", tr.sel.Name)
	}
	press(key.NameEnd)
	if tr.sel.Name != "interfaces" {
		t.Errorf("End chose %s", tr.sel.Name)
	}
	press(key.NameLeftArrow)
	if tr.sel.Name != "mib-2" {
		t.Errorf("Left on a closed row chose %s", tr.sel.Name)
	}
	press(key.NameLeftArrow)
	if len(tr.rows) != 1 {
		t.Errorf("Left on an open row left %d rows", len(tr.rows))
	}
	press("?")
	if !tr.help {
		t.Error("? did not show the keys")
	}
}

// A favourite is written to the webview's document, as favoritesStore.js
// writes it, and taken out of it again.
func TestAFavouriteIsTheWebviewsDocument(t *testing.T) {
	s := newShell(t, 1400)
	u := s.u
	u.mib.load(mib.MibLoadResponse{Tree: testTree()})
	sysName := u.mib.byOID["1.3.6.1.2.1.1.5"]
	u.act(s.gtx, actAddFavourite, sysName)
	doc := s.app.state[favouritesKey]
	var favs []map[string]any
	if err := json.Unmarshal([]byte(doc), &favs); err != nil || len(favs) != 1 {
		t.Fatalf("%s: %v", doc, err)
	}
	f := favs[0]
	if f["oid"] != "1.3.6.1.2.1.1.5" || f["name"] != "sysName" || f["type"] != "Scalar" ||
		f["path"] != "iso › org › dod › internet › mgmt › mib-2 › system › sysName" || f["addedAt"].(float64) <= 0 {
		t.Errorf("written %s", doc)
	}
	if got := readFavourites(doc); len(got) != 1 || got[0].OID != "1.3.6.1.2.1.1.5" {
		t.Errorf("read back %+v", got)
	}
	u.act(s.gtx, actRemoveFavourite, sysName)
	if s.app.state[favouritesKey] != "[]" {
		t.Errorf("after removing: %s", s.app.state[favouritesKey])
	}
	if readFavourites("not json") != nil {
		t.Error("a document that cannot be read is favourites")
	}
}

// The details name every module that defines the node, the one in use first,
// and say INDEX of a column that is in it and of nothing else.
func TestTheDetailsSayTheModulesAndTheIndex(t *testing.T) {
	u := newShell(t, 1400).u
	value := func(n *mib.Node, label string) string {
		for _, r := range u.detailRows(n) {
			if r.label == label {
				return r.value
			}
		}
		return ""
	}
	ifIndex := &mib.Node{Name: "ifIndex", MibType: "Column", Modules: []string{"IF-MIB", "RFC1213-MIB"}, IsIndex: true}
	if got := value(ifIndex, "nodeDetails.modules"); got != "IF-MIB, RFC1213-MIB" {
		t.Errorf("ifIndex is defined in %q", got)
	}
	if value(ifIndex, "nodeDetails.index") == "" {
		t.Error("nothing says ifIndex is in the INDEX")
	}
	ifDescr := &mib.Node{Name: "ifDescr", MibType: "Column", Modules: []string{"IF-MIB"}}
	if got := value(ifDescr, "nodeDetails.index"); got != "" {
		t.Errorf("ifDescr is not in the INDEX, and the details say %q", got)
	}
}

// The menu offers what the webview's does for each kind: GET and SET on an
// object, SET off when it is read-only, a walk on a subtree and the table
// walk on a table. n and o, among them, are this window's own: added to the
// GET, and to the dashboard.
func TestTheMenuOffersWhatTheNodeCanDo(t *testing.T) {
	s := newShell(t, 1400)
	u := s.u
	u.mib.load(mib.MibLoadResponse{Tree: testTree()})
	offered := func(oid string) string {
		items, acts := u.menuItems(u.mib.byOID[oid])
		var b strings.Builder
		for i, it := range items {
			switch {
			case it.Line:
				b.WriteString("|")
			case it.Off:
				b.WriteString("-")
				fallthrough
			default:
				b.WriteString(string(rune('a' + int(acts[i]))))
			}
		}
		return b.String()
	}
	for oid, want := range map[string]string{
		"1.3.6.1.2.1.1.1": "bcd|enf-gho|k", // read-only scalar: SET off, walked too
		"1.3.6.1.2.1.1.5": "bcd|enfgho|k",  // read-write
		"1.3.6.1.2.1.2.2": "bcd|hijo|k",    // table
		"1.3.6.1.2.1.1":   "bcd|hi|k",      // group
	} {
		if got := offered(oid); got != want {
			t.Errorf("%s offers %s, want %s", oid, got, want)
		}
	}
	u.mib.favs = []favourite{{OID: "1.3.6.1.2.1.1"}}
	if got := offered("1.3.6.1.2.1.1"); !strings.HasSuffix(got, "l") {
		t.Errorf("a favourite offers %s", got)
	}
}

// Through the router: a row clicked takes the focus and opens; right-clicked,
// its menu opens over the window, and the arrows reach the menu and not the
// tree that has the focus.
func TestARowsMenuIsDrivenFromTheKeyboard(t *testing.T) {
	s := newShell(t, 1400)
	u := s.u
	u.m.setMibs(1)
	u.m.post(func() { u.mib.load(mib.MibLoadResponse{Tree: testTree()}) })
	s.frame()
	s.frame()
	// The first row is somewhere under the search field and the buttons.
	y := 0
	for at := 120; at < 300 && u.mib.sel == nil; at += 4 {
		s.click(150, at)
		s.frame()
		y = at
	}
	if u.mib.sel == nil || u.mib.sel.Name != "mib-2" || len(u.mib.rows) != 3 {
		t.Fatalf("a click on the first row chose %v, %d rows", u.mib.sel, len(u.mib.rows))
	}
	// Chosen, the node has a breadcrumb, which moves the tree down.
	for at := y; at < 400 && !u.mib.menu.IsOpen(); at += 4 {
		s.r.Queue(
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: f32.Pt(150, float32(at))},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(150, float32(at))},
		)
		s.frame()
		s.frame()
	}
	if !u.mib.menu.IsOpen() || u.mib.menuFor == nil || u.mib.menuFor.Name != "mib-2" {
		t.Fatalf("a right click opened %v", u.mib.menuFor)
	}
	rows := len(u.mib.rows)
	// Up from nothing is the last item: Add to favourites.
	s.press(key.NameUpArrow, 0)
	s.press(key.NameReturn, 0)
	s.frame()
	if u.mib.menu.IsOpen() || len(u.mib.favs) != 1 || u.mib.favs[0].Name != "mib-2" {
		t.Errorf("Up and Enter: open %v, favourites %+v", u.mib.menu.IsOpen(), u.mib.favs)
	}
	if len(u.mib.rows) != rows || u.mib.sel.Name != "mib-2" {
		t.Error("the keys meant for the menu moved the tree")
	}
	// And with the menu closed, they are the tree's again.
	s.press(key.NameDownArrow, 0)
	if u.mib.sel.Name != "system" {
		t.Errorf("Down after the menu chose %s", u.mib.sel.Name)
	}
}
