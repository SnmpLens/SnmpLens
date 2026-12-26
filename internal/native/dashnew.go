package native

import (
	"image"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// What is done to a whole dashboard: one started, one arranged, one kept as a
// preset for other devices, one deleted.

// newBoard is the dialog that starts one: the device it is of, and what it
// starts from.
type newBoard struct {
	dlg           kit.Dialog
	device, start kit.Select
	devices       []string
	presets       []preset.Info
	ok, cancel    widget.Clickable
	busy          bool
	problem       string
	// then is what comes with it, once it is open.
	then func()
}

// The questions asked before something is lost, or about a name.
const (
	askLeave = iota
	askRemove
	askKeep
	askOver // saving in the place of what somebody saved meanwhile
)

type boardQuestion struct {
	dlg     kit.Dialog
	of      int
	yes, no widget.Clickable
	name    widget.Editor
	busy    bool
	problem string
}

// modal says whether a dialog is over the page.
func (p *dashPage) modal() bool {
	return p.form != nil || p.adding != nil || p.starting != nil || p.asking != nil
}

// escape steps back out of what is open over the page, or says there is
// nothing: the board being arranged is not left by a key.
func (p *dashPage) escape() bool {
	switch {
	case p.adding != nil && p.adding.calc != nil:
		p.adding.calc = nil
	case p.adding != nil:
		p.adding.close()
		p.adding = nil
	case p.form != nil:
		p.form = nil
	case p.asking != nil:
		p.asking = nil
	case p.starting != nil:
		p.starting = nil
	case p.full != "":
		p.full = ""
	default:
		return false
	}
	return true
}

// boardButtons are what the page offers beside the boards.
func (u *ui) boardButtons(gtx C, of board) D {
	b, tr := &u.dash.bar, u.tr
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(u.barFor(&b.create, accounts.Operator, "plus", tr.T("native.dash.newBoard"))),
		layout.Rigid(u.barFor(&b.edit, accounts.Operator, "pencil", tr.T("native.dash.arrange"))),
		layout.Rigid(func(gtx C) D {
			// A preset is bound to one device at a time.
			if len(of.sessions) > 1 && of.sessions[0].Preset.Board != "" {
				return u.barIcon(gtx, &b.keep, "file-plus", tr.T("native.dash.keepShared"), true)
			}
			return u.barFor(&b.keep, accounts.Operator, "file-plus", tr.T("native.dash.keepAsPreset"))(gtx)
		}),
		// Its sessions go with it, and what they read.
		layout.Rigid(u.barFor(&b.remove, accounts.Admin, "trash-2", tr.T("native.dash.deleteBoard"))),
	)
}

// boardsUpdate reads what is done to whole boards, and says whether the page
// has to be read again.
func (u *ui) boardsUpdate(gtx C, f frame) bool {
	p := &u.dash
	b := &p.bar
	draft, rev := p.draft, 0
	if draft != nil {
		rev = draft.rev
	}
	if (b.create.click.Clicked(gtx) || b.begin.click.Clicked(gtx)) && draft == nil {
		u.openNewBoard(nil)
	}
	if draft == nil && len(f.board.sessions) > 0 {
		if b.edit.click.Clicked(gtx) {
			u.openDraft(f)
		}
		if b.keep.click.Clicked(gtx) {
			p.asking = &boardQuestion{of: askKeep}
			single(&p.asking.name, boardName(f.board))
		}
		if b.remove.click.Clicked(gtx) {
			p.asking = &boardQuestion{of: askRemove}
		}
	}
	u.newBoardUpdate(gtx)
	u.questionUpdate(gtx, f)
	u.addUpdate(gtx)
	return p.draft != draft || draft != nil && draft.rev != rev
}

func boardName(b board) string {
	s := b.sessions[0]
	if s.Preset != nil && s.Preset.Name != "" {
		return s.Preset.Name
	}
	return s.Name
}

// boardDialogs draws what is open over the page.
func (u *ui) boardDialogs(gtx C, f frame) {
	p := &u.dash
	if p.starting != nil {
		u.newBoardView(gtx)
	}
	if p.asking != nil {
		u.questionView(gtx, f)
	}
	if p.adding != nil {
		u.addView(gtx)
	}
}

// openNewBoard asks what a new dashboard is of; then is done once it is open.
func (u *ui) openNewBoard(then func()) {
	n := &newBoard{then: then}
	for _, t := range u.app.Targets().List {
		n.devices = append(n.devices, t.Address)
	}
	u.dash.starting = n
	src := u.app
	go func() {
		list := bindable(src.ListPresets())
		u.m.post(func() { n.presets = list })
	}()
}

func (u *ui) newBoardUpdate(gtx C) {
	n := u.dash.starting
	if n == nil {
		return
	}
	n.device.Update(gtx, len(n.devices))
	n.start.Update(gtx, len(n.presets)+1)
	if n.dlg.Dismissed(gtx) || n.cancel.Clicked(gtx) {
		u.dash.starting = nil
		return
	}
	if !n.ok.Clicked(gtx) || n.busy || n.device.Selected >= len(n.devices) {
		return
	}
	target := n.devices[n.device.Selected]
	if i := n.start.Selected - 1; i >= 0 && i < len(n.presets) {
		n.busy, n.problem = true, ""
		src, file := u.app, n.presets[i].File
		go func() {
			b, err := src.DraftPreset(file, target)
			u.m.post(func() {
				n.busy = false
				if u.dash.starting != n {
					return // given up since
				}
				if err != nil {
					n.problem = u.reason(err)
					return
				}
				u.startBoard(target, b, n.then)
			})
		}()
		return
	}
	u.startBoard(target, engine.Board{Name: u.tr.T("native.dash.newName"), IntervalMs: 30000}, n.then)
}

// newBoardID is the session a new dashboard is of until it is saved.
const newBoardID = "new"

// isNewBoard says whether a session is one that does not exist yet: a new
// dashboard's, or a device's that joined one.
func isNewBoard(id string) bool { return strings.HasPrefix(id, newBoardID) }

// startBoard opens a dashboard that is nowhere yet.
func (u *ui) startBoard(target string, b engine.Board, then func()) {
	p := &u.dash
	p.starting, p.full = nil, ""
	d := newDraft(newBoardID, []storage.Session{{
		ID: newBoardID, Name: b.Name, Targets: []string{target}, IntervalMs: b.IntervalMs, Calcs: b.Calcs,
		Preset: &storage.SessionPreset{Name: b.Name, FormatVersion: preset.FormatVersion, Widgets: b.Widgets},
	}})
	d.fresh = true
	p.draft = d
	if then != nil {
		then()
	}
}

func (u *ui) newBoardView(gtx C) {
	n := u.dash.starting
	th, tr := u.th, u.tr
	c := th.C
	th.Dialog(&n.dlg, tr.T("native.dash.newBoard")).WithIcon("plus").Wide(520).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, func(gtx C) D {
				if len(n.devices) == 0 {
					return th.Label(13, c.Muted, tr.T("native.dash.noTarget")).Wrapped(4).Layout(gtx)
				}
				labels := targetLabels(u.monitor.book)
				devices := make([]string, len(n.devices))
				for i, t := range n.devices {
					devices[i] = u.anon.shownTarget(labels, t)
				}
				starts := []string{tr.T("native.dash.fromNothing")}
				for _, p := range n.presets {
					starts = append(starts, presetLabel(p))
				}
				rows := []layout.Widget{
					u.fld(tr.T("native.dash.device"), th.Select(&n.device, devices...).Layout, tr.T("native.dash.deviceHint")),
					u.fld(tr.T("native.dash.startFrom"), th.Select(&n.start, starts...).Layout, tr.T("native.dash.startHint")),
				}
				if n.problem != "" {
					rows = append(rows, th.Label(12, c.Bad, n.problem).Wrapped(4).Layout)
				}
				return u.rows(gtx, 14, rows...)
			})
		},
		func(gtx C) D {
			said := tr.T("common.next")
			if n.busy {
				said = tr.T("common.working")
			}
			return u.dialogButtons(gtx,
				th.Button(&n.cancel, kit.Secondary, tr.T("common.cancel")),
				th.Button(&n.ok, kit.Primary, said).Off(n.busy || len(n.devices) == 0))
		})
}

// dialogButtons are a dialog's, at its right.
func (u *ui) dialogButtons(gtx C, buttons ...kit.ButtonStyle) D {
	children := []layout.FlexChild{layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} })}
	for i, b := range buttons {
		if i > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Width: 10}.Layout))
		}
		children = append(children, layout.Rigid(b.Layout))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

func (u *ui) questionUpdate(gtx C, f frame) {
	p := &u.dash
	q := p.asking
	if q == nil {
		return
	}
	entered := submitted(gtx, &q.name)
	if q.dlg.Dismissed(gtx) || q.no.Clicked(gtx) {
		p.asking = nil
		return
	}
	if !(q.yes.Clicked(gtx) || entered) || q.busy {
		return
	}
	src := u.app
	switch q.of {
	case askLeave:
		p.asking, p.draft = nil, nil
	case askOver:
		if p.asking = nil; p.draft != nil {
			p.draft.catchUp(f.sessions)
			u.saveDraft()
		}
	case askKeep:
		name := strings.TrimSpace(q.name.Text())
		if name == "" || len(f.board.sessions) == 0 {
			return
		}
		b := boardWas(f.board.sessions[0])
		b.Name = name
		q.busy, q.problem = true, ""
		go func() {
			file, err := src.AddPreset(b.Preset(true))
			if err == nil {
				u.m.tell(message{key: "native.dash.keptAsPreset", args: []any{"file", file}}, kit.StateGood)
			}
			u.m.post(func() {
				q.busy = false
				if err != nil {
					q.problem = u.presetProblem(err)
					return
				}
				u.readPresets()
				if p.asking == q {
					p.asking = nil
				}
			})
		}()
	case askRemove:
		var ids []string
		for _, s := range f.board.sessions {
			ids = append(ids, s.ID)
		}
		q.busy, q.problem = true, ""
		go func() {
			var err error
			for _, id := range ids {
				_ = src.MonitorStop(id)
				if err = src.MonitorDeleteSession(id); err != nil {
					break
				}
			}
			if rerr := u.m.reload(false); err == nil {
				err = rerr
			}
			u.m.post(func() {
				q.busy = false
				if err != nil {
					q.problem = u.reason(err)
				} else if p.asking == q {
					p.asking = nil
				}
			})
		}()
	}
}

// presetProblem is why a preset was refused, in the window's words.
func (u *ui) presetProblem(err error) string {
	if e, ok := err.(preset.Error); ok {
		return u.tr.T(e.Message, presetArgs(e.Args)...)
	}
	return u.reason(err)
}

func (u *ui) questionView(gtx C, f frame) {
	q := u.dash.asking
	th, tr := u.th, u.tr
	var title, icon, said, yes string
	kind := kit.Danger
	switch q.of {
	case askLeave:
		title, icon, said, yes = tr.T("native.dash.leaveTitle"), "undo-2", tr.T("native.dash.leaveSaid"), tr.T("native.dash.leaveYes")
	case askOver:
		title, icon, said, yes = tr.T("native.dash.overTitle"), "circle-alert", tr.T("native.dash.overSaid"), tr.T("native.dash.overYes")
		if d := u.dash.draft; d != nil {
			if o := d.overtaken(f.sessions); o.gone {
				title, said = tr.T("native.dash.againTitle"), tr.T("native.dash.againSaid")
				yes, kind = tr.T("common.save"), kit.Primary
			} else if o.is {
				said = u.overtakenSaid(o) + " " + said
			}
		}
	case askRemove:
		title, icon, yes = tr.T("native.dash.deleteBoard"), "trash-2", tr.T("common.delete")
		if len(f.board.sessions) > 0 {
			said = tr.T("native.dash.deleteSaid", "name", boardName(f.board), "devices", u.targetsShown(f.board.sessions))
		}
	default:
		title, icon, said, yes = tr.T("native.dash.keepAsPreset"), "file-plus", tr.T("native.dash.keepSaid"), tr.T("common.save")
		kind = kit.Primary
	}
	th.Dialog(&q.dlg, title).WithIcon(icon).Wide(500).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, func(gtx C) D {
				var rows []layout.Widget
				if q.of == askKeep {
					rows = append(rows, u.fld(tr.T("common.name"), th.Field(&q.name, "").Layout, ""))
				}
				rows = append(rows, th.Label(13, th.C.Text, said).Wrapped(6).Layout)
				if q.problem != "" {
					rows = append(rows, th.Label(12, th.C.Bad, q.problem).Wrapped(4).Layout)
				}
				return u.rows(gtx, 12, rows...)
			})
		},
		func(gtx C) D {
			return u.dialogButtons(gtx,
				th.Button(&q.no, kit.Secondary, tr.T("common.cancel")),
				th.Button(&q.yes, kind, yes).Off(q.busy))
		})
}
