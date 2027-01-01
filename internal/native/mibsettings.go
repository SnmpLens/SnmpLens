package native

import (
	"image"
	"image/color"
	"math"
	"slices"
	"strings"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
)

// The MIB section of the settings is MibSettings.svelte and MibSources.svelte:
// how the files of the library were judged, the folders the MIBs load from,
// and the sources of the MIB index. Each change is written at once, as the
// webview's stores write it, and the MIBs are loaded again when asked.

// mibSettingsSource is what the section asks of the application.
type mibSettingsSource interface {
	MibFolders() ([]app.MibFolder, error)
	AddMibFolder(dir string) error
	RemoveMibFolder(dir string) error
	SwitchMibFolder(dir string, on bool) error
	ListSystemMibDirectories() []app.SystemMibDirectory
	MibFileStatuses() []app.MibFileStatus
	OpenFolder(path string) error
	LoadMibs() mib.MibLoadResponse

	MibSources() app.MibSourcePrefs
	SetMibSources(p app.MibSourcePrefs) error
	MibIndexSources() (app.MibIndexInfo, error)
	MibIndexUpdate() (app.MibIndexUpdateResult, error)
	MibSymbolsSources() ([]app.MibSymbolsState, error)
	MibSymbolsFetch(source string) (app.MibSymbolsState, error)
	MibSymbolsRemove(source string) (app.MibSymbolsState, error)
	MibSymbolsOffers() (map[string]int64, error)
}

type mibsForm struct {
	// gen tells this opening of the section from the last: what a goroutine
	// of an earlier one finds is dropped.
	gen      int
	read     bool
	folders  []app.MibFolder
	system   []app.SystemMibDirectory
	verdicts map[string]int
	// library opens the Library; levels opens it at the modules of a verdict.
	library widget.Clickable
	levels  map[string]*widget.Clickable
	clicks  map[string]*folderClicks
	newPath widget.Editor
	browse  widget.Clickable
	add     widget.Clickable
	reload  widget.Clickable
	loading bool

	removing  string
	removeDlg kit.Dialog
	removeYes widget.Clickable
	removeNo  widget.Clickable

	src sourcesForm
}

// folderClicks are a folder's buttons, and an offered folder's Add.
type folderClicks struct{ open, remove, on, off, add widget.Clickable }

type sourcesForm struct {
	info     *app.MibIndexInfo
	err      string
	prefs    app.MibSourcePrefs
	symbols  map[string]app.MibSymbolsState
	offers   map[string]int64
	offered  bool
	check    widget.Clickable
	checking bool
	update   *indexNote
	busy     string
	notes    map[string]indexNote
	rows     map[string]*sourceClicks
}

type sourceClicks struct {
	ask                     widget.Bool
	up, down, fetch, remove widget.Clickable
}

// indexNote is what the last check for a newer index, or the last download
// of a source's names, said.
type indexNote struct {
	kind           string // taken, latest, failed; good, bad
	built          string
	err            string
	count, modules int
}

// verdictLevels are LEVELS, worst first, each with its icon, key and colour.
var verdictLevels = []struct{ level, icon, key string }{
	{level: "failed", icon: "circle-x", key: "settings.mibs.verdict.failed"},
	{level: "error", icon: "circle-alert", key: "settings.mibs.verdict.error"},
	{level: "warning", icon: "triangle-alert", key: "settings.mibs.verdict.warning"},
	{level: "ok", icon: "circle-check", key: "settings.mibs.verdict.ok"},
}

// stateOfVerdict is mibLibrary.js's: the Library's state listing the modules
// of a verdict. A warning is loaded, as a module that loads with warnings is.
func stateOfVerdict(level string) string {
	return map[string]string{"failed": libFailed, "error": libError, "warning": libLoaded, "ok": libLoaded}[level]
}

// countVerdicts counts the loaded files' verdicts by level, less the files
// another one declaring the same module was loaded instead of.
func countVerdicts(statuses []app.MibFileStatus) map[string]int {
	out := map[string]int{}
	for _, s := range statuses {
		if s.Loaded && !s.Duplicate && s.Verdict.Level != "" {
			out[s.Verdict.Level]++
		}
	}
	return out
}

// sourceLine is a source as the section lists it: in the order asked, with
// whether it is.
type sourceLine struct {
	app.MibIndexSource
	on bool
}

// orderedSources is utils/mibSources.js's: those the preferences name
// first, in their order, the rest in the index's.
func orderedSources(sources []app.MibIndexSource, p app.MibSourcePrefs) []sourceLine {
	place := map[string]int{}
	for i, id := range p.Order {
		if _, ok := place[id]; !ok {
			place[id] = i
		}
	}
	type ranked struct {
		sourceLine
		rank int
	}
	list := make([]ranked, len(sources))
	for i, s := range sources {
		r, ok := place[s.ID]
		if !ok {
			r = len(p.Order) + i
		}
		list[i] = ranked{sourceLine{s, !slices.Contains(p.Off, s.ID)}, r}
	}
	slices.SortStableFunc(list, func(a, b ranked) int { return a.rank - b.rank })
	out := make([]sourceLine, len(list))
	for i, l := range list {
		out[i] = l.sourceLine
	}
	return out
}

// setSourceOn is setSourceOn: a source switched on or off.
func setSourceOn(p app.MibSourcePrefs, id string, on bool) app.MibSourcePrefs {
	off := slices.DeleteFunc(slices.Clone(p.Off), func(s string) bool { return s == id })
	if !on {
		off = append(off, id)
	}
	return app.MibSourcePrefs{Order: slices.Clone(p.Order), Off: off}
}

// moveSource is moveSource: a source up (-1) or down (+1), the whole order
// written, so that what is shown is what Go reads.
func moveSource(p app.MibSourcePrefs, sources []app.MibIndexSource, id string, delta int) app.MibSourcePrefs {
	var ids []string
	for _, s := range orderedSources(sources, p) {
		ids = append(ids, s.ID)
	}
	from := slices.Index(ids, id)
	to := from + delta
	if from < 0 || to < 0 || to >= len(ids) {
		return p
	}
	ids[from], ids[to] = ids[to], ids[from]
	return app.MibSourcePrefs{Order: ids, Off: slices.Clone(p.Off)}
}

// symbolsView is symbolsView: what is said of a source's names, and what may
// be done with them.
func symbolsView(st app.MibSymbolsState) (kind string, mb float64, canDownload, canRemove bool) {
	kind = "absent"
	if st.State == "kept" || st.State == "setAside" || st.State == "unpublished" {
		kind = st.State
	}
	return kind, megabytes(st.Size), kind != "kept" || st.Older, kind == "kept" || kind == "setAside"
}

// megabytes is megabytes: bytes in mebibytes, one decimal.
func megabytes(bytes int64) float64 { return math.Round(float64(bytes)/104857.6) / 10 }

func day(rfc3339 string) string  { return rfc3339[:min(10, len(rfc3339))] }
func short(commit string) string { return commit[:min(7, len(commit))] }

// countLoads is how many files of a load were loaded, and how many failed: one
// another file declaring the same module was loaded instead of did neither.
func countLoads(results []mib.MibLoadResult) (loaded, failed int) {
	for i := range results {
		switch {
		case results[i].Success:
			loaded++
		case !results[i].IsDuplicate():
			failed++
		}
	}
	return loaded, failed
}

// readMibs reads what the section shows, when it opens: the folders listed
// again, then the sources, then the verdicts, which the first time after a
// load means analysing every file.
func (u *ui) readMibs() {
	f := &u.settings.mibs
	gen, src := f.gen, u.app
	keep := func(fn func()) {
		u.m.post(func() {
			if f.gen == gen {
				fn()
			}
		})
	}
	go func() {
		folders, err := src.MibFolders()
		system := src.ListSystemMibDirectories()
		keep(func() { f.folders, f.system = folders, system })
		own, ownErr := src.MibsOfThisComputer()
		keep(func() { u.shared.own = own })
		if err = cmpErr(err, ownErr); err != nil {
			u.failed(err)
		}
		u.readSources(gen)
		statuses := src.MibFileStatuses()
		keep(func() { f.verdicts = countVerdicts(statuses) })
	}()
}

// readSources reads the index's sources, the preferences and each source's
// names; it runs on a goroutine.
func (u *ui) readSources(gen int) {
	f := &u.settings.mibs
	src := u.app
	info, err := src.MibIndexSources()
	prefs := src.MibSources()
	states, _ := src.MibSymbolsSources()
	symbols := map[string]app.MibSymbolsState{}
	for _, s := range states {
		symbols[s.Source] = s
	}
	u.m.post(func() {
		if f.gen != gen {
			return
		}
		s := &f.src
		s.prefs, s.symbols, s.err = prefs, symbols, ""
		if err != nil {
			s.err = err.Error()
		} else {
			s.info = &info
		}
	})
}

// refolder lists the folders again after a change.
func (u *ui) refolder(change func() error) {
	f := &u.settings.mibs
	gen, src := f.gen, u.app
	go func() {
		err := change()
		folders, ferr := src.MibFolders()
		if err = cmpErr(err, ferr); err != nil {
			u.failed(err)
		}
		u.m.post(func() {
			if f.gen == gen && ferr == nil {
				f.folders = folders
			}
		})
	}()
}

func cmpErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// reloadMibs is mibStore.load: the MIBs switched on, from every folder,
// loaded again, and the tree and the header told.
func (u *ui) reloadMibs(done func()) {
	src := u.app
	u.mib.loading = true
	go func() {
		resp := src.LoadMibs()
		loaded, _ := countLoads(resp.Diagnostics)
		u.m.post(func() {
			u.mib.loading = false
			u.mibsLoaded(resp)
			if done != nil {
				done()
			}
		})
		u.m.setMibs(loaded)
	}()
}

// mibsLoaded shows other MIBs: their tree, and the names they give.
func (u *ui) mibsLoaded(resp mib.MibLoadResponse) {
	u.mib.load(resp)
	u.names.forget()
}

func (u *ui) updateMibs(gtx C) {
	f := &u.settings.mibs
	s := &f.src
	if !f.read {
		f.read = true
		f.newPath.SingleLine, f.newPath.Submit = true, true
		f.clicks, f.levels = map[string]*folderClicks{}, map[string]*widget.Clickable{}
		s.rows, s.notes = map[string]*sourceClicks{}, map[string]indexNote{}
		u.readMibs()
	}
	clicks := func(path string) *folderClicks {
		c := f.clicks[path]
		if c == nil {
			c = new(folderClicks)
			f.clicks[path] = c
		}
		return c
	}
	u.updateTeamMibs(gtx)
	if f.library.Clicked(gtx) {
		u.settings.open = false
		u.openInLibrary("", "", "", nil)
	}
	for _, v := range verdictLevels {
		if clickOf(f.levels, v.level).Clicked(gtx) {
			u.settings.open = false
			u.openInLibrary("", "", stateOfVerdict(v.level), nil)
		}
	}
	src := u.app
	for _, d := range f.folders {
		c, path := clicks(d.Path), d.Path
		if c.open.Clicked(gtx) {
			go func() {
				if err := src.OpenFolder(path); err != nil {
					u.failed(err)
				}
			}()
		}
		if c.on.Clicked(gtx) {
			u.refolder(func() error { return src.SwitchMibFolder(path, true) })
		}
		if c.off.Clicked(gtx) {
			u.refolder(func() error { return src.SwitchMibFolder(path, false) })
		}
		if c.remove.Clicked(gtx) && !d.Default {
			f.removing = path
		}
	}
	for _, d := range f.system {
		path := d.Path
		if clicks("system:" + path).add.Clicked(gtx) {
			u.refolder(func() error { return src.AddMibFolder(path) })
		}
	}
	submitted := false
	for {
		ev, ok := f.newPath.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			submitted = true
		}
	}
	if (f.add.Clicked(gtx) || submitted) && strings.TrimSpace(f.newPath.Text()) != "" {
		path := strings.TrimSpace(f.newPath.Text())
		f.newPath.SetText("")
		u.refolder(func() error { return src.AddMibFolder(path) })
	}
	if f.browse.Clicked(gtx) {
		files, gen := u.files, f.gen
		go func() {
			path, err := files.OpenDirectory(app.FileDialog{Title: "Select MIB Directory"})
			if err != nil {
				u.failed(err)
				return
			}
			if path = strings.TrimSpace(path); path != "" {
				u.m.post(func() {
					if f.gen == gen {
						f.newPath.SetText(path)
					}
				})
			}
		}()
	}
	if f.reload.Clicked(gtx) && !f.loading {
		f.loading = true
		gen := f.gen
		reloaded := func() {
			// Said wherever the window is, as mibStore.load says it: the tree
			// behind the dialog changes, and nothing in the dialog shows it.
			loaded, failed := countLoads(u.mib.diagnostics)
			if failed > 0 {
				u.m.tell(message{key: "mibEditor.reloadedWithFailures", args: []any{"count", failed}}, kit.StateWarn)
			} else {
				u.m.tell(message{key: "mibEditor.reloaded", args: []any{"count", loaded}}, kit.StateGood)
			}
			if f.gen != gen {
				return
			}
			f.loading = false
			go func() {
				statuses := src.MibFileStatuses()
				u.m.post(func() {
					if f.gen == gen {
						f.verdicts = countVerdicts(statuses)
					}
				})
			}()
		}
		go func() {
			// Every folder listed again, as the section does when it opens: the
			// load reads them as they are now, and so does what is shown.
			folders, err := src.MibFolders()
			if err != nil {
				u.failed(err)
			}
			u.m.post(func() {
				if err == nil && f.gen == gen {
					f.folders = folders
				}
				u.reloadMibs(reloaded)
			})
		}()
	}
	if f.removing != "" {
		if f.removeDlg.Dismissed(gtx) || f.removeNo.Clicked(gtx) {
			f.removing = ""
		} else if f.removeYes.Clicked(gtx) {
			path := f.removing
			f.removing = ""
			u.refolder(func() error { return src.RemoveMibFolder(path) })
		}
	}
	u.updateSources(gtx)
}

func (u *ui) updateSources(gtx C) {
	f := &u.settings.mibs
	s := &f.src
	src, gen := u.app, f.gen
	if s.info == nil {
		return
	}
	rows := orderedSources(s.info.Sources, s.prefs)
	prefsTo := func(p app.MibSourcePrefs) {
		s.prefs = p
		if err := src.SetMibSources(p); err != nil {
			u.failed(err)
		}
	}
	for _, r := range rows {
		c := s.rows[r.ID]
		if c == nil {
			c = new(sourceClicks)
			s.rows[r.ID] = c
		}
		c.ask.Value = r.on
		id := r.ID
		if c.ask.Update(gtx) {
			prefsTo(setSourceOn(s.prefs, id, c.ask.Value))
		}
		if c.up.Clicked(gtx) {
			prefsTo(moveSource(s.prefs, s.info.Sources, id, -1))
		}
		if c.down.Clicked(gtx) {
			prefsTo(moveSource(s.prefs, s.info.Sources, id, 1))
		}
		for act, click := range map[string]*widget.Clickable{"fetch": &c.fetch, "remove": &c.remove} {
			if !click.Clicked(gtx) || s.busy != "" {
				continue
			}
			s.busy = id
			delete(s.notes, id)
			go func() {
				var st app.MibSymbolsState
				var err error
				if act == "remove" {
					st, err = src.MibSymbolsRemove(id)
				} else {
					st, err = src.MibSymbolsFetch(id)
				}
				u.m.post(func() {
					if f.gen != gen {
						return
					}
					s.busy = ""
					switch {
					case err != nil:
						s.notes[id] = indexNote{kind: "bad", err: err.Error()}
					default:
						s.symbols[id] = st
						if act != "remove" && st.State == "kept" {
							s.notes[id] = indexNote{kind: "good", count: st.Symbols, modules: st.Modules}
						}
					}
				})
			}()
		}
	}
	if !s.offered {
		for _, st := range s.symbols {
			if _, _, can, _ := symbolsView(st); can {
				s.offered = true
				go func() {
					offers, _ := src.MibSymbolsOffers()
					u.m.post(func() {
						if f.gen == gen {
							s.offers = offers
						}
					})
				}()
				break
			}
		}
	}
	if s.check.Clicked(gtx) && !s.checking {
		s.checking, s.update = true, nil
		go func() {
			res, err := src.MibIndexUpdate()
			note := indexNote{kind: "latest", built: res.Built}
			if err != nil {
				note = indexNote{kind: "failed", err: err.Error()}
			} else if res.Updated {
				note.kind = "taken"
				u.readSources(gen)
			}
			u.m.post(func() {
				if f.gen == gen {
					s.checking, s.update = false, &note
				}
			})
		}()
	}
}

// mibsSection draws the section.
func (u *ui) mibsSection(gtx C) D {
	f := &u.settings.mibs
	th, tr := u.th, u.tr
	c := th.C
	gap := layout.Rigid(layout.Spacer{Height: 18}.Layout)
	var counts []func(C) D
	for _, v := range verdictLevels {
		n := f.verdicts[v.level]
		if n == 0 {
			continue
		}
		col := map[string]kit.State{"failed": kit.StateBad, "error": kit.StateBad, "warning": kit.StateWarn, "ok": kit.StateGood}[v.level]
		glyph, text, click := v.icon, tr.T(v.key, "count", n), clickOf(f.levels, v.level)
		counts = append(counts, func(gtx C) D { return u.verdictPill(gtx, click, glyph, text, c.Kind(col)) })
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return th.Section(gtx, tr.T("settings.mibs.libraryTitle"), "layers", func(gtx C) D {
				return u.rows(gtx, 8,
					u.sub(tr.T("settings.mibs.libraryHint")),
					func(gtx C) D { return kit.Flow(gtx, 6, counts...) },
					th.Button(&f.library, kit.Primary, tr.T("settings.mibs.openLibrary")).WithIcon("layers").Layout,
				)
			})
		}),
		gap,
		layout.Rigid(func(gtx C) D {
			if u.team.now.Joined {
				return th.Section(gtx, tr.T("native.files.title"), "server", u.teamMibsView)
			}
			return th.Section(gtx, tr.T("settings.mibs.directoriesTitle"), "folder", u.mibFoldersView)
		}),
		gap,
		layout.Rigid(func(gtx C) D {
			return th.Section(gtx, tr.T("settings.mibs.sources.title"), "package", u.mibSourcesView)
		}),
	)
}

// verdictPill is .verdict-count: a verdict's count in its colour, a pill whose
// border takes the accent when pointed at, opening the Library at it.
func (u *ui) verdictPill(gtx C, click *widget.Clickable, glyph, text string, col color.NRGBA) D {
	c := u.th.C
	return click.Layout(gtx, func(gtx C) D {
		m := op.Record(gtx.Ops)
		dims := layout.Inset{Top: 2, Bottom: 2, Left: 8, Right: 8}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 13, col) }),
				layout.Rigid(layout.Spacer{Width: 4}.Layout),
				layout.Rigid(u.th.Label(12, col, text).Layout),
			)
		})
		call := m.Stop()
		edge := c.Border
		if click.Hovered() {
			edge = c.Accent
		}
		r := image.Rectangle{Max: dims.Size}
		call.Add(gtx.Ops)
		kit.Outline(gtx, edge, r, dims.Size.Y/2, gtx.Dp(1))
		pointer.CursorPointer.Add(gtx.Ops)
		return dims
	})
}

// mibFoldersView is the folders' fieldset: the MIB folder, those added, the
// form that adds one, the system's folders offered, and Reload.
func (u *ui) mibFoldersView(gtx C) D {
	f := &u.settings.mibs
	th, tr := u.th, u.tr
	c := th.C
	if f.folders == nil {
		return th.Label(13, c.Muted, tr.T("common.loading")).Layout(gtx)
	}
	rows := []layout.Widget{func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, u.sub(tr.T("mibImport.hint"))),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Rigid(u.importButton(&u.imp.settings, kit.Secondary)),
		)
	}}
	for _, d := range f.folders {
		rows = append(rows, u.folderCard(d))
	}
	rows = append(rows, th.Label(14, c.Text, tr.T("settings.mibs.addCustomTitle")).Medium().Layout,
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Field(&f.newPath, tr.T("settings.mibs.addPlaceholder")).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(&f.browse, kit.Secondary, tr.T("common.browse")).WithIcon("folder-open").Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(&f.add, kit.Primary, tr.T("common.add")).WithIcon("plus").
					Off(strings.TrimSpace(f.newPath.Text()) == "").Layout),
			)
		}, u.sub(tr.T("settings.mibs.addHint")))
	var offered []app.SystemMibDirectory
	for _, d := range f.system {
		if !slices.ContainsFunc(f.folders, func(m app.MibFolder) bool { return m.Path == d.Path }) {
			offered = append(offered, d)
		}
	}
	if len(offered) > 0 {
		rows = append(rows, th.Label(13, c.Text, tr.T("settings.mibs.systemTitle")).Medium().Layout, u.sub(tr.T("settings.mibs.systemHint")))
		for _, d := range offered {
			click := &f.clicks["system:"+d.Path].add
			if f.clicks["system:"+d.Path] == nil {
				continue
			}
			path, files := d.Path, d.Files
			rows = append(rows, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, th.Code(12, c.Text, path).Layout),
					layout.Rigid(th.Label(12, c.Muted, tr.T("settings.mibs.systemFiles", "count", files)).Layout),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Rigid(th.Button(click, kit.Secondary, tr.T("common.add")).WithIcon("plus").Smaller().Layout),
				)
			})
		}
	}
	return u.rows(gtx, 12, append(rows, u.reloadRows()...)...)
}

// reloadRows are Reload and what it is for.
func (u *ui) reloadRows() []layout.Widget {
	f := &u.settings.mibs
	th, tr := u.th, u.tr
	label, glyph := tr.T("settings.mibs.reloadAll"), "refresh-cw"
	if f.loading {
		label, glyph = tr.T("settings.mibs.reloadingAll"), "loader-circle"
	}
	return []layout.Widget{func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return th.Button(&f.reload, kit.Primary, label).WithIcon(glyph).Off(f.loading).Layout(gtx)
	}, u.sub(tr.T("settings.mibs.reloadHint"))}
}

// folderCard is .mib-path-item: the folder's badge and path, Open, Remove
// for one added, and what was found in it with Enable all and Disable all.
func (u *ui) folderCard(d app.MibFolder) layout.Widget {
	f := &u.settings.mibs
	th, tr := u.th, u.tr
	c := th.C
	return func(gtx C) D {
		cl := f.clicks[d.Path]
		if cl == nil {
			return D{}
		}
		badge, state := tr.T("settings.mibs.custom"), kit.StateValue
		switch {
		case u.team.now.Joined:
			badge, state = tr.T("native.files.badge"), kit.StateGood
		case d.Default:
			badge, state = tr.T("settings.mibs.default"), kit.StateGood
		}
		head := []layout.FlexChild{
			layout.Rigid(th.Badge(badge).WithState(state).Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Flexed(1, th.Code(12, c.Text, d.Path).Layout),
			layout.Rigid(th.Button(&cl.open, kit.Secondary, tr.T("settings.mibs.openFolder")).WithIcon("folder-open").Smaller().Layout),
		}
		if !d.Default {
			head = append(head, layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.Button(&cl.remove, kit.Ghost, "").WithIcon("x").Smaller().Layout))
		}
		rows := []layout.Widget{
			func(gtx C) D { return layout.Flex{Alignment: layout.Middle}.Layout(gtx, head...) },
			func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, th.Label(12, c.Muted, tr.T("settings.mibs.mibsDetected", "count", d.Files)).Layout),
					layout.Rigid(u.forMibs(&cl.on, th.Button(&cl.on, kit.Tertiary, tr.T("common.enableAll")).Smaller())),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(u.forMibs(&cl.off, th.Button(&cl.off, kit.Tertiary, tr.T("common.disableAll")).Smaller())),
				)
			},
		}
		if u.team.now.Joined {
			rows = append(rows, u.copyState)
		}
		if d.Partial {
			rows = append(rows, u.note(tr.T("settings.mibs.partial"), true))
		}
		return th.Card(gtx, 12, func(gtx C) D { return u.rows(gtx, 10, rows...) })
	}
}

// mibSourcesView is MibSources.svelte: the index answering, a check for a
// newer one, and each source, asked or not, in its order, with its names.
func (u *ui) mibSourcesView(gtx C) D {
	f := &u.settings.mibs
	s := &f.src
	th, tr := u.th, u.tr
	c := th.C
	rows := []layout.Widget{u.sub(tr.T("settings.mibs.sources.intro"))}
	if s.err != "" {
		rows = append(rows, th.Label(12, c.Bad, s.err).Wrapped(4).Layout)
	}
	if s.info == nil {
		if s.err == "" {
			rows = append(rows, u.sub(tr.T("common.loading")))
		}
		return u.rows(gtx, 10, rows...)
	}
	info := s.info
	line := tr.T("settings.mibs.sources.indexEmbedded", "date", day(info.Built))
	if info.Origin == "downloaded" {
		line = tr.T("settings.mibs.sources.indexDownloaded", "date", day(info.Built), "embedded", day(info.EmbeddedBuilt))
	}
	glyph := "refresh-cw"
	if s.checking {
		glyph = "loader-circle"
	}
	rows = append(rows, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, th.Label(13, c.Text, line).Wrapped(3).Layout),
			layout.Rigid(th.Button(&s.check, kit.Secondary, tr.T("settings.mibs.sources.checkNewer")).WithIcon(glyph).Smaller().Off(s.checking).Layout),
		)
	})
	if info.Problem != "" {
		rows = append(rows, u.note(tr.T("settings.mibs.sources.setAside", "problem", info.Problem), true))
	}
	if n := s.update; n != nil {
		switch n.kind {
		case "taken":
			rows = append(rows, th.Label(12, c.Good, tr.T("settings.mibs.sources.taken", "date", day(n.built))).Wrapped(3).Layout)
		case "latest":
			rows = append(rows, u.sub(tr.T("settings.mibs.sources.latest", "date", day(n.built))))
		default:
			rows = append(rows, th.Label(12, c.Bad, tr.T("settings.mibs.sources.updateFailed", "error", n.err)).Wrapped(4).Layout)
		}
	}
	lines := orderedSources(info.Sources, s.prefs)
	asked := 0
	for _, l := range lines {
		if l.on {
			asked++
		}
	}
	if asked == 0 {
		rows = append(rows, u.note(tr.T("settings.mibs.sources.allOff"), true))
	}
	for i, l := range lines {
		rows = append(rows, u.sourceRow(l, i == 0, i == len(lines)-1))
	}
	rows = append(rows, u.sub(tr.T("settings.mibs.sources.orderHint")), u.sub(tr.T("settings.mibs.sources.symbols.intro")))
	return u.rows(gtx, 10, rows...)
}

// sourceRow is .source: its switch, its name and size, where it comes from,
// its licence, its names, and Up and Down.
func (u *ui) sourceRow(l sourceLine, first, last bool) layout.Widget {
	s := &u.settings.mibs.src
	th, tr := u.th, u.tr
	c := th.C
	return func(gtx C) D {
		cl := s.rows[l.ID]
		if cl == nil {
			return D{}
		}
		fg := c.Text
		if !l.on {
			fg = c.Muted
		}
		text := []layout.Widget{
			func(gtx C) D {
				return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
					layout.Rigid(th.Label(13, fg, l.Name).Medium().Layout),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(th.Label(12, c.Muted, tr.T("settings.mibs.sources.modules", "count", l.Modules)).Layout),
				)
			},
			th.Code(11, c.Muted, l.Repo+" @ "+short(l.Commit)).Layout,
		}
		if l.Licence != "" {
			text = append(text, th.Label(11, c.Muted, l.Licence).Wrapped(3).Layout)
		}
		if st, ok := s.symbols[l.ID]; ok {
			text = append(text, u.symbolsLine(l.ID, st))
		}
		return th.Card(gtx, 10, func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(th.Checkbox(&cl.ask, "").Called(l.Name).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Flexed(1, func(gtx C) D { return u.rows(gtx, 4, text...) }),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(th.Button(&cl.up, kit.Ghost, "").WithIcon("chevron-up").Smaller().Off(first).Layout),
						layout.Rigid(layout.Spacer{Height: 4}.Layout),
						layout.Rigid(th.Button(&cl.down, kit.Ghost, "").WithIcon("chevron-down").Smaller().Off(last).Layout),
					)
				}),
			)
		})
	}
}

// symbolsLine is .symbols: what is kept of a source's names, and Download
// or Remove.
func (u *ui) symbolsLine(id string, st app.MibSymbolsState) layout.Widget {
	s := &u.settings.mibs.src
	th, tr := u.th, u.tr
	c := th.C
	return func(gtx C) D {
		cl := s.rows[id]
		kind, mb, canDownload, canRemove := symbolsView(st)
		var said string
		col := c.Muted
		switch kind {
		case "kept":
			said = tr.T("settings.mibs.sources.symbols.kept", "mb", mb, "date", day(st.Built))
			if st.Older {
				said += " " + tr.T("settings.mibs.sources.symbols.older")
			}
		case "setAside":
			said, col = tr.T("settings.mibs.sources.symbols.setAside", "problem", st.Problem), c.Warn
		case "unpublished":
			said, col = tr.T("settings.mibs.sources.symbols.unpublished"), c.Warn
		default:
			said = tr.T("settings.mibs.sources.symbols.absent")
		}
		parts := []func(C) D{th.Label(12, col, said).Wrapped(3).Layout}
		if s.busy == id {
			parts = append(parts, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "loader-circle", 13, c.Muted) }),
					layout.Rigid(layout.Spacer{Width: 5}.Layout),
					layout.Rigid(th.Label(12, c.Muted, tr.T("settings.mibs.sources.symbols.working")).Layout),
				)
			})
		} else {
			if canDownload {
				label := tr.T("settings.mibs.sources.symbols.downloadAgain")
				if kind == "absent" || kind == "unpublished" {
					label = tr.T("settings.mibs.sources.symbols.download")
				}
				if size := megabytes(s.offers[id]); size > 0 {
					label += " (" + tr.T("settings.mibs.sources.symbols.size", "mb", size) + ")"
				}
				parts = append(parts, th.Button(&cl.fetch, kit.Secondary, label).WithIcon("download").Smaller().Off(s.busy != "").Layout)
			}
			if canRemove {
				parts = append(parts, th.Button(&cl.remove, kit.Secondary, tr.T("settings.mibs.sources.symbols.remove")).
					WithIcon("trash-2").Smaller().Off(s.busy != "").Layout)
			}
		}
		rows := []layout.Widget{func(gtx C) D { return kit.Flow(gtx, 8, parts...) }}
		if n, ok := s.notes[id]; ok {
			if n.kind == "good" {
				rows = append(rows, u.sub(tr.T("settings.mibs.sources.symbols.taken", "count", n.count, "modules", n.modules)))
			} else {
				rows = append(rows, th.Label(12, c.Bad, tr.T("settings.mibs.sources.symbols.failed", "error", n.err)).Wrapped(4).Layout)
			}
		}
		return u.rows(gtx, 4, rows...)
	}
}

// removeFolderDialog asks before a folder goes, as confirm() does.
func (u *ui) removeFolderDialog(gtx C) {
	f := &u.settings.mibs
	th, tr := u.th, u.tr
	th.Dialog(&f.removeDlg, tr.T("common.remove")).WithIcon("folder").Wide(480).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx,
				th.Label(14, th.C.Text, tr.T("settings.mibs.removeConfirm", "path", f.removing)).Wrapped(6).Layout)
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
				layout.Rigid(th.Button(&f.removeNo, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&f.removeYes, kit.Danger, tr.T("common.remove")).WithIcon("x").Layout),
			)
		})
}
