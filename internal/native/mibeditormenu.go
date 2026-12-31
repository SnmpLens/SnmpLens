package native

import (
	"image"
	"strings"

	"gioui.org/op"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
)

// The MIB editor's context menu (smimenu.go): opened by a right-click in the
// text or Shift+F10, about the word where it was opened, and F12 on its own.

// textMenuState is the open menu and what it is about.
type textMenuState struct {
	menu    kit.Menu
	at      int
	entries []textEntry
	word    string
	here    *mib.OutlineItem
	in      string
	oid     string
	node    *mib.Node
}

// textTarget is what the editor knows of the word at an offset of the text.
func (u *ui) textTarget(at int) (word string, here *mib.OutlineItem, in, oid string, node *mib.Node) {
	e := &u.editor
	text := []rune(e.surface.text())
	from, to := smiWordAt(text, at)
	if from < 0 {
		return "", nil, "", "", nil
	}
	word = string(text[from:to])
	module := moduleOf(e.surface.text())
	here, in = definitionOf(word, module, e.an.Outline, e.catalogue, e.files)
	if sy := symbolNamed(e.catalogue, word, module); sy != nil && sy.Oid != "" {
		oid = sy.Oid
		node = u.mib.byOID[oid]
	}
	return word, here, in, oid, node
}

// updateTextMenu reads the menu's keys before the file list and the surface
// do: Return would open the file under the list's row, or break the line
// under the caret.
func (u *ui) updateTextMenu(gtx C) {
	if t := &u.editor.textMenu; t.menu.IsOpen() {
		t.menu.Update(gtx, u.textMenuItems(t.entries))
	}
}

// askedOfText opens the menu, or goes to a definition, as the surface's keys
// and its right-click asked.
func (u *ui) askedOfText() {
	e := &u.editor
	s := e.surface
	if s.wantDefinition {
		s.wantDefinition = false
		start, _ := s.ed.Selection()
		word, here, in, _, _ := u.textTarget(start)
		u.goToDefinition(word, here, in)
	}
	if !s.wantMenu {
		return
	}
	s.wantMenu = false
	t := &e.textMenu
	t.word, t.here, t.in, t.oid, t.node = u.textTarget(s.menuAt)
	about := textAbout{
		undo: s.canUndo(), redo: s.canRedo(),
		canFix: s.hover.actions.canFix, canMute: s.hover.actions.canMute,
		word: t.word, here: t.here != nil, in: t.in, oid: t.oid,
		highlight: t.word != "" && nameRune([]rune(t.word)[0]) && !isDigits(t.word),
	}
	t.at, about.ask = s.menuAt, u.m.assist.found
	about.diags = diagsAt(s.text(), s.menuAt, s.diags)
	if n := t.node; n != nil {
		about.inTree, about.get, about.walk = true, canGet(n.MibType), offersWalk(n.MibType)
	}
	t.entries = textMenu(about)
	switch {
	case s.pressed || !s.hover.known:
		t.menu.Open(u.th)
	default:
		t.menu.OpenAt(s.hover.origin.Add(s.caretBox()).Add(image.Pt(0, 2)))
	}
}

func isDigits(s string) bool {
	return strings.Trim(s, "0123456789") == ""
}

// diagsAt are the problems whose underline holds the offset, advice too: it
// is drawn with no underline, and an unused import is fixed from its name.
func diagsAt(text string, at int, diags []mib.Diagnostic) []mib.Diagnostic {
	marked := make([]mib.Diagnostic, len(diags))
	for i, d := range diags {
		marked[i] = d
		if d.Severity == "info" {
			marked[i].Severity = "advice"
		}
	}
	var out []mib.Diagnostic
	for _, sp := range underlineSpans(text, marked) {
		if sp.from <= at && at <= sp.to {
			out = append(out, diags[sp.diag])
		}
	}
	return out
}

// moduleOf is the module a text declares: its first word that is not in a
// comment.
func moduleOf(text string) string {
	for line := range strings.Lines(text) {
		if i := strings.Index(line, "--"); i >= 0 {
			line = line[:i]
		}
		if f := strings.Fields(line); len(f) > 0 {
			return f[0]
		}
	}
	return ""
}

// textMenuItems are the entries in the window's language.
func (u *ui) textMenuItems(entries []textEntry) []kit.MenuItem {
	out := make([]kit.MenuItem, len(entries))
	for i, en := range entries {
		if en.line {
			out[i] = kit.MenuItem{Line: true}
			continue
		}
		out[i] = kit.MenuItem{Label: u.tr.T(en.key, en.args...), Icon: en.icon, Hint: en.hint, Off: en.off}
	}
	return out
}

// textMenuOverlay draws the open menu over the window and does what was
// chosen.
func (u *ui) textMenuOverlay(gtx C) {
	t := &u.editor.textMenu
	u.th.Menu(&t.menu, u.textMenuItems(t.entries)).Layout(gtx)
	if i, ok := t.menu.Chosen(); ok && i < len(t.entries) {
		u.textMenuAct(gtx, t.entries[i])
	}
}

// textMenuAct does an entry of the menu. The keyboard goes back to the text,
// where the menu took it from.
func (u *ui) textMenuAct(gtx C, en textEntry) {
	e := &u.editor
	s := e.surface
	t := &e.textMenu
	if e.src == nil {
		return
	}
	e.focus = true
	changed := false
	switch en.action {
	case "fix":
		u.editorQuickFix(en.code, []string{en.symbol})
	case "ask":
		// The question is where the keyboard goes.
		e.focus = false
		u.askAboutMib(t.word, t.at, diagsAt(s.text(), t.at, s.diags))
	case "mute":
		u.muteRule(en.code)
	case "definition":
		u.goToDefinition(t.word, t.here, t.in)
	case "copyOid":
		u.copy(gtx, t.oid, "mib.oidCopied")
	case "showInTree":
		if t.node != nil {
			u.revealNode(t.node)
		}
	case "get", "walk":
		// The Operations tab opens on the request: the keyboard is its.
		e.focus = false
		if t.node != nil {
			a := actGet
			if en.action == "walk" {
				a = actWalk
			}
			u.act(gtx, a, t.node)
		}
	case "highlight":
		n := s.highlight(t.word, u.th.C)
		u.m.tell(message{key: "mibEditor.textMenu.highlighted", args: []any{"count", n, "name", t.word}}, kit.StateValue)
	case "undo":
		changed = s.undo()
	case "redo":
		changed = s.redo()
	case "cut":
		changed = s.copyText(gtx, true)
	case "copy":
		s.copyText(gtx, false)
	case "paste":
		s.paste(gtx)
	case "selectAll":
		s.selectAll()
	case "comment":
		changed = s.toggleComment()
	case "find":
		s.wantFind = true
	case "goToLine":
		s.wantGoto = true
	}
	if changed {
		s.hover.hide()
		s.colour()
		s.unmark()
		u.editorChanged()
	}
	// What was asked of the editor is read by its next frame.
	gtx.Execute(op.InvalidateCmd{})
}

// goToDefinition puts the caret on where a word is defined: in the file, or
// in the file of the module that defines it, opened once the file open may go.
func (u *ui) goToDefinition(word string, here *mib.OutlineItem, in string) {
	if word == "" {
		return
	}
	if here != nil {
		u.editorJump(here.Line, here.Column)
		return
	}
	if in == "" {
		u.m.tell(message{key: "mibEditor.textMenu.noDefinition", args: []any{"name", word}}, kit.StateWarn)
		return
	}
	jump := func() {
		e := &u.editor
		for _, d := range e.an.Outline {
			if d.Name == word {
				line, col := d.Line, d.Column
				e.afterLayout = append(e.afterLayout, func() { u.editorJump(line, col) })
				return
			}
		}
	}
	open := func(file string) {
		u.editorConfirmDiscard(func() { u.editorRead(file, jump) })
	}
	for _, f := range u.editor.files {
		if f.Module == in {
			open(f.Name)
			return
		}
	}
	// Not in the MIB folder: a folder of the settings may hold it, and the
	// Library knows which file of the library is the module.
	src := u.app
	go func() {
		page, err := src.MibLibrarySearch(app.MibLibraryQuery{Text: in}, src.MibSources())
		file := ""
		if err == nil {
			for _, r := range page.Rows {
				if r.Module == in && r.File != "" {
					file = r.File
					break
				}
			}
		}
		u.m.post(func() {
			switch {
			case file != "":
				open(file)
			case mib.EngineCarries(in):
				u.m.tell(message{key: "mibEditor.textMenu.builtIn", args: []any{"name", word, "module", in}}, kit.StateValue)
			default:
				u.m.tell(message{key: "mibEditor.textMenu.noFile", args: []any{"name", word, "module", in}}, kit.StateWarn)
			}
		})
	}()
}
