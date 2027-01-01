package native

import (
	_ "embed"
	"encoding/json"
	"log"
	"slices"
	"strings"
	"time"

	"gioui.org/gesture"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
)

// The MIB tab's Editor view, the webview's MibEditorPanel.svelte over
// stores/mibEditorStore.js: the files of the MIB folder with their verdicts,
// the file open on the surface (smisurface.go), analysed after a pause in
// typing and kept as a draft until it is saved, then the MIBs rebuilt.

// editorSource is what the editor asks: the bound methods the webview's
// panel calls, and the rebuild of the MIBs the settings keep.
type editorSource interface {
	MibEditorList() ([]mib.FileInfo, error)
	MibEditorRead(name string) (mib.Source, error)
	MibEditorReadAs(name, encoding string) (mib.Source, error)
	MibEditorReopenExternalAs(encoding string) (mib.Source, error)
	MibEditorOpenExternal() (mib.Source, error)
	MibEditorEncodings() []string
	MibEditorAnalyse(name, content string) mib.Analysis
	MibEditorSave(name, content, baseSha256 string, force bool) (mib.SaveResult, error)
	MibEditorRestoreBundled(name string) (mib.Source, error)
	MibEditorSymbols() mib.Catalogue
	MibEditorFixImports(content string) mib.ImportFix
	MibEditorQuickFix(content, code string, symbols []string) mib.QuickFixResult
	MibEditorRepair(content string) mib.RepairResult
	MibEditorSaveDraft(name, content string) error
	MibEditorReadDraft(name string) (string, error)
	MibEditorDiscardDraft(name string) error
	MibEditorSetMutedRules(codes []string) []string
	fileActionSource
	// RebuildMibs is MibEditorReload of the MIBs the settings keep.
	RebuildMibs() mib.Reloaded
}

// mutedRulesKey is stores/mutedRules.js's document: the advice the viewer
// muted, which Go must have before it judges a verdict.
const mutedRulesKey = "snmplens.mibEditor.mutedRules"

// The pauses mibEditorStore waits: the analysis once typing stops, and the
// draft written beside the file.
const (
	analyseAfter = 350 * time.Millisecond
	draftAfter   = 1200 * time.Millisecond
)

// smiSnippet is one of tokenize.js's SNIPPETS, which the window embeds as the
// webview's test holds them: smisnippets.json.
type smiSnippet struct {
	Key  string `json:"key"`
	Text string `json:"text"`
}

//go:embed smisnippets.json
var snippetsJSON []byte

var smiSnippets = func() []smiSnippet {
	var out []smiSnippet
	if err := json.Unmarshal(snippetsJSON, &out); err != nil {
		panic("native: the editor's snippets: " + err.Error())
	}
	return out
}()

// snippetText is insertSnippet's: the placeholder name, capitalised where
// the snippet wants a type.
func snippetText(s smiSnippet) string {
	return strings.NewReplacer("${Name}", "MyObject", "${name}", "myObject").Replace(s.Text)
}

// encodingLabels is ENCODING_LABELS: how an encoding is written.
var encodingLabels = map[string]string{
	"utf-8": "UTF-8", "windows-1252": "Windows-1252", "iso-8859-1": "ISO-8859-1", "iso-8859-15": "ISO-8859-15",
	"windows-1250": "Windows-1250", "windows-1251": "Windows-1251", "koi8-r": "KOI8-R", "shift_jis": "Shift_JIS",
	"euc-jp": "EUC-JP", "gbk": "GBK", "gb18030": "GB18030", "big5": "Big5", "euc-kr": "EUC-KR",
}

func encodingLabel(enc string) string {
	if l, ok := encodingLabels[enc]; ok {
		return l
	}
	return enc
}

type mibEditor struct {
	started bool
	// loadSeen is the tree's load the list was read after: a load from
	// anywhere else — Settings' Reload, the Library, a fetch — changes the
	// verdicts, and mibStatusStore asks for them again after every one.
	loadSeen int
	// listAsked numbers the lists asked for, so that only the latest is kept:
	// two may be under way, and nothing orders their answers.
	listAsked int

	files    []mib.FileInfo
	statuses []app.MibFileStatus
	judged   judgedFiles
	filter   widget.Editor
	// onlyProblems is FileList's toggle: the files with something to look at.
	onlyProblems                 bool
	onlyClick, refresh, external widget.Clickable
	fileRows                     map[string]*widget.Clickable
	fileList                     kit.Rows

	// src is the file as it was read, nil when none is open; buffer is the
	// text on the surface, an what its latest analysis found.
	src      *mib.Source
	buffer   string
	an       mib.Analysis
	checking bool
	inFlight int
	// token is openToken: a read another open overtook is dropped.
	token int
	// analyseGen and draftGen let a timer know it was overtaken; drafting is
	// whether a draft is still to be written.
	analyseGen, draftGen int
	drafting             bool
	surface              *smiSurface
	search               editorSearch
	// focus gives the surface the keyboard at the next frame: after a jump.
	focus bool

	catalogue mib.Catalogue
	encodings []string
	encoding  kit.Select
	saving    bool
	muted     []string

	undo, redo, insert, symbols, restore, revert, save widget.Clickable
	fixImports, repair                                 widget.Clickable
	snippetMenu                                        kit.Menu
	symbolsOpen                                        bool
	symbolFilter                                       widget.Editor
	symbolRows                                         map[string]*widget.Clickable
	symbolsFound                                       foundSymbols
	symbolList                                         kit.Rows

	// textMenu is the text's context menu (mibeditormenu.go).
	textMenu textMenuState

	outlineOpen   bool
	outlineHead   widget.Clickable
	outlineFilter widget.Editor
	outlineRows   map[int]*widget.Clickable
	outlineDrawn  []drawnRow[mib.OutlineItem]
	outlineList   kit.Rows

	table problemTable
	// askFile asks the assistant about the file.
	askFile    widget.Clickable
	askFileTip kit.Tip

	// fa is the file list's selection, menu and dialogs (mibfileactions.go);
	// keepListFocus leaves the keyboard on the list when a click on it
	// opens a file, as the webview's button keeps it.
	fa            fileActions
	keepListFocus bool
	// afterLayout waits for the text just opened to be laid out.
	afterLayout []func()

	// asking is a confirm() of the webview's: a question before something
	// is lost.
	asking        *editorQuestion
	askDlg        kit.Dialog
	askYes, askNo widget.Clickable
}

type editorQuestion struct {
	title, text, yes string
	// say, when there is one, is the text as it is by the time it is read.
	say      func() string
	danger   bool
	then, no func()
}

// problemTable is ProblemTable.svelte's state.
type problemTable struct {
	sortKey  string
	sortDesc bool
	hidden   map[string]bool // the severities not shown
	heads    map[string]*widget.Clickable
	sevs     map[string]*widget.Clickable
	fixAll   map[string]*widget.Clickable
	unmute   map[string]*widget.Clickable
	copy     widget.Clickable
	list     kit.Rows
	jump     []widget.Clickable
	fix      []widget.Clickable
	mute     []widget.Clickable
	// drawn are the rows of the last frame, which are all there is to read.
	drawn []drawnRow[mib.Diagnostic]

	// height is the rows' height, dragged from the grip above the table or
	// moved by the arrows, 0 until it is: problemsDefault. drawnAt is the
	// height last drawn and grab where the pointer took the grip; limit is
	// the most the editor's column allows.
	height  unit.Dp
	resize  gesture.Drag
	drawnAt int
	grab    float32
	limit   int
}

// drawnRow is what was drawn on a row of a list, by its place there.
type drawnRow[T any] struct {
	row  int
	what T
}

// dirty is isDirty: a file open whose text is not the text read.
func (e *mibEditor) dirty() bool { return e.src != nil && e.buffer != e.src.Content }

// openName is the file the verdicts name: none for a file from outside.
func (e *mibEditor) openName() string {
	if e.src == nil || e.src.External {
		return ""
	}
	return e.src.Name
}

// listed is the diagnostics once the muted rules are taken out.
func (e *mibEditor) listed() []mib.Diagnostic {
	muted := map[string]bool{}
	for _, c := range e.muted {
		muted[c] = true
	}
	return withoutMuted(e.an.Diagnostics, muted)
}

// judgedFiles is every file's verdict and how many there are at each level, kept
// with what it was worked out of: a folder has thousands, and each frame asks.
type judgedFiles struct {
	of     judgedOf
	byFile map[string]fileVerdict
	counts map[string]int
}

// judgedOf is the list Go gave, known by where it is, since another takes its
// place and nothing is written in it, and the open file as it is typed.
type judgedOf struct {
	first *app.MibFileStatus
	n     int
	open  string
	dirty bool
	live  mib.Verdict
}

// verdicts is verdictMap over what Go last said, the open file judged as it
// is typed while it has changes, and countFileVerdicts over that.
func (e *mibEditor) verdicts() (map[string]fileVerdict, map[string]int) {
	of := judgedOf{n: len(e.statuses), open: e.openName(), dirty: e.dirty()}
	if of.n > 0 {
		of.first = &e.statuses[0]
	}
	var live *mib.Verdict
	if of.dirty {
		of.live = e.an.Verdict
		live = &of.live
	}
	if e.judged.byFile == nil || e.judged.of != of {
		byFile := verdictMap(e.statuses, of.open, live)
		e.judged = judgedFiles{of, byFile, countFileVerdicts(byFile)}
	}
	return e.judged.byFile, e.judged.counts
}

// setFiles takes the folder's files. One renamed or deleted leaves the
// selection with the list, and what was done to its row is about no file.
func (e *mibEditor) setFiles(files []mib.FileInfo) {
	there := map[string]bool{}
	for _, f := range files {
		there[f.Name] = true
	}
	gone := func(name string) bool { return !there[name] }
	e.files = files
	e.fa.selected = slices.DeleteFunc(e.fa.selected, gone)
	e.fa.drawn = slices.DeleteFunc(e.fa.drawn, gone)
}

// startEditor reads what the view shows the first time it is drawn.
func (u *ui) startEditor() {
	e := &u.editor
	if e.started {
		return
	}
	e.started = true
	e.outlineOpen = true
	e.filter.SingleLine, e.outlineFilter.SingleLine, e.symbolFilter.SingleLine = true, true, true
	e.fileRows, e.symbolRows, e.outlineRows = map[string]*widget.Clickable{}, map[string]*widget.Clickable{}, map[int]*widget.Clickable{}
	e.fileList.Axis, e.outlineList.Axis, e.symbolList.Axis = layout.Vertical, layout.Vertical, layout.Vertical
	e.table = problemTable{
		sortKey: "severity", hidden: map[string]bool{},
		heads: map[string]*widget.Clickable{}, sevs: map[string]*widget.Clickable{},
		fixAll: map[string]*widget.Clickable{}, unmute: map[string]*widget.Clickable{},
	}
	e.table.list.Axis = layout.Vertical
	e.fa.start()
	if e.surface == nil {
		e.surface = u.newEditorSurface()
	}
	e.loadSeen = u.mib.loads
	u.editorRefreshFiles()
	u.refreshSwitches()
	src := u.app
	go func() {
		cat, encs := src.MibEditorSymbols(), src.MibEditorEncodings()
		u.m.post(func() {
			e.catalogue = cat
			if len(encs) > 0 {
				e.encodings = encs
			}
			u.editorEncodingShown()
		})
	}()
}

// editorRefreshFiles is refreshList: the files, and what Go says of each.
func (u *ui) editorRefreshFiles() {
	e := &u.editor
	e.listAsked++
	mine := e.listAsked
	src := u.app
	go func() {
		files, err := src.MibEditorList()
		statuses := src.MibFileStatuses()
		u.m.post(func() {
			if mine != e.listAsked {
				return
			}
			if err != nil {
				u.failed(err)
				return
			}
			e.setFiles(files)
			e.statuses = statuses
		})
	}()
}

// editorFollowLoad reads again what a load changes and the editor shows: the
// files and their verdicts, the names it completes, and the open file's
// analysis, whose imports resolve against the MIBs loaded.
func (u *ui) editorFollowLoad() {
	e := &u.editor
	e.loadSeen = u.mib.loads
	u.editorRefreshFiles()
	src := u.app
	go func() {
		cat := src.MibEditorSymbols()
		u.m.post(func() { e.catalogue = cat })
	}()
	u.editorAnalyseNow()
}

// adoptMutedRules gives Go the rules the viewer muted, before any verdict is
// judged, as mutedRules.ready does; it runs off the window's goroutine.
func (u *ui) adoptMutedRules(doc string) {
	var list []string
	if doc != "" {
		if err := json.Unmarshal([]byte(doc), &list); err != nil {
			list = nil
		}
	}
	taken := u.app.MibEditorSetMutedRules(list)
	u.m.post(func() { u.editor.muted = taken })
}

// setMuted is mutedRules.push: Go takes what it takes, the document keeps
// it, and the open file is analysed again.
func (u *ui) setMuted(list []string) {
	src := u.app
	go func() {
		taken := src.MibEditorSetMutedRules(list)
		if raw, err := json.Marshal(taken); err == nil {
			if err := src.StateSave(mutedRulesKey, string(raw)); err != nil {
				log.Printf("native: the muted rules: %v", err)
			}
		}
		u.m.post(func() {
			u.editor.muted = taken
			u.editorAnalyseNow()
		})
	}()
}

func (u *ui) muteRule(code string) {
	if !slices.Contains(u.editor.muted, code) {
		u.setMuted(append(slices.Clone(u.editor.muted), code))
	}
}

func (u *ui) unmuteRule(code string) {
	if slices.Contains(u.editor.muted, code) {
		u.setMuted(slices.DeleteFunc(slices.Clone(u.editor.muted), func(c string) bool { return c == code }))
	}
}

// ask is the webview's window.confirm, drawn by the editor's view.
func (u *ui) ask(q editorQuestion) { u.editor.asking = &q }

// editorConfirmDiscard is confirmDiscard: nothing to lose, or the person
// says to lose it.
func (u *ui) editorConfirmDiscard(then func()) {
	e := &u.editor
	if !e.dirty() {
		then()
		return
	}
	u.ask(editorQuestion{
		title: u.tr.T("mibEditor.revert"), text: u.tr.T("mibEditor.discardConfirm"), yes: u.tr.T("common.confirm"), danger: true,
		then: func() {
			u.editorDiscardDraft(draftKey(e.src))
			then()
		},
	})
}

// openInEditor is the Library's and the import report's: the file, in the
// editor, once its changes may go.
func (u *ui) openInEditor(file string) {
	if file == "" {
		return
	}
	u.editorConfirmDiscard(func() {
		u.editorRead(file, func() { u.showMibView(true) })
	})
}

// editorOpen is the file list's open.
func (u *ui) editorOpen(name string) {
	u.editorConfirmDiscard(func() { u.editorRead(name, nil) })
}

// editorRead is mibEditorStore.open: the file, and its draft when one was
// left with other text in it.
func (u *ui) editorRead(name string, then func()) {
	e := &u.editor
	u.editorFlushDraft()
	e.token++
	token := e.token
	src := u.app
	go func() {
		s, err := src.MibEditorRead(name)
		if err != nil {
			u.failed(err)
			return
		}
		draft, err := src.MibEditorReadDraft(draftKey(&s))
		if err != nil {
			draft = ""
		}
		draft = strings.ReplaceAll(strings.ReplaceAll(draft, "\r\n", "\n"), "\r", "\n")
		u.m.post(func() {
			if token != e.token {
				return
			}
			recovered := draft != "" && draft != s.Content
			text := s.Content
			if recovered {
				text = draft
			}
			u.editorShow(&s, text)
			if recovered {
				u.m.tell(message{key: "mibEditor.draftRecovered", args: []any{"name", name}}, kit.StateWarn)
				u.editorAnalyseNow()
			}
			if then != nil {
				then()
			}
		})
	}()
}

// editorOpenSource is openSource: a file read some other way — from outside,
// in another encoding, restored — whose draft goes.
func (u *ui) editorOpenSource(s *mib.Source) {
	e := &u.editor
	e.token++
	e.draftGen++
	e.drafting = false
	u.editorShow(s, s.Content)
	u.editorDiscardDraft(draftKey(s))
}

// editorShow puts a file on the surface with the analysis it came with.
func (u *ui) editorShow(s *mib.Source, text string) {
	e := &u.editor
	if e.surface == nil {
		e.surface = u.newEditorSurface()
	}
	e.src, e.buffer, e.checking = s, text, false
	e.afterLayout = nil
	e.an = mib.Analysis{Diagnostics: s.Diagnostics, Missing: s.Missing, Outline: s.Outline, Verdict: s.Verdict}
	e.surface.setText(text, u.th)
	e.surface.setDiagnostics(e.listed(), u.th.C)
	e.focus = !e.keepListFocus
	e.keepListFocus = false
	u.editorEncodingShown()
}

// editorEncodingShown points the encoding's list at the file's.
func (u *ui) editorEncodingShown() {
	e := &u.editor
	if e.src == nil {
		return
	}
	enc := e.src.Encoding
	if enc == "" {
		enc = "utf-8"
	}
	if !slices.Contains(e.encodings, enc) {
		e.encodings = append(e.encodings, enc)
	}
	e.encoding.Selected = slices.Index(e.encodings, enc)
}

// editorChanged is setBuffer: the text the person, or a fix, left on the
// surface.
func (u *ui) editorChanged() {
	e := &u.editor
	e.buffer = e.surface.text()
	e.checking = true
	u.editorScheduleAnalysis()
	u.editorScheduleDraft()
}

func (u *ui) editorScheduleAnalysis() {
	e := &u.editor
	e.analyseGen++
	gen := e.analyseGen
	time.AfterFunc(analyseAfter, func() {
		u.m.post(func() {
			if gen == e.analyseGen {
				u.editorAnalyseNow()
			}
		})
	})
}

// editorAnalyseNow is refresh: the text on screen analysed, the answer kept
// only while it is still that text — analyses overlap while the person
// types, and their lines would point at lines that have moved.
func (u *ui) editorAnalyseNow() {
	e := &u.editor
	if e.src == nil {
		return
	}
	asked, name := e.buffer, e.openName()
	// One that was to come would be of this very text, and its answer would close the card
	// that was opened since.
	e.analyseGen++
	e.inFlight++
	e.checking = true
	src := u.app
	go func() {
		out := src.MibEditorAnalyse(name, asked)
		u.m.post(func() {
			e.inFlight--
			if e.buffer == asked && e.src != nil {
				e.an = out
				e.surface.setDiagnostics(e.listed(), u.th.C)
			}
			if e.inFlight == 0 {
				e.checking = false
			}
		})
	}()
}

func (u *ui) editorScheduleDraft() {
	e := &u.editor
	if e.src == nil {
		return
	}
	e.draftGen++
	e.drafting = true
	gen, key := e.draftGen, draftKey(e.src)
	time.AfterFunc(draftAfter, func() {
		u.m.post(func() {
			if gen != e.draftGen || e.src == nil || draftKey(e.src) != key {
				return
			}
			u.editorFlushDraft()
		})
	})
}

// editorFlushDraft writes the draft still to be written: the text while it
// differs from the file, nothing once it does not.
func (u *ui) editorFlushDraft() {
	e := &u.editor
	if !e.drafting || e.src == nil {
		return
	}
	e.drafting = false
	e.draftGen++
	key, text, dirty := draftKey(e.src), e.buffer, e.dirty()
	src := u.app
	go func() {
		var err error
		if dirty {
			err = src.MibEditorSaveDraft(key, text)
		} else {
			err = src.MibEditorDiscardDraft(key)
		}
		if err != nil {
			log.Printf("native: the editor's draft: %v", err)
		}
	}()
}

// editorClosing writes the draft before the window goes, as the webview's
// pagehide does: the timer would fire into a window that is no more.
func (u *ui) editorClosing() {
	e := &u.editor
	if !e.drafting || e.src == nil || !e.dirty() {
		return
	}
	e.drafting = false
	if err := u.app.MibEditorSaveDraft(draftKey(e.src), e.buffer); err != nil {
		log.Printf("native: the editor's draft: %v", err)
	}
}

func (u *ui) editorDiscardDraft(key string) {
	u.editor.draftGen++
	u.editor.drafting = false
	if key == "" {
		return
	}
	src := u.app
	go func() { _ = src.MibEditorDiscardDraft(key) }()
}

// editorSave is save: a conflict asked about, the draft gone once what was
// written is what is on screen, then the MIBs rebuilt.
func (u *ui) editorSave(force bool) {
	e := &u.editor
	if e.src == nil || e.saving {
		return
	}
	if why := u.mibsBarred(); why != "" {
		u.m.tell(message{text: why}, kit.StateWarn)
		return
	}
	e.saving = true
	s := e.src
	name, written, sha, key := s.Name, e.buffer, s.Sha256, draftKey(s)
	src := u.app
	go func() {
		res, err := src.MibEditorSave(name, written, sha, force)
		u.m.post(func() {
			e.saving = false
			switch {
			case err != nil:
				u.failed(err)
			case res.Conflict:
				q := editorQuestion{
					title: u.tr.T("common.save"), text: u.tr.T("mibEditor.conflictConfirm"), yes: u.tr.T("common.save"), danger: true,
					then: func() { u.editorSave(true) },
				}
				if u.team.now.Joined {
					q.say = func() string { return u.overwriting(name) }
				}
				u.ask(q)
			case !res.Saved:
				u.m.tell(message{key: "mibEditor.saveFailed"}, kit.StateBad)
			default:
				if e.src == s {
					s.Content, s.Sha256, s.External = written, res.Sha256, false
				}
				if written == e.buffer {
					u.editorDiscardDraft(key)
				}
				said := "mibEditor.saved"
				if res.BackupPath != "" {
					said = "mibEditor.savedWithBackup"
				}
				u.m.tell(message{key: said, args: []any{"name", name}}, kit.StateGood)
				u.editorReload()
			}
		})
	}()
}

// editorReload is the panel's reload, once and not twice: the webview rebuilds
// the MIBs, then loads them again for its store. The tree, the verdicts, the
// symbols and the analysis follow.
func (u *ui) editorReload() {
	e := &u.editor
	src := u.app
	u.mib.loading = true
	go func() {
		res := src.RebuildMibs()
		files, ferr := src.MibEditorList()
		statuses := src.MibFileStatuses()
		cat := src.MibEditorSymbols()
		loaded, failed := countLoads(res.Diagnostics)
		u.m.post(func() {
			u.mib.loading = false
			u.mibsLoaded(mib.MibLoadResponse{Tree: res.Tree, Diagnostics: res.Diagnostics})
			// What this load changed is read here, once.
			e.loadSeen = u.mib.loads
			e.listAsked++
			if ferr == nil {
				e.setFiles(files)
			}
			e.statuses, e.catalogue = statuses, cat
			switch {
			case !res.Health.Ok:
				u.m.tell(message{key: "mibEditor.treeBroken", args: []any{"failures", strings.Join(res.Health.Failures, ", ")}}, kit.StateBad)
			case failed > 0:
				u.m.tell(message{key: "mibEditor.reloadedWithFailures", args: []any{"count", failed}}, kit.StateWarn)
			default:
				u.m.tell(message{key: "mibEditor.reloaded", args: []any{"count", res.Health.Modules}}, kit.StateGood)
			}
			u.editorAnalyseNow()
		})
		u.m.setMibs(loaded)
	}()
}

// editorRestoreBundled is restoreBundled: the copy SnmpLens ships, over the
// file and the changes to it.
func (u *ui) editorRestoreBundled() {
	e := &u.editor
	if e.src == nil || !e.src.Bundled {
		return
	}
	name := e.src.Name
	u.ask(editorQuestion{
		title: u.tr.T("mibEditor.restore"), text: u.tr.T("mibEditor.restoreConfirm", "name", name),
		yes: u.tr.T("mibEditor.restore"), danger: true,
		then: func() {
			src := u.app
			go func() {
				s, err := src.MibEditorRestoreBundled(name)
				u.m.post(func() {
					if err != nil {
						u.failed(err)
						return
					}
					u.editorOpenSource(&s)
					u.m.tell(message{key: "mibEditor.restored", args: []any{"name", name}}, kit.StateGood)
					u.editorReload()
				})
			}()
		},
	})
}

// editorRevert is revert: the file as it was read, a fresh history with it.
func (u *ui) editorRevert() {
	e := &u.editor
	if !e.dirty() {
		return
	}
	u.ask(editorQuestion{
		title: u.tr.T("mibEditor.revert"), text: u.tr.T("mibEditor.revertConfirm"), yes: u.tr.T("mibEditor.revert"), danger: true,
		then: func() {
			key := draftKey(e.src)
			e.buffer = e.src.Content
			e.surface.setText(e.buffer, u.th)
			u.editorAnalyseNow()
			u.editorDiscardDraft(key)
		},
	})
}

// editorOpenExternal is openExternal: a file from anywhere, through the
// system's dialog, which waits for the person.
func (u *ui) editorOpenExternal() {
	u.editorConfirmDiscard(func() {
		src := u.app
		go func() {
			s, err := src.MibEditorOpenExternal()
			u.m.post(func() {
				switch {
				case err != nil:
					u.failed(err)
				case s.Name != "":
					u.editorOpenSource(&s)
					u.m.tell(message{key: "mibEditor.externalOpened", args: []any{"name", s.Name}}, kit.StateValue)
				}
			})
		}()
	})
}

// editorChangeEncoding is changeEncoding: the file read again in another
// encoding, once its changes may go; the list goes back when they may not.
func (u *ui) editorChangeEncoding(enc string) {
	e := &u.editor
	if e.src == nil || enc == e.src.Encoding {
		return
	}
	s := e.src
	u.editor.asking = nil
	reread := func() {
		src := u.app
		go func() {
			var got mib.Source
			var err error
			if s.External {
				got, err = src.MibEditorReopenExternalAs(enc)
			} else {
				got, err = src.MibEditorReadAs(s.Name, enc)
			}
			u.m.post(func() {
				switch {
				case err != nil:
					u.editorEncodingShown()
					u.failed(err)
				case got.Name == "":
					u.editorEncodingShown()
				default:
					u.editorOpenSource(&got)
					u.m.tell(message{key: "mibEditor.encodingChanged", args: []any{"name", got.Name, "encoding", encodingLabel(enc)}}, kit.StateValue)
				}
			})
		}()
	}
	if !e.dirty() {
		reread()
		return
	}
	u.ask(editorQuestion{
		title: u.tr.T("mibEditor.encodingLabel"), text: u.tr.T("mibEditor.discardConfirm"), yes: u.tr.T("common.confirm"), danger: true,
		then: func() {
			u.editorDiscardDraft(draftKey(s))
			reread()
		},
		no: u.editorEncodingShown,
	})
}

// editorFix brings a fix Go wrote into the buffer as one undoable edit.
func (u *ui) editorFix(content string, said message) {
	e := &u.editor
	if content == "" || e.src == nil {
		return
	}
	// A file opened for the fix is laid out once first (smiSurface.fresh).
	if e.surface.fresh {
		e.afterLayout = append(e.afterLayout, func() { u.editorFix(content, said) })
		return
	}
	e.surface.replaceAll(content)
	u.editorChanged()
	u.m.tell(said, kit.StateGood)
}

func (u *ui) editorFixImports() {
	asked := u.editor.buffer
	src := u.app
	go func() {
		fix := src.MibEditorFixImports(asked)
		u.m.post(func() {
			if u.editor.buffer == asked {
				u.editorFix(fix.Content, message{key: "mibEditor.importsFixed", args: []any{"count", len(fix.Missing)}})
			}
		})
	}()
}

func (u *ui) editorRepair() {
	asked := u.editor.buffer
	src := u.app
	go func() {
		fix := src.MibEditorRepair(asked)
		u.m.post(func() {
			if u.editor.buffer == asked {
				u.editorFix(fix.Content, message{key: "mibEditor.repaired", args: []any{"count", len(fix.Fixes)}})
			}
		})
	}()
}

// editorQuickFix is quickFix: one rule's findings fixed, those of the symbols
// given or every one.
func (u *ui) editorQuickFix(code string, symbols []string) {
	asked := u.editor.buffer
	src := u.app
	go func() {
		fix := src.MibEditorQuickFix(asked, code, symbols)
		u.m.post(func() {
			if u.editor.buffer == asked {
				u.editorFix(fix.Content, message{key: "mibEditor.problemTable.fixed", args: []any{"count", len(fix.Fixed)}})
			}
		})
	}()
}

// editorInsert writes text at the caret: a snippet, a symbol.
func (u *ui) editorInsert(text string) {
	e := &u.editor
	if e.src == nil {
		return
	}
	e.surface.insert(text)
	u.editorChanged()
	e.focus = true
}

// editorJump puts the caret on a problem or a definition.
func (u *ui) editorJump(line, col int) {
	e := &u.editor
	if e.src == nil || line <= 0 {
		return
	}
	e.surface.jumpTo(line, max(col, 1))
	e.focus = true
}

// foundSymbols is what matchingSymbols last found, and of what: the names of a
// large folder are hundreds of thousands, gone through to the last when few match.
type foundSymbols struct {
	first  *mib.Symbol
	n      int
	filter string
	found  []mib.Symbol
}

// foundSymbols is matchingSymbols for the names there are and the filter typed.
func (e *mibEditor) foundSymbols() []mib.Symbol {
	of := foundSymbols{n: len(e.catalogue.Symbols), filter: e.symbolFilter.Text()}
	if of.n > 0 {
		of.first = &e.catalogue.Symbols[0]
	}
	if f := &e.symbolsFound; f.first != of.first || f.n != of.n || f.filter != of.filter {
		of.found = matchingSymbols(e.catalogue, of.filter)
		*f = of
	}
	return e.symbolsFound.found
}

// matchingSymbols is the Symbols menu's: from two characters, the first sixty
// names holding the filter.
func matchingSymbols(cat mib.Catalogue, filter string) []mib.Symbol {
	if len([]rune(filter)) < 2 {
		return nil
	}
	q := strings.ToLower(filter)
	var out []mib.Symbol
	for _, s := range cat.Symbols {
		if strings.Contains(strings.ToLower(s.Name), q) {
			out = append(out, s)
			if len(out) == 60 {
				break
			}
		}
	}
	return out
}

// newEditorSurface is the editor's surface, completing from the names the
// loaded tree has.
func (u *ui) newEditorSurface() *smiSurface {
	e := &u.editor
	s := newSMISurface(u.th)
	s.comp.symbols = func() []mib.Symbol { return e.catalogue.Symbols }
	// actionsFor: a fix where pkg/mib writes one, a mute for advice.
	s.hover.actions = hoverActions{
		canFix:   func(d mib.Diagnostic) bool { return mib.QuickFixable[d.Code] && d.Symbol != "" },
		canMute:  func(d mib.Diagnostic) bool { return mib.Mutable(d.Code) && d.Severity != "error" },
		fix:      u.editorQuickFix,
		mute:     u.muteRule,
		fixWord:  func() string { return u.tr.T("mibEditor.problemTable.fix") },
		muteWord: func(code string) string { return u.tr.T("mibEditor.cm.mute", "code", code) },
	}
	return s
}
