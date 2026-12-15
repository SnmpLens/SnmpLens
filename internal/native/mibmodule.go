package native

import (
	"image/color"
	"slices"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
)

// One module of the Library (miblibrary/ModuleDetail.svelte): its state and
// its file, what a loaded module says of itself, what it imports and what
// imports it, the sources that hold it — MibModuleInfo, asked again after
// every load — and what can be done to it.

type moduleDetail struct {
	module  string
	gen     int
	info    *app.MibModuleInfo
	failure string
	token   int

	diagnosis  *mib.LoadDiagnosis
	diagnosing bool
	diagView   diagnosisView
	descOpen   bool
	revsOpen   bool

	// graph is MibDependencyGraph's, read once per load; graphFor is the
	// load it was read after, -1 before any.
	graph    []mib.GraphNode
	graphFor int
	read     bool
	diagram  diagramView
	list     widget.List

	fetch, off, on, editor, tree, diagnose, export, folder widget.Clickable
	descBtn, revBtn                                        widget.Clickable
	imports, importers, copies                             map[string]*widget.Clickable
}

// shown is the module's row while its description answers for it, else the
// list's.
func (u *ui) shownModule() (*app.MibLibraryRow, *app.MibModuleInfo) {
	p := &u.lib
	d := &p.detail
	if d.info != nil && d.info.Row.Module == d.module {
		return &d.info.Row, d.info
	}
	for i := range p.rows {
		if p.rows[i].Module == d.module {
			return &p.rows[i], nil
		}
	}
	return nil, nil
}

func (u *ui) describeModule() {
	p := &u.lib
	d := &p.detail
	d.token++
	mine, module := d.token, d.module
	d.diagnosis = nil
	if module == "" {
		d.info = nil
		return
	}
	src := u.app
	go func() {
		info, err := src.MibModuleInfo(module, src.MibSources())
		u.m.post(func() {
			if mine != d.token {
				return
			}
			if err != nil {
				d.info, d.failure = nil, err.Error()
				return
			}
			d.info, d.failure = &info, ""
		})
	}()
}

func (u *ui) updateModuleDetail(gtx C) {
	p := &u.lib
	d := &p.detail
	if !d.read {
		d.read, d.graphFor = true, -1
		d.imports, d.importers, d.copies = map[string]*widget.Clickable{}, map[string]*widget.Clickable{}, map[string]*widget.Clickable{}
		d.diagram.boxes = map[string]*widget.Clickable{}
	}
	if p.current != d.module || p.generation != d.gen {
		if p.current != d.module {
			d.descOpen, d.revsOpen = false, false
			d.diagram.hovered = ""
		}
		d.module, d.gen = p.current, p.generation
		u.describeModule()
	}
	// The dependency graph, read once per load: it reads the head of every
	// file of the library, which Go remembers while a file does not change.
	if d.graphFor != p.generation {
		d.graphFor = p.generation
		gen := p.generation
		src := u.app
		go func() {
			nodes, err := src.MibDependencyGraph()
			if err != nil || nodes == nil {
				nodes = []mib.GraphNode{}
			}
			u.m.post(func() {
				if d.graphFor == gen {
					d.graph = nodes
				}
			})
		}()
	}
	row, info := u.shownModule()
	if row == nil {
		return
	}
	acts := actionsFor([]app.MibLibraryRow{*row})
	if d.fetch.Clicked(gtx) {
		u.fetchModules(acts.fetch)
	}
	if d.off.Clicked(gtx) {
		u.setSwitched(acts.switchOff, false)
	}
	if d.on.Clicked(gtx) {
		u.setSwitched(acts.switchOn, true)
	}
	if d.editor.Clicked(gtx) {
		u.notYet(u.tr.T("mibLibrary.openInEditor"))
	}
	if d.tree.Clicked(gtx) {
		u.showInTree(*row)
	}
	if d.export.Clicked(gtx) {
		u.exportWithDependencies([]app.MibLibraryRow{*row})
	}
	if d.diagnose.Clicked(gtx) && row.File != "" && !d.diagnosing {
		d.diagnosing = true
		mine, file := d.token, row.File
		src := u.app
		go func() {
			res := src.MibDiagnose(file)
			u.m.post(func() {
				d.diagnosing = false
				if mine == d.token {
					d.diagnosis, d.diagView = &res, diagnosisView{}
				}
			})
		}()
	}
	if d.folder.Clicked(gtx) && row.Folder != "" {
		folder := row.Folder
		src := u.app
		go func() {
			if err := src.OpenFolder(folder); err != nil {
				u.m.post(func() { u.m.tell(message{text: err.Error()}, kit.StateBad) })
			}
		}()
	}
	if d.descBtn.Clicked(gtx) {
		d.descOpen = !d.descOpen
	}
	if d.revBtn.Clicked(gtx) {
		d.revsOpen = !d.revsOpen
	}
	if info != nil {
		for _, m := range info.Imports {
			if clickOf(d.imports, m).Clicked(gtx) {
				p.current = m
			}
		}
		for _, m := range info.ImportedBy {
			if clickOf(d.importers, m).Clicked(gtx) {
				p.current = m
			}
		}
	}
	for _, c := range row.Copies {
		if clickOf(d.copies, c.Source+":"+c.Path).Clicked(gtx) {
			one := *row
			one.Copies = []app.MibIndexCopy{c}
			u.fetchModules([]app.MibLibraryRow{one})
		}
	}
	if m, ok := u.updateDiagram(gtx, &d.diagram); ok {
		p.current = m
	}
}

// showInTree is the Library's: the module's place in the MIB tree, chosen
// and unfolded, the panel opened if it was folded.
func (u *ui) showInTree(row app.MibLibraryRow) {
	if row.Root == "" {
		u.m.tell(message{key: "mibEditor.fileActions.notInTree", args: []any{"module", row.Module}}, kit.StateWarn)
		return
	}
	n := u.mib.byOID[row.Root]
	if n == nil {
		u.m.tell(message{key: "mib.nodeNotFound", args: []any{"name", row.Module}}, kit.StateBad)
		return
	}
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

// moduleDetailView draws the detail pane.
func (u *ui) moduleDetailView(gtx C) D {
	p := &u.lib
	d := &p.detail
	th, tr := u.th, u.tr
	c := th.C
	row, info := u.shownModule()
	if row == nil {
		if d.failure != "" {
			return th.Label(13, c.Bad, tr.T("mibLibrary.infoFailed", "module", d.module, "error", d.failure)).Wrapped(6).Layout(gtx)
		}
		return th.Label(13, c.Muted, tr.T("common.loading")).Layout(gtx)
	}
	var identity *mib.ModuleIdentity
	if info != nil {
		identity = info.Identity
	}
	acts := actionsFor([]app.MibLibraryRow{*row})
	stateCol := libStateColour(c, row.State)
	var parts []func(C) D

	parts = append(parts, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, libStateIcons[row.State], 18, stateCol) }),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, th.Code(16, c.Text, row.Module).Bold().Layout),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(th.Label(12, stateCol, tr.T(libStateKey+row.State)).Bold().Layout),
		)
	})
	parts = append(parts, th.Label(12, c.Muted, tr.T(libStateHintKey+row.State)).Wrapped(4).Layout)

	// The actions.
	parts = append(parts, func(gtx C) D {
		var ws []func(C) D
		busy := u.mib.loading
		if len(acts.fetch) > 0 {
			label := tr.T("mibLibrary.fetch.from", "source", row.Copies[0].SourceName)
			if p.fetching == row.Module {
				label = tr.T("mibLibrary.fetch.fetching")
			}
			ws = append(ws, th.Button(&d.fetch, kit.Primary, label).WithIcon("download").Smaller().Off(p.fetching != "" || busy).Layout)
		}
		if len(acts.switchOff) > 0 {
			ws = append(ws, th.Button(&d.off, kit.Secondary, tr.T("mibLibrary.switchOff")).WithIcon("eye-off").Smaller().Off(busy).Layout)
		}
		if len(acts.switchOn) > 0 {
			ws = append(ws, th.Button(&d.on, kit.Primary, tr.T("mibLibrary.switchOn")).WithIcon("eye").Smaller().Off(busy).Layout)
		}
		if row.File != "" {
			ws = append(ws, th.Button(&d.editor, kit.Secondary, tr.T("mibLibrary.openInEditor")).WithIcon("pencil").Smaller().Layout)
		}
		if inTree(*row) {
			ws = append(ws, th.Button(&d.tree, kit.Secondary, tr.T("mibLibrary.showInTree")).WithIcon("list-filter").Smaller().Layout)
		}
		if row.File != "" {
			label := tr.T("mibLibrary.diagnose")
			if d.diagnosing {
				label = tr.T("mibLibrary.diagnosing")
			}
			ws = append(ws,
				th.Button(&d.diagnose, kit.Secondary, label).WithIcon("bug").Smaller().Off(d.diagnosing).Layout,
				th.Button(&d.export, kit.Secondary, tr.T("mibLibrary.exportDeps")).WithIcon("download").Smaller().Layout)
		}
		return kit.Flow(gtx, 6, ws...)
	})
	if d.diagnosis != nil {
		parts = append(parts, func(gtx C) D { return u.diagnosis(gtx, &d.diagView, d.diagnosis, row.File, "") })
	}

	// The facts.
	var facts []func(C) D
	fact := func(k string, v layout.Widget) {
		facts = append(facts, func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Dp(120)
					gtx.Constraints.Max.X = gtx.Dp(120)
					return th.Label(12, c.Muted, k).Wrapped(2).Layout(gtx)
				}),
				layout.Flexed(1, v),
			)
		})
	}
	if row.File != "" {
		added := row.Folder != "" && normaliseDir(row.Folder) != normaliseDir(p.mibFolder)
		fact(tr.T("mibLibrary.file"), func(gtx C) D {
			var lines []func(C) D
			lines = append(lines, func(gtx C) D {
				ws := []func(C) D{th.Code(12, c.Text, row.File).Layout}
				if added {
					ws = append(ws, func(gtx C) D { return th.Tag(gtx, c.Muted, tr.T("mibLibrary.addedFolder")) })
				}
				if row.Folder != "" {
					ws = append(ws, func(gtx C) D { return u.link(gtx, &d.folder, "folder-open", tr.T("mibLibrary.openFolder")) })
				}
				return kit.Flow(gtx, 8, ws...)
			})
			if o, ok := p.origins[row.File]; ok && !added {
				lines = append(lines, th.Label(12, c.Muted, tr.T("mibLibrary.origin", "source", o.SourceName, "path", o.Path)).Wrapped(3).Layout)
			}
			if len(row.Others) > 0 {
				lines = append(lines, th.Label(12, c.Muted, tr.T("mibLibrary.others", "files", strings.Join(row.Others, ", "))).Wrapped(4).Layout)
			}
			return u.stack(gtx, 3, lines)
		})
	}
	if v := row.Verdict; v != nil {
		fact(tr.T("mibLibrary.verdict"), func(gtx C) D {
			col := verdictColour(c, v.Level)
			return u.rows(gtx, 2,
				func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return icon.Layout(gtx, verdictIcons[v.Level], 14, col) }),
						layout.Rigid(layout.Spacer{Width: 5}.Layout),
						layout.Rigid(th.Label(12, col, tr.T(verdictKey+v.Level, "count", v.Count)).Layout),
					)
				},
				func(gtx C) D {
					if v.Detail == "" {
						return D{}
					}
					return th.Label(12, c.Muted, v.Detail).Wrapped(4).Layout(gtx)
				})
		})
	}
	if row.Root != "" {
		fact(tr.T("mibLibrary.root"), th.Code(12, c.OID, row.Root).Wrapped(2).Layout)
	}
	if row.Vendor != "" {
		fact(tr.T("mibLibrary.vendor"), th.Label(12, c.Text, row.Vendor).Wrapped(2).Layout)
	}
	if identity != nil {
		if identity.Organization != "" {
			fact(tr.T("mibLibrary.organization"), th.Label(12, c.Text, identity.Organization).Wrapped(4).Layout)
		}
		if identity.LastUpdated != "" {
			fact(tr.T("mibLibrary.lastUpdated"), th.Label(12, c.Text, smiDate(identity.LastUpdated)).Layout)
		}
		contents := slices.DeleteFunc([]string{
			identity.Language,
			tr.T("mibLibrary.objects", "count", identity.Objects),
			tr.T("mibLibrary.tables", "count", identity.Tables),
			tr.T("mibLibrary.notifications", "count", identity.Notifications),
			tr.T("mibLibrary.types", "count", identity.Types),
		}, func(s string) bool { return s == "" })
		fact(tr.T("mibLibrary.contents"), th.Label(12, c.Text, strings.Join(contents, " · ")).Wrapped(3).Layout)
		if identity.ContactInfo != "" {
			fact(tr.T("mibLibrary.contact"), th.Label(12, c.Text, identity.ContactInfo).Wrapped(12).Layout)
		}
	}
	parts = append(parts, func(gtx C) D { return u.stack(gtx, 6, facts) })

	// What the last load could not import.
	if wanted := missingEntry(dependencyRoll(u.mib.diagnostics), row.Module); wanted != nil {
		files := make([]string, len(wanted.neededBy))
		for i, n := range wanted.neededBy {
			files[i] = n.file
		}
		parts = append(parts, u.section(tr.T("mibLibrary.wantedBy"),
			th.Code(12, c.Text, strings.Join(files, ", ")).Wrapped(6).Layout,
			func(gtx C) D {
				if s := symbolsWanted(*wanted); len(s) > 0 {
					return th.Label(12, c.Muted, tr.T("mibLibrary.wantedSymbols", "symbols", strings.Join(s, ", "))).Wrapped(4).Layout(gtx)
				}
				return D{}
			},
			func(gtx C) D {
				if wanted.cause == "" {
					return D{}
				}
				return th.Label(12, c.Muted, wanted.cause).Wrapped(4).Layout(gtx)
			}))
	}

	// The diagram.
	parts = append(parts, u.section(tr.T("mibLibrary.diagram.heading"), func(gtx C) D {
		return u.diagramPane(gtx, &d.diagram, d.graph, d.graph != nil, row.Module, detailImports(row, info, d), detailStatus(row), false)
	}))

	if identity != nil && identity.Description != "" {
		long := isLong(identity.Description)
		parts = append(parts, u.section(tr.T("mibLibrary.description"),
			func(gtx C) D {
				l := th.Label(13, c.Text, identity.Description).Wrapped(0)
				if long && !d.descOpen {
					l = l.Wrapped(6)
				}
				return l.Layout(gtx)
			},
			func(gtx C) D {
				if !long {
					return D{}
				}
				label := tr.T("mibLibrary.moreText")
				if d.descOpen {
					label = tr.T("mibLibrary.less")
				}
				return u.link(gtx, &d.descBtn, "", label)
			}))
	}
	if identity != nil && len(identity.Revisions) > 0 {
		revs := identity.Revisions
		shown := revs
		if !d.revsOpen {
			shown = revs[:min(3, len(revs))]
		}
		var ws []func(C) D
		for _, r := range shown {
			ws = append(ws, func(gtx C) D {
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(th.Code(12, c.Text, smiDate(r.Date)).Layout),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, th.Label(12, c.Muted, r.Description).Wrapped(6).Layout),
				)
			})
		}
		if len(revs) > 3 {
			label := tr.T("mibLibrary.allRevisions", "count", len(revs))
			if d.revsOpen {
				label = tr.T("mibLibrary.less")
			}
			ws = append(ws, func(gtx C) D { return u.link(gtx, &d.revBtn, "", label) })
		}
		parts = append(parts, u.section(tr.T("mibLibrary.revisions"), ws...))
	}
	if info != nil {
		chips := func(list []string, clicks *map[string]*widget.Clickable, none string) func(C) D {
			return func(gtx C) D {
				if len(list) == 0 {
					return th.Label(12, c.Muted, tr.T(none)).Layout(gtx)
				}
				var ws []func(C) D
				for _, m := range list {
					ws = append(ws, func(gtx C) D { return u.moduleChip(gtx, clickOf(*clicks, m), m) })
				}
				return kit.Flow(gtx, 6, ws...)
			}
		}
		parts = append(parts,
			u.section(tr.T("mibLibrary.imports"), chips(info.Imports, &d.imports, "mibLibrary.importsNone")),
			u.section(tr.T("mibLibrary.importedBy"), chips(info.ImportedBy, &d.importers, "mibLibrary.importedByNone")))
	}
	if len(row.Copies) > 0 {
		var ws []func(C) D
		for _, cp := range row.Copies {
			ws = append(ws, func(gtx C) D {
				items := []func(C) D{
					th.Label(12, c.Text, cp.SourceName).Bold().Layout,
					th.Code(12, c.Muted, cp.Path).Layout,
				}
				if cp.Errors > 0 {
					items = append(items, func(gtx C) D { return th.Tag(gtx, c.Warn, tr.T("mibLibrary.copyErrors", "count", cp.Errors)) })
				}
				if len(acts.fetch) > 0 && len(row.Copies) > 1 {
					items = append(items, func(gtx C) D {
						return u.link(gtx, clickOf(d.copies, cp.Source+":"+cp.Path), "", tr.T("mibLibrary.fetch.thisCopy"))
					})
				}
				return kit.Flow(gtx, 8, items...)
			})
		}
		parts = append(parts, u.section(tr.T("mibLibrary.copies"), ws...))
	}
	return u.stack(gtx, 12, parts)
}

// section is the detail's <section>: a heading and what is under it.
func (u *ui) section(title string, ws ...func(C) D) layout.Widget {
	return func(gtx C) D {
		return u.stack(gtx, 6, append([]func(C) D{u.th.Label(13, u.th.C.Text, title).Bold().Layout}, ws...))
	}
}

// libStateColour is a module state's colour, as the Library's .state-*
// classes draw it.
func libStateColour(c kit.Colours, state string) color.NRGBA {
	switch state {
	case libLoaded:
		return c.Good
	case libError, libMissing:
		return c.Warn
	case libFailed:
		return c.Bad
	case libIndex:
		return c.Accent
	}
	return c.Muted
}

// link is a .link button: text in the accent colour, an icon before it.
func (u *ui) link(gtx C, click *widget.Clickable, glyph, text string) D {
	c := u.th.C
	col := c.Accent
	if click.Hovered() {
		col = c.AccentHover
	}
	return click.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				if glyph == "" {
					return D{}
				}
				return layout.Inset{Right: 4}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, glyph, 13, col) })
			}),
			layout.Rigid(u.th.Label(12, col, text).Layout),
		)
	})
}

// normaliseDir is normaliseFolder, for telling an added folder from the MIB
// folder.
func normaliseDir(path string) string {
	s := strings.ReplaceAll(path, `\`, "/")
	for strings.Contains(s, "//") {
		s = strings.ReplaceAll(s, "//", "/")
	}
	if len(s) > 1 {
		s = strings.TrimSuffix(s, "/")
	}
	return s
}

// stack is rows for a list of plain functions, as the Library builds them.
func (u *ui) stack(gtx C, gap unit.Dp, ws []func(C) D) D {
	rows := make([]layout.Widget, len(ws))
	for i, w := range ws {
		rows[i] = w
	}
	return u.rows(gtx, gap, rows...)
}

// detailImports are what the diagram is told a module imports when the
// graph does not hold it: a module only a source has.
func detailImports(row *app.MibLibraryRow, info *app.MibModuleInfo, d *moduleDetail) []string {
	if info == nil || slices.ContainsFunc(d.graph, func(n mib.GraphNode) bool { return n.Module == row.Module }) {
		return nil
	}
	return info.Imports
}

// detailStatus is the root's status in the diagram when the graph does not
// say it.
func detailStatus(row *app.MibLibraryRow) string {
	if row.State == libIndex {
		return diagIndex
	}
	return ""
}
