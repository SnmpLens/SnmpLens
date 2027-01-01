package native

import (
	"cmp"
	"image"
	"image/color"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
)

// What a MIB import did, one row per module (utils/importReport.js and
// mib/ImportReport.svelte): the version kept, whether it loads, the versions
// set aside under it, then what could not be imported, then the files that
// are not MIBs, grouped by what they are. Each module's state is the verdict
// every other screen shows; the load adds the warnings and the diagnosis.
// The Library opens it after a fetch whose import needs reading
// (miblibrary/FetchResult.svelte), and an import of files as a dialog of its
// own (mibimport.go).

const (
	importErrorKey = "mibImport.error."
	importWarnKey  = "mibImport.warning."
	importLostKey  = "mibImport.lost."
	importKindKey  = "mibImport.kind."
	dropStageKey   = "app.mibDrop.stage."
	dropReasonKey  = "app.mibDrop.reason."
	importChosen   = "chosen"
)

type setAsideVersion struct{ source, path, reason, date string }

type importLoad struct {
	status    string
	count     int
	detail    string
	warnings  []mib.Diagnostic
	err       string
	diagnosis *mib.LoadDiagnosis
}

type importRow struct {
	module, storedAs, source, path, outcome, date, replaced string
	setAside                                                []setAsideVersion
	load                                                    *importLoad
}

type importErr struct{ fileName, module, reason, err, code string }

type ignoredGroup struct {
	kind  string
	files []string
}

type importCounts struct{ modules, warned, errored, failed, setAside, ignored, errors int }

type importReport struct {
	modules []importRow
	errors  []importErr
	ignored []ignoredGroup
	counts  importCounts
}

func outcomeOf(r app.MibImportResult) string {
	switch {
	case r.Outcome != "":
		return r.Outcome
	case !r.Success:
		return app.ImportOutcomeError
	case r.Skipped:
		return app.ImportOutcomePresent
	}
	return app.ImportOutcomeImported
}

// buildImportReport is importReport.js's.
func buildImportReport(results []app.MibImportResult, diagnostics []mib.MibLoadResult, statuses []app.MibFileStatus) importReport {
	loads, verdicts := reportIndexes(diagnostics, statuses)
	var rep importReport
	var order []string
	rows := map[string]*importRow{}
	ignored := map[string][]string{}
	var kinds []string
	for _, r := range results {
		outcome := outcomeOf(r)
		if outcome == app.ImportOutcomeIgnored {
			kind := cmp.Or(r.Reason, "binary")
			if _, ok := ignored[kind]; !ok {
				kinds = append(kinds, kind)
			}
			ignored[kind] = append(ignored[kind], r.FileName)
			continue
		}
		if outcome == app.ImportOutcomeError {
			rep.errors = append(rep.errors, importErr{r.FileName, r.Module, r.Reason, r.Error, r.Code})
			continue
		}
		key := cmp.Or(r.Module, r.StoredAs, r.FileName)
		row := rows[key]
		if row == nil {
			row = &importRow{module: key}
			rows[key] = row
			order = append(order, key)
		}
		if outcome == app.ImportOutcomeSetAside {
			row.setAside = append(row.setAside, setAsideVersion{r.FileName, r.Source, cmp.Or(r.Reason, "undecided"), r.Date})
			continue
		}
		row.storedAs, row.source, row.path = r.StoredAs, r.FileName, r.Source
		row.outcome, row.date, row.replaced = outcome, r.Date, r.Replaced
	}
	for _, k := range order {
		row := rows[k]
		if row.outcome == "" {
			row.outcome = app.ImportOutcomeError
		}
		row.load = loadOf(row.storedAs, loads, verdicts)
		rep.modules = append(rep.modules, *row)
	}
	for _, k := range kinds {
		rep.ignored = append(rep.ignored, ignoredGroup{k, ignored[k]})
	}
	slices.SortStableFunc(rep.ignored, func(a, b ignoredGroup) int {
		return cmp.Or(len(b.files)-len(a.files), strings.Compare(a.kind, b.kind))
	})
	rep.finish()
	return rep
}

// reportIndexes are the load's results and the verdicts, by file.
func reportIndexes(diagnostics []mib.MibLoadResult, statuses []app.MibFileStatus) (map[string]mib.MibLoadResult, map[string]mib.Verdict) {
	loads := map[string]mib.MibLoadResult{}
	for _, d := range diagnostics {
		if d.FileName != "" {
			loads[d.FileName] = d
		}
	}
	verdicts := map[string]mib.Verdict{}
	for _, s := range statuses {
		if s.Name != "" && s.Verdict.Level != "" {
			verdicts[s.Name] = s.Verdict
		}
	}
	return loads, verdicts
}

// loadOf is what a row says about loading: the verdict Go gave the stored
// file, and the warnings and diagnosis only the load result carries.
func loadOf(storedAs string, loads map[string]mib.MibLoadResult, verdicts map[string]mib.Verdict) *importLoad {
	d, ok := loads[storedAs]
	if !ok {
		return nil
	}
	v, ok := verdicts[storedAs]
	if !ok {
		v = mib.Verdict{Level: "ok"}
		if !d.Success {
			v = mib.Verdict{Level: "failed", Count: 1, Detail: d.Error}
		}
	}
	return &importLoad{status: v.Level, count: v.Count, detail: v.Detail, warnings: d.Warnings, err: d.Error, diagnosis: d.Diagnosis}
}

// verdictRank is mibVerdict.js's RANK: failed first, unknown last.
func verdictRank(level string) int {
	switch level {
	case "failed":
		return 0
	case "error":
		return 1
	case "warning":
		return 2
	case "ok":
		return 3
	}
	return 4
}

func (rep *importReport) finish() {
	rank := func(r importRow) int {
		switch {
		case r.outcome == app.ImportOutcomeError:
			return -1
		case r.load == nil:
			return 4
		}
		return verdictRank(r.load.status) - verdictRank("ok")
	}
	slices.SortStableFunc(rep.modules, func(a, b importRow) int {
		return cmp.Or(rank(a)-rank(b), strings.Compare(a.module, b.module))
	})
	c := importCounts{errors: len(rep.errors)}
	for _, r := range rep.modules {
		if r.outcome != app.ImportOutcomeError {
			c.modules++
		}
		if r.load != nil {
			switch r.load.status {
			case "warning":
				c.warned++
			case "error":
				c.errored++
			case "failed":
				c.failed++
			}
		}
		c.setAside += len(r.setAside)
	}
	for _, g := range rep.ignored {
		c.ignored += len(g.files)
	}
	rep.counts = c
}

// needsAttention says the report is worth opening: a clean import of
// modules that all load says everything in a notification.
func (rep importReport) needsAttention() bool {
	c := rep.counts
	if c.errors+c.failed+c.errored+c.warned+c.setAside+c.ignored > 0 {
		return true
	}
	for _, r := range rep.modules {
		if r.outcome == app.ImportOutcomeReplaced {
			return true
		}
	}
	return false
}

var pathParts = regexp.MustCompile(`[/\\]`)

// shortPath is the end of a path that tells it apart.
func shortPath(path string, keep int) string {
	var parts []string
	for _, s := range pathParts.Split(path, -1) {
		if s != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) <= keep {
		return strings.Join(parts, "/")
	}
	return "…/" + strings.Join(parts[len(parts)-keep:], "/")
}

// repairable are the codes a repair in the editor removes (pkg/mib/repair.go).
var repairable = []string{"escaped-quote", "bad-date", "import-alias"}

// fetchReport is FetchResult.svelte's dialog: what a fetch did, when there
// is something to read.
type fetchReport struct {
	summary fetchSummary
	report  *importReport
	dlg     kit.Dialog
	close   widget.Clickable
	list    widget.List
	// open are the module rows unfolded; failures open by themselves.
	open        map[string]bool
	heads       map[string]*widget.Clickable
	editors     map[string]*widget.Clickable
	chips       map[string]*widget.Clickable
	showIgnored bool
	ignoredBtn  widget.Clickable
	diag        map[string]*diagnosisView
	// use are the "Use this version" buttons by the version's path, and
	// choosing the one being imported.
	use      map[string]*widget.Clickable
	useTips  map[string]*kit.Tip
	choosing string
}

func (u *ui) openFetchReport(r *fetchReport) {
	u.openReportIn(r)
	u.lib.result = r
}

// openReportIn readies a report to be drawn: its failures unfolded.
func (u *ui) openReportIn(r *fetchReport) {
	r.list.Axis = layout.Vertical
	r.open = map[string]bool{}
	r.heads, r.editors, r.chips = map[string]*widget.Clickable{}, map[string]*widget.Clickable{}, map[string]*widget.Clickable{}
	r.use, r.useTips = map[string]*widget.Clickable{}, map[string]*kit.Tip{}
	if r.report != nil {
		for _, row := range r.report.modules {
			if row.load != nil && (row.load.status == "failed" || row.load.status == "error") {
				r.open[row.module] = true
			}
		}
	}
}

func (u *ui) updateFetchReport(gtx C) {
	r := u.lib.result
	if r == nil {
		return
	}
	if r.close.Clicked(gtx) || r.dlg.Dismissed(gtx) {
		u.lib.result = nil
		return
	}
	for _, m := range r.summary.missing {
		if clickOf(r.chips, m).Clicked(gtx) {
			u.lib.current = m
		}
	}
	u.reportClicks(gtx, r, func() { u.lib.result = nil })
}

// clicked says whether a button that has been drawn was clicked: one never
// drawn has no entry, and an archive's report has thousands of rows.
func clicked(gtx C, m map[string]*widget.Clickable, k string) bool {
	c := m[k]
	return c != nil && c.Clicked(gtx)
}

// reportClicks reads what was done in an import report wherever it is
// drawn: a module unfolded, the files set aside shown, a file opened in the
// editor, after which done closes what holds the report.
func (u *ui) reportClicks(gtx C, r *fetchReport, done func()) {
	if r.ignoredBtn.Clicked(gtx) {
		r.showIgnored = !r.showIgnored
	}
	if r.report == nil {
		return
	}
	for _, row := range r.report.modules {
		if clicked(gtx, r.heads, row.module) {
			r.open[row.module] = !r.open[row.module]
		}
		for _, v := range row.setAside {
			if canChoose(v) && clicked(gtx, r.use, v.path) {
				u.useVersion(r, row.module, v)
			}
		}
		if clicked(gtx, r.editors, row.module) {
			// The report closes once the file opens, as ImportReport's
			// dispatch('close').
			file := row.storedAs
			u.editorConfirmDiscard(func() {
				u.editorRead(file, func() {
					u.showMibView(true)
					done()
				})
			})
		}
	}
}

// fetchReportOverlay draws the dialog over the window.
func (u *ui) fetchReportOverlay(gtx C) {
	r := u.lib.result
	if r == nil {
		return
	}
	th, tr := u.th, u.tr
	u.th.Dialog(&r.dlg, tr.T("mibLibrary.fetch.title")).WithIcon("download").Wide(720).Layout(gtx,
		func(gtx C) D {
			parts := u.fetchReportParts(r)
			return material.List(th.Material(), &r.list).Layout(gtx, len(parts), func(gtx C, i int) D {
				return layout.Inset{Left: 20, Right: 20, Top: 5, Bottom: 5}.Layout(gtx, parts[i])
			})
		},
		func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(th.Button(&r.close, kit.Secondary, tr.T("common.close")).Layout),
			)
		})
}

// line is FetchResult's .line: a framed paragraph in a state's colour.
func (u *ui) line(state kit.State, rows ...layout.Widget) layout.Widget {
	return func(gtx C) D {
		c := u.th.C
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return u.framed(gtx, c.Kind(state), func(gtx C) D { return u.rows(gtx, 3, rows...) })
	}
}

// framed is a box with a border of the colour given.
func (u *ui) framed(gtx C, edge color.NRGBA, w layout.Widget) D {
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 10, Right: 10, Top: 8, Bottom: 8}.Layout(gtx, w)
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	kit.Outline(gtx, edge, r, gtx.Dp(4), gtx.Dp(1))
	call.Add(gtx.Ops)
	return dims
}

// statePill is the report's summary .chip: an icon and a figure in a
// state's colour, framed in it.
func (u *ui) statePill(gtx C, glyph, text string, col color.NRGBA) D {
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 9, Right: 9, Top: 3, Bottom: 3}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				if glyph == "" {
					return D{}
				}
				return layout.Inset{Right: 5}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, glyph, 13, col) })
			}),
			layout.Rigid(u.th.Label(12, col, text).Layout),
		)
	})
	call := m.Stop()
	kit.Outline(gtx, col, image.Rectangle{Max: dims.Size}, dims.Size.Y/2, gtx.Dp(1))
	call.Add(gtx.Ops)
	return dims
}

// subhead is an h4 of the report.
func (u *ui) subhead(s string) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Top: 6}.Layout(gtx, u.th.Label(13, u.th.C.Text, s).Bold().Layout)
	}
}

// verdictColour is a verdict's colour, as .status draws it.
func verdictColour(c kit.Colours, level string) color.NRGBA {
	switch level {
	case "ok":
		return c.Good
	case "warning":
		return c.Warn
	case "error", "failed":
		return c.Bad
	}
	return c.Muted
}

func (u *ui) fetchReportParts(r *fetchReport) []func(C) D {
	th, tr := u.th, u.tr
	c := th.C
	s := r.summary
	var parts []func(C) D
	text := func(col color.NRGBA, str string) layout.Widget {
		return th.Label(13, col, str).Wrapped(8).Layout
	}
	mono := func(str string) layout.Widget { return th.Code(12, c.Muted, str).Wrapped(4).Layout }
	if len(s.done) > 0 {
		parts = append(parts, u.line(kit.StateGood, text(c.Text, tr.T("mibLibrary.fetch.done", "count", len(s.done), "files", s.files))))
	}
	for _, p := range s.problems {
		parts = append(parts, u.line(kit.StateBad,
			text(c.Text, tr.T(fetchProblemKey(p.Reason), "module", p.module)),
			mono(p.Source+": "+p.Path+" — "+p.Detail),
			text(c.Text, tr.T("mibFinder.nothingImported"))))
	}
	for _, e := range s.errors {
		parts = append(parts, u.line(kit.StateBad,
			text(c.Text, tr.T("mibLibrary.fetch.failed", "module", e.module)),
			mono(e.err)))
	}
	if len(s.missing) > 0 {
		parts = append(parts, u.line(kit.StateWarn,
			text(c.Text, tr.T("mibLibrary.fetch.missing", "count", len(s.missing))),
			func(gtx C) D {
				var chips []func(C) D
				for _, m := range s.missing {
					chips = append(chips, func(gtx C) D { return u.moduleChip(gtx, clickOf(r.chips, m), m) })
				}
				return kit.Flow(gtx, 6, chips...)
			}))
	}
	if r.report != nil {
		parts = append(parts, u.importReportParts(r, *r.report)...)
	}
	return parts
}

// moduleChip is a module named as a chip, which shows it when clicked.
func (u *ui) moduleChip(gtx C, click *widget.Clickable, module string) D {
	return u.chip(gtx, click, module, false, u.th.C.Text, false, nil)
}

func (u *ui) importReportParts(r *fetchReport, rep importReport) []func(C) D {
	th, tr := u.th, u.tr
	c := th.C
	cnt := rep.counts
	var parts []func(C) D
	parts = append(parts, func(gtx C) D {
		type chip struct {
			state  kit.State
			glyph  string
			text   string
			muted  bool
			hidden bool
		}
		chips := []chip{
			{kit.StateGood, "circle-check", tr.T("mibImport.summary.modules", "count", cnt.modules), false, false},
			{kit.StateWarn, "triangle-alert", tr.T("mibImport.summary.warned", "count", cnt.warned), false, cnt.warned == 0},
			{kit.StateBad, "circle-alert", tr.T("mibImport.summary.errored", "count", cnt.errored), false, cnt.errored == 0},
			{kit.StateBad, "circle-x", tr.T("mibImport.summary.failed", "count", cnt.failed), false, cnt.failed == 0},
			{kit.StateBad, "circle-x", tr.T("mibImport.summary.errors", "count", cnt.errors), false, cnt.errors == 0},
			{kit.StateValue, "", tr.T("mibImport.summary.setAside", "count", cnt.setAside), true, cnt.setAside == 0},
			{kit.StateValue, "", tr.T("mibImport.summary.ignored", "count", cnt.ignored), true, cnt.ignored == 0},
		}
		var ws []func(C) D
		for _, ch := range chips {
			if ch.hidden {
				continue
			}
			col := c.Kind(ch.state)
			if ch.muted {
				col = c.Muted
			}
			ws = append(ws, func(gtx C) D { return u.statePill(gtx, ch.glyph, ch.text, col) })
		}
		return kit.Flow(gtx, 6, ws...)
	})
	if len(rep.errors) > 0 {
		parts = append(parts, u.subhead(tr.T("mibImport.errorsTitle")))
		for _, e := range rep.errors {
			why := e.err
			if e.reason != "" {
				why = tr.T(importErrorKey + e.reason)
			}
			why = cmpOr(u.refusal(e.code), why)
			parts = append(parts, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(th.Code(12, c.Muted, shortPath(e.fileName, 2)).Layout),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, th.Label(12, c.Bad, why).Wrapped(3).Layout),
				)
			})
		}
	}
	if len(rep.modules) > 0 {
		parts = append(parts, u.subhead(tr.T("mibImport.modulesTitle")))
		for _, row := range rep.modules {
			parts = append(parts, func(gtx C) D { return u.importRowView(gtx, r, row) })
		}
	}
	if len(rep.ignored) > 0 {
		parts = append(parts, func(gtx C) D {
			glyph := "chevron-right"
			if r.showIgnored {
				glyph = "chevron-down"
			}
			return u.rows(gtx, 4,
				func(gtx C) D {
					return th.Folding(gtx, &r.ignoredBtn, r.showIgnored, func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 13, c.Muted) }),
							layout.Rigid(layout.Spacer{Width: 4}.Layout),
							layout.Rigid(th.Label(13, c.Text, tr.T("mibImport.ignoredTitle", "count", cnt.ignored)).Bold().Layout),
						)
					})
				},
				func(gtx C) D {
					var ws []func(C) D
					for _, g := range rep.ignored {
						ws = append(ws, th.Label(12, c.Muted, tr.T(importKindKey+g.kind)+"  "+strconv.Itoa(len(g.files))).Layout)
					}
					return kit.Flow(gtx, 12, ws...)
				},
			)
		})
		if r.showIgnored {
			for _, g := range rep.ignored {
				parts = append(parts, th.Label(12, c.Muted, tr.T(importKindKey+g.kind)).Bold().Layout)
				for _, f := range g.files {
					parts = append(parts, th.Code(12, c.Muted, shortPath(f, 3)).Layout)
				}
			}
		}
	}
	return parts
}

// importRowView is one module of the report: its line, and what it says
// when unfolded.
func (u *ui) importRowView(gtx C, r *fetchReport, row importRow) D {
	th, tr := u.th, u.tr
	c := th.C
	open := r.open[row.module]
	status := ""
	if row.load != nil {
		status = row.load.status
	}
	head := func(gtx C) D {
		return th.Folding(gtx, clickOf(r.heads, row.module), open, func(gtx C) D {
			glyph := "chevron-right"
			if open {
				glyph = "chevron-down"
			}
			glyphState := cmp.Or(verdictIcons[status], "circle-dot")
			var badges []func(C) D
			badge := func(col color.NRGBA, s string) layout.Widget {
				return func(gtx C) D { return th.Tag(gtx, col, s) }
			}
			switch status {
			case "failed":
				badges = append(badges, badge(c.Bad, tr.T("mibImport.row.fail")))
			case "error":
				badges = append(badges, badge(c.Bad, tr.T("mibImport.row.errors", "count", row.load.count)))
			case "warning":
				badges = append(badges, badge(c.Warn, tr.T("mibImport.row.warnings", "count", row.load.count)))
			}
			switch row.outcome {
			case app.ImportOutcomeReplaced:
				badges = append(badges, badge(c.Muted, tr.T("mibImport.row.replaced")))
			case app.ImportOutcomePresent:
				badges = append(badges, badge(c.Muted, tr.T("mibImport.row.present")))
			}
			if len(row.setAside) > 0 {
				badges = append(badges, badge(c.Muted, tr.T("mibImport.row.setAside", "count", len(row.setAside))))
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 13, c.Muted) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyphState, 14, verdictColour(c, status)) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.Code(13, c.Text, row.module).Bold().Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Flexed(1, th.Code(12, c.Muted, shortPath(row.source, 2)).Layout),
				layout.Rigid(func(gtx C) D { return kit.Flow(gtx, 4, badges...) }),
			)
		})
	}
	if !open {
		return head(gtx)
	}
	var body []func(C) D
	fact := func(k, v string, mono bool) layout.Widget {
		return func(gtx C) D {
			val := th.Label(12, c.Text, v).Wrapped(3)
			if mono {
				val = th.Code(12, c.Text, v).Wrapped(3)
			}
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Dp(130)
					return layout.Inset{Right: 8}.Layout(gtx, th.Label(12, c.Muted, k).Layout)
				}),
				layout.Flexed(1, val.Layout),
			)
		}
	}
	body = append(body, fact(tr.T("mibImport.detail.storedAs"), row.storedAs, true), fact(tr.T("mibImport.detail.source"), row.source, true))
	if row.date != "" {
		body = append(body, fact(tr.T("mibImport.detail.date"), row.date, false))
	}
	if row.replaced != "" {
		body = append(body, fact(tr.T("mibImport.detail.replaced"), row.replaced+" — "+tr.T("mibImport.detail.backup"), false))
	}
	if status == "failed" {
		d := row.load.diagnosis
		if d == nil {
			d = &mib.LoadDiagnosis{Summary: row.load.err}
		}
		if r.diag == nil {
			r.diag = map[string]*diagnosisView{}
		}
		dv := r.diag[row.module]
		if dv == nil {
			dv = &diagnosisView{}
			r.diag[row.module] = dv
		}
		body = append(body, func(gtx C) D { return u.diagnosis(gtx, dv, d, row.storedAs, row.load.err) })
	}
	if status == "error" && row.load.detail != "" {
		body = append(body, th.Label(12, c.Text, row.load.detail).Wrapped(4).Layout,
			th.Label(12, c.Muted, tr.T("mibImport.detail.analysis")).Wrapped(4).Layout)
	}
	if row.load != nil && len(row.load.warnings) > 0 {
		for _, w := range row.load.warnings {
			body = append(body, func(gtx C) D {
				pos := ""
				if w.Line > 0 {
					pos = "  " + tr.T("mibImport.line", "line", w.Line)
				}
				return u.rows(gtx, 1,
					th.Label(12, c.Warn, tr.T(importWarnKey+w.Code)+pos).Bold().Layout,
					th.Label(12, c.Muted, w.Message).Wrapped(4).Layout)
			})
		}
		if slices.ContainsFunc(row.load.warnings, func(w mib.Diagnostic) bool { return slices.Contains(repairable, w.Code) }) {
			body = append(body, th.Label(12, c.Muted, tr.T("mibImport.tolerated")).Wrapped(4).Layout)
		}
	}
	if len(row.setAside) > 0 {
		body = append(body, th.Label(12, c.Muted, tr.T("mibImport.detail.setAside")).Bold().Layout)
		for _, v := range row.setAside {
			body = append(body, func(gtx C) D {
				children := []layout.FlexChild{
					layout.Flexed(1, th.Code(12, c.Text, shortPath(v.source, 2)).Layout),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(th.Label(12, c.Muted, tr.T(importLostKey+v.reason)).Layout),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(th.Label(12, c.Muted, v.date).Layout),
				}
				if canChoose(v) {
					children = append(children, layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(func(gtx C) D { return u.useVersionButton(gtx, r, v) }))
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
			})
		}
	}
	if row.load != nil && status != "ok" {
		body = append(body, th.Button(clickOf(r.editors, row.module), kit.Primary, tr.T("mibLibrary.openInEditor")).WithIcon("book-marked").Smaller().Layout)
	}
	return u.rows(gtx, 6, head, func(gtx C) D {
		return layout.Inset{Left: 20}.Layout(gtx, func(gtx C) D { return u.stack(gtx, 6, body) })
	})
}

// useVersionButton imports a version set aside in place of the one kept.
func (u *ui) useVersionButton(gtx C, r *fetchReport, v setAsideVersion) D {
	label := u.tr.T("mibImport.useVersion")
	if r.choosing == v.path {
		label = u.tr.T("mibImport.usingVersion")
	}
	tip := r.useTips[v.path]
	if tip == nil {
		tip = new(kit.Tip)
		r.useTips[v.path] = tip
	}
	return u.th.Tip(tip, u.tr.T("mibImport.useVersionHint")).Layout(gtx,
		u.th.Button(clickOf(r.use, v.path), kit.Secondary, label).Smaller().Off(r.choosing != "" || u.imp.running || u.mib.loading).Layout)
}

// diagnosisView is MibDiagnosis.svelte's state: whether the loader's own
// message is unfolded, and the stage's tip.
type diagnosisView struct {
	raw      widget.Clickable
	open     bool
	stageTip kit.Tip
}

// diagnosis is MibDiagnosis.svelte: one file's load diagnosis — the stage
// it stopped at, the located problems, the imports it could not satisfy,
// the hints, and the loader's message on demand.
func (u *ui) diagnosis(gtx C, dv *diagnosisView, d *mib.LoadDiagnosis, fileName, summary string) D {
	if d == nil {
		return D{}
	}
	th, tr := u.th, u.tr
	c := th.C
	if dv.raw.Clicked(gtx) {
		dv.open = !dv.open
	}
	name := cmp.Or(fileName, d.FileName)
	said := cmp.Or(summary, d.Summary)
	var rows []func(C) D
	rows = append(rows, func(gtx C) D {
		var ws []func(C) D
		ws = append(ws, th.Code(12, c.Text, name).Bold().Layout)
		if d.Stage != "" {
			// The stage's title says what it measures, as .diag-stage's does.
			ws = append(ws, func(gtx C) D {
				return th.Tip(&dv.stageTip, tr.T("app.mibDrop.stageHint")).Layout(gtx, func(gtx C) D {
					return th.Tag(gtx, c.Warn, tr.T(dropStageKey+d.Stage))
				})
			})
		}
		if d.ModuleName != "" {
			ws = append(ws, th.Code(12, c.Muted, d.ModuleName).Layout)
		}
		return kit.Flow(gtx, 8, ws...)
	})
	col := c.Text
	if d.Loaded && d.Stage == "loaded" {
		col = c.Good
	}
	rows = append(rows, th.Label(13, col, said).Wrapped(6).Layout)
	for _, x := range d.Diagnostics[:min(12, len(d.Diagnostics))] {
		rows = append(rows, func(gtx C) D {
			s := x.Message
			if x.Line > 0 {
				s = tr.T("app.mibDrop.at", "line", x.Line, "column", x.Column) + "  " + s
			}
			return th.Label(12, c.Text, "• "+s).Wrapped(4).Layout(gtx)
		})
	}
	if len(d.Missing) > 0 {
		rows = append(rows, th.Label(12, c.Muted, tr.T("app.mibDrop.missingImports")).Bold().Layout)
		for _, m := range d.Missing {
			rows = append(rows, func(gtx C) D {
				var parts []func(C) D
				parts = append(parts, func(gtx C) D {
					line := tr.T(dropReasonKey + m.Reason)
					if len(m.Symbols) > 0 {
						line += "  " + tr.T("app.mibDrop.usedFor", "symbols", strings.Join(m.Symbols, ", "))
					}
					return layout.Flex{}.Layout(gtx,
						layout.Rigid(th.Code(12, c.Text, "• "+m.Module).Layout),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Flexed(1, th.Label(12, c.Muted, line).Wrapped(3).Layout),
					)
				})
				if m.Cause != "" {
					parts = append(parts, func(gtx C) D {
						return layout.Inset{Left: 12}.Layout(gtx, th.Label(12, c.Muted, m.Cause).Wrapped(4).Layout)
					})
				}
				return u.stack(gtx, 2, parts)
			})
		}
	}
	for _, h := range d.Hints {
		rows = append(rows, th.Code(12, c.Text, h).Wrapped(20).Layout)
	}
	if d.Detail != "" {
		rows = append(rows, func(gtx C) D {
			glyph := "chevron-right"
			if dv.open {
				glyph = "chevron-down"
			}
			return th.Folding(gtx, &dv.raw, dv.open, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 12, c.Muted) }),
					layout.Rigid(layout.Spacer{Width: 4}.Layout),
					layout.Rigid(th.Label(12, c.Muted, tr.T("app.mibDrop.rawDetail")).Layout),
				)
			})
		})
		if dv.open {
			rows = append(rows, th.Code(11, c.Muted, d.Detail).Wrapped(40).Layout)
		}
	}
	return u.framed(gtx, c.Border, func(gtx C) D { return u.stack(gtx, 4, rows) })
}
