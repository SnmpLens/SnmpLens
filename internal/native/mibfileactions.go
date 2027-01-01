package native

import (
	"cmp"
	"image"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
)

// What the MIB editor's file list does besides opening a file: its context
// menu (mibfilemenu.go decides what it offers), the dialogs it opens and the
// actions themselves — mibeditor/FileActions.svelte. internal/app/mibfiles.go
// does the writing.

// fileActionSource is what the file list's actions ask besides the editor's
// own calls.
type fileActionSource interface {
	GetPersistentMibDirectory() string
	OpenFolder(path string) error
	MibDiagnose(name string) mib.LoadDiagnosis
	MibDependencyGraph() ([]mib.GraphNode, error)
	MibEditorRevealFile(name string) error
	MibEditorDuplicateFile(name, newName string) error
	MibEditorDeleteFiles(names []string) ([]string, error)
	MibEditorBackups(name string) ([]app.MibBackup, error)
	MibEditorDeletedFiles() ([]app.MibBackup, error)
	MibEditorReadBackup(id string) (string, error)
	MibEditorRestoreDeleted(id string) (string, error)
	MibEditorBundledContent(name string) (string, error)
	MibEditorModuleRoot(module string) string
	MibEditorExportWithDependencies(names []string) (app.MibExportResult, error)
	// MibFilesOff and RenameMibFile are the settings' half, which the
	// webview's mibPathsStore keeps.
	MibFilesOff() map[string]bool
	RenameMibFile(from, to string) error
	SwitchMibFiles(list []app.MibSwitch) ([]string, error)
}

// fileActions is the list's selection, its menu and its dialogs.
type fileActions struct {
	// selected are the files selected, in the order shown; anchor is the
	// one a Shift-click ranges from.
	selected []string
	anchor   string
	// off are the files the settings switched off; mibDir is the folder
	// the settings key them under.
	off    map[string]bool
	mibDir string

	menu      kit.Menu
	menuItems []fileEntry
	menuNames []string
	// drawn are the files whose row was drawn in the last frame, in the
	// order shown: there is nothing to read from the thousands of others.
	drawn []string
	// rowTags take a right-click on a row; listTag one on the list itself.
	rowTags map[string]*fileRowTag
	listTag int
	// listAt is where the list is in the window, known once the pointer
	// has been over it, and rowHeight a row's: a menu opened from the
	// keyboard opens under the row, as ContextMenu.svelte opens it.
	listAt    image.Point
	listKnown bool
	rowHeight int

	// toCopy is what copyText leaves for the next frame: the text and
	// what it is called.
	toCopy *[2]string

	naming    *nameDialog
	backups   *backupsDialog
	diff      *diffDialog
	deps      *depsDialog
	diagnosis *fileDiagnosis
}

type fileRowTag struct{ name string }

// nameDialog is NameDialog.svelte: a rename or a duplicate.
type nameDialog struct {
	duplicate  bool
	name       string
	field      widget.Editor
	err        string
	busy       bool
	focused    bool
	dlg        kit.Dialog
	ok, cancel widget.Clickable
}

// backupsDialog is BackupsDialog.svelte: the copies of one file, or the
// files deleted.
type backupsDialog struct {
	name             string
	deleted, loading bool
	copies           []app.MibBackup
	compare, restore []widget.Clickable
	list             widget.List
	dlg              kit.Dialog
	close            widget.Clickable
}

// diffDialog is DiffDialog.svelte.
type diffDialog struct {
	title, left, right string
	d                  lineDiff
	rows               []lineRow
	list               widget.List
	dlg                kit.Dialog
	close              widget.Clickable
}

// depsDialog is DepsDialog.svelte: what a module imports, or what imports it.
type depsDialog struct {
	module, mode     string
	loading          bool
	nodes            []mib.GraphNode
	tree             []depItem
	direct, indirect []string
	opens            map[string]*widget.Clickable
	list             widget.List
	dlg              kit.Dialog
	close            widget.Clickable
}

type fileDiagnosis struct {
	name   string
	result *mib.LoadDiagnosis
	view   diagnosisView
	dlg    kit.Dialog
	close  widget.Clickable
}

func (fa *fileActions) start() {
	fa.rowTags = map[string]*fileRowTag{}
	fa.off = map[string]bool{}
}

func (fa *fileActions) rowTag(name string) *fileRowTag {
	t, ok := fa.rowTags[name]
	if !ok {
		t = &fileRowTag{name: name}
		fa.rowTags[name] = t
	}
	return t
}

func (fa *fileActions) isEnabled(name string) bool { return !fa.off[name] }

// refreshSwitches reads which files load at start again, off the window's
// goroutine.
func (u *ui) refreshSwitches() {
	src := u.app
	go func() {
		dir, off := src.GetPersistentMibDirectory(), src.MibFilesOff()
		u.m.post(func() {
			u.editor.fa.mibDir, u.editor.fa.off = dir, off
		})
	}()
}

// updateFileRows reads the list's clicks, its right-clicks and its keys: a
// click opens a file and selects it alone, Ctrl or Cmd adds it to the
// selection or takes it out, Shift selects the range; F2 renames, Delete
// deletes, Shift+F10 opens the menu.
func (u *ui) updateFileRows(gtx C) {
	e := &u.editor
	fa := &e.fa
	shown := func() []string {
		verdicts, _ := e.verdicts()
		var names []string
		for _, f := range shownFiles(e.files, e.filter.Text(), e.onlyProblems, verdicts) {
			names = append(names, f.Name)
		}
		return names
	}
	for _, name := range fa.drawn {
		c := clickOf(e.fileRows, name)
		for {
			click, ok := c.Update(gtx)
			if !ok {
				break
			}
			// The row keeps the keyboard, as the webview's button does:
			// F2 and Delete are about it.
			gtx.Execute(key.FocusCmd{Tag: c})
			toggle, rng := click.Modifiers.Contain(key.ModShortcut), click.Modifiers.Contain(key.ModShift)
			fa.selected, fa.anchor = selectFiles(fa.selected, fa.anchor, name, shown(), toggle, rng)
			if !toggle && !rng && (e.src == nil || e.openName() != name) {
				e.keepListFocus = true
				u.editorOpen(name)
			}
		}
		for {
			ev, ok := fa.rowKey(gtx, c)
			if !ok {
				break
			}
			if k, ok := ev.(key.Event); ok && k.State == key.Press {
				switch k.Name {
				case key.NameF2:
					u.fileAction("rename", []string{name})
				case key.NameDeleteForward:
					u.fileAction("delete", fa.namesFor(name))
				default:
					u.openFileMenu(fa.namesFor(name))
					if at, ok := fa.rowAt(name, shown(), e.fileList.Position, gtx.Dp(24)); ok {
						fa.menu.OpenAt(at)
					}
				}
			}
		}
	}
	rowMenu := false
	for _, name := range fa.drawn {
		for {
			ev, ok := fa.rowPress(gtx, name)
			if !ok {
				break
			}
			if p, ok := ev.(pointer.Event); ok && p.Buttons == pointer.ButtonSecondary {
				rowMenu = true
				u.openFileMenu(fa.namesFor(name))
			}
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &fa.listTag, Kinds: pointer.Press | pointer.Move | pointer.Enter})
		if !ok {
			break
		}
		p, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		fa.listAt, fa.listKnown = u.th.Origin(p.Position.Round()), true
		// A right-click on a row reaches the list too: the row's is the
		// menu.
		if p.Kind == pointer.Press && p.Buttons == pointer.ButtonSecondary && !rowMenu {
			fa.menuNames, fa.menuItems = nil, u.fileEntries(listMenu())
			fa.menu.Open(u.th)
		}
	}
}

// rowKey and rowPress are the next key pressed on a file's row, and the next
// press of the pointer there.
func (fa *fileActions) rowKey(gtx C, c *widget.Clickable) (event.Event, bool) {
	return gtx.Event(
		key.Filter{Focus: c, Name: key.NameF2},
		key.Filter{Focus: c, Name: key.NameDeleteForward},
		key.Filter{Focus: c, Name: key.NameF10, Required: key.ModShift},
	)
}

func (fa *fileActions) rowPress(gtx C, name string) (event.Event, bool) {
	return gtx.Event(pointer.Filter{Target: fa.rowTag(name), Kinds: pointer.Press})
}

// namesFor is FileList's: a menu on a selected file is about the selection,
// on any other about that file, which it selects.
func (fa *fileActions) namesFor(name string) []string {
	if slices.Contains(fa.selected, name) {
		return slices.Clone(fa.selected)
	}
	fa.selected, fa.anchor = []string{name}, name
	return []string{name}
}

// rowAt is where a menu about a row opens from the keyboard: under it, a
// little in, once the list knows where it is.
func (fa *fileActions) rowAt(name string, shown []string, pos layout.Position, in int) (image.Point, bool) {
	i := slices.Index(shown, name)
	if !fa.listKnown || fa.rowHeight == 0 || i < pos.First {
		return image.Point{}, false
	}
	y := (i-pos.First+1)*fa.rowHeight - pos.Offset
	return fa.listAt.Add(image.Pt(in, y)), true
}

func (u *ui) openFileMenu(names []string) {
	e := &u.editor
	fa := &e.fa
	verdicts, _ := e.verdicts()
	items := u.fileEntries(fileMenu(names, e.files, fa.isEnabled, verdicts))
	if len(items) == 0 {
		return
	}
	fa.menuNames, fa.menuItems = names, items
	fa.menu.Open(u.th)
}

// fileEntries are those of a menu that whoever is here may choose.
func (u *ui) fileEntries(items []fileEntry) []fileEntry {
	if u.mibsBarred() != "" {
		return withoutChanges(items)
	}
	return items
}

// fileMenuItems are the entries in the window's language.
func (u *ui) fileMenuItems(entries []fileEntry) []kit.MenuItem {
	out := make([]kit.MenuItem, len(entries))
	for i, e := range entries {
		if e.line {
			out[i] = kit.MenuItem{Line: true}
			continue
		}
		hint := e.hint
		if hint == "Del" {
			hint = u.tr.T("mibEditor.fileMenu.delKey")
		}
		why := ""
		if e.reason != "" {
			why = u.tr.T(e.reason)
		}
		out[i] = kit.MenuItem{Label: u.tr.T(e.key, e.args...), Icon: e.icon, Off: e.off, Hint: hint, Why: why}
	}
	return out
}

func (u *ui) fileSay(m message, state kit.State) { u.m.tell(m, state) }

func (u *ui) fileFail(err error) {
	if err != nil {
		u.failed(err)
	}
}

func (u *ui) fileOf(name string) (mib.FileInfo, bool) {
	for _, f := range u.editor.files {
		if f.Name == name {
			return f, true
		}
	}
	return mib.FileInfo{}, false
}

// filesChanged is the panel's filesChanged: the folder listed again, the
// switches read again and the MIBs rebuilt.
func (u *ui) filesChanged() {
	u.refreshSwitches()
	u.editorReload()
}

// fileAction is run: what F2, Delete and the menu all come through.
func (u *ui) fileAction(action string, names []string) {
	if len(names) == 0 && action != "restoreDeleted" && action != "openFolder" && action != "refresh" {
		return
	}
	if why := u.mibsBarred(); why != "" && changesFiles[action] {
		u.m.tell(message{text: why}, kit.StateWarn)
		return
	}
	e := &u.editor
	fa := &e.fa
	src := u.app
	name := ""
	if len(names) > 0 {
		name = names[0]
	}
	f, _ := u.fileOf(name)
	switch action {
	case "copyName":
		label := u.tr.T("mibEditor.fileActions.nameLabel")
		if len(names) > 1 {
			label = u.tr.T("mibEditor.fileActions.namesLabel", "count", len(names))
		}
		u.copyText(strings.Join(names, "\n"), label)
	case "copyPath":
		u.copyText(filepath.Join(fa.mibDir, name), u.tr.T("mibEditor.fileActions.pathLabel"))
	case "copyModule":
		u.copyText(f.Module, u.tr.T("mibEditor.fileActions.moduleLabel"))
	case "reveal":
		go func() { u.fileFailLater(src.MibEditorRevealFile(name)) }()
	case "rename":
		if f.Bundled {
			return
		}
		u.askName(false, name, name)
	case "renameToModule":
		u.renameFile(name, nameForModule(f.Module, name), nil)
	case "duplicate":
		taken := make([]string, len(e.files))
		for i, f := range e.files {
			taken[i] = f.Name
		}
		u.askName(true, name, copyNameFor(name, taken))
	case "delete":
		var deletable []string
		for _, n := range names {
			if f, ok := u.fileOf(n); ok && !f.Bundled {
				deletable = append(deletable, n)
			}
		}
		if len(deletable) > 0 {
			q := editorQuestion{
				title: u.tr.T("mibEditor.fileActions.deleteTitle", "count", len(deletable)),
				text:  u.tr.T("mibEditor.fileActions.deleteText", "names", strings.Join(deletable, ", ")),
				yes:   u.tr.T("mibEditor.fileActions.deleteConfirm"), danger: true,
				then: func() { u.deleteFiles(deletable) },
			}
			if u.team.now.Joined {
				q.text = u.tr.T("native.files.deleteText", "names", strings.Join(deletable, ", "))
			}
			u.ask(q)
		}
	case "compareBundled":
		go func() {
			shipped, err := src.MibEditorBundledContent(name)
			u.m.post(func() {
				if err != nil {
					u.fileFail(err)
					return
				}
				u.compareWith(name, shipped, u.tr.T("mibEditor.fileActions.shipped"))
			})
		}()
	case "restoreBundled":
		u.restoreBundledFile(name)
	case "backups":
		u.showBackups(name, false)
	case "enable", "disable":
		on := action == "enable"
		list := make([]app.MibSwitch, len(names))
		for i, n := range names {
			list[i] = app.MibSwitch{Folder: fa.mibDir, File: n, On: on}
		}
		u.switchEditorFiles(list, nil)
	case "useThisVersion":
		var list []app.MibSwitch
		for _, o := range e.files {
			if o.Name != name && strings.EqualFold(o.Module, f.Module) {
				list = append(list, app.MibSwitch{Folder: fa.mibDir, File: o.Name})
			}
		}
		list = append(list, app.MibSwitch{Folder: fa.mibDir, File: name, On: true})
		u.switchEditorFiles(list, &message{key: "mibEditor.fileActions.versionChosen", args: []any{"name", name, "module", cmp.Or(f.Module, name)}})
	case "diagnose":
		d := &fileDiagnosis{name: name}
		fa.diagnosis = d
		go func() {
			res := src.MibDiagnose(name)
			u.m.post(func() { d.result = &res })
		}()
	case "showInTree":
		module := f.Module
		go func() {
			root := ""
			if module != "" {
				root = src.MibEditorModuleRoot(module)
			}
			u.m.post(func() { u.showRootInTree(cmp.Or(module, name), root) })
		}()
	case "imports", "importers":
		d := &depsDialog{module: cmp.Or(f.Module, name), mode: action, loading: true, opens: map[string]*widget.Clickable{}}
		d.list.Axis = layout.Vertical
		fa.deps = d
		go func() {
			nodes, err := src.MibDependencyGraph()
			u.m.post(func() {
				d.loading = false
				if err != nil {
					u.fileFail(err)
					return
				}
				d.nodes = nodes
				if d.mode == "imports" {
					d.tree = importTree(nodes, d.module)
				} else {
					d.direct, d.indirect = importersOf(nodes, d.module)
				}
			})
		}()
	case "export":
		list := slices.Clone(names)
		go func() {
			r, err := src.MibEditorExportWithDependencies(list)
			u.m.post(func() {
				switch {
				case err != nil:
					u.fileFail(err)
				case r.Path == "": // cancelled
				default:
					u.fileSay(message{key: "mibEditor.fileActions.exported", args: []any{"count", len(r.Files), "path", r.Path}}, kit.StateGood)
					if len(r.Missing) > 0 {
						u.fileSay(message{key: "mibEditor.fileActions.exportMissing", args: []any{"modules", strings.Join(r.Missing, ", ")}}, kit.StateWarn)
					}
				}
			})
		}()
	case "copyProblems":
		u.copyProblemsOf(name)
	case "openAndFix":
		u.openAndFix(name)
	case "restoreDeleted":
		u.showBackups("", true)
	case "openFolder":
		dir := fa.mibDir
		go func() { u.fileFailLater(src.OpenFolder(dir)) }()
	case "refresh":
		u.editorRefreshFiles()
		u.refreshSwitches()
	}
}

// fileFailLater says an error found off the window's goroutine.
func (u *ui) fileFailLater(err error) {
	if err != nil {
		u.failed(err)
	}
}

// copyText copies text at the editor's next frame, as copyToClipboard does:
// an action decided outside a frame has no context to write the clipboard
// with.
func (u *ui) copyText(text, label string) {
	u.editor.fa.toCopy = &[2]string{text, label}
	u.m.invalidate()
}

func (u *ui) askName(duplicate bool, name, value string) {
	d := &nameDialog{duplicate: duplicate, name: name}
	d.field.SingleLine, d.field.Submit = true, true
	d.field.SetText(value)
	// The name without its extension is what is chosen, as NameDialog
	// selects it.
	end := len([]rune(value))
	if dot := strings.LastIndex(value, "."); dot > 0 && !duplicate {
		end = len([]rune(value[:dot]))
	}
	d.field.SetCaret(end, 0)
	u.editor.fa.naming = d
}

// submitName is submitName: the rename or the duplicate, the dialog kept
// open with the error when Go refuses.
func (u *ui) submitName() {
	d := u.editor.fa.naming
	if d == nil || d.busy {
		return
	}
	value := strings.TrimSpace(d.field.Text())
	if value == "" {
		return
	}
	d.busy, d.err = true, ""
	failed := func(err error) {
		d.busy, d.err = false, u.reason(err)
	}
	if !d.duplicate {
		u.renameFile(d.name, value, failed)
		return
	}
	src := u.app
	name := d.name
	go func() {
		err := src.MibEditorDuplicateFile(name, value)
		u.m.post(func() {
			if err != nil {
				failed(err)
				return
			}
			u.editor.fa.naming = nil
			u.fileSay(message{key: "mibEditor.fileActions.duplicated", args: []any{"name", name, "copy", value}}, kit.StateGood)
			u.filesChanged()
		})
	}()
}

// renameFile is renameFile: the unsaved buffer written to its draft first,
// so that the rename carries it and the file reopened recovers it.
func (u *ui) renameFile(from, to string, failed func(error)) {
	if to == "" || to == from {
		u.editor.fa.naming = nil
		return
	}
	e := &u.editor
	wasOpen := e.src != nil && !e.src.External && e.src.Name == from
	draft, keep := "", false
	if wasOpen && e.dirty() {
		draft, keep = e.buffer, true
		e.drafting = false
		e.draftGen++
	}
	src := u.app
	go func() {
		if keep {
			if err := src.MibEditorSaveDraft(from, draft); err != nil {
				u.fileFailLater(err)
			}
		}
		err := src.RenameMibFile(from, to)
		u.m.post(func() {
			if err != nil {
				if failed != nil {
					failed(err)
				} else {
					u.fileFail(err)
				}
				return
			}
			e.fa.naming = nil
			if wasOpen {
				u.editorRead(strings.TrimSpace(to), nil)
			}
			u.fileSay(message{key: "mibEditor.fileActions.renamed", args: []any{"from", from, "to", strings.TrimSpace(to)}}, kit.StateGood)
			u.filesChanged()
		})
	}()
}

// deleteFiles is doDelete: what went and what was refused both said.
func (u *ui) deleteFiles(names []string) {
	src := u.app
	go func() {
		moved, err := src.MibEditorDeleteFiles(names)
		u.m.post(func() {
			u.fileFail(err)
			e := &u.editor
			if e.src != nil && !e.src.External && slices.Contains(moved, e.src.Name) {
				u.editorClose()
			}
			if len(moved) > 0 {
				said := message{key: "mibEditor.fileActions.deleted", args: []any{"count", len(moved)}}
				if u.team.now.Joined {
					said.key = "native.files.deleted"
				}
				u.fileSay(said, kit.StateGood)
				u.filesChanged()
			}
		})
	}()
}

// editorClose is mibEditorStore.close: nothing open, nothing drafted.
func (u *ui) editorClose() {
	e := &u.editor
	e.token++
	e.draftGen++
	e.drafting = false
	e.src, e.buffer, e.an, e.checking = nil, "", mib.Analysis{}, false
	e.afterLayout = nil
	if e.surface != nil {
		e.surface.setText("", u.th)
		e.surface.setDiagnostics(nil, u.th.C)
	}
}

// currentText is what a file reads as now: the buffer for the file open,
// what is on disk for any other.
func (u *ui) currentText(name string, then func(text string)) {
	e := &u.editor
	if e.src != nil && !e.src.External && e.src.Name == name {
		then(e.buffer)
		return
	}
	src := u.app
	go func() {
		s, err := src.MibEditorRead(name)
		u.m.post(func() {
			if err != nil {
				u.fileFail(err)
				return
			}
			then(s.Content)
		})
	}()
}

func (u *ui) compareWith(name, other, otherLabel string) {
	e := &u.editor
	open := e.src != nil && !e.src.External && e.src.Name == name
	u.currentText(name, func(now string) {
		right := u.tr.T("mibEditor.fileActions.onDisk", "name", name)
		if open {
			right = u.tr.T("mibEditor.fileActions.inEditor", "name", name)
		}
		d := &diffDialog{
			title: u.tr.T("mibEditor.fileActions.compareTitle", "name", name),
			left:  otherLabel, right: right,
			d: diffLines(other, now, diffMaxEdits),
		}
		d.rows = hunks(d.d.rows, diffContext)
		d.list.Axis = layout.Vertical
		e.fa.diff = d
	})
}

func (u *ui) restoreBundledFile(name string) {
	e := &u.editor
	if e.src != nil && !e.src.External && e.src.Name == name {
		u.editorRestoreBundled()
		return
	}
	u.ask(editorQuestion{
		title: u.tr.T("mibEditor.restore"), text: u.tr.T("mibEditor.restoreConfirm", "name", name),
		yes: u.tr.T("mibEditor.restore"), danger: true,
		then: func() {
			src := u.app
			go func() {
				_, err := src.MibEditorRestoreBundled(name)
				u.m.post(func() {
					if err != nil {
						u.fileFail(err)
						return
					}
					u.fileSay(message{key: "mibEditor.fileActions.restoredBundled", args: []any{"name", name}}, kit.StateGood)
					u.filesChanged()
				})
			}()
		},
	})
}

func (u *ui) showBackups(name string, deleted bool) {
	d := &backupsDialog{name: name, deleted: deleted, loading: true}
	d.list.Axis = layout.Vertical
	u.editor.fa.backups = d
	src := u.app
	go func() {
		var copies []app.MibBackup
		var err error
		if deleted {
			copies, err = src.MibEditorDeletedFiles()
		} else {
			copies, err = src.MibEditorBackups(name)
		}
		u.m.post(func() {
			d.loading = false
			if err != nil {
				u.fileFail(err)
				return
			}
			d.copies = copies
		})
	}()
}

// backupWhen is when: the day and the time a copy was made.
func (u *ui) backupWhen(iso string) string {
	t, err := time.Parse(time.RFC3339Nano, iso)
	if err != nil {
		return iso
	}
	return localDate(u.tr.Locale(), t.Local()) + " " + t.Local().Format("15:04:05")
}

func (u *ui) compareBackup(c app.MibBackup) {
	name := u.editor.fa.backups.name
	src := u.app
	go func() {
		text, err := src.MibEditorReadBackup(c.ID)
		u.m.post(func() {
			if err != nil {
				u.fileFail(err)
				return
			}
			u.compareWith(name, text, u.tr.T("mibEditor.fileActions.copyOf", "date", u.backupWhen(c.SavedAt)))
		})
	}()
}

// restoreBackup is restoreBackup: a copy of a file goes into the editor, to
// be looked at and saved; a deleted file goes back into the folder, under
// the name it had.
func (u *ui) restoreBackup(c app.MibBackup) {
	e := &u.editor
	d := e.fa.backups
	src := u.app
	if d.deleted {
		go func() {
			name, err := src.MibEditorRestoreDeleted(c.ID)
			u.m.post(func() {
				if err != nil {
					u.fileFail(err)
					return
				}
				e.fa.backups = nil
				u.fileSay(message{key: "mibEditor.fileActions.restoredDeleted", args: []any{"name", name}}, kit.StateGood)
				u.filesChanged()
			})
		}()
		return
	}
	go func() {
		text, err := src.MibEditorReadBackup(c.ID)
		u.m.post(func() {
			if err != nil {
				u.fileFail(err)
				return
			}
			e.fa.backups = nil
			into := func() {
				u.editorFix(text, message{key: "mibEditor.fileActions.backupRestored", args: []any{"date", u.backupWhen(c.SavedAt)}})
			}
			if e.src != nil && !e.src.External && e.src.Name == d.name {
				into()
				return
			}
			u.editorConfirmDiscard(func() { u.editorRead(d.name, into) })
		})
	}()
}

// switchEditorFiles writes whether files load at start, then lists and rebuilds.
func (u *ui) switchEditorFiles(list []app.MibSwitch, said *message) {
	src := u.app
	go func() {
		_, err := src.SwitchMibFiles(list)
		u.m.post(func() {
			if err != nil {
				u.fileFail(err)
				return
			}
			if said != nil {
				u.fileSay(*said, kit.StateGood)
			}
			u.filesChanged()
		})
	}()
}

// showRootInTree is showInTree: the module's place in the MIB tree, chosen
// and unfolded, the panel opened if it was folded.
func (u *ui) showRootInTree(module, root string) {
	if root == "" {
		u.m.tell(message{key: "mibEditor.fileActions.notInTree", args: []any{"module", module}}, kit.StateWarn)
		return
	}
	n := u.mib.byOID[root]
	if n == nil {
		u.m.tell(message{key: "mib.nodeNotFound", args: []any{"name", module}}, kit.StateBad)
		return
	}
	u.revealNode(u.mib.inModule(module, n))
}

// revealNode chooses a node in the MIB tree, unfolded, the panel opened if it
// was folded.
func (u *ui) revealNode(n *mib.Node) {
	u.mib.choose(n, true)
	p := &u.panel
	switch p.view(p.class) {
	case panelHidden:
		p.drawer = true
	case panelRail:
		open := true
		p.open = &open
	}
}

func (u *ui) copyProblemsOf(name string) {
	e := &u.editor
	muted := map[string]bool{}
	for _, c := range e.muted {
		muted[c] = true
	}
	say := func(diags []mib.Diagnostic) {
		list := sortProblems(withoutMuted(diags, muted), "severity", false)
		if len(list) == 0 {
			u.fileSay(message{key: "mibEditor.fileActions.noProblems", args: []any{"name", name}}, kit.StateValue)
			return
		}
		label := u.tr.T("mibEditor.problemTable.copiedLabel", "count", len(list))
		u.copyText(problemsText(name, label, list, u.severityWord), label)
	}
	if e.src != nil && !e.src.External && e.src.Name == name {
		say(e.an.Diagnostics)
		return
	}
	src := u.app
	go func() {
		s, err := src.MibEditorRead(name)
		u.m.post(func() {
			if err != nil {
				u.fileFail(err)
				return
			}
			say(s.Diagnostics)
		})
	}()
}

// openAndFix is openAndFix: everything the editor can fix written into the
// buffer as one edit to be reviewed and saved — the lenient reading's
// repairs, then each quick fix of a rule not muted.
func (u *ui) openAndFix(name string) {
	e := &u.editor
	fix := func() {
		before := e.buffer
		muted := slices.Clone(e.muted)
		src := u.app
		go func() {
			text, count := before, 0
			if r := src.MibEditorRepair(text); r.Content != "" {
				text, count = r.Content, count+len(r.Fixes)
			}
			for _, code := range fixableRules {
				if slices.Contains(muted, code) {
					continue
				}
				if q := src.MibEditorQuickFix(text, code, nil); q.Content != "" {
					text, count = q.Content, count+len(q.Fixed)
				}
			}
			u.m.post(func() {
				said := message{key: "mibEditor.fileActions.fixedAll", args: []any{"count", count, "name", name}}
				if e.buffer != before || text == before {
					u.fileSay(said, kit.StateValue)
					return
				}
				u.editorFix(text, said)
			})
		}()
	}
	if e.src != nil && !e.src.External && e.src.Name == name {
		fix()
		return
	}
	u.editorConfirmDiscard(func() { u.editorRead(name, fix) })
}

// escapeFileActions closes what the file list opened, the top first.
func (u *ui) escapeFileActions() bool {
	fa := &u.editor.fa
	switch {
	case fa.naming != nil:
		fa.naming = nil
	case fa.diff != nil:
		fa.diff = nil
	case fa.backups != nil:
		fa.backups = nil
	case fa.deps != nil:
		fa.deps = nil
	case fa.diagnosis != nil:
		fa.diagnosis = nil
	default:
		return false
	}
	return true
}

// fileActionsOpen says whether a dialog of the list is on screen.
func (fa *fileActions) dialogOpen() bool {
	return fa.naming != nil || fa.diff != nil || fa.backups != nil || fa.deps != nil || fa.diagnosis != nil
}
