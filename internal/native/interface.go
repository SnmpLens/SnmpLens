package native

import (
	"image"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/windowpref"
)

// This window is the default, and the classic one is kept beside it for
// whoever meets a problem here until it is fixed (internal/windowpref). What
// the window says of that: the welcome, once; the choice in Settings ›
// General; the header's button to report a problem.

// interfaceSource is what the choice is read and written through.
type interfaceSource interface {
	InterfaceGet() app.InterfaceChoice
	InterfaceSet(window string) (app.InterfaceChoice, error)
	InterfaceRestart() error
	// Welcomed and SetWelcomed are the Lifecycle's: the welcome is said once
	// per account.
	Welcomed() bool
	SetWelcomed() error
	// GoOnWithout and TryClassicAgain answer what Instead says: this window
	// opened in the classic one's place (instead.go).
	GoOnWithout() error
	TryClassicAgain() error
}

// interfaceForm is Settings › General's Interface section.
type interfaceForm struct {
	choice  app.InterfaceChoice
	pick    kit.Choice
	restart widget.Clickable
	report  widget.Clickable
	busy    bool
}

// interfaceWindows are the choices, in the segmented control's order.
var interfaceWindows = []string{"native", "webview"}

func (f *interfaceForm) load(c app.InterfaceChoice) {
	f.choice = c
	f.pick.Selected = max(0, indexIn(interfaceWindows, c.Window))
}

// welcome is the dialog the window opens with the first time it is the one
// SnmpLens opens.
type welcome struct {
	open bool
	// webview says whether the classic window can be offered: read once,
	// when the welcome opens.
	webview             bool
	dlg                 kit.Dialog
	report, classic, ok widget.Clickable
}

// reportProblem opens the issue form in the browser.
func (u *ui) reportProblem() {
	u.browse(u.app.InterfaceGet().Report)
}

// chooseInterface writes the window the next start opens.
func (u *ui) chooseInterface(window string) {
	f := &u.settings.iface
	c, err := u.app.InterfaceSet(window)
	f.load(c)
	if err != nil {
		u.m.tell(message{text: err.Error()}, kit.StateBad)
	}
}

// restartInterface starts SnmpLens again in the window chosen, and ends this
// one: off the window's goroutine, since what quits is the window.
func (u *ui) restartInterface() {
	u.settings.iface.busy = true
	go func() {
		if err := u.app.InterfaceRestart(); err != nil {
			u.m.tell(message{key: "settings.general.interfaceRestartFailed", args: []any{"error", err.Error()}}, kit.StateBad)
			u.m.post(func() { u.settings.iface.busy = false })
		}
	}()
}

// updateInterface reads what the section's controls were asked.
func (u *ui) updateInterface(gtx C) {
	f := &u.settings.iface
	if f.pick.Update(gtx) {
		if w := interfaceWindows[f.pick.Selected]; w == "webview" && !u.app.InterfaceGet().Ready {
			// Chosen, it would not open: what it needs is said instead.
			f.pick.Selected = 0
			u.openInstead(windowpref.Missing, false)
		} else {
			u.chooseInterface(w)
		}
	}
	if f.restart.Clicked(gtx) && !f.busy {
		u.restartInterface()
	}
	if f.report.Clicked(gtx) {
		u.browse(f.choice.Report)
	}
}

// interfaceSection is the webview's Interface fieldset.
func (u *ui) interfaceSection(gtx C) D {
	f := &u.settings.iface
	th, tr := u.th, u.tr
	hint := tr.T("settings.general.interfaceNativeHint")
	if f.choice.Window == "webview" {
		hint = tr.T("settings.general.interfaceClassicHint")
	}
	if u.team.now.Joined {
		hint = tr.T("native.server.classicAlone")
	}
	row := func(text string, button layout.Widget) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Label(13, th.C.TextLight, text).Wrapped(4).Layout),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Rigid(button),
			)
		})
	}
	return th.Section(gtx, tr.T("settings.general.interfaceTitle"), "monitor", func(gtx C) D {
		var children []layout.FlexChild
		if f.choice.Webview {
			children = append(children,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(400))
					return th.Segmented(&f.pick,
						tr.T("settings.general.interfaceNative"), tr.T("settings.general.interfaceClassic"),
					).Stretched().Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Height: 10}.Layout),
				layout.Rigid(th.Label(12, th.C.Muted, hint).Wrapped(6).Layout),
			)
			if f.choice.Window != f.choice.Running {
				children = append(children,
					layout.Rigid(layout.Spacer{Height: 12}.Layout),
					row(tr.T("settings.general.interfaceNextStart"),
						th.Button(&f.restart, kit.Primary, tr.T("settings.general.interfaceRestart")).WithIcon("refresh-cw").Smaller().Off(f.busy).Layout),
				)
			}
		} else {
			children = append(children, layout.Rigid(th.Label(12, th.C.Muted, tr.T("settings.general.interfaceNativeOnly")).Wrapped(4).Layout))
		}
		children = append(children,
			layout.Rigid(layout.Spacer{Height: 12}.Layout),
			row(tr.T("settings.general.interfaceReportHint"),
				th.Button(&f.report, kit.Secondary, tr.T("settings.general.interfaceReport")).WithIcon("message-square-warning").Smaller().Layout),
		)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

// updateWelcome reads the welcome's buttons. Each says the welcome was seen:
// it is said once, whatever was answered.
func (u *ui) updateWelcome(gtx C) {
	w := &u.welcome
	if !w.open {
		return
	}
	seen := func() {
		if err := u.app.SetWelcomed(); err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
		}
	}
	done := func() {
		w.open = false
		go seen()
	}
	switch {
	case w.report.Clicked(gtx):
		u.reportProblem()
		done()
	case w.classic.Clicked(gtx):
		// Before this window ends, which going there does.
		w.open = false
		seen()
		u.goClassic()
	case w.ok.Clicked(gtx), w.dlg.Dismissed(gtx):
		done()
	}
}

// escapeWelcome is Escape over the welcome: Continue.
func (u *ui) escapeWelcome() {
	u.welcome.open = false
	go func() { _ = u.app.SetWelcomed() }()
}

// welcomeDialog says what this window is, that nothing was lost, where the
// classic one is and how to tell us about a problem.
func (u *ui) welcomeDialog(gtx C) {
	w := &u.welcome
	if !w.open {
		return
	}
	th, tr := u.th, u.tr
	classic := w.webview
	th.Dialog(&w.dlg, tr.T("native.welcome.title")).WithIcon("monitor").Wide(540).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(th.Label(14, th.C.Text, tr.T("native.welcome.body")).Wrapped(8).Layout),
					layout.Rigid(layout.Spacer{Height: 12}.Layout),
					layout.Rigid(th.Label(14, th.C.TextLight, tr.T("native.welcome.problem")).Wrapped(8).Layout),
				)
			})
		},
		func(gtx C) D {
			children := []layout.FlexChild{
				layout.Rigid(th.Button(&w.report, kit.Secondary, tr.T("native.welcome.report")).WithIcon("message-square-warning").Layout),
				layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
			}
			if classic {
				children = append(children,
					layout.Rigid(th.Button(&w.classic, kit.Secondary, tr.T("native.welcome.classic")).Layout),
					layout.Rigid(layout.Spacer{Width: 10}.Layout))
			}
			children = append(children, layout.Rigid(th.Button(&w.ok, kit.Primary, tr.T("native.welcome.ok")).Layout))
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
		})
}
