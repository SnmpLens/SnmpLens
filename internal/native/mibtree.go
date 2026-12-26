package native

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"slices"
	"strings"

	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
)

// The MIB tree in the panel on the left: MibPanel.svelte's search and
// filters, its tree — compact by default, a chain of single children folded
// into one row —, the breadcrumb, the favourites, the details of the node
// chosen and its context menu. What a node offers that only the Operations
// page can do says it is not in this window yet.

// favourite is one entry of the favourites document, as favoritesStore.js
// writes it: the two windows keep one list.
type favourite struct {
	OID     string `json:"oid"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Path    string `json:"path"`
	AddedAt int64  `json:"addedAt"`
}

const favouritesKey = "snmplens_favorites"

// readFavourites reads the document; one that cannot be read is no
// favourites, as the store's load answers.
func readFavourites(doc string) []favourite {
	if doc == "" {
		return nil
	}
	var favs []favourite
	if err := json.Unmarshal([]byte(doc), &favs); err != nil {
		log.Printf("native: the favourites cannot be read: %v", err)
		return nil
	}
	return favs
}

// The chips the webview offers once a search or a filter is on.
var (
	typeFilters   = []string{"Scalar", "Table", "Column", "Notification"}
	accessFilters = []string{"read-only", "read-write"}
)

type mibTree struct {
	roots  []*mib.Node
	parent map[*mib.Node]*mib.Node
	byOID  map[string]*mib.Node

	// open is what is unfolded, by OID, so that it survives a reload.
	open    map[string]bool
	sel     *mib.Node
	compact bool
	term    string
	types   map[string]bool
	access  map[string]bool
	// kids is the filtered view: a node listed here shows only those
	// children, any other all of its own. Nil with no filter.
	kids   map[*mib.Node][]*mib.Node
	froots []*mib.Node

	rows         []kit.TreeRow
	starts, ends []*mib.Node
	dirty        bool
	// reveal asks for the chosen row to be scrolled to, once the rows are
	// made again.
	reveal bool

	tree        kit.Tree
	search      widget.Editor
	typeChips   [4]widget.Clickable
	accessChips [2]widget.Clickable
	expandAll   widget.Clickable
	collapseAll widget.Clickable
	compactBtn  widget.Clickable
	finder      widget.Clickable
	helpBtn     widget.Clickable
	help        bool
	crumbs      []*widget.Clickable

	menu    kit.Menu
	menuFor *mib.Node

	// loads counts the loads; loading says one is running (mibStore's
	// isLoading); diagnostics are the last one's, file by file.
	loads       int
	loading     bool
	diagnostics []mib.MibLoadResult

	details      bool // folded
	height       int  // the panel's, which the details take a part of
	detailsBtn   widget.Clickable
	copyOID      widget.Clickable
	detailsList  widget.List
	favList      widget.List
	favs         []favourite
	favGo, favRm map[string]*widget.Clickable
	favClear     widget.Clickable
	clearing     bool
	clearDlg     kit.Dialog
	clearYes     widget.Clickable
	clearNo      widget.Clickable
}

func (t *mibTree) init() {
	t.compact = true
	t.open = map[string]bool{}
	t.types = map[string]bool{}
	t.access = map[string]bool{}
	t.favGo = map[string]*widget.Clickable{}
	t.favRm = map[string]*widget.Clickable{}
	t.search.SingleLine = true
	t.detailsList.Axis = layout.Vertical
	t.favList.Axis = layout.Vertical
}

// load takes a new load of the MIBs: the indexes are made again, and what was
// chosen and unfolded is kept by OID. What the load said of each file is kept
// for the Library (mibDiagnostics), and loads counts the loads, which the
// Library searches again after.
func (t *mibTree) load(resp mib.MibLoadResponse) {
	roots := resp.Tree
	t.loads++
	t.diagnostics = resp.Diagnostics
	t.roots = roots
	t.parent = map[*mib.Node]*mib.Node{}
	t.byOID = map[string]*mib.Node{}
	var walk func(n, p *mib.Node)
	walk = func(n, p *mib.Node) {
		t.parent[n] = p
		t.byOID[n.Oid] = n
		for _, c := range n.Children {
			walk(c, n)
		}
	}
	for _, r := range roots {
		walk(r, nil)
	}
	if t.sel != nil {
		t.sel = t.byOID[t.sel.Oid]
	}
	t.tree.Forget()
	t.refilter()
}

func (t *mibTree) filtering() bool {
	return t.term != "" || len(t.types) > 0 || len(t.access) > 0
}

// refilter makes the filtered view again: a node that matches is kept with
// all its children, one that does not is kept with those of its children
// that are kept, and only while it has any — filterTree's rule.
func (t *mibTree) refilter() {
	t.dirty = true
	if !t.filtering() {
		t.kids, t.froots = nil, t.roots
		return
	}
	term := strings.ToLower(t.term)
	t.kids = map[*mib.Node][]*mib.Node{}
	var keep func(n *mib.Node) bool
	keep = func(n *mib.Node) bool {
		if t.matches(n, term) {
			return true
		}
		var ks []*mib.Node
		for _, c := range n.Children {
			if keep(c) {
				ks = append(ks, c)
			}
		}
		if len(ks) == 0 {
			return false
		}
		t.kids[n] = ks
		return true
	}
	t.froots = nil
	for _, r := range t.roots {
		if keep(r) {
			t.froots = append(t.froots, r)
		}
	}
}

// matches is the search's predicate: the filters, then the term in the name,
// the OID, the description, the syntax or an enumeration's names.
func (t *mibTree) matches(n *mib.Node, term string) bool {
	if len(t.types) > 0 && !t.types[n.MibType] {
		return false
	}
	if len(t.access) > 0 && !t.access[normalAccess(n.Access)] {
		return false
	}
	if term == "" {
		return true
	}
	if containsFold(n.Name, term) || strings.Contains(n.Oid, term) ||
		containsFold(n.Description, term) || containsFold(n.Syntax, term) {
		return true
	}
	for name := range n.EnumValues {
		if containsFold(name, term) {
			return true
		}
	}
	return false
}

// containsFold says whether s holds term, a term in lower case, whatever the
// case of s's ASCII letters: every description of the tree is searched at
// each key typed, and lowering each one first would copy them all.
func containsFold(s, term string) bool {
	n := len(term)
	if n == 0 {
		return true
	}
	for i := 0; i+n <= len(s); i++ {
		j := 0
		for ; j < n; j++ {
			c := s[i+j]
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != term[j] {
				break
			}
		}
		if j == n {
			return true
		}
	}
	return false
}

// snippet says what a search matched when it is not the name or the OID, as
// the row shows under it.
func snippet(n *mib.Node, term string) string {
	if term == "" || strings.Contains(strings.ToLower(n.Name), term) || strings.Contains(n.Oid, term) {
		return ""
	}
	if strings.Contains(strings.ToLower(n.Description), term) {
		return "description: " + around(n.Description, term)
	}
	if strings.Contains(strings.ToLower(n.Syntax), term) {
		return "syntax: " + n.Syntax
	}
	names := make([]string, 0, len(n.EnumValues))
	for name := range n.EnumValues {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if strings.Contains(strings.ToLower(name), term) {
			return "enum: " + name
		}
	}
	return ""
}

// around is the description on one line, cut 30 characters before the term
// and 50 after it, as truncateAround cuts it.
func around(text, term string) string {
	text = strings.Join(strings.Fields(text), " ")
	r, lower := []rune(text), []rune(strings.ToLower(text))
	if len(r) != len(lower) {
		r = lower
	}
	at := strings.Index(string(lower), term)
	if at < 0 {
		return string(r[:min(len(r), 80)]) + "..."
	}
	at = len([]rune(string(lower)[:at]))
	start, end := max(0, at-30), min(len(r), at+len([]rune(term))+50)
	s := string(r[start:end])
	if start > 0 {
		s = "..." + s
	}
	if end < len(r) {
		s += "..."
	}
	return s
}

// kidsOf is what a node shows under it in the view.
func (t *mibTree) kidsOf(n *mib.Node) []*mib.Node {
	if t.kids != nil {
		if ks, ok := t.kids[n]; ok {
			return ks
		}
	}
	return n.Children
}

// chainEnd is where a row starting at n ends: in the compact view, past
// every node with one child.
func (t *mibTree) chainEnd(n *mib.Node) (*mib.Node, []string) {
	if !t.compact {
		return n, nil
	}
	var names []string
	for {
		ks := t.kidsOf(n)
		if len(ks) != 1 {
			return n, names
		}
		names = append(names, n.Name)
		n = ks[0]
	}
}

// flatten makes the rows on show: every root, and under each row that is
// unfolded the rows of what its chain ends on.
func (t *mibTree) flatten() {
	t.dirty = false
	t.rows, t.starts, t.ends = t.rows[:0], t.starts[:0], t.ends[:0]
	term := strings.ToLower(t.term)
	var add func(nodes []*mib.Node, depth int)
	add = func(nodes []*mib.Node, depth int) {
		for _, n := range nodes {
			end, names := t.chainEnd(n)
			ks := t.kidsOf(end)
			row := kit.TreeRow{
				Key: n, Depth: depth, Branch: len(ks) > 0, Open: t.open[n.Oid],
				Selected: t.sel != nil && t.inChain(n, end, t.sel),
				Icon:     kindIcon(end.MibType), Label: end.Name, Snippet: snippet(end, term),
			}
			if len(names) > 0 {
				row.Path = strings.Join(names, ".") + "."
				if len(ks) > 1 {
					row.Hint = fmt.Sprintf("(%d)", len(ks))
				}
			}
			t.rows, t.starts, t.ends = append(t.rows, row), append(t.starts, n), append(t.ends, end)
			if row.Open && row.Branch {
				add(ks, depth+1)
			}
		}
	}
	add(t.froots, 0)
}

// inChain says whether x is one of the nodes a row from start to end stands
// for.
func (t *mibTree) inChain(start, end, x *mib.Node) bool {
	for n := end; n != nil; n = t.parent[n] {
		if n == x {
			return true
		}
		if n == start {
			return false
		}
	}
	return false
}

// rowOf is the row that shows x, -1 when none does.
func (t *mibTree) rowOf(x *mib.Node) int {
	for i := range t.rows {
		if t.inChain(t.starts[i], t.ends[i], x) {
			return i
		}
	}
	return -1
}

// toggle unfolds or folds row i; unfolded in the compact view, its whole
// chain is, as expandCompactPath does.
func (t *mibTree) toggle(i int) {
	start := t.starts[i]
	if t.open[start.Oid] {
		delete(t.open, start.Oid)
	} else {
		t.unfold(start)
	}
	t.dirty = true
}

func (t *mibTree) unfold(start *mib.Node) {
	t.open[start.Oid] = true
	if t.compact {
		for n := start; len(t.kidsOf(n)) == 1; {
			n = t.kidsOf(n)[0]
			t.open[n.Oid] = true
		}
	}
}

// choose makes n the node chosen; revealed, every node above it is unfolded,
// a filter hiding it is cleared, and the list scrolls to it.
func (t *mibTree) choose(n *mib.Node, reveal bool) {
	t.sel, t.dirty = n, true
	if !reveal {
		return
	}
	if t.filtering() && !t.shown(n) {
		t.term = ""
		t.search.SetText("")
		clear(t.types)
		clear(t.access)
		t.refilter()
	}
	for p := t.parent[n]; p != nil; p = t.parent[p] {
		t.open[p.Oid] = true
	}
	t.reveal = true
}

// shown says whether the filtered view holds n.
func (t *mibTree) shown(n *mib.Node) bool {
	for {
		p := t.parent[n]
		if p == nil {
			return slices.Contains(t.froots, n)
		}
		if !slices.Contains(t.kidsOf(p), n) {
			return false
		}
		n = p
	}
}

// pathOf is a node's names from the root, as Copy path and a favourite
// write it.
func (t *mibTree) pathOf(n *mib.Node) string {
	var names []string
	for ; n != nil; n = t.parent[n] {
		names = append(names, n.Name)
	}
	slices.Reverse(names)
	return strings.Join(names, " › ")
}

// setAll unfolds or folds every node of the view, as Expand all and Collapse
// all do.
func (t *mibTree) setAll(open bool) {
	var walk func(nodes []*mib.Node)
	walk = func(nodes []*mib.Node) {
		for _, n := range nodes {
			if ks := t.kidsOf(n); len(ks) > 0 {
				if open {
					t.open[n.Oid] = true
				} else {
					delete(t.open, n.Oid)
				}
				walk(ks)
			}
		}
	}
	walk(t.froots)
	t.dirty = true
}

func (t *mibTree) isFavourite(oid string) bool {
	return slices.ContainsFunc(t.favs, func(f favourite) bool { return f.OID == oid })
}

func clickOf(m map[string]*widget.Clickable, k string) *widget.Clickable {
	c := m[k]
	if c == nil {
		c = new(widget.Clickable)
		m[k] = c
	}
	return c
}

// menuAction is what an item of the context menu does.
type menuAction int

const (
	actLine menuAction = iota
	actCopyOID
	actCopyName
	actCopyPath
	actGet
	actGetNext
	actSet
	actWalk
	actGetBulk
	actWalkTable
	actAddFavourite
	actRemoveFavourite
	actAsk
	actAddToGet // this window's own: an OID among several (addToGet)
	actAddToBoard
)

// menuItems is buildContextMenuItems: copying, then what can be asked of a
// device about the node, then the favourites.
func (u *ui) menuItems(n *mib.Node) ([]kit.MenuItem, []menuAction) {
	tr := u.tr
	var items []kit.MenuItem
	var acts []menuAction
	add := func(a menuAction, label, glyph string, off bool) {
		items, acts = append(items, kit.MenuItem{Label: label, Icon: glyph, Off: off}), append(acts, a)
	}
	line := func() {
		if len(items) > 0 && !items[len(items)-1].Line {
			items, acts = append(items, kit.MenuItem{Line: true}), append(acts, actLine)
		}
	}
	add(actCopyOID, tr.T("mib.contextMenu.copyOid"), "copy", false)
	add(actCopyName, tr.T("mib.contextMenu.copyName"), "tag", false)
	add(actCopyPath, tr.T("mib.contextMenu.copyPath"), "route", false)
	line()
	if canGet(n.MibType) {
		add(actGet, tr.T("mib.contextMenu.snmpGet"), "download", false)
		add(actAddToGet, tr.T("native.operations.addToGet"), "plus", false)
		add(actGetNext, tr.T("mib.contextMenu.snmpGetNext"), "arrow-right-to-line", false)
		add(actSet, tr.T("mib.contextMenu.snmpSet"), "upload", !writable(n.Access) || !u.team.now.MayWrite())
	}
	if canWalk(n.MibType) {
		add(actWalk, tr.T("mib.contextMenu.snmpWalk"), "footprints", false)
		add(actGetBulk, tr.T("mib.contextMenu.snmpGetBulk"), "layers", false)
	}
	if canWalkAsTable(n.MibType) {
		add(actWalkTable, tr.T("mib.walkAsTable"), "table", false)
	}
	if (canGet(n.MibType) || canWalkAsTable(n.MibType)) && u.may(accounts.Operator) {
		add(actAddToBoard, tr.T("native.dash.addToBoard"), "activity", false)
	}
	line()
	if u.mib.isFavourite(n.Oid) {
		add(actRemoveFavourite, tr.T("mib.contextMenu.removeFavorite"), "star", false)
	} else {
		add(actAddFavourite, tr.T("mib.contextMenu.addFavorite"), "star", false)
	}
	if u.m.assist.found {
		line()
		add(actAsk, tr.T("native.assistant.ask"), "message-square", false)
	}
	return items, acts
}

// copy puts s on the clipboard and says so.
func (u *ui) copy(gtx C, s, said string) {
	gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(s))})
	u.toasts.Add(u.tr.T(said), kit.StateGood, gtx.Now)
}

// act does what was chosen in the context menu, on n.
func (u *ui) act(gtx C, a menuAction, n *mib.Node) {
	t := &u.mib
	switch a {
	case actCopyOID:
		u.copy(gtx, n.Oid, "mib.oidCopied")
	case actCopyName:
		u.copy(gtx, n.Name, "mib.nameCopied")
	case actCopyPath:
		u.copy(gtx, t.pathOf(n), "mib.pathCopied")
	case actGet:
		u.operate(n, opGet)
		u.toasts.Add(u.tr.T("mib.readyGet", "name", n.Name), kit.StateValue, gtx.Now)
	case actAddToGet:
		u.addToGet(withInstance(n, u.ops.inst), n.Name)
	case actAddToBoard:
		u.addToBoard(n.Oid)
	case actGetNext:
		u.operate(n, opGetNext)
		u.toasts.Add(u.tr.T("mib.readyGetNext", "name", n.Name), kit.StateValue, gtx.Now)
	case actGetBulk:
		u.operate(n, opGetBulk)
		u.toasts.Add(u.tr.T("mib.readyGetBulk", "name", n.Name), kit.StateValue, gtx.Now)
	case actWalk, actWalkTable:
		u.operate(n, opWalk)
		u.toasts.Add(u.tr.T("mib.readyWalk", "name", n.Name), kit.StateValue, gtx.Now)
	case actSet:
		u.operate(n, opSet)
		u.toasts.Add(u.tr.T("mib.readySet", "name", n.Name), kit.StateValue, gtx.Now)
	case actAddFavourite:
		if !t.isFavourite(n.Oid) {
			t.favs = append(t.favs, favourite{OID: n.Oid, Name: n.Name, Type: n.MibType, Path: t.pathOf(n), AddedAt: gtx.Now.UnixMilli()})
			u.saveFavourites()
		}
		u.toasts.Add(u.tr.T("mib.addedFavorite", "name", n.Name), kit.StateGood, gtx.Now)
	case actAsk:
		u.askAboutNode(n)
	case actRemoveFavourite:
		u.removeFavourite(n.Oid)
		u.toasts.Add(u.tr.T("mib.removedFavorite", "name", n.Name), kit.StateGood, gtx.Now)
	}
}

func (u *ui) removeFavourite(oid string) {
	t := &u.mib
	t.favs = slices.DeleteFunc(t.favs, func(f favourite) bool { return f.OID == oid })
	u.saveFavourites()
}

// saveFavourites writes the document whole, as the store does; an empty
// list is written as one, the store's clear apart.
func (u *ui) saveFavourites() {
	favs := u.mib.favs
	if favs == nil {
		favs = []favourite{}
	}
	body, err := json.Marshal(favs)
	if err == nil {
		err = u.app.StateSave(favouritesKey, string(body))
	}
	if err != nil {
		u.failed(err)
	}
}

// updateTree reads what was done in the panel since the last frame.
func (u *ui) updateTree(gtx C) {
	t := &u.mib
	// Open, the context menu reads the arrows and Enter before the tree,
	// which has the focus, is given them: a key goes to the first handler
	// of the frame that asks for it.
	if t.menu.IsOpen() && t.menuFor != nil {
		items, _ := u.menuItems(t.menuFor)
		t.menu.Update(gtx, items)
	}
	for {
		ev, ok := t.search.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.ChangeEvent); ok && t.search.Text() != t.term {
			t.term = t.search.Text()
			t.refilter()
		}
	}
	for i := range t.typeChips {
		if t.typeChips[i].Clicked(gtx) {
			flip(t.types, typeFilters[i])
			t.refilter()
		}
	}
	for i := range t.accessChips {
		if t.accessChips[i].Clicked(gtx) {
			flip(t.access, accessFilters[i])
			t.refilter()
		}
	}
	if t.expandAll.Clicked(gtx) {
		t.setAll(true)
	}
	if t.collapseAll.Clicked(gtx) {
		t.setAll(false)
	}
	if t.compactBtn.Clicked(gtx) {
		t.compact, t.dirty = !t.compact, true
	}
	if t.finder.Clicked(gtx) {
		u.openFinder("")
	}
	if t.helpBtn.Clicked(gtx) {
		t.help = !t.help
	}
	if t.detailsBtn.Clicked(gtx) {
		t.details = !t.details
	}
	if t.copyOID.Clicked(gtx) && t.sel != nil {
		u.copy(gtx, t.sel.Oid, "mib.oidCopied")
	}
	for i, c := range t.crumbs {
		if c.Clicked(gtx) && t.sel != nil {
			path := t.ancestry(t.sel)
			if i < len(path) {
				t.choose(path[i], true)
			}
		}
	}
	for _, fav := range slices.Clone(t.favs) {
		if clickOf(t.favRm, fav.OID).Clicked(gtx) {
			u.removeFavourite(fav.OID)
			continue
		}
		if clickOf(t.favGo, fav.OID).Clicked(gtx) {
			if n := t.byOID[fav.OID]; n != nil {
				t.choose(n, true)
				u.toasts.Add(u.tr.T("mib.navigatedTo", "name", fav.Name), kit.StateGood, gtx.Now)
			} else {
				u.toasts.Add(u.tr.T("mib.nodeNotFound", "name", fav.Name), kit.StateBad, gtx.Now)
			}
		}
	}
	if t.favClear.Clicked(gtx) {
		t.clearing = true
	}
	if t.dirty {
		t.flatten()
	}
	// Under a dialog the tree is given nothing: no press reaches it, and
	// the keys are the dialog's.
	if !u.settings.open && !u.targets.open && !t.clearing {
		for _, ev := range t.tree.Update(gtx) {
			u.treeEvent(gtx, ev)
		}
	}
	if t.dirty {
		t.flatten()
	}
	if t.reveal {
		t.reveal = false
		if i := t.rowOf(t.sel); i >= 0 {
			t.tree.Show(i)
		}
	}
}

func flip(set map[string]bool, k string) {
	if set[k] {
		delete(set, k)
	} else {
		set[k] = true
	}
}

// ancestry is the nodes from the root down to n.
func (t *mibTree) ancestry(n *mib.Node) []*mib.Node {
	var path []*mib.Node
	for ; n != nil; n = t.parent[n] {
		path = append(path, n)
	}
	slices.Reverse(path)
	return path
}

// treeEvent does what a row or a key asked: a click unfolds or folds the row
// and chooses what it ends on, the arrows move as MibPanel's keyboard does.
func (u *ui) treeEvent(gtx C, ev kit.TreeEvent) {
	t := &u.mib
	if ev.Kind == kit.TreeKey {
		u.treeKey(gtx, ev.Name)
		return
	}
	start, _ := ev.Key.(*mib.Node)
	i := slices.Index(t.starts, start)
	if i < 0 {
		return
	}
	switch ev.Kind {
	case kit.TreeClick:
		t.toggle(i)
		t.choose(t.ends[i], false)
	case kit.TreeDouble:
		// The second click of the two unfolded or folded the row again, as
		// in the webview: a double click is the GET it asks for.
		t.toggle(i)
		u.operate(t.ends[i], opGet)
	case kit.TreeMenu:
		t.menuFor = t.ends[i]
		t.menu.Open(u.th)
	}
}

func (u *ui) treeKey(gtx C, name key.Name) {
	t := &u.mib
	if len(t.rows) == 0 {
		return
	}
	i := t.rowOf(t.sel)
	to := func(j int) {
		j = max(0, min(j, len(t.rows)-1))
		t.choose(t.ends[j], false)
		t.reveal = true
	}
	switch name {
	case key.NameDownArrow:
		to(i + 1)
	case key.NameUpArrow:
		to(max(i-1, 0))
	case key.NameHome:
		to(0)
	case key.NameEnd:
		to(len(t.rows) - 1)
	case key.NameRightArrow:
		if i < 0 || !t.rows[i].Branch {
			return
		}
		if !t.rows[i].Open {
			t.unfold(t.starts[i])
			t.dirty = true
		} else {
			to(i + 1)
		}
	case key.NameLeftArrow:
		if i < 0 {
			return
		}
		if t.rows[i].Open && t.rows[i].Branch {
			delete(t.open, t.starts[i].Oid)
			t.dirty = true
		} else if p := t.parent[t.starts[i]]; p != nil {
			t.choose(p, true)
		}
	case key.NameReturn, key.NameEnter:
		if i >= 0 {
			t.toggle(i)
		}
	case "/":
		gtx.Execute(key.FocusCmd{Tag: &t.search})
	case "?":
		t.help = !t.help
	}
}
