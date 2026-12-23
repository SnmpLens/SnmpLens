package native

import (
	"cmp"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/mibfetch"
)

// The MIB Library (MibLibraryPanel.svelte, design/mib-library.md): the
// modules of the library, each in the state Go gives it
// (internal/app/miblibrary.go), and what can be done to them; with the
// sources, every module of the index besides, to be fetched. The list is
// searched in Go a page at a time, and what it decides is utils/mibLibrary.js,
// ported here and held to its cases.

// librarySource is what the Library asks beyond the MIB settings' calls.
type librarySource interface {
	MibLibrarySearch(q app.MibLibraryQuery, prefs app.MibSourcePrefs) (app.MibLibraryPage, error)
	MibModuleInfo(module string, prefs app.MibSourcePrefs) (app.MibModuleInfo, error)
	MibIndexFetch(source, module string, prefs app.MibSourcePrefs) (app.MibFetchResult, error)
	MibDependencyGraph() ([]mib.GraphNode, error)
	MibDiagnose(fileName string) mib.LoadDiagnosis
	MibEditorExportWithDependencies(names []string) (app.MibExportResult, error)
	ListMibOrigins() ([]app.MibOrigin, error)
	GetPersistentMibDirectory() string
	ImportMibFiles(paths []string) []app.MibImportResult
	SwitchMibFiles(list []app.MibSwitch) ([]string, error)
	DetectMibFolder(dir string) error
}

// The documents the MIB tab keeps (stores/mibView.js): which view it shows,
// and whether the Library searches the sources too.
const (
	mibViewKey        = "snmplens_mib_view"
	librarySourcesKey = "snmplens_library_sources"
)

// The states of a module (MibLibraryRow.State), in the order the filter
// offers them, and their icons.
const (
	libLoaded  = "loaded"
	libError   = "error"
	libFailed  = "failed"
	libOff     = "off"
	libBuiltIn = "builtin"
	libIndex   = "index"
	libMissing = "missing"

	// libPage is how many modules a page holds.
	libPage = 100
	// libPause is how long typing waits before the search.
	libPause = 200 * time.Millisecond

	libStateKey     = "mibLibrary.state."
	libStateHintKey = "mibLibrary.stateHint."
	verdictKey      = "mibVerdict."
)

var libStates = []string{libLoaded, libError, libFailed, libOff, libBuiltIn, libIndex, libMissing}

var libStateIcons = map[string]string{
	libLoaded: "circle-check", libError: "circle-alert", libFailed: "circle-x", libOff: "eye-off",
	libBuiltIn: "package", libIndex: "download", libMissing: "triangle-alert",
}

// verdictIcons are mibVerdict.js's ICONS.
var verdictIcons = map[string]string{"failed": "circle-x", "error": "circle-alert", "warning": "triangle-alert", "ok": "circle-check"}

// libraryPage is the Library's state, kept across visits to the tab.
type libraryPage struct {
	// started says the MIB folder and the sources were asked.
	started   bool
	mibFolder string
	sources   []app.MibIndexSource
	// sourcesOn is librarySearchesSources; editor is the view, Library or
	// Editor (mibView).
	sourcesOn bool
	editor    bool
	// views and scope are the two switches drawn from those.
	views kit.Choice
	scope kit.Choice

	text, vendor     widget.Editor
	typed, vendorWas string
	state            string
	source           kit.Select
	sourceIDs        []string
	// due is when a pause in typing searches; visible, the tab's last frame.
	due     time.Time
	visible bool

	rows       []app.MibLibraryRow
	total      int
	counts     map[string]int
	oid        string
	asked      int
	indexBuilt string
	symbols    string
	lacking    []string
	searching  bool
	failure    string
	token      int
	loadSeen   int
	symbolsWas int

	offers      map[string]int64
	offersAsked bool
	downloading string
	fetching    string
	result      *fetchReport

	current  string
	selected []string
	// generation is raised after every load, so the detail asks again.
	generation int
	origins    map[string]app.MibOrigin
	detail     moduleDetail

	// confirm is the switch-off question: the rows it would switch.
	confirm    []app.MibLibraryRow
	confirmIn  []string
	confirmDlg kit.Dialog
	confirmYes widget.Clickable
	confirmNo  widget.Clickable

	all        widget.Clickable
	more       widget.Clickable
	clearSel   widget.Clickable
	fetchSel   widget.Clickable
	onSel      widget.Clickable
	offSel     widget.Clickable
	exportSel  widget.Clickable
	settings   widget.Clickable
	chips      map[string]*widget.Clickable
	pick, tick map[string]*widget.Clickable
	download   map[string]*widget.Clickable
	list       widget.List
}

// openInLibrary is mibView.js's: the Library at a module, at a search, or at
// the modules in a state; sources searches the sources too when given.
func (u *ui) openInLibrary(module, text, state string, sources *bool) {
	p := &u.lib
	if sources != nil && *sources != p.sourcesOn {
		p.sourcesOn = *sources
		u.saveLibraryDoc(librarySourcesKey, strconv.FormatBool(p.sourcesOn))
	}
	p.text.SetText(cmp.Or(text, module))
	p.state = ""
	if slices.Contains(libStates, state) {
		p.state = state
	}
	p.vendor.SetText("")
	if module != "" {
		p.current = module
	}
	p.typed, p.vendorWas = p.text.Text(), ""
	p.due = time.Time{}
	if p.started {
		u.librarySearch(0, libPage)
	}
	u.showMibView(false)
}

// showMibView shows the MIB tab at a view, remembered as mibView remembers it.
func (u *ui) showMibView(editor bool) {
	if u.lib.editor != editor {
		u.lib.editor = editor
		view := "library"
		if editor {
			view = "editor"
		}
		u.saveLibraryDoc(mibViewKey, view)
	}
	u.tab.Selected = indexOf(tabMIB)
}

func (u *ui) saveLibraryDoc(key, value string) {
	src := u.app
	go func() { _ = src.StateSave(key, value) }()
}

// libraryLoaded reads a page's answer into the list: mergePage, then what
// the page says of the search.
func (p *libraryPage) take(page app.MibLibraryPage, offset int) {
	p.rows = mergePage(p.rows, page.Rows, offset)
	p.total, p.counts = page.Total, page.Counts
	p.oid, p.asked, p.indexBuilt = page.OID, page.Asked, page.IndexBuilt
	p.symbols, p.lacking = page.Symbols, page.SymbolsLacking
	p.failure = ""
}

// librarySearch asks Go for a page: the latest answer alone is kept.
func (u *ui) librarySearch(offset, limit int) {
	p := &u.lib
	p.token++
	mine := p.token
	p.searching = true
	q := app.MibLibraryQuery{
		Text:   strings.TrimSpace(p.text.Text()),
		State:  p.state,
		Vendor: strings.TrimSpace(p.vendor.Text()),
		Index:  p.sourcesOn,
		Offset: max(0, offset),
		Limit:  limit,
	}
	if p.sourcesOn {
		q.Source = p.chosenSource()
	}
	src := u.app
	go func() {
		page, err := src.MibLibrarySearch(q, src.MibSources())
		u.m.post(func() {
			if mine != p.token {
				return
			}
			p.searching = false
			if err != nil {
				p.failure = err.Error()
				if offset == 0 {
					p.rows = nil
				}
				return
			}
			p.take(page, offset)
		})
	}()
}

// shownRows is how many rows a search after a load asks for, so that the
// list does not jump back to its first page.
func (p *libraryPage) shownRows() int { return min(500, max(libPage, len(p.rows))) }

func (p *libraryPage) chosenSource() string {
	if i := p.source.Selected; i > 0 && i < len(p.sourceIDs) {
		return p.sourceIDs[i]
	}
	return ""
}

// startLibrary asks for what the Library needs once: the MIB folder and the
// index's sources.
func (u *ui) startLibrary() {
	p := &u.lib
	p.started = true
	p.chips, p.pick, p.tick, p.download = map[string]*widget.Clickable{}, map[string]*widget.Clickable{}, map[string]*widget.Clickable{}, map[string]*widget.Clickable{}
	p.text.SingleLine, p.vendor.SingleLine = true, true
	p.list.Axis = layout.Vertical
	p.loadSeen = u.mib.loads
	p.symbolsWas = u.m.symbolsRead()
	src := u.app
	go func() {
		dir := src.GetPersistentMibDirectory()
		info, _ := src.MibIndexSources()
		u.m.post(func() {
			p.mibFolder, p.sources = dir, info.Sources
		})
	}()
	u.libraryOrigins()
	u.librarySearch(0, libPage)
}

func (u *ui) libraryOrigins() {
	p := &u.lib
	src := u.app
	go func() {
		list, err := src.ListMibOrigins()
		byFile := map[string]app.MibOrigin{}
		if err == nil {
			for _, o := range list {
				byFile[o.File] = o
			}
		}
		u.m.post(func() { p.origins = byFile })
	}()
}

// shownSources are the sources asked, in the order asked: the source filter's
// choices.
func (p *libraryPage) shownSources(prefs app.MibSourcePrefs) []app.MibIndexSource {
	var out []app.MibIndexSource
	for _, s := range orderedSources(p.sources, prefs) {
		if s.on {
			out = append(out, s.MibIndexSource)
		}
	}
	return out
}

// updateLibrary reads what was done to the Library since the last frame.
func (u *ui) updateLibrary(gtx C) {
	p := &u.lib
	if !p.started {
		u.startLibrary()
	}
	if !p.visible {
		// Back on the tab: asked again, as the webview's panel is when it
		// mounts, for as many rows as are shown.
		p.visible = true
		if p.token > 1 || p.rows != nil {
			u.librarySearch(0, p.shownRows())
		}
	}
	if p.views.Update(gtx) {
		u.showMibView(p.views.Selected == 1)
	}
	p.views.Selected = 0
	if p.editor {
		p.views.Selected = 1
	}

	// A load moves every row to its new state: asked again, the detail too.
	if p.loadSeen != u.mib.loads {
		p.loadSeen = u.mib.loads
		p.generation++
		u.librarySearch(0, p.shownRows())
		u.libraryOrigins()
	}
	if n := u.m.symbolsRead(); n != p.symbolsWas {
		p.symbolsWas = n
		if p.symbols == "reading" {
			u.librarySearch(0, p.shownRows())
		}
	}

	// What is typed is searched once the person pauses; a change of scope
	// at once, from the top.
	if t, v := p.text.Text(), p.vendor.Text(); t != p.typed || v != p.vendorWas {
		p.typed, p.vendorWas = t, v
		p.due = gtx.Now.Add(libPause)
	}
	for _, s := range append([]string{""}, libStates...) {
		if clickOf(p.chips, s).Clicked(gtx) && p.state != s {
			p.state = s
			p.due = gtx.Now.Add(libPause)
		}
	}
	if !p.due.IsZero() {
		if !gtx.Now.Before(p.due) {
			p.due = time.Time{}
			u.librarySearch(0, libPage)
		} else {
			gtx.Execute(op.InvalidateCmd{At: p.due})
		}
	}
	if p.scope.Update(gtx) {
		u.setLibrarySources(p.scope.Selected == 1)
	}
	p.scope.Selected = 0
	if p.sourcesOn {
		p.scope.Selected = 1
	}
	if p.sourcesOn && p.source.Update(gtx, len(p.sourceIDs)) {
		u.librarySearch(0, libPage)
	}
	if p.settings.Clicked(gtx) {
		u.openSettings()
		u.settings.nav.Selected = indexOfSection("mibs")
	}

	// The list.
	for _, r := range p.rows {
		if clickOf(p.pick, r.Module).Clicked(gtx) {
			p.current = r.Module
		}
		if clickOf(p.tick, r.Module).Clicked(gtx) {
			p.selected = toggled(p.selected, r.Module)
		}
	}
	chosen := selectedRows(p.rows, p.selected)
	acts := actionsFor(chosen)
	if p.all.Clicked(gtx) && len(p.rows) > 0 {
		if len(chosen) == len(p.rows) {
			p.selected = nil
		} else {
			p.selected = make([]string, len(p.rows))
			for i, r := range p.rows {
				p.selected[i] = r.Module
			}
		}
	}
	if p.clearSel.Clicked(gtx) {
		p.selected = nil
	}
	if p.fetchSel.Clicked(gtx) {
		u.fetchModules(acts.fetch)
	}
	if p.onSel.Clicked(gtx) {
		u.setSwitched(acts.switchOn, true)
	}
	if p.offSel.Clicked(gtx) {
		u.setSwitched(acts.switchOff, false)
	}
	if p.exportSel.Clicked(gtx) {
		u.exportWithDependencies(acts.exportable)
	}
	if p.more.Clicked(gtx) && !p.searching {
		u.librarySearch(len(p.rows), libPage)
	}
	for _, id := range p.lacking {
		if clickOf(p.download, id).Clicked(gtx) {
			u.downloadSymbols(id)
		}
	}
	if offered := p.offered(); len(offered) > 0 && !p.offersAsked {
		p.offersAsked = true
		src := u.app
		go func() {
			offers, _ := src.MibSymbolsOffers()
			u.m.post(func() { p.offers = offers })
		}()
	}

	// The switch-off question.
	if p.confirm != nil {
		if p.confirmYes.Clicked(gtx) {
			list := p.confirm
			p.confirm = nil
			u.switchFiles(list, false)
		}
		if p.confirmNo.Clicked(gtx) || p.confirmDlg.Dismissed(gtx) {
			p.confirm = nil
		}
	}
	u.updateModuleDetail(gtx)
	u.updateFetchReport(gtx)
}

// offered are the sources whose object names a search that found nothing
// lacked: what the Library offers to download.
func (p *libraryPage) offered() []string {
	if len(p.rows) > 0 || p.searching || p.failure != "" || p.symbols != "searched" {
		return nil
	}
	return p.lacking
}

func (u *ui) setLibrarySources(on bool) {
	p := &u.lib
	p.sourcesOn = on
	if !on {
		p.source.Selected = 0
	}
	u.saveLibraryDoc(librarySourcesKey, strconv.FormatBool(on))
	u.librarySearch(0, libPage)
}

// setSwitched is the Library's: a module something imports is switched off
// only once the person agreed.
func (u *ui) setSwitched(list []app.MibLibraryRow, on bool) {
	if len(list) == 0 || u.mib.loading {
		return
	}
	if imported := importedAmong(list); !on && len(imported) > 0 {
		u.lib.confirm, u.lib.confirmIn = list, imported
		return
	}
	u.switchFiles(list, on)
}

// switchFiles is the settings' flag, then a load: the state shown is the
// load's.
func (u *ui) switchFiles(list []app.MibLibraryRow, on bool) {
	var changes []app.MibSwitch
	for _, r := range list {
		changes = append(changes, app.MibSwitch{Folder: r.Folder, File: r.File, On: on})
	}
	u.lib.selected = nil
	src := u.app
	go func() {
		refused, err := src.SwitchMibFiles(changes)
		u.m.post(func() {
			for _, f := range refused {
				u.m.tell(message{key: "mibLibrary.notSwitchable", args: []any{"file", f}}, kit.StateWarn)
			}
			if err != nil {
				u.m.tell(message{text: err.Error()}, kit.StateBad)
				return
			}
			u.reloadMibs(nil)
		})
	}()
}

// exportWithDependencies writes the modules' files, and what they import,
// into a zip chosen in a save dialog.
func (u *ui) exportWithDependencies(list []app.MibLibraryRow) {
	var files []string
	for _, r := range list {
		if r.File != "" {
			files = append(files, r.File)
		}
	}
	if len(files) == 0 {
		return
	}
	src := u.app
	go func() {
		r, err := src.MibEditorExportWithDependencies(files)
		u.m.post(func() {
			switch {
			case err != nil:
				u.m.tell(message{text: err.Error()}, kit.StateBad)
			case r.Path == "":
			default:
				u.m.tell(message{key: "mibEditor.fileActions.exported", args: []any{"count", len(r.Files), "path", r.Path}}, kit.StateGood)
				if len(r.Missing) > 0 {
					u.m.tell(message{key: "mibEditor.fileActions.exportMissing", args: []any{"modules", strings.Join(r.Missing, ", ")}}, kit.StateWarn)
				}
			}
		})
	}()
}

// downloadSymbols downloads a source's object names, then searches again.
func (u *ui) downloadSymbols(id string) {
	p := &u.lib
	if p.downloading != "" {
		return
	}
	p.downloading = id
	name := sourceName(p.sources, id)
	src := u.app
	go func() {
		st, err := src.MibSymbolsFetch(id)
		u.m.post(func() {
			p.downloading = ""
			switch {
			case err != nil:
				u.m.tell(message{key: "mibLibrary.symbols.failed", args: []any{"name", name, "error", err.Error()}}, kit.StateBad)
			case st.State == "kept":
				u.m.tell(message{key: "mibLibrary.symbols.taken", args: []any{"name", name, "count", st.Symbols}}, kit.StateGood)
			default:
				u.m.tell(message{key: "mibLibrary.symbols.unpublished", args: []any{"name", name}}, kit.StateWarn)
			}
			u.librarySearch(0, libPage)
		})
	}()
}

func sourceName(sources []app.MibIndexSource, id string) string {
	for _, s := range sources {
		if s.ID == id {
			return s.Name
		}
	}
	return id
}

// fetchModules is the finder's fetch, one module after another (a module
// an earlier fetch brought as an import is not fetched again), then a load,
// which moves the rows to their new state; a fetch that met a problem, or
// whose import needs reading, opens its report.
func (u *ui) fetchModules(list []app.MibLibraryRow) {
	p := &u.lib
	if p.fetching != "" || u.mib.loading || len(list) == 0 {
		return
	}
	src := u.app
	mibDir := p.mibFolder
	p.fetching = list[0].Module
	go func() {
		var outcomes []fetchOutcome
		brought := map[string]bool{}
		prefs := src.MibSources()
		for _, r := range list {
			if len(r.Copies) == 0 || brought[r.Module] {
				continue
			}
			module := r.Module
			u.m.post(func() { p.fetching = module })
			res, err := src.MibIndexFetch(r.Copies[0].Source, module, prefs)
			if err != nil {
				outcomes = append(outcomes, fetchOutcome{module: module, err: err.Error()})
				continue
			}
			outcomes = append(outcomes, fetchOutcome{module: module, result: &res})
			for _, f := range res.Fetched {
				brought[f.Module] = true
			}
		}
		summary := summariseFetch(outcomes)
		reload := false
		for _, r := range summary.imported {
			if r.Outcome == app.ImportOutcomeImported || r.Outcome == app.ImportOutcomeReplaced {
				reload = true
			}
		}
		u.m.post(func() {
			p.fetching = ""
			p.selected = nil
			// The verdicts after the load, which can take a while the first
			// time: asked off the window's goroutine.
			finish := func() {
				diagnostics := u.mib.diagnostics
				go func() {
					report := buildImportReport(summary.imported, diagnostics, src.MibFileStatuses())
					u.m.post(func() {
						if len(summary.done) > 0 {
							u.m.tell(message{key: "mibLibrary.fetch.done", args: []any{"count", len(summary.done), "files", summary.files}}, kit.StateGood)
						}
						attention := report.needsAttention()
						if attention || len(summary.problems)+len(summary.errors)+len(summary.missing) > 0 {
							r := &fetchReport{summary: summary}
							if attention {
								r.report = &report
							}
							u.openFetchReport(r)
						}
					})
				}()
			}
			if !reload {
				finish()
				return
			}
			go func() {
				_ = src.DetectMibFolder(mibDir)
				u.m.post(func() { u.reloadMibs(finish) })
			}()
		})
	}()
}

// The rules, utils/mibLibrary.js's.

// mergePage is the rows shown after a page arrives: the page alone when it
// is the first, else appended, a module never twice.
func mergePage(shown, page []app.MibLibraryRow, offset int) []app.MibLibraryRow {
	if offset == 0 {
		return slices.Clone(page)
	}
	seen := map[string]bool{}
	for _, r := range shown {
		seen[r.Module] = true
	}
	out := slices.Clone(shown)
	for _, r := range page {
		if !seen[r.Module] {
			out = append(out, r)
		}
	}
	return out
}

// totalOf is every module the counts add up to: what "all" offers.
func totalOf(counts map[string]int) int {
	n := 0
	for _, c := range counts {
		n += c
	}
	return n
}

// libActions is what can be done to a selection, each with the modules it
// applies to.
type libActions struct {
	switchOn, switchOff, exportable, fetch []app.MibLibraryRow
}

// actionsFor is mibLibrary.js's: a module is switched on when it is off and
// off when its file is in the load; anything with a file can be exported; a
// module only a source holds is fetched.
func actionsFor(rows []app.MibLibraryRow) libActions {
	var a libActions
	for _, r := range rows {
		if r.File != "" {
			if r.State == libOff {
				a.switchOn = append(a.switchOn, r)
			}
			if r.State == libLoaded || r.State == libError || r.State == libFailed {
				a.switchOff = append(a.switchOff, r)
			}
			a.exportable = append(a.exportable, r)
		}
		if fetchable(r) {
			a.fetch = append(a.fetch, r)
		}
	}
	return a
}

// fetchable says only a source holds the module.
func fetchable(r app.MibLibraryRow) bool { return r.State == libIndex && len(r.Copies) > 0 }

// inTree says the module is in the MIB tree, so that it can be shown there.
func inTree(r app.MibLibraryRow) bool {
	return r.State == libLoaded || r.State == libError || r.State == libBuiltIn
}

// importedAmong are the modules of a selection something else imports.
func importedAmong(rows []app.MibLibraryRow) []string {
	var out []string
	for _, r := range rows {
		if r.ImportedBy > 0 {
			out = append(out, r.Module)
		}
	}
	return out
}

// toggled is a selection with one module added or taken out.
func toggled(selected []string, module string) []string {
	if slices.Contains(selected, module) {
		return slices.DeleteFunc(slices.Clone(selected), func(m string) bool { return m == module })
	}
	return append(slices.Clone(selected), module)
}

// selectedRows are the rows of the selection on screen, in the order shown.
func selectedRows(rows []app.MibLibraryRow, selected []string) []app.MibLibraryRow {
	var out []app.MibLibraryRow
	for _, r := range rows {
		if slices.Contains(selected, r.Module) {
			out = append(out, r)
		}
	}
	return out
}

var smiDateRE = regexp.MustCompile(`(?i)^(\d{2}|\d{4})(\d{2})(\d{2})(\d{2})(\d{2})Z$`)

// smiDate is a LAST-UPDATED or REVISION as a date and a time, UTC; what
// does not read as one is shown as written.
func smiDate(value string) string {
	s := strings.TrimSpace(value)
	m := smiDateRE.FindStringSubmatch(s)
	if m == nil {
		return s
	}
	year := m[1]
	if len(year) == 2 {
		year = "19" + year
	}
	n := func(x string) int { v, _ := strconv.Atoi(x); return v }
	if month, day, hour, minute := n(m[2]), n(m[3]), n(m[4]), n(m[5]); month < 1 || month > 12 || day < 1 || day > 31 || hour > 23 || minute > 59 {
		return s
	}
	return year + "-" + m[2] + "-" + m[3] + " " + m[4] + ":" + m[5]
}

var mibExtension = regexp.MustCompile(`(?i)\.(my|mib|txt|mi2|smi)$`)

// shownFile is the file to name beside a module: none when it is the
// module's name with an extension a MIB is commonly given, whatever the
// folder it is in.
func shownFile(r app.MibLibraryRow) string {
	if r.File == "" {
		return ""
	}
	if strings.EqualFold(mibExtension.ReplaceAllString(path.Base(r.File), ""), r.Module) {
		return ""
	}
	return r.File
}

// fileFolder is the folder a row's file is in, which its name says below the
// folder of the settings.
func fileFolder(r app.MibLibraryRow) string {
	return filepath.Join(r.Folder, filepath.FromSlash(path.Dir(r.File)))
}

// isLong says a text is folded: more than six lines or 480 characters.
func isLong(text string) bool {
	return len([]rune(text)) > 480 || strings.Count(text, "\n")+1 > 6
}

// libOffer is a source a search lacked the object names of, with the size
// of its download in megabytes when the release says it.
type libOffer struct {
	id, name string
	mb       float64
}

// lackingOffers is mibLibrary.js's.
func lackingOffers(lacking []string, sources []app.MibIndexSource, offers map[string]int64) []libOffer {
	out := []libOffer{}
	for _, id := range lacking {
		out = append(out, libOffer{id: id, name: sourceName(sources, id), mb: megabytes(offers[id])})
	}
	return out
}

// The missing modules of a load (utils/mibDependencies.js).

type rollNeed struct {
	file    string
	symbols []string
}

type rollEntry struct {
	module, reason, cause string
	neededBy              []rollNeed
}

// dependencyRoll is mibDependencies.js's: one entry per module a file
// could not import, the worst reason kept, most wanted first.
func dependencyRoll(diagnostics []mib.MibLoadResult) []rollEntry {
	severity := map[string]int{mib.ImportAbsent: 3, mib.ImportFailed: 2, mib.ImportNotLoaded: 1}
	var order []string
	byModule := map[string]*rollEntry{}
	for _, d := range diagnostics {
		if d.Diagnosis == nil {
			continue
		}
		for _, m := range d.Diagnosis.Missing {
			if m.Module == "" {
				continue
			}
			e := byModule[m.Module]
			if e == nil {
				e = &rollEntry{module: m.Module, reason: cmp.Or(m.Reason, mib.ImportAbsent), cause: m.Cause}
				byModule[m.Module] = e
				order = append(order, m.Module)
			}
			if severity[m.Reason] > severity[e.reason] {
				e.reason = m.Reason
			}
			if e.cause == "" {
				e.cause = m.Cause
			}
			e.neededBy = append(e.neededBy, rollNeed{file: d.FileName, symbols: m.Symbols})
		}
	}
	out := make([]rollEntry, 0, len(order))
	for _, m := range order {
		out = append(out, *byModule[m])
	}
	slices.SortStableFunc(out, func(a, b rollEntry) int {
		return cmp.Or(len(b.neededBy)-len(a.neededBy), strings.Compare(a.module, b.module))
	})
	return out
}

// missingEntry is the roll's entry for a module, if it is missing.
func missingEntry(roll []rollEntry, module string) *rollEntry {
	for i := range roll {
		if roll[i].module == module {
			return &roll[i]
		}
	}
	return nil
}

// symbolsWanted is every symbol a module was needed for, once, sorted.
func symbolsWanted(e rollEntry) []string {
	var out []string
	for _, n := range e.neededBy {
		for _, s := range n.symbols {
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	slices.Sort(out)
	return out
}

// fetchOutcome is one module asked of the sources: MibIndexFetch's answer,
// or the error.
type fetchOutcome struct {
	module string
	result *app.MibFetchResult
	err    string
}

type fetchProblem struct {
	mibfetch.Problem
	module string
}

type fetchError struct{ module, err string }

// fetchSummary is what fetching several modules did.
type fetchSummary struct {
	done     []string
	files    int
	brought  []string
	problems []fetchProblem
	errors   []fetchError
	missing  []string
	imported []app.MibImportResult
}

// summariseFetch is mibLibrary.js's fetchSummary: a fetch that met a
// problem imported nothing; an import every fetched module still lacks is
// said once, unless another fetch brought it.
func summariseFetch(outcomes []fetchOutcome) fetchSummary {
	var s fetchSummary
	var done []fetchOutcome
	for _, o := range outcomes {
		if o.module == "" {
			continue
		}
		switch {
		case o.err != "":
			s.errors = append(s.errors, fetchError{o.module, o.err})
		case o.result != nil && o.result.Problem != nil:
			s.problems = append(s.problems, fetchProblem{*o.result.Problem, o.module})
		case o.result != nil:
			done = append(done, o)
		}
	}
	brought := map[string]bool{}
	for _, o := range done {
		s.done = append(s.done, o.module)
		s.files += len(o.result.Fetched)
		for _, f := range o.result.Fetched {
			if !brought[f.Module] {
				brought[f.Module] = true
				s.brought = append(s.brought, f.Module)
			}
		}
		s.imported = append(s.imported, o.result.Imported...)
	}
	for _, o := range done {
		for _, m := range o.result.Missing {
			if !brought[m] && !slices.Contains(s.missing, m) {
				s.missing = append(s.missing, m)
			}
		}
	}
	slices.Sort(s.missing)
	return s
}

// fetchProblemKeys are mibFinder.js's PROBLEM_REASONS: the locale keys of a
// fetch's problem, the network's for a reason it does not know.
var fetchProblemKeys = map[string]string{
	mibfetch.ReasonNetwork:  "mibFinder.problem.network",
	mibfetch.ReasonStatus:   "mibFinder.problem.status",
	mibfetch.ReasonSize:     "mibFinder.problem.size",
	mibfetch.ReasonChecksum: "mibFinder.problem.checksum",
	mibfetch.ReasonSource:   "mibFinder.problem.source",
}

func fetchProblemKey(reason string) string {
	if k, ok := fetchProblemKeys[reason]; ok {
		return k
	}
	return fetchProblemKeys[mibfetch.ReasonNetwork]
}
