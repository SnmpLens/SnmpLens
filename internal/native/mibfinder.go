package native

import (
	"strings"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/mibfetch"
)

// The MIB finder (mib/MibFinder.svelte, design/mib-workshop.md, step 4):
// which module defines an OID, from the index SnmpLens embeds, on this
// machine, and fetching it. A fetch brings the module with what it imports,
// each file checked against the index, and imports it as a drop is
// imported; then the MIBs are loaded again and the OID asked about again,
// because only a load says how deep a module goes. What it decides is
// utils/mibFinder.js's, ported and held to its cases.

// finderSource is what the finder asks beyond the Library's calls.
type finderSource interface {
	MibIndexFind(oid string, prefs app.MibSourcePrefs) (app.MibFinding, error)
}

// The kinds of what a fetch did for the OID (fetchOutcome).
const (
	findDeeper  = "deeper"
	findSame    = "same"
	findProblem = "problem"
)

// finderOutcome is what the last fetch did.
type finderOutcome struct {
	kind    string
	problem *mibfetch.Problem
	module  string
	count   int
	missing []string
	named   string
}

// mibFinder is the dialog's state.
type mibFinder struct {
	open  bool
	dlg   kit.Dialog
	input widget.Editor
	// focus puts the keyboard in the field on the next frame.
	focus bool
	// finding is MibIndexFind's answer for the OID asked last; failure what
	// went wrong instead.
	finding   *app.MibFinding
	failure   string
	searching bool
	// token is the latest search: an answer to an earlier one is dropped.
	token int
	// fetching is "source/module" while it is fetched.
	fetching string
	outcome  *finderOutcome
	// report is the import of the last fetch, when it has something to
	// read, drawn as the Library's report is.
	report *fetchReport

	find, close, library, allOff widget.Clickable
	fetch, settings              map[string]*widget.Clickable
	list                         widget.List
}

// namedShortOfAnObject is mibFinder.js's: whether an OID's details say no
// loaded MIB names it down to an object — where "find its MIB" is offered. An
// instance of an object the MIBs know carries its syntax; details not there
// (ok false) offer nothing.
func namedShortOfAnObject(info mib.OidInfo, ok bool) bool {
	return ok && info.Syntax == ""
}

// oidDepth is depthOf: how many arcs a dotted OID has, 0 for none.
func oidDepth(oid string) int {
	s := strings.TrimPrefix(oid, ".")
	if s == "" {
		return 0
	}
	return strings.Count(s, ".") + 1
}

// fetchOutcomeOf is fetchOutcome: deeper when the loaded MIBs now name the
// OID further down than before the fetch, else same — the module came and
// does not define the OID, which is then what no source does. No answer
// after the fetch is not progress.
func fetchOutcomeOf(before, after *app.MibFinding) string {
	at := func(f *app.MibFinding) string {
		if f == nil {
			return ""
		}
		return f.At
	}
	if oidDepth(at(after)) > oidDepth(at(before)) {
		return findDeeper
	}
	return findSame
}

// candidateKey is what a candidate is told apart by: its source and module.
func candidateKey(c app.MibCandidate) string { return c.Source + "/" + c.Module }

// openFinder is findMibOf: the finder on oid, asked at once, or empty with
// the keyboard in its field.
func (u *ui) openFinder(oid string) {
	fd := &u.finder
	if fd.fetching != "" {
		// A fetch under way keeps the dialog as it is.
		fd.open = true
		return
	}
	*fd = mibFinder{open: true, token: fd.token}
	fd.input.SingleLine, fd.input.Submit = true, true
	fd.input.SetText(oid)
	fd.list.Axis = layout.Vertical
	fd.fetch, fd.settings = map[string]*widget.Clickable{}, map[string]*widget.Clickable{}
	if strings.TrimSpace(oid) != "" {
		u.finderSearch(oid)
		return
	}
	fd.focus = true
}

// closeFinder closes the dialog, never while a fetch runs.
func (u *ui) closeFinder() {
	if u.finder.fetching != "" {
		return
	}
	u.finder.open = false
}

// finderSearch asks the index which modules may define the OID, the sources
// in the person's order.
func (u *ui) finderSearch(value string) {
	fd := &u.finder
	wanted := strings.TrimSpace(value)
	if wanted == "" {
		return
	}
	fd.token++
	token := fd.token
	fd.searching, fd.failure, fd.outcome, fd.report = true, "", nil, nil
	src := u.app
	go func() {
		answer, err := src.MibIndexFind(wanted, src.MibSources())
		u.m.post(func() {
			if fd.token != token {
				return
			}
			fd.searching = false
			if err != nil {
				fd.finding, fd.failure = nil, err.Error()
				return
			}
			fd.finding = &answer
		})
	}()
}

// finderFetch fetches a candidate with what it imports; then, when a file
// came in, the folder is listed again and the MIBs loaded, the import read
// as a report when it needs reading, and the OID asked again.
func (u *ui) finderFetch(before app.MibFinding, c app.MibCandidate) {
	fd := &u.finder
	if fd.fetching != "" || u.mib.loading {
		return
	}
	fd.fetching, fd.outcome, fd.report, fd.failure = candidateKey(c), nil, nil, ""
	src := u.app
	stop := func(failure string, outcome *finderOutcome) {
		u.m.post(func() {
			fd.fetching = ""
			fd.failure, fd.outcome = failure, outcome
		})
	}
	go func() {
		prefs := src.MibSources()
		res, err := src.MibIndexFetch(c.Source, c.Module, prefs)
		if err != nil {
			stop(err.Error(), nil)
			return
		}
		if res.Problem != nil {
			stop("", &finderOutcome{kind: findProblem, problem: res.Problem})
			return
		}
		reload := false
		for _, r := range res.Imported {
			if r.Outcome == app.ImportOutcomeImported || r.Outcome == app.ImportOutcomeReplaced {
				reload = true
			}
		}
		u.m.post(func() {
			finish := func() {
				diagnostics := u.mib.diagnostics
				go func() {
					report := buildImportReport(res.Imported, diagnostics, src.MibFileStatuses())
					after, err := src.MibIndexFind(before.OID, prefs)
					u.m.post(func() {
						fd.fetching = ""
						if report.needsAttention() {
							r := &fetchReport{report: &report}
							u.openReportIn(r)
							fd.report = r
						}
						if err != nil {
							fd.failure = err.Error()
							return
						}
						fd.finding = &after
						fd.outcome = &finderOutcome{kind: fetchOutcomeOf(&before, &after), module: c.Module,
							count: len(res.Fetched), missing: res.Missing, named: after.Named}
					})
				}()
			}
			if !reload {
				finish()
				return
			}
			go func() {
				_ = src.DetectMibFolder(src.GetPersistentMibDirectory())
				u.m.post(func() { u.reloadMibs(finish) })
			}()
		})
	}()
}

// finderLibrary is the same question in the Library, where every module on
// the OID's path is listed with its state, and the sources with them.
func (u *ui) finderLibrary() {
	fd := &u.finder
	wanted := strings.TrimSpace(fd.input.Text())
	if fd.finding != nil && fd.finding.OID != "" {
		wanted = fd.finding.OID
	}
	if wanted == "" || fd.fetching != "" {
		return
	}
	on := true
	u.openInLibrary("", wanted, "", &on)
	fd.open = false
}

// finderSettings opens the MIB settings, where a source is switched on and
// a module of the library switched on, and closes the finder.
func (u *ui) finderSettings() {
	u.finder.open = false
	u.openSettings()
	u.settings.nav.Selected = indexOfSection("mibs")
}

// updateFinder reads what the last frame's input asked of the dialog.
func (u *ui) updateFinder(gtx C) {
	fd := &u.finder
	if !fd.open {
		return
	}
	if fd.dlg.Dismissed(gtx) || fd.close.Clicked(gtx) {
		u.closeFinder()
		return
	}
	if fd.focus {
		fd.focus = false
		gtx.Execute(key.FocusCmd{Tag: &fd.input})
	}
	for {
		ev, ok := fd.input.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok && u.finderCanFind() {
			u.finderSearch(fd.input.Text())
		}
	}
	if fd.find.Clicked(gtx) && u.finderCanFind() {
		u.finderSearch(fd.input.Text())
	}
	if fd.library.Clicked(gtx) {
		u.finderLibrary()
		return
	}
	if fd.allOff.Clicked(gtx) {
		u.finderSettings()
		return
	}
	if f := fd.finding; f != nil {
		for _, c := range f.Candidates {
			if clickOf(fd.settings, candidateKey(c)).Clicked(gtx) {
				u.finderSettings()
				return
			}
			if clickOf(fd.fetch, candidateKey(c)).Clicked(gtx) {
				u.finderFetch(*f, c)
			}
		}
	}
	if fd.report != nil {
		// A file opened from the report closes the finder with it, as
		// ImportReport's dispatch('close') does.
		u.reportClicks(gtx, fd.report, func() { fd.open, fd.report = false, nil })
	}
}

// finderCanFind says whether Find may be pressed: something typed, nothing
// asked or fetched.
func (u *ui) finderCanFind() bool {
	fd := &u.finder
	return !fd.searching && fd.fetching == "" && strings.TrimSpace(fd.input.Text()) != ""
}
