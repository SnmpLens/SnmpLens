package native

import (
	"slices"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
)

// Importing MIB files. The webview takes them dropped on its window, which
// Gio does not hear of, so this one asks for them: a button in the Library
// and in the MIB settings, through the system's dialog. What follows is
// App.svelte's handleFileDrop: the import, the MIBs loaded again when
// something of it was written, then the report when it has something to say.

// mibImport is an import, wherever it was asked from.
type mibImport struct {
	// asking says the system's dialog is open, and running that what was
	// chosen is being imported, loaded and judged.
	asking, running bool
	// report is the dialog, over everything the window has open.
	report *fetchReport

	library, empty, settings widget.Clickable
	libraryTip               kit.Tip
}

// updateMibImport reads the import's buttons, before the pages that draw them
// do: a button drawn takes the clicks nobody has read.
func (u *ui) updateMibImport(gtx C) {
	i := &u.imp
	for _, b := range []*widget.Clickable{&i.library, &i.empty, &i.settings} {
		if b.Clicked(gtx) {
			u.importMibs()
		}
	}
}

// updateImportReport reads what was done in the import's dialog.
func (u *ui) updateImportReport(gtx C) {
	i := &u.imp
	r := i.report
	if r == nil {
		return
	}
	if r.close.Clicked(gtx) || r.dlg.Dismissed(gtx) {
		i.report = nil
		return
	}
	// A file opened from the report shows in the MIB tab, which the settings
	// would cover.
	u.reportClicks(gtx, r, func() { i.report, u.settings.open = nil, false })
}

// importButton is the button, wherever it is drawn.
func (u *ui) importButton(click *widget.Clickable, kind kit.ButtonKind) layout.Widget {
	i := &u.imp
	b := u.th.Button(click, kind, u.tr.T("mibImport.action")).WithIcon("upload").Off(i.asking || u.mib.loading)
	if i.running {
		b = u.th.Button(click, kind, u.tr.T("mibImport.usingVersion")).WithIcon("loader-circle").Off(true)
	}
	return u.forMibs(click, b)
}

// importMibs asks for files and imports them.
func (u *ui) importMibs() {
	i := &u.imp
	if i.asking || i.running || u.mib.loading {
		return
	}
	i.asking = true
	// Any file may be chosen: a MIB often has no extension, or one of its
	// vendor's own, and it is by its content that Go takes it or not.
	ask := app.FileDialog{Title: u.tr.T("mibImport.choose"),
		Filters: []app.FileFilter{{DisplayName: u.tr.T("mibImport.files"), Pattern: "*"}}}
	files := u.files
	go func() {
		paths, err := files.OpenFiles(ask)
		if err != nil {
			u.failed(err)
		}
		u.m.post(func() {
			i.asking = false
			if len(paths) > 0 {
				u.importPaths(paths)
			}
		})
	}()
}

// importPaths is handleFileDrop's import of the paths given.
func (u *ui) importPaths(paths []string) {
	i := &u.imp
	i.running = true
	src := u.app
	// The verdicts after a load can take a while the first time: asked off
	// the window's goroutine.
	finish := func(results []app.MibImportResult) {
		diagnostics := u.mib.diagnostics
		go func() {
			statuses := src.MibFileStatuses()
			report := buildImportReport(results, diagnostics, statuses)
			refused := u.refusal(refusedAlike(results))
			folders, err := src.MibFolders()
			own, ownErr := src.MibsOfThisComputer()
			u.m.post(func() {
				i.running = false
				if ownErr == nil {
					u.shared.own = own
				}
				if refused != "" {
					u.m.tell(message{text: refused}, kit.StateBad)
				} else if msg, state, ok := importSaid(results, report); ok {
					u.m.tell(msg, state)
				}
				if refused == "" && report.needsAttention() {
					r := &fetchReport{report: &report}
					u.openReportIn(r)
					i.report = r
				}
				// The MIB settings, when they are what it was asked from,
				// count the files again.
				if f := &u.settings.mibs; u.settings.open && f.read {
					f.verdicts = countVerdicts(statuses)
					if err == nil {
						f.folders = folders
					}
				}
			})
		}()
	}
	go func() {
		results := src.ImportMibFiles(paths)
		if !slices.ContainsFunc(results, wrote) {
			u.m.post(func() { finish(results) })
			return
		}
		_ = src.DetectMibFolder(src.GetPersistentMibDirectory())
		u.m.post(func() { u.reloadMibs(func() { finish(results) }) })
	}()
}

// wrote says a result put a file in the MIB folder.
func wrote(r app.MibImportResult) bool {
	return r.Outcome == app.ImportOutcomeImported || r.Outcome == app.ImportOutcomeReplaced
}

// importSaid is what an import says in a notification, if anything: how many
// modules it brought and how many to look at, or that every one was there.
func importSaid(results []app.MibImportResult, rep importReport) (message, kit.State, bool) {
	written, present := 0, 0
	for _, r := range results {
		switch {
		case wrote(r):
			written++
		case r.Outcome == app.ImportOutcomePresent:
			present++
		}
	}
	c := rep.counts
	switch problems := c.failed + c.errored + c.errors; {
	case written == 0 && present > 0 && c.errors == 0:
		return message{key: "app.mibDrop.allSkipped", args: []any{"count", present}}, kit.StateValue, true
	case problems > 0:
		return message{key: "mibImport.toast", args: []any{"count", written, "problems", problems}}, kit.StateWarn, true
	case written > 0:
		return message{key: "mibImport.toast", args: []any{"count", written, "problems", 0}}, kit.StateGood, true
	}
	return message{}, kit.StateValue, false
}

// canChoose says whether a version set aside can be imported instead: one the
// import read, by a path it gave back, and not a copy of the version kept.
func canChoose(v setAsideVersion) bool { return v.path != "" && v.reason != mib.LostIdentical }

// chooseVersion is importReport.js's: the report once a version set aside was
// imported in place of the one kept. That version is the row, and the one it
// replaced is set aside under it as the person's choice.
func chooseVersion(rep importReport, module string, chosen setAsideVersion, res app.MibImportResult, diagnostics []mib.MibLoadResult, statuses []app.MibFileStatus) importReport {
	loads, verdicts := reportIndexes(diagnostics, statuses)
	rep.modules = slices.Clone(rep.modules)
	for i, row := range rep.modules {
		if row.module != module {
			continue
		}
		var aside []setAsideVersion
		if row.source != "" {
			aside = append(aside, setAsideVersion{row.source, row.path, importChosen, row.date})
		}
		for _, v := range row.setAside {
			if v.path != chosen.path {
				aside = append(aside, v)
			}
		}
		if res.StoredAs != "" {
			row.storedAs = res.StoredAs
		}
		row.source, row.path, row.setAside = chosen.source, chosen.path, aside
		row.outcome = outcomeOf(res)
		if row.date = res.Date; row.date == "" {
			row.date = chosen.date
		}
		if res.Replaced != "" {
			row.replaced = res.Replaced
		}
		row.load = loadOf(row.storedAs, loads, verdicts)
		rep.modules[i] = row
	}
	rep.finish()
	return rep
}

// useVersion imports a version the import set aside in place of the one it
// kept, which goes to mib-backups like any version replaced.
func (u *ui) useVersion(r *fetchReport, module string, v setAsideVersion) {
	if r.choosing != "" || u.imp.running || u.mib.loading || r.report == nil {
		return
	}
	r.choosing = v.path
	src := u.app
	go func() {
		results := src.ImportMibFiles([]string{v.path})
		if len(results) == 0 || !results[0].Success {
			said := message{key: "mibImport.useVersionFailed"}
			if len(results) > 0 && results[0].Error != "" {
				said = message{text: cmpOr(u.refusal(results[0].Code), results[0].Error)}
			}
			u.m.tell(said, kit.StateBad)
			u.m.post(func() { r.choosing = "" })
			return
		}
		u.m.post(func() {
			u.reloadMibs(func() {
				diagnostics, was := u.mib.diagnostics, *r.report
				go func() {
					next := chooseVersion(was, module, v, results[0], diagnostics, src.MibFileStatuses())
					u.m.post(func() { r.report, r.choosing = &next, "" })
					u.m.tell(message{key: "mibImport.versionUsed", args: []any{"module", module}}, kit.StateGood)
				}()
			})
		})
	}()
}

// mibImportOverlay draws the report over the window.
func (u *ui) mibImportOverlay(gtx C) {
	u.updateImportReport(gtx)
	r := u.imp.report
	if r == nil {
		return
	}
	th, tr := u.th, u.tr
	th.Dialog(&r.dlg, tr.T("mibImport.title")).WithIcon("upload").Wide(760).Fitted().Layout(gtx,
		func(gtx C) D {
			parts := u.importReportParts(r, *r.report)
			return layout.Inset{Top: 12, Bottom: 12}.Layout(gtx, func(gtx C) D {
				return material.List(th.Material(), &r.list).Layout(gtx, len(parts), func(gtx C, i int) D {
					return layout.Inset{Left: 20, Right: 20, Top: 5, Bottom: 5}.Layout(gtx, parts[i])
				})
			})
		},
		func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(th.Button(&r.close, kit.Primary, tr.T("common.close")).Layout),
			)
		})
}
