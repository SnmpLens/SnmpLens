package native

import (
	"io"
	"runtime"
	"slices"
	"strings"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"

	"SnmpLens/pkg/mib"
)

// focusText gives the text the keyboard, as a click into it does.
func (s *shell) focusText(e *mibEditor) {
	if !s.gtx.Focused(e.surface.ed) {
		s.gtx.Execute(key.FocusCmd{Tag: e.surface.ed})
		s.frame()
	}
}

// textMenuAt opens the text's menu from the keyboard at a line and a column.
func (s *shell) textMenuAt(e *mibEditor, line, col int) {
	s.t.Helper()
	s.focusText(e)
	e.surface.jumpTo(line, col)
	s.frame()
	s.press(key.NameF10, key.ModShift)
	if !e.textMenu.menu.IsOpen() {
		s.t.Fatalf("Shift+F10 at %d:%d opened no menu", line, col)
	}
}

// chooseText chooses an entry of the open menu with the arrows and Return.
func (s *shell) chooseText(e *mibEditor, action string) {
	s.t.Helper()
	steps := 0
	for _, en := range e.textMenu.entries {
		if en.line || en.off {
			continue
		}
		steps++
		if en.action != action {
			continue
		}
		for range steps {
			s.press(key.NameDownArrow, 0)
		}
		s.press(key.NameReturn, 0)
		s.frame()
		if e.textMenu.menu.IsOpen() {
			s.t.Fatalf("%s chosen, the menu is still open", action)
		}
		return
	}
	s.t.Fatalf("the menu offers no %s: %v", action, actions(e.textMenu.entries))
}

// The menu's editing: Shift+F10 opens it at the caret, its keys are the
// menu's while it is open, and what it does is one undoable edit each.
func TestTheTextMenuEdits(t *testing.T) {
	s, e := editorShell(t)
	s.openFile(e, "ACME-MIB")
	s.textMenuAt(e, 3, 12)
	if e.textMenu.word != "Integerr32" {
		t.Errorf("the menu is about %q", e.textMenu.word)
	}
	want := []string{"highlight", "|", "undo(off)", "redo(off)", "|", "cut", "copy", "paste", "selectAll", "|", "comment", "find", "goToLine"}
	if got := actions(e.textMenu.entries); !slices.Equal(got, want) {
		t.Errorf("on a misspelt type: %v", got)
	}
	// Down and Return were the menu's: the caret did not move, the text did
	// not break.
	s.chooseText(e, "comment")
	if !strings.Contains(e.buffer, "\n    -- SYNTAX Integerr32\n") || !e.dirty() {
		t.Fatalf("commented: %q", e.buffer)
	}
	s.press("/", key.ModShortcut)
	if e.buffer != acmeMib {
		t.Fatalf("Ctrl+/ again: %q", e.buffer)
	}

	// Copy with nothing selected copies the line, as Ctrl+C does.
	s.textMenuAt(e, 3, 12)
	s.chooseText(e, "copy")
	// On Windows as the system writes it, as gvcode's Ctrl+C does.
	line := "    SYNTAX Integerr32\n"
	if runtime.GOOS == "windows" {
		line = "    SYNTAX Integerr32\r\n"
	}
	if _, got, ok := s.r.WriteClipboard(); !ok || string(got) != line {
		t.Errorf("copied %q", got)
	}
	// Paste asks the clipboard, and gvcode writes what it answers.
	s.textMenuAt(e, 3, 12)
	s.chooseText(e, "paste")
	s.r.Queue(transfer.DataEvent{Type: "application/text", Open: func() io.ReadCloser { return io.NopCloser(strings.NewReader("X")) }})
	s.frame()
	if !strings.Contains(e.buffer, "SYNTAX XIntegerr32") {
		t.Fatalf("pasted: %q", e.buffer)
	}
	s.textMenuAt(e, 1, 1)
	s.chooseText(e, "undo")
	if e.buffer != acmeMib {
		t.Fatalf("undone: %q", e.buffer)
	}
	s.textMenuAt(e, 1, 1)
	s.chooseText(e, "selectAll")
	if from, to := e.surface.ed.Selection(); min(from, to) != 0 || max(from, to) != len([]rune(acmeMib)) {
		t.Errorf("select all selected %d-%d", from, to)
	}
	s.press(key.NameF10, key.ModShift)
	if !e.textMenu.menu.IsOpen() {
		t.Fatal("Shift+F10 over a selection opened no menu")
	}
	s.press(key.NameEscape, 0)
	if e.textMenu.menu.IsOpen() {
		t.Error("Escape left the menu open")
	}
}

// textPoint is where an offset of the text is drawn in the window, found by
// passing the pointer over the editor until the surface has seen it.
func (s *shell) textPoint(e *mibEditor, off int) f32.Point {
	s.t.Helper()
	h := &e.surface.hover
	for x := 200; !h.known && x < s.size.X; x += 20 {
		s.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(float32(x), 300)})
		s.frame()
	}
	if !h.known {
		s.t.Fatal("the pointer crossed no text")
	}
	at := e.surface.ed.TextView().RuneCoords(off)
	return f32.Pt(float32(h.origin.X+e.surface.ed.GutterWidth())+at.X+3, float32(h.origin.Y)+at.Y-4)
}

// A right-click opens the menu about the word it pressed on, with the caret
// put there; highlighting marks the word wherever it is written, until
// Escape.
func TestARightClickOpensTheMenuOnAWord(t *testing.T) {
	s, e := editorShell(t)
	s.app.edMu.Lock()
	s.app.edFiles["ACME-MIB"] = "ACME-MIB DEFINITIONS ::= BEGIN\nacmeTemp OBJECT-TYPE\n    INDEX { acmeTemp }\nEND\n"
	s.app.edMu.Unlock()
	s.openFile(e, "ACME-MIB")
	at := s.textPoint(e, 33)
	s.r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: at},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at},
	)
	s.frame()
	s.frame()
	if !e.textMenu.menu.IsOpen() || e.textMenu.word != "acmeTemp" {
		t.Fatalf("a right-click opened %v about %q", e.textMenu.menu.IsOpen(), e.textMenu.word)
	}
	if start, _ := e.surface.ed.Selection(); start < 31 || start > 39 {
		t.Errorf("the caret is at %d, not in the word pressed on", start)
	}
	if e.textMenu.entries[0].action != "definition" || e.textMenu.here == nil {
		t.Errorf("the definition here is not offered first: %v", actions(e.textMenu.entries))
	}
	s.chooseText(e, "highlight")
	said := s.settle("the count", func() bool { return e.surface.occurrence == "acmeTemp" })
	s.frame()
	if !slices.Contains(s.said, "2 places hold acmeTemp") {
		t.Errorf("said %v", append(said, s.said...))
	}
	s.press(key.NameEscape, 0)
	if e.surface.occurrence != "" {
		t.Error("Escape left the highlight")
	}
}

// What the loaded MIBs know of a name: its OID copied, its node in the tree,
// a GET of it; and F12 goes to the file of the module that defines a name.
func TestTheTextMenuKnowsWhatTheMibsSayOfAName(t *testing.T) {
	s, e := editorShell(t)
	s.u.m.post(func() { s.u.mib.load(mib.MibLoadResponse{Tree: testTree()}) })
	s.frame()
	user := "USER-MIB DEFINITIONS ::= BEGIN\nIMPORTS sysDescr FROM SNMPv2-MIB\n        acmeTemp FROM ACME-MIB;\nEND\n"
	s.app.edMu.Lock()
	s.app.edFiles["USER-MIB"] = user
	s.app.edMu.Unlock()
	s.u.editorOpen("USER-MIB")
	s.settle("USER-MIB open", func() bool { return e.src != nil && e.src.Name == "USER-MIB" })
	s.settle("the catalogue", func() bool { return len(e.catalogue.Symbols) > 0 })
	s.frame()

	s.textMenuAt(e, 2, 12)
	want := []string{"definition", "copyOid", "showInTree", "get", "walk", "highlight"}
	if got := actions(e.textMenu.entries); !slices.Equal(got[:len(want)], want) {
		t.Fatalf("on sysDescr: %v", got)
	}
	if d := e.textMenu.entries[0]; d.key != "mibEditor.textMenu.goToDefinitionIn" || d.args[1] != "SNMPv2-MIB" {
		t.Errorf("the definition: %+v", d)
	}
	s.chooseText(e, "copyOid")
	if _, got, ok := s.r.WriteClipboard(); !ok || string(got) != "1.3.6.1.2.1.1.1" {
		t.Errorf("copied %q", got)
	}
	s.textMenuAt(e, 2, 12)
	s.chooseText(e, "showInTree")
	if s.u.mib.sel == nil || s.u.mib.sel.Name != "sysDescr" {
		t.Errorf("the tree chose %v", s.u.mib.sel)
	}
	s.textMenuAt(e, 2, 12)
	s.chooseText(e, "get")
	if tabs[s.u.tab.Selected].id != tabOperations || s.u.ops.tab.Selected != opGet {
		t.Fatalf("GET opened tab %d", s.u.tab.Selected)
	}
	s.u.tab.Selected = indexOf(tabMIB)
	s.frame()

	// F12 on a name nothing defines says so; on a module's name, opens it.
	s.focusText(e)
	e.surface.jumpTo(1, 3)
	s.frame()
	s.press(key.NameF12, 0)
	s.settle("the editor's answer", func() bool {
		return slices.Contains(s.said, "Neither this file nor the loaded MIBs define USER-MIB.") || e.src.Name != "USER-MIB"
	})
	if e.src.Name != "USER-MIB" {
		t.Fatalf("F12 on the file's own module opened %s", e.src.Name)
	}
	e.surface.jumpTo(3, 11)
	s.frame()
	s.press(key.NameF12, 0)
	s.settle("ACME-MIB open on acmeTemp", func() bool {
		if e.src == nil || e.src.Name != "ACME-MIB" {
			return false
		}
		start, _ := e.surface.ed.Selection()
		return start == 31
	})
}

// A right-click past the end of a line, where most of a line's width is,
// puts the caret at that line's end and scrolls nothing: gvcode says no rune
// is there, and the caret used to go to the end of the file, the view with it.
func TestARightClickPastALinesEndStaysOnThatLine(t *testing.T) {
	s, e := editorShell(t)
	long := "ACME-MIB DEFINITIONS ::= BEGIN\nacmeTemp OBJECT-TYPE\n" + strings.Repeat("-- filler\n", 200) + "END\n"
	s.app.edMu.Lock()
	s.app.edFiles["ACME-MIB"] = long
	s.app.edMu.Unlock()
	s.openFile(e, "ACME-MIB")
	scroll := e.surface.ed.TextView().ScrollOff()
	at := s.textPoint(e, 39) // the end of acmeTemp OBJECT-TYPE's first word
	at.X += 400
	s.r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: at},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at},
	)
	s.frame()
	s.frame()
	if !e.textMenu.menu.IsOpen() {
		t.Fatal("a right-click past a line's end opened no menu")
	}
	if start, end := e.surface.ed.Selection(); start != 51 || end != 51 {
		t.Errorf("the caret went to %d-%d, not the end of line 2 (51)", start, end)
	}
	if got := e.surface.ed.TextView().ScrollOff(); got != scroll {
		t.Errorf("the view scrolled from %v to %v", scroll, got)
	}

	// Inside the selection, the selection stays: the menu is about it.
	s.press(key.NameEscape, 0)
	e.surface.ed.TextView().SetCaret(39, 31)
	at = s.textPoint(e, 34)
	s.r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: at},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at},
	)
	s.frame()
	s.frame()
	if start, end := e.surface.ed.Selection(); start != 39 || end != 31 || !e.textMenu.menu.IsOpen() {
		t.Errorf("a right-click in the selection left %d-%d, the menu open %v", start, end, e.textMenu.menu.IsOpen())
	}
}
