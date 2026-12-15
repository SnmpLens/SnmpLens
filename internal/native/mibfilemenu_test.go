package native

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/i18n"
	"SnmpLens/pkg/mib"
)

// The cases of tests/filemenu.test.mjs, diff.test.mjs and mibgraph.test.mjs,
// held against the ports.

var menuFiles = []mib.FileInfo{
	{Name: "IF-MIB", Module: "IF-MIB", Bundled: true, Modified: true},
	{Name: "SNMPv2-SMI", Module: "SNMPv2-SMI", Bundled: true},
	{Name: "vendor.txt", Module: "EXAMPLE-VENDOR-MIB"},
	{Name: "vendor-2.txt", Module: "EXAMPLE-VENDOR-MIB"},
	{Name: "loose.mib"},
}

func menuOf(names ...string) []fileEntry {
	verdicts := map[string]fileVerdict{
		"vendor.txt": {level: "warning", loaded: true},
		"IF-MIB":     {level: "ok", loaded: true},
		"SNMPv2-SMI": {level: "failed", loaded: true},
	}
	return fileMenu(names, menuFiles, func(n string) bool { return n != "vendor-2.txt" }, verdicts)
}

func menuActions(m []fileEntry) []string {
	var out []string
	for _, e := range m {
		if e.line {
			out = append(out, "---")
		} else {
			out = append(out, e.action)
		}
	}
	return out
}

func menuEntry(m []fileEntry, action string) *fileEntry {
	for i := range m {
		if m[i].action == action {
			return &m[i]
		}
	}
	return nil
}

func TestTheFileMenuIsTheWebviews(t *testing.T) {
	m := menuOf("vendor.txt")
	for _, a := range []string{"copyName", "copyPath", "copyModule", "reveal", "rename", "renameToModule", "duplicate", "delete",
		"backups", "disable", "useThisVersion", "diagnose", "showInTree", "imports", "importers", "export",
		"copyProblems", "openAndFix"} {
		if menuEntry(m, a) == nil {
			t.Errorf("a vendor file does not offer %s", a)
		}
	}
	if menuEntry(m, "restoreBundled") != nil || menuEntry(m, "compareBundled") != nil {
		t.Error("a vendor file offers what a standard MIB is offered")
	}
	if e := menuEntry(m, "useThisVersion"); fmt.Sprint(e.args) != "[count 1]" {
		t.Errorf("use this version: %v", e.args)
	}
	if menuEntry(m, "rename").off || menuEntry(m, "delete").off {
		t.Error("rename or delete refused")
	}
	if menuEntry(m, "rename").hint != "F2" || menuEntry(m, "delete").hint != "Del" {
		t.Error("the shortcuts are not shown")
	}

	std := menuOf("IF-MIB")
	if menuEntry(std, "compareBundled") == nil || menuEntry(std, "restoreBundled") == nil {
		t.Error("a modified standard MIB cannot be compared or restored")
	}
	if r := menuEntry(std, "rename"); !r.off || r.reason != "mibEditor.fileMenu.bundledKeepsName" {
		t.Errorf("rename: %+v", r)
	}
	if d := menuEntry(std, "delete"); !d.off || d.reason != "mibEditor.fileMenu.bundledStays" {
		t.Errorf("delete: %+v", d)
	}
	if menuEntry(std, "renameToModule") != nil || menuEntry(std, "copyModule") != nil {
		t.Error("a file named after its module is offered to be")
	}
	smi := menuOf("SNMPv2-SMI")
	if menuEntry(smi, "restoreBundled") != nil {
		t.Error("an unmodified standard MIB is offered a restore")
	}
	if s := menuEntry(smi, "showInTree"); !s.off || s.reason != "mibEditor.fileMenu.notInTree" {
		t.Errorf("a failed module in the tree: %+v", s)
	}

	off := menuOf("vendor-2.txt")
	if menuEntry(off, "enable") == nil || menuEntry(off, "disable") != nil || !menuEntry(off, "showInTree").off {
		t.Errorf("a disabled file: %v", menuActions(off))
	}
	loose := menuOf("loose.mib")
	for _, a := range []string{"useThisVersion", "showInTree", "copyModule", "renameToModule"} {
		if menuEntry(loose, a) != nil {
			t.Errorf("a file declaring no module offers %s", a)
		}
	}

	several := menuOf("IF-MIB", "vendor.txt", "vendor-2.txt")
	got := slices.DeleteFunc(menuActions(several), func(a string) bool { return a == "---" })
	if strings.Join(got, ",") != "copyName,enable,disable,export,delete" {
		t.Errorf("several: %v", got)
	}
	if fmt.Sprint(menuEntry(several, "delete").args) != "[count 2]" {
		t.Errorf("the delete counts %v", menuEntry(several, "delete").args)
	}
	if !menuEntry(menuOf("IF-MIB", "SNMPv2-SMI"), "delete").off {
		t.Error("standard MIBs alone can be deleted")
	}
	if menuEntry(menuOf("IF-MIB", "vendor.txt"), "enable") != nil {
		t.Error("all enabled, and enable offered")
	}

	for _, names := range [][]string{{"vendor.txt"}, {"IF-MIB"}, {"loose.mib"}, {"IF-MIB", "vendor.txt"}} {
		a := menuActions(menuOf(names...))
		if a[0] == "---" || a[len(a)-1] == "---" || strings.Contains(strings.Join(a, ","), "---,---") {
			t.Errorf("%v: %v", names, a)
		}
	}
	if len(menuOf()) != 0 || len(menuOf("gone.txt")) != 0 {
		t.Error("nothing selected, and something offered")
	}
	if strings.Join(menuActions(listMenu()), ",") != "restoreDeleted,openFolder,refresh" {
		t.Errorf("the list: %v", menuActions(listMenu()))
	}
}

// Every entry, every reason, is a key en.json has: they are written whole,
// which the key test reads only for the entries.
func TestEveryFileMenuWordIsTranslated(t *testing.T) {
	en, err := i18n.Load(os.DirFS(filepath.Join("..", "..", "frontend", "src", "i18n")), "en")
	if err != nil {
		t.Fatal(err)
	}
	for _, names := range [][]string{{"vendor.txt"}, {"IF-MIB"}, {"SNMPv2-SMI"}, {"vendor-2.txt"}, {"IF-MIB", "vendor.txt", "vendor-2.txt"}, {"IF-MIB", "SNMPv2-SMI"}} {
		for _, e := range append(menuOf(names...), listMenu()...) {
			for _, k := range []string{e.key, e.reason} {
				if k != "" && !en.Has(k) {
					t.Errorf("%q is not in en.json", k)
				}
			}
		}
	}
}

func TestTheFileSelectionIsTheWebviews(t *testing.T) {
	shown := []string{"a", "b", "c", "d", "e"}
	join := func(s []string, _ string) string { return strings.Join(s, ",") }
	if got := join(selectFiles([]string{"a", "b"}, "a", "c", shown, false, false)); got != "c" {
		t.Errorf("a click: %s", got)
	}
	if got := join(selectFiles([]string{"a"}, "a", "c", shown, true, false)); got != "a,c" {
		t.Errorf("Ctrl adds: %s", got)
	}
	if got := join(selectFiles([]string{"a", "c"}, "a", "c", shown, true, false)); got != "a" {
		t.Errorf("Ctrl removes: %s", got)
	}
	sel, anchor := selectFiles([]string{"d"}, "d", "b", shown, false, true)
	if strings.Join(sel, ",") != "b,c,d" || anchor != "d" {
		t.Errorf("Shift: %v from %s", sel, anchor)
	}
	if got := join(selectFiles(nil, "", "b", shown, false, true)); got != "b" {
		t.Errorf("Shift with no anchor: %s", got)
	}

	if got := copyNameFor("vendor.txt", nil); got != "vendor copy.txt" {
		t.Error(got)
	}
	if got := copyNameFor("IF-MIB", nil); got != "IF-MIB copy" {
		t.Error(got)
	}
	if got := copyNameFor("IF-MIB", []string{"IF-MIB copy", "IF-MIB copy 2"}); got != "IF-MIB copy 3" {
		t.Error(got)
	}
	if got := copyNameFor("SNMP.FRAMEWORK-MIB-LONGNAME", nil); got != "SNMP.FRAMEWORK-MIB-LONGNAME copy" {
		t.Error(got)
	}
	if got := nameForModule("EXAMPLE-MIB", "vendor.TXT"); got != "EXAMPLE-MIB.TXT" {
		t.Error(got)
	}
	if got := nameForModule("EXAMPLE-MIB", "vendor.asn1"); got != "EXAMPLE-MIB" {
		t.Error(got)
	}
}

// rebuilds is diff.test.mjs's: the rows give both texts back, each numbered
// in order.
func rebuilds(before, after string, d lineDiff) bool {
	var old, neu []string
	for _, r := range d.rows {
		if r.kind != "add" {
			if r.a != len(old)+1 {
				return false
			}
			old = append(old, r.text)
		}
		if r.kind != "del" {
			if r.b != len(neu)+1 {
				return false
			}
			neu = append(neu, r.text)
		}
	}
	return strings.Join(old, "\n") == strings.TrimSuffix(before, "\n") && strings.Join(neu, "\n") == strings.TrimSuffix(after, "\n")
}

func TestTheDiffIsTheWebviews(t *testing.T) {
	base := strings.Join([]string{"A-MIB DEFINITIONS ::= BEGIN", "IMPORTS x FROM Y;", "a OBJECT IDENTIFIER ::= { x 1 }",
		"b OBJECT IDENTIFIER ::= { x 2 }", "c OBJECT IDENTIFIER ::= { x 3 }", "END"}, "\n") + "\n"
	d := diffLines(base, base, diffMaxEdits)
	if d.added+d.removed != 0 || len(hunks(d.rows, diffContext)) != 0 {
		t.Error("identical texts differ")
	}

	after := strings.Replace(base, "{ x 2 }", "{ x 20 }", 1)
	d = diffLines(base, after, diffMaxEdits)
	if d.removed != 1 || d.added != 1 || !rebuilds(base, after, d) {
		t.Errorf("one line changed: %d/%d", d.removed, d.added)
	}
	for _, r := range d.rows {
		if (r.kind == "del" && r.a != 4) || (r.kind == "add" && r.b != 4) {
			t.Errorf("at %+v", r)
		}
	}

	after = strings.Replace(strings.Replace(base, "IMPORTS x FROM Y;\n", "IMPORTS x FROM Y;\n-- a comment\n-- and another\n", 1),
		"c OBJECT IDENTIFIER ::= { x 3 }\n", "", 1)
	d = diffLines(base, after, diffMaxEdits)
	if d.added != 2 || d.removed != 1 || !rebuilds(base, after, d) {
		t.Errorf("insertions and a deletion: %d/%d", d.removed, d.added)
	}

	if diffLines("", "a\nb\n", diffMaxEdits).added != 2 || diffLines("a\nb\n", "", diffMaxEdits).removed != 2 {
		t.Error("from or to nothing")
	}
	if diffLines("a\r\nb\r\n", "a\nb\n", diffMaxEdits).added != 0 || diffLines("a\nb", "a\nb\n", diffMaxEdits).added != 0 {
		t.Error("line ends")
	}

	var lines, changed []string
	for i := range 40 {
		lines = append(lines, fmt.Sprintf("line %d", i+1))
		changed = append(changed, lines[i])
	}
	changed[19] = "changed"
	h := hunks(diffLines(strings.Join(lines, "\n"), strings.Join(changed, "\n"), diffMaxEdits).rows, diffContext)
	shown, skips := 0, []int{}
	for _, r := range h {
		if r.kind == "skip" {
			skips = append(skips, r.count)
		} else {
			shown++
		}
	}
	if shown != 8 || fmt.Sprint(skips) != "[16 17]" {
		t.Errorf("context: %d shown, %v folded", shown, skips)
	}

	var x, y []string
	for i := range 50 {
		x, y = append(x, fmt.Sprintf("x%d", i)), append(y, fmt.Sprintf("y%d", i))
	}
	if !diffLines(strings.Join(x, "\n"), strings.Join(y, "\n"), 20).tooDifferent {
		t.Error("too different is computed")
	}
	if d := diffLines(strings.Join(x, "\n"), strings.Join(y, "\n"), diffMaxEdits); d.tooDifferent || !rebuilds(strings.Join(x, "\n"), strings.Join(y, "\n"), d) {
		t.Error("within the bound")
	}

	seed := 7
	rnd := func() float64 {
		seed = (seed*1103515245 + 12345) & 0x7fffffff
		return float64(seed) / 0x7fffffff
	}
	for range 200 {
		var a, b []string
		for range int(rnd() * 30) {
			a = append(a, fmt.Sprintf("l%d", int(rnd()*6)))
		}
		for _, l := range a {
			if rnd() > 0.2 {
				b = append(b, l)
				if rnd() > 0.8 {
					b = append(b, fmt.Sprintf("n%d", int(rnd()*6)))
				}
			}
		}
		d := diffLines(strings.Join(a, "\n"), strings.Join(b, "\n"), diffMaxEdits)
		if !rebuilds(strings.Join(a, "\n"), strings.Join(b, "\n"), d) || d.added+d.removed > len(a)+len(b) {
			t.Fatalf("%v to %v", a, b)
		}
	}
}

func TestTheDependencyListsAreTheWebviews(t *testing.T) {
	node := func(module string, imports ...string) mib.GraphNode {
		return mib.GraphNode{Module: module, File: module, Present: true, Loaded: true, Imports: imports}
	}
	nodes := []mib.GraphNode{
		node("ACME-POE-MIB", "ACME-SMI", "SNMPv2-TC", "IF-MIB"),
		node("ACME-SMI", "SNMPv2-SMI"),
		node("SNMPv2-TC", "SNMPv2-SMI"),
		node("IF-MIB", "SNMPv2-SMI", "SNMPv2-TC", "GONE-MIB"),
		node("SNMPv2-SMI"),
		{Module: "RFC1155-SMI", BuiltIn: true, Loaded: true},
	}
	by := map[string][]string{}
	for _, n := range nodes {
		for _, m := range n.Imports {
			by[m] = append(by[m], n.Module)
		}
	}
	for i := range nodes {
		nodes[i].ImportedBy = by[nodes[i].Module]
	}

	var got []string
	for _, it := range importTree(nodes, "ACME-POE-MIB") {
		mark := ""
		switch {
		case it.repeated:
			mark = "+"
		case it.status == diagMissing:
			mark = "?"
		}
		got = append(got, fmt.Sprintf("%d%s%s", it.depth, it.module, mark))
	}
	want := "1ACME-SMI 2SNMPv2-SMI 1SNMPv2-TC 2SNMPv2-SMI+ 1IF-MIB 2SNMPv2-SMI+ 2SNMPv2-TC+ 2GONE-MIB?"
	if strings.Join(got, " ") != want {
		t.Errorf("the tree:\n%s\nwant\n%s", strings.Join(got, " "), want)
	}

	cyclic := []mib.GraphNode{node("A-MIB", "B-MIB"), node("B-MIB", "C-MIB"), node("C-MIB", "A-MIB")}
	flat := importTree(cyclic, "A-MIB")
	if len(flat) != 3 || flat[2].module != "A-MIB" || !flat[2].cycle {
		t.Errorf("a cycle: %+v", flat)
	}

	direct, indirect := importersOf(nodes, "SNMPv2-SMI")
	if strings.Join(direct, ",") != "ACME-SMI,IF-MIB,SNMPv2-TC" || strings.Join(indirect, ",") != "ACME-POE-MIB" {
		t.Errorf("importers: %v then %v", direct, indirect)
	}
	if depFile(nodes, "GONE-MIB") != "" || depFile(nodes, "IF-MIB") != "IF-MIB" {
		t.Error("the files")
	}
}

// focusRow gives a file of the list the keyboard, as a click leaves it.
func (s *shell) focusRow(e *mibEditor, name string) {
	s.gtx.Execute(key.FocusCmd{Tag: clickOf(e.fileRows, name)})
	s.frame()
}

// chooseFromMenu presses Down until the menu's hot item is the one asked
// for, then Return.
func (s *shell) chooseFromMenu(e *mibEditor, action string) {
	s.t.Helper()
	at := slices.IndexFunc(e.fa.menuItems, func(f fileEntry) bool { return f.action == action })
	if at < 0 || e.fa.menuItems[at].off {
		s.t.Fatalf("the menu offers no %s: %+v", action, e.fa.menuItems)
	}
	for range len(e.fa.menuItems) {
		if e.fa.menu.Hot() == at {
			break
		}
		s.press(key.NameDownArrow, 0)
	}
	s.press(key.NameReturn, 0)
	s.frame()
}

// The list's keys are FileList's: F2 renames the file that has the keyboard,
// Shift+F10 opens its menu, Delete deletes the selection after asking; a
// renamed file keeps its draft and stays open, a deleted one closes, and
// "Restore a deleted file" brings it back.
func TestTheFileListRenamesDeletesAndRestores(t *testing.T) {
	s, e := editorShell(t)
	s.openFile(e, "ACME-MIB")
	s.typeText(e, "-- mine\n")
	if !e.dirty() {
		t.Fatal("typing changed nothing")
	}

	s.focusRow(e, "ACME-MIB")
	s.press(key.NameF2, 0)
	d := e.fa.naming
	if d == nil || d.duplicate || d.field.Text() != "ACME-MIB" {
		t.Fatalf("F2 opened %+v", d)
	}
	// A name that is taken is refused where it was typed.
	d.field.SetText("OTHER-MIB")
	s.u.submitName()
	s.settle("the refusal", func() bool { return d.err != "" })
	if e.fa.naming != d || !strings.Contains(d.err, "already exists") {
		t.Fatalf("a taken name: dialog %v, error %q", e.fa.naming != nil, d.err)
	}
	d.field.SetText("ACME-NEW-MIB")
	s.u.submitName()
	s.settle("the renamed file open", func() bool { return e.src != nil && e.src.Name == "ACME-NEW-MIB" })
	if e.fa.naming != nil {
		t.Error("the dialog stayed open after the rename")
	}
	if _, ok := s.app.draft("ACME-NEW-MIB"); !ok || !strings.Contains(e.buffer, "-- mine") {
		t.Errorf("the unsaved change did not follow the rename: buffer %q", e.buffer)
	}

	// Shift+F10 is the row's menu; Delete asks first.
	s.settle("the list", func() bool {
		return slices.ContainsFunc(e.files, func(f mib.FileInfo) bool { return f.Name == "ACME-NEW-MIB" })
	})
	s.focusRow(e, "ACME-NEW-MIB")
	s.press(key.NameF10, key.ModShift)
	if !e.fa.menu.IsOpen() || !slices.Equal(e.fa.menuNames, []string{"ACME-NEW-MIB"}) {
		t.Fatalf("Shift+F10 opened %v for %v", e.fa.menu.IsOpen(), e.fa.menuNames)
	}
	s.press(key.NameEscape, 0)
	if e.fa.menu.IsOpen() {
		t.Fatal("Escape left the menu open")
	}
	s.focusRow(e, "ACME-NEW-MIB")
	s.press(key.NameDeleteForward, 0)
	if e.asking == nil || !e.asking.danger {
		t.Fatalf("Delete asked %+v", e.asking)
	}
	s.push(&e.askYes)
	s.settle("the file gone", func() bool { return e.src == nil && len(e.files) == 1 })
	if s.app.edDeleted["ACME-NEW-MIB.1.deleted"] != "ACME-NEW-MIB" {
		t.Errorf("deleted: %v", s.app.edDeleted)
	}

	s.u.fileAction("restoreDeleted", nil)
	b := e.fa.backups
	s.settle("the deleted files", func() bool { return b != nil && !b.loading })
	if len(b.copies) != 1 || b.copies[0].Name != "ACME-NEW-MIB" {
		t.Fatalf("deleted files listed: %+v", b.copies)
	}
	s.frame()
	s.push(&b.restore[0])
	s.settle("the file back", func() bool { return len(e.files) == 2 })
	if e.fa.backups != nil {
		t.Error("the dialog stayed open after the restore")
	}
}

// Ctrl selects several files, Shift a range; a menu on the selection is
// about all of it, and switching them off writes the settings' flags.
func TestTheFileListSelectsSeveral(t *testing.T) {
	s, e := editorShell(t)
	s.app.edMu.Lock()
	s.app.edFiles["THIRD-MIB"] = "THIRD-MIB DEFINITIONS ::= BEGIN\nEND\n"
	s.app.edMu.Unlock()
	s.u.fileAction("refresh", nil)
	s.settle("three files", func() bool { return len(e.files) == 3 })
	shown := []string{"ACME-MIB", "OTHER-MIB", "THIRD-MIB"}
	fa := &e.fa
	fa.selected, fa.anchor = selectFiles(nil, "", "ACME-MIB", shown, false, false)
	fa.selected, fa.anchor = selectFiles(fa.selected, fa.anchor, "THIRD-MIB", shown, false, true)
	if !slices.Equal(fa.selected, shown) {
		t.Fatalf("Shift selected %v", fa.selected)
	}
	if got := fa.namesFor("OTHER-MIB"); !slices.Equal(got, shown) {
		t.Errorf("a menu on a selected file is about %v", got)
	}
	s.u.openFileMenu(fa.namesFor("OTHER-MIB"))
	if !fa.menu.IsOpen() {
		t.Fatal("no menu on the selection")
	}
	s.chooseFromMenu(e, "disable")
	switched := func() bool {
		s.app.modMu.Lock()
		defer s.app.modMu.Unlock()
		return len(s.app.switches) == 3
	}
	s.settle("the switches", switched)
	for _, sw := range s.app.switches {
		if sw.On || sw.Folder != "/mibs" {
			t.Errorf("switched %+v", sw)
		}
	}
	// A menu on a file outside the selection selects it alone.
	if got := fa.namesFor("NONE"); !slices.Equal(got, []string{"NONE"}) || !slices.Equal(fa.selected, []string{"NONE"}) {
		t.Errorf("outside the selection: %v, selected %v", got, fa.selected)
	}
}

// Comparing with the copy the release shipped, the copies of a file and its
// imports are dialogs over the list; Escape closes the one on top.
func TestTheFileListsDialogs(t *testing.T) {
	s, e := editorShell(t)
	s.app.edMu.Lock()
	s.app.edFiles["SNMPv2-TC"] = "SNMPv2-TC DEFINITIONS ::= BEGIN\nchanged\nEND\n"
	s.app.edCopies["ACME-MIB"] = []app.MibBackup{{ID: "ACME-MIB.20261215.bak", Name: "ACME-MIB", SavedAt: "2026-12-15T09:00:00Z", Size: 900}}
	s.app.copyText["ACME-MIB.20261215.bak"] = "ACME-MIB DEFINITIONS ::= BEGIN\nEND\n"
	s.app.libGraph = []mib.GraphNode{
		{Module: "ACME-MIB", File: "ACME-MIB", Imports: []string{"SNMPv2-SMI", "LOST-MIB"}, Present: true, Loaded: true},
		{Module: "SNMPv2-SMI", BuiltIn: true, Loaded: true},
		{Module: "LOST-MIB"},
	}
	s.app.edMu.Unlock()
	s.u.fileAction("refresh", nil)
	s.settle("the bundled file", func() bool { return len(e.files) == 3 })

	s.u.fileAction("compareBundled", []string{"SNMPv2-TC"})
	s.settle("the comparison", func() bool { return e.fa.diff != nil })
	if d := e.fa.diff.d; d.added != 3 || d.removed != 1 {
		t.Errorf("BUNDLED against the file: +%d −%d", d.added, d.removed)
	}
	s.frame()
	s.press(key.NameEscape, 0)
	if e.fa.diff != nil {
		t.Fatal("Escape left the comparison open")
	}

	s.u.fileAction("backups", []string{"ACME-MIB"})
	b := e.fa.backups
	s.settle("the copies", func() bool { return !b.loading })
	if len(b.copies) != 1 {
		t.Fatalf("copies: %+v", b.copies)
	}
	s.frame()
	// Restoring a copy writes it into the buffer, to be saved.
	s.push(&b.restore[0])
	s.settle("the copy in the editor", func() bool {
		return e.src != nil && e.src.Name == "ACME-MIB" && e.buffer == "ACME-MIB DEFINITIONS ::= BEGIN\nEND\n"
	})
	if !e.dirty() {
		t.Error("a restored copy was saved, not left to be saved")
	}

	s.u.fileAction("imports", []string{"ACME-MIB"})
	deps := e.fa.deps
	s.settle("the imports", func() bool { return !deps.loading })
	if len(deps.tree) != 2 || deps.tree[1].module != "LOST-MIB" || deps.tree[1].status != diagMissing {
		t.Errorf("imports: %+v", deps.tree)
	}
	s.frame()
	s.press(key.NameEscape, 0)
	if e.fa.deps != nil {
		t.Error("Escape left the imports open")
	}
	s.u.fileAction("diagnose", []string{"ACME-MIB"})
	s.settle("the diagnosis", func() bool { return e.fa.diagnosis != nil && e.fa.diagnosis.result != nil })
	s.frame()
	s.press(key.NameEscape, 0)
	if e.fa.diagnosis != nil {
		t.Error("Escape left the diagnosis open")
	}

	// Show in the MIB tree chooses the module's place.
	s.u.m.post(func() { s.u.mib.load(mib.MibLoadResponse{Tree: testTree()}) })
	s.frame()
	s.u.fileAction("showInTree", []string{"ACME-MIB"})
	s.settle("the node chosen", func() bool { return s.u.mib.sel != nil && s.u.mib.sel.Oid == "1.3.6.1.2.1" })
}

// "Open and fix" opens the file and writes every fix into the buffer as one
// edit, saved by nobody; "Copy the name" reaches the clipboard from outside
// a frame.
func TestTheFileListOpensAndFixes(t *testing.T) {
	s, e := editorShell(t)
	s.app.edMu.Lock()
	s.app.edFiles["OTHER-MIB"] = "OTHER-MIB DEFINITIONS ::= BEGIN\nIMPORTS UNUSED FROM X;\nEND\n"
	s.app.edMu.Unlock()
	s.u.fileAction("openAndFix", []string{"OTHER-MIB"})
	s.settle("the fixes", func() bool { return e.src != nil && strings.Contains(e.buffer, "IMPORTS used") })
	if !e.dirty() || len(s.app.edSaved) != 0 {
		t.Errorf("the fixes: dirty %v, saved %v", e.dirty(), s.app.edSaved)
	}
	if e.surface.undo(); e.surface.text() != "OTHER-MIB DEFINITIONS ::= BEGIN\nIMPORTS UNUSED FROM X;\nEND\n" {
		t.Errorf("one undo left %q", e.surface.text())
	}

	s.u.fileAction("copyName", []string{"ACME-MIB", "OTHER-MIB"})
	if e.fa.toCopy == nil || e.fa.toCopy[0] != "ACME-MIB\nOTHER-MIB" {
		t.Fatalf("to copy: %v", e.fa.toCopy)
	}
	s.frame()
	if e.fa.toCopy != nil {
		t.Error("the copy was not made at the next frame")
	}

	s.u.fileAction("reveal", []string{"ACME-MIB"})
	s.settle("the file revealed", func() bool { return slices.Contains(s.app.fileActs(), "reveal ACME-MIB") })
}
