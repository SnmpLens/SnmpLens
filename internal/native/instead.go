package native

import (
	"image"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/windowpref"
)

// This window opens in the classic one's place where that one would not open
// (internal/windowpref, Decide): a computer without WebView2, or a window that
// ended before it had drawn anything. It says so, once a start, until the
// person keeps this one or the other opens.

// webview2Page is where Microsoft gives the WebView2 runtime: the small
// installer, and the standalone one a computer without Internet access needs.
const webview2Page = "https://developer.microsoft.com/microsoft-edge/webview2/"

// instead is that dialog.
type instead struct {
	reason windowpref.Instead // "" when it is closed
	// ready says whether the classic window has what it needs, and looked that
	// it was looked for again and still is not there.
	ready, looked bool
	busy          bool
	dlg           kit.Dialog
	left          widget.Clickable
	again, keep   widget.Clickable
}

// openInstead says why the classic window is not the one that opened.
func (u *ui) openInstead(reason windowpref.Instead, ready bool) {
	u.instead = instead{reason: reason, ready: ready}
}

// goClassic opens the classic window, as chosen by the person: at once where
// the computer has what it needs, and else by saying what that is.
func (u *ui) goClassic() {
	if !u.app.InterfaceGet().Ready {
		u.openInstead(windowpref.Missing, false)
		return
	}
	u.chooseInterface("webview")
	if u.settings.iface.choice.Window == "webview" {
		u.restartInterface()
	}
}

func (u *ui) updateInstead(gtx C) {
	d := &u.instead
	if d.reason == "" {
		return
	}
	for d.left.Clicked(gtx) {
		if d.ready {
			u.reportProblem()
		} else {
			u.browse(webview2Page)
		}
	}
	if d.again.Clicked(gtx) && !d.busy {
		u.tryClassic()
	}
	switch {
	case d.keep.Clicked(gtx):
		d.reason = ""
		go func() {
			if err := u.app.GoOnWithout(); err != nil {
				u.m.tell(message{text: err.Error()}, kit.StateBad)
			}
			u.m.post(func() { u.settings.iface.load(u.app.InterfaceGet()) })
		}()
	case d.dlg.Dismissed(gtx):
		// Nothing was chosen: the next start asks again.
		d.reason = ""
	}
}

// tryClassic looks for what the classic window needs, then starts SnmpLens
// again in it.
func (u *ui) tryClassic() {
	d := &u.instead
	d.busy, d.looked = true, false
	go func() {
		ready := u.app.InterfaceGet().Ready
		var err error
		if ready {
			err = u.app.TryClassicAgain()
		}
		u.m.post(func() { d.busy, d.ready, d.looked = false, ready, !ready })
		if err != nil {
			u.m.tell(message{key: "settings.general.interfaceRestartFailed", args: []any{"error", err.Error()}}, kit.StateBad)
		}
	}()
}

func (u *ui) insteadDialog(gtx C) {
	d := &u.instead
	if d.reason == "" {
		return
	}
	th, tr := u.th, u.tr
	title, body, how := tr.T("native.classic.missingTitle"), tr.T("native.classic.missingBody"), tr.T("native.classic.missingHow")
	keep, keeping, trying := tr.T("native.classic.keep"), kit.Primary, kit.Secondary
	switch {
	case d.reason == windowpref.NotHandedOver:
		title, body, how = tr.T("native.classic.owedTitle"), tr.T("native.classic.owedBody"), tr.T("native.classic.owedHow")
		if d.ready {
			how = tr.T("native.classic.owedAgain")
		}
		// Going on without them is for good, and is not what is put forward.
		keep, keeping, trying = tr.T("native.classic.without"), kit.Secondary, kit.Primary
	case d.reason == windowpref.Failed:
		title, body, how = tr.T("native.classic.failedTitle"), tr.T("native.classic.failedBody"), tr.T("native.classic.failedHow")
	}
	left, icon := tr.T("native.classic.get"), "download"
	if d.ready {
		left, icon = tr.T("native.welcome.report"), "message-square-warning"
	}
	th.Dialog(&d.dlg, title).WithIcon("monitor").Wide(580).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, func(gtx C) D {
				gap := layout.Rigid(layout.Spacer{Height: 12}.Layout)
				rows := []layout.FlexChild{
					layout.Rigid(th.Label(14, th.C.Text, body).Wrapped(8).Layout), gap,
					layout.Rigid(th.Label(14, th.C.TextLight, how).Wrapped(8).Layout),
				}
				if d.reason != windowpref.NotHandedOver {
					rows = append(rows, gap, layout.Rigid(th.Label(13, th.C.Muted, tr.T("native.classic.leaving")).Wrapped(6).Layout))
				}
				if d.looked {
					rows = append(rows, gap, layout.Rigid(th.Label(13, th.C.Bad, tr.T("native.classic.stillMissing")).Wrapped(4).Layout))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
			})
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Button(&d.left, kit.Secondary, left).WithIcon(icon).Layout),
				layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
				layout.Rigid(th.Button(&d.again, trying, tr.T("native.classic.again")).Off(d.busy).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&d.keep, keeping, keep).Layout),
			)
		})
}
