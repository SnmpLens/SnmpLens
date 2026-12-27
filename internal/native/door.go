package native

import (
	"context"
	"errors"
	"image"
	"regexp"
	"strings"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
)

// The door is how somebody comes back to the server their window works on: over the
// whole window while nothing was read of it yet, in a dialog once the window shows
// what it had. What it says is worked out from where the connection is, and from
// nothing it remembers.

type door struct {
	open bool
	dlg  kit.Dialog
	// filled says that the name was put in, as it was given the last time.
	filled         bool
	name, password widget.Editor
	keep           widget.Bool
	asked          askedForm
	// invite is the code that lets this computer in, asked for once the server said that it
	// does not know it.
	invite  widget.Editor
	invited bool
	// other is what was asked of somebody who would rather come in otherwise: of the person
	// whose window is locked, when it is somebody else who is there.
	other    *team.Ask
	somebody widget.Clickable
	// byBrowser is the way in by the provider of a company, whose name is as the server said
	// it last; first says that they came so the last time, and goes that they pressed it.
	byBrowser   widget.Clickable
	provider    string
	first, goes bool
	// shown is the certificate whose fingerprint is on screen: the one that is
	// trusted, whatever the server shows since. nil when it could not be.
	shown                       *team.Untrusted
	enter, try, trust, get, own widget.Clickable
	leaving                     bool
	// was is what stood there as of the last frame.
	was doorKind
}

// doorKind is what stands between this window and its server.
type doorKind int

const (
	doorComing  doorKind = iota // on its way
	doorAway                    // it does not answer, and is tried again
	doorSignIn                  // a name and a password
	doorAsked                   // what the server asks for after them
	doorCompare                 // a certificate nobody has vouched for
	doorVersion                 // versions that do not go together
)

func doorOf(s team.State) doorKind {
	var u *team.Untrusted
	switch {
	case s.Connected || s.Err == nil:
		return doorComing
	case errors.As(s.Err, &u):
		return doorCompare
	case errors.Is(s.Err, team.Other):
		return doorVersion
	case team.AskOf(s.Err) != nil:
		return doorAsked
	case s.Blocked():
		return doorSignIn
	}
	return doorAway
}

// doorIs is doorOf, for whoever is there.
func (u *ui) doorIs() doorKind {
	s := u.team.now.State
	if ask := team.AskOf(s.Err); ask != nil && ask == u.team.door.other {
		return doorSignIn
	}
	return doorOf(s)
}

// asksInvite says that a server lets in only the computers it knows, and that this one is
// none of them yet.
func asksInvite(err error) bool { return team.NotKnown.Is(err) || team.BadInvite.Is(err) }

func (d *door) fill(u *ui) {
	if d.filled {
		return
	}
	d.filled = true
	d.name.SingleLine, d.name.Submit = true, true
	d.password.SingleLine, d.password.Submit, d.password.Mask = true, true, '•'
	d.invite.SingleLine, d.invite.Submit = true, true
	last, _ := u.app.LastServer()
	d.keep.Value, d.provider, d.first = last.Keep, last.Provider, last.Browser && last.Provider != ""
	if !d.first {
		d.name.SetText(last.User)
	}
}

// doorUpdate reads the door's buttons.
func (u *ui) doorUpdate(gtx C) {
	d := &u.team.door
	s := u.team.now
	d.fill(u)
	d.invited = d.invited || asksInvite(s.Err)
	if d.somebody.Clicked(gtx) {
		d.asked.browser.drop()
		d.other = team.AskOf(s.Err)
		d.name.SetText("")
	}
	if is := u.doorIs(); is != d.was {
		if d.was = is; is == doorSignIn && !d.first {
			at := &d.password
			if d.name.Len() == 0 {
				at = &d.name
			}
			gtx.Execute(key.FocusCmd{Tag: at})
		}
	}
	enter := submitted(gtx, &d.name, &d.password, &d.invite)
	if d.enter.Clicked(gtx) || enter {
		if name := strings.TrimSpace(d.name.Text()); name != "" && d.password.Len() > 0 && u.doorIs() == doorSignIn {
			u.app.SignIn(name, d.password.Text(), strings.TrimSpace(d.invite.Text()), d.keep.Value)
			d.password.SetText("")
		}
	}
	if another := d.asked.browser.another.Clicked(gtx); d.byBrowser.Clicked(gtx) || another {
		d.goes = true
		d.asked.asks(nil)
		u.app.SignInByBrowser(another, strings.TrimSpace(d.invite.Text()), d.keep.Value)
		u.teamRead()
		s = u.team.now
	}
	if ask := team.AskOf(s.Err); ask != nil || doorOf(s.State) != doorComing {
		if d.goes {
			d.goes = false
			d.asked.asksBrowser(ask)
		}
		d.asked.asks(ask) // what was answered stays while it is on its way
	}
	if a, ok := u.askedAnswer(gtx, &d.asked, d.name.Text()); ok && u.doorIs() == doorAsked {
		u.app.AnswerServer(a)
	}
	if d.try.Clicked(gtx) {
		u.app.RetryServer()
	}
	if d.trust.Clicked(gtx) && d.shown != nil {
		u.app.TrustServer(d.shown.Trust())
	}
	if d.get.Clicked(gtx) {
		var v *team.VersionError
		if errors.As(s.Err, &v) {
			u.browse(releasePage(v.Server))
		}
	}
	if d.own.Clicked(gtx) && !d.leaving {
		d.leaving = true
		u.leaveServer(func() { d.leaving = false })
	}
	if d.dlg.Dismissed(gtx) {
		d.open = false
	}
}

// leaveServer has SnmpLens start again on its own, and says when it cannot.
func (u *ui) leaveServer(failed func()) {
	src := u.app
	go func() {
		err := src.LeaveServer(context.Background())
		if err == nil {
			err = src.InterfaceRestart()
		}
		if err != nil {
			u.m.tell(message{key: "settings.general.interfaceRestartFailed", args: []any{"error", err.Error()}}, kit.StateBad)
			u.m.post(failed)
		}
	}()
}

// published is a version there is a release of, and releasePage where it is.
var published = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

func releasePage(version string) string {
	if !published.MatchString(version) {
		return "https://github.com/SnmpLens/SnmpLens/releases"
	}
	return "https://github.com/SnmpLens/SnmpLens/releases/tag/" + version
}

// doorTitle names what stands between the two.
func (u *ui) doorTitle() string {
	s, tr := u.team.now.State, u.tr
	server := u.teamName()
	switch u.doorIs() {
	case doorAway:
		return tr.T("native.team.door.away", "server", server)
	case doorSignIn:
		return tr.T("native.team.door.signIn", "server", server)
	case doorAsked:
		return u.askedTitle(team.AskOf(s.Err))
	case doorCompare:
		return tr.T("native.team.door.compare")
	case doorVersion:
		return tr.T("native.team.door.version")
	}
	if s.Connected {
		return tr.T("native.team.door.reading", "server", server)
	}
	return tr.T("native.team.door.coming", "server", server)
}

// doorBody says it, and holds what there is to give.
func (u *ui) doorBody(gtx C) D {
	d := &u.team.door
	s, th := u.team.now, u.th
	c := th.C
	says := func(text string) layout.Widget { return th.Label(14, c.TextLight, text).Wrapped(10).Layout }
	var rows []layout.Widget
	switch u.doorIs() {
	case doorComing:
		rows = append(rows, th.Code(13, c.Muted, s.Address).Layout)
	case doorAway:
		rows = append(rows, says(sentence(u.reason(s.Err))), th.Label(13, c.Muted, u.tryAgainIn(gtx)).Wrapped(2).Layout,
			th.Code(13, c.Muted, s.Address).Layout)
	case doorSignIn:
		col := c.Bad
		if errors.Is(s.Err, team.SignedOut) {
			col = c.TextLight
		}
		if d.other == nil || team.AskOf(s.Err) != d.other {
			rows = append(rows, th.Label(14, col, sentence(u.reason(s.Err))).Wrapped(4).Layout)
		}
		rows = append(rows, func(gtx C) D { return u.signInFields(gtx, d) })
	case doorAsked:
		rows = append(rows, func(gtx C) D { return u.askedFields(gtx, &d.asked, d.name.Text(), s.Err, false) })
		if asksWho(team.AskOf(s.Err)) {
			say := u.tr.T("native.team.somebodyElse")
			if d.asked.stranger {
				say = u.tr.T("native.team.browser.otherwise")
			}
			rows = append(rows, func(gtx C) D {
				return kit.Flow(gtx, 10, th.Button(&d.somebody, kit.Tertiary, say).Smaller().Layout)
			})
		}
	case doorCompare:
		var un *team.Untrusted
		errors.As(s.Err, &un)
		if d.shown = un; un.Why != nil {
			d.shown = nil
		}
		rows = append(rows, func(gtx C) D { return u.certificateToCompare(gtx, un, s.Fingerprint) })
	case doorVersion:
		var v *team.VersionError
		if errors.As(s.Err, &v) {
			rows = append(append(rows, says(u.versionWords(v))), u.updateStatus()...)
		} else {
			rows = append(rows, says(sentence(u.reason(s.Err))))
		}
	}
	return u.rows(gtx, 12, rows...)
}

// signInFields are who comes in, and what with.
func (u *ui) signInFields(gtx C, d *door) D {
	th, tr := u.th, u.tr
	rows := []layout.Widget{
		func(gtx C) D {
			return u.labelled(gtx, tr.T("native.team.name"), th.Field(&d.name, "").Layout)
		},
		func(gtx C) D {
			return u.labelled(gtx, tr.T("native.team.password"), th.Field(&d.password, "").Layout)
		},
	}
	if d.invited {
		rows = append(rows, u.inviteField(&d.invite, false))
	}
	rows = append(rows, th.Checkbox(&d.keep, tr.T("native.team.keep")).Layout)
	if d.first {
		rows = append([]layout.Widget{func(gtx C) D { return kit.Flow(gtx, 10, u.browserButton(&d.byBrowser, kit.Primary, d.provider).Layout) },
			u.sub(tr.T("native.team.browser.orName"))}, rows...)
	} else {
		rows = append(rows, func(gtx C) D {
			return kit.Flow(gtx, 10, u.browserButton(&d.byBrowser, kit.Secondary, d.provider).Smaller().Layout)
		})
	}
	return u.rows(gtx, 12, rows...)
}

func (u *ui) inviteField(ed *widget.Editor, off bool) layout.Widget {
	return func(gtx C) D {
		return u.labelled(gtx, u.tr.T("native.team.invite"), u.th.Field(ed, "").Code().Off(off).Layout)
	}
}

// certificateToCompare is the fingerprint a person compares with the one the server
// says. was is the one it was known by, "" when an authority vouched for it.
func (u *ui) certificateToCompare(gtx C, un *team.Untrusted, was string) D {
	th, tr := u.th, u.tr
	c := th.C
	if un.Why != nil {
		return u.rows(gtx, 12, th.Label(14, c.Bad, tr.T("native.team.certificate.bad", "why", un.Why.Error())).Wrapped(8).Layout)
	}
	fingerprint := func(f string, shown bool) layout.Widget {
		col := c.Text
		if !shown {
			col = c.Muted
		}
		return th.Code(13, col, foldedFingerprint(f)).Wrapped(4).Layout
	}
	rows := []layout.Widget{th.Label(14, c.TextLight, tr.T("native.team.certificate.compare")).Wrapped(10).Layout}
	if un.Changed {
		before := th.Label(13, c.Muted, tr.T("native.team.certificate.byAuthority")).Layout
		if was != "" {
			before = fingerprint(was, false)
		}
		rows = []layout.Widget{th.Label(14, c.Warn, tr.T("native.team.certificate.changed")).Wrapped(12).Layout}
		if un.Vouched {
			rows = append(rows, th.Label(14, c.TextLight, tr.T("native.team.certificate.vouched")).Wrapped(6).Layout)
		}
		rows = append(rows, th.Label(13, c.Muted, tr.T("native.team.certificate.was")).Layout, before,
			th.Label(13, c.Muted, tr.T("native.team.certificate.is")).Layout)
	}
	return u.rows(gtx, 10, append(rows, fingerprint(team.Fingerprint(un.Shown), true),
		th.Label(12, c.Muted, tr.T("native.team.certificate.where")).Wrapped(4).Layout,
		th.Code(12, c.Text, "snmplens server fingerprint").Layout)...)
}

// foldedFingerprint is one on two lines, the same on both sides of a table.
func foldedFingerprint(f string) string {
	if middle := len(f) / 2; middle > 0 && f[middle] == ':' {
		return f[:middle] + "\n" + f[middle+1:]
	}
	return f
}

// versionWords say which of the two is behind, and what to install.
func (u *ui) versionWords(v *team.VersionError) string {
	if v.Newer {
		return u.tr.T("native.team.version.older", "server", v.Server, "window", v.Window)
	}
	return u.tr.T("native.team.version.newer", "server", v.Server, "window", v.Window)
}

// doorButton is what there is to do about it, nil when nothing is.
func (u *ui) doorButton() layout.Widget {
	d := &u.team.door
	th, tr := u.th, u.tr
	switch u.doorIs() {
	case doorAway:
		return th.Button(&d.try, kit.Primary, tr.T("native.team.tryNow")).WithIcon("refresh-cw").Layout
	case doorSignIn:
		kind := kit.Primary
		if d.first {
			kind = kit.Secondary
		}
		return th.Button(&d.enter, kind, tr.T("native.team.signIn")).
			Off(strings.TrimSpace(d.name.Text()) == "" || d.password.Len() == 0).Layout
	case doorAsked:
		return u.askedButton(&d.asked).Layout
	case doorCompare:
		if d.shown == nil {
			return th.Button(&d.try, kit.Primary, tr.T("native.team.tryNow")).WithIcon("refresh-cw").Layout
		}
		kind := kit.Primary
		if d.shown.Changed {
			kind = kit.Danger
		}
		return th.Button(&d.trust, kind, tr.T("native.team.certificate.same")).Layout
	case doorVersion:
		if b := u.updateButton(); b != nil {
			return b
		}
		return th.Button(&d.get, kit.Primary, tr.T("native.team.version.get")).WithIcon("download").Layout
	}
	return nil
}

// doorDialog is the door of a window that shows what it had.
func (u *ui) doorDialog(gtx C) {
	d := &u.team.door
	if !d.open || u.team.covered() || !u.team.now.Joined {
		return
	}
	th := u.th
	th.Dialog(&d.dlg, u.doorTitle()).WithIcon("server").Wide(560).Fitted().Layout(gtx,
		func(gtx C) D { return layout.UniformInset(20).Layout(gtx, u.doorBody) },
		func(gtx C) D {
			children := []layout.FlexChild{layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} })}
			if b := u.doorButton(); b != nil {
				children = append(children, layout.Rigid(b))
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
		})
}

// doorPage is the whole window until the server has been read: which window, which
// server, and what stands between the two. It is also that of a window that may not
// open, which says why.
func (u *ui) doorPage(gtx C) D {
	u.updateUpdate(gtx)
	u.doorUpdate(gtx)
	th, tr := u.th, u.tr
	c := th.C
	d := &u.team.door
	u.m.mu.Lock()
	status := u.m.status
	u.m.mu.Unlock()
	// A second window of an account is told so, and nothing else is of use to it.
	alone := u.shut || status.key == "native.otherWindow" || status.key == "" && status.text != ""

	paint.FillShape(gtx.Ops, c.Bg, clip.Rect{Max: gtx.Constraints.Max}.Op())
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(u.doorBar),
		layout.Rigid(u.updateBannerView),
		layout.Flexed(1, func(gtx C) D {
			return layout.Center.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Max.X = min(gtx.Constraints.Max.X-gtx.Dp(32), gtx.Dp(500))
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return th.Card(gtx, 24, func(gtx C) D {
					if alone {
						return th.Label(14, c.Text, u.say(status)).Wrapped(8).Layout(gtx)
					}
					return u.rows(gtx, 16,
						func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "server", 22, c.Accent) }),
								layout.Rigid(layout.Spacer{Width: 12}.Layout),
								layout.Flexed(1, th.Label(18, c.Text, u.doorTitle()).Bold().Wrapped(3).Layout))
						},
						u.doorBody,
						func(gtx C) D {
							children := []layout.FlexChild{
								layout.Rigid(th.Button(&d.own, kit.Tertiary, tr.T("native.team.alone")).Smaller().Off(d.leaving).Layout),
								layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
							}
							if b := u.doorButton(); b != nil {
								children = append(children, layout.Rigid(b))
							}
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
						},
						th.Label(12, c.Muted, tr.T("native.team.aloneHint")).Wrapped(4).Layout)
				})
			})
		}))
}

// doorBar is the window's title, which moves it, and its buttons where the system
// draws none.
func (u *ui) doorBar(gtx C) D {
	c := u.th.C
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(headerHeight))
	paint.FillShape(gtx.Ops, c.Cell, clip.Rect{Max: size}.Op())
	paint.FillShape(gtx.Ops, c.Border, clip.Rect{Min: image.Pt(0, size.Y-gtx.Dp(1)), Max: size}.Op())
	gtx.Constraints = layout.Exact(size)
	brand := func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		return layout.W.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min = image.Point{}
			return layout.Inset{Left: 12}.Layout(gtx, func(gtx C) D { return u.brand(gtx, false) })
		})
	}
	children := []layout.FlexChild{layout.Flexed(1, func(gtx C) D {
		if u.deco == nil {
			return brand(gtx)
		}
		return u.deco.LayoutMove(gtx, brand)
	})}
	if u.deco != nil {
		children = append(children, layout.Rigid(u.windowButtons))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}
