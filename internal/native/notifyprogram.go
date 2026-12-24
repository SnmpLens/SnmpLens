package native

import (
	"runtime"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/notify"
)

// A program destination runs a program of the person's for each alert. It has
// no message to write either: what is beside its fields says what the program
// is given, and what the last test came to. The classic window does not make
// one, since nothing the renderer calls may choose what is run here.

type programForm struct {
	path, args, timeout widget.Editor
	browse              widget.Clickable
	noPath              bool
	// run is what the last test came to.
	run *engine.ProgramRun
}

func (f *programForm) load(c notify.ProgramConfig) {
	single(&f.path, c.Path)
	f.args.SetText(strings.Join(c.Args, "\n"))
	if c.TimeoutSec == 0 {
		c.TimeoutSec = notify.DefaultProgramTimeout
	}
	single(&f.timeout, strconv.Itoa(c.TimeoutSec))
}

// value is the program as the form describes it: an argument a line, as it is
// written, and a line left empty is none.
func (f *programForm) value() notify.ProgramConfig {
	c := notify.ProgramConfig{Path: strings.TrimSpace(f.path.Text()),
		TimeoutSec: numberOr(&f.timeout, notify.DefaultProgramTimeout)}
	for line := range strings.Lines(f.args.Text()) {
		if line = strings.TrimRight(line, "\r\n"); strings.TrimSpace(line) != "" {
			c.Args = append(c.Args, line)
		}
	}
	return c
}

func (u *ui) updateProgramSink(gtx C, e *sinkEditor) {
	f := &e.program
	if f.noPath && strings.TrimSpace(f.path.Text()) != "" {
		f.noPath = false
	}
	if !f.browse.Clicked(gtx) {
		return
	}
	dialogs := u.files
	if dialogs == nil {
		u.m.tell(message{text: errNoDialogs.Error()}, kit.StateBad)
		return
	}
	title := u.tr.T("notify.program.path")
	go func() {
		path, err := dialogs.OpenFile(app.FileDialog{Title: title, Filters: []app.FileFilter{anyFilter}})
		if err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
			return
		}
		if path != "" {
			u.m.post(func() { f.path.SetText(path) })
		}
	}()
}

// testProgram runs a program as a test: from the editor, what it came to is
// shown there; from its row, it is said.
func (u *ui) testProgram(cfg notify.SinkConfig, which string) {
	f := &u.settings.notify
	f.testing = which
	src, gen, e := u.app, f.gen, f.sink
	if e != nil {
		e.program.run = nil
	}
	go func() {
		run, err := src.TestProgram(cfg)
		if err != nil {
			run.Error = err.Error()
		}
		if run.Error != "" {
			u.m.tell(message{key: "notify.testFailed", args: []any{"error", run.Error}}, kit.StateBad)
		} else {
			u.m.tell(message{key: "notify.program.testRan", args: []any{"ms", run.TookMs}}, kit.StateGood)
		}
		u.m.post(func() {
			if f.gen != gen {
				return
			}
			f.testing = ""
			if e != nil && f.sink == e {
				e.program.run = &run
			}
		})
	}()
}

// programSinkConfig is the fields under the destination's name.
func (u *ui) programSinkConfig(e *sinkEditor) []layout.Widget {
	f := &e.program
	th, tr := u.th, u.tr
	where, example := tr.T("notify.program.runsAsYou"), exampleProgram
	if folder := u.settings.notify.programs.Folder; folder != "" {
		where, example = tr.T("notify.program.runsAsService", "folder", folder), folder
	}
	path := func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, th.Field(&f.path, example).Code().Wrong(f.noPath).Layout),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(th.Button(&f.browse, kit.Secondary, tr.T("notify.program.browse")).WithIcon("folder-open").Layout),
		)
	}
	if f.noPath {
		field := path
		path = func(gtx C) D {
			return u.rows(gtx, 4, field, u.problemLine(problem{text: tr.T("notify.program.needPath"), bad: true}))
		}
	}
	return []layout.Widget{
		u.fld(tr.T("notify.program.path"), path, where),
		u.fld(tr.T("notify.program.args"), th.Field(&f.args, "--queue\nnetwork").Rows(4).Code().Layout, tr.T("notify.program.argsHint")),
		u.fld(tr.T("notify.program.timeout"), th.Field(&f.timeout, strconv.Itoa(notify.DefaultProgramTimeout)).Code().Wide(110).Layout,
			tr.T("notify.program.timeoutHint", "max", notify.MaxProgramTimeout)),
	}
}

// programSinkGives is beside the fields, where the other kinds have a message.
func (u *ui) programSinkGives(gtx C) D {
	f := &u.settings.notify.sink.program
	th, tr := u.th, u.tr
	c := th.C
	box := func(w ...layout.Widget) layout.Widget {
		return func(gtx C) D {
			return boxed(gtx, c.Card, c.Border, 5, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.UniformInset(10).Layout(gtx, func(gtx C) D { return u.rows(gtx, 6, w...) })
			})
		}
	}
	names := make([]func(C) D, 0, 20)
	for _, n := range notify.ProgramVariables() {
		names = append(names, th.Code(11, c.TextLight, n).Layout)
	}
	rows := []layout.Widget{
		th.Label(13, c.Text, tr.T("notify.program.sentTitle")).Bold().Layout,
		u.iconNote("file", tr.T("notify.program.sentStdin")),
		u.iconNote("tag", tr.T("notify.program.sentEnv")),
		box(func(gtx C) D { return kit.Flow(gtx, 8, names...) }),
		u.iconNote("shield", tr.T("notify.program.sentUntrusted")),
		u.iconNote("refresh-cw", tr.T("notify.program.sentResult")),
	}
	if r := f.run; r != nil {
		result := []layout.Widget{th.Label(12, c.TextLight, tr.T("notify.program.testTitle")).Medium().Layout}
		if r.Error != "" {
			result = append(result, th.Label(12, c.Bad, r.Error).Wrapped(6).Layout)
		} else {
			result = append(result, th.Label(12, c.Good, tr.T("notify.program.testRan", "ms", r.TookMs)).Layout)
		}
		if r.Output != "" {
			result = append(result, th.Code(12, c.Text, r.Output).Wrapped(40).Layout)
		} else {
			result = append(result, u.sub(tr.T("notify.program.testQuiet")))
		}
		rows = append(rows, box(result...))
	}
	return u.rows(gtx, 12, rows...)
}

// exampleProgram is what the path's field shows while it is empty.
var exampleProgram = func() string {
	if runtime.GOOS == "windows" {
		return `C:\Scripts\ticket.bat`
	}
	return "/usr/local/bin/ticket"
}()
