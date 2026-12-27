package native

import (
	"image"
	"image/color"
	"strconv"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/autostart"
	"SnmpLens/pkg/service"
)

// The Service section is ServiceSettings.svelte's, SystemService.svelte's block
// first: what runs while no window is open. Unlike General it is written as it
// is changed, as the webview writes it, and Cancel does not undo it: these
// preferences are not the settings document but service.json, which Go reads
// before any window exists, and the system service's steps go through the
// administrator's prompt.

// serviceSource is what the section asks of the application.
type serviceSource interface {
	ServiceGetStatus() app.ServiceStatus
	ServiceSetConfig(service.Config) (app.ServiceStatus, error)
	AutostartGet() autostart.Status
	AutostartSet(enabled bool) (autostart.Status, error)
	SystemServiceStatus() app.SystemServiceLink
	SystemServiceInstall() (app.SystemServiceLink, error)
	SystemServiceUninstall(bringBack, purge bool) (app.SystemServiceLink, error)
	SystemServiceStart() (app.SystemServiceLink, error)
	SystemServiceStop() (app.SystemServiceLink, error)
	SystemServiceAllow() (app.SystemServiceLink, error)
	SystemServiceHandOver() (app.SystemServiceLink, error)
}

type serviceForm struct {
	// status is nil until the section has read it, each time it is shown.
	status  *app.ServiceStatus
	login   *autostart.Status
	link    *app.SystemServiceLink
	reading bool
	// saving is a preference being written, busy a system service step.
	saving, busy bool

	background, hidden, atLogin widget.Bool
	resume, traps, audit        widget.Bool
	trapPort                    widget.Editor
	portFocused                 bool

	install, update, start, stop     widget.Clickable
	allow, handOver, remove, confirm widget.Clickable
	removing                         bool
	bringBack, purge                 widget.Bool
}

// readService reads the section afresh: the OS is asked about the login entry
// every time, since it can be removed behind SnmpLens's back, and a remembered
// "yes" would be a lie this section keeps repeating.
func (u *ui) readService() {
	v := &u.settings.service
	v.reading = true
	src := u.app
	go func() {
		st := src.ServiceGetStatus()
		login := src.AutostartGet()
		link := src.SystemServiceStatus()
		u.m.post(func() {
			v.reading = false
			v.show(st)
			v.login, v.link = &login, &link
			v.atLogin.Value = login.Enabled
		})
	}()
}

// show fills the section from what Go answered.
func (v *serviceForm) show(st app.ServiceStatus) {
	v.status = &st
	c := st.Config
	v.background.Value, v.hidden.Value = c.RunInBackground, c.StartHidden
	v.resume.Value, v.traps.Value, v.audit.Value = c.AutoResumeMonitors, c.AutoStartTrapListener, c.AuditFailedSets
	v.trapPort.Submit = true
	v.trapPort.SetText(strconv.Itoa(c.TrapPort))
}

// applyService writes the preferences with one changed, and shows what was
// written — or, when it failed, what is.
func (u *ui) applyService(change func(*service.Config)) {
	v := &u.settings.service
	if v.status == nil || v.saving {
		return
	}
	next := v.status.Config
	change(&next)
	v.saving = true
	src := u.app
	go func() {
		st, err := src.ServiceSetConfig(next)
		// Said before it is shown, so that whoever waits for the change
		// finds the message already there.
		if err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
		} else {
			u.m.tell(message{key: "service.saved"}, kit.StateGood)
		}
		u.m.post(func() {
			v.saving = false
			v.show(st)
		})
	}()
}

// setLogin registers or removes the login entry.
func (u *ui) setLogin(enabled bool) {
	v := &u.settings.service
	v.saving = true
	src := u.app
	go func() {
		st, err := src.AutostartSet(enabled)
		if err != nil {
			// What the OS holds now, whatever was asked.
			st = src.AutostartGet()
		}
		switch {
		case err != nil:
			u.m.tell(message{text: err.Error()}, kit.StateBad)
		case enabled:
			u.m.tell(message{key: "service.loginRegistered"}, kit.StateGood)
		default:
			u.m.tell(message{key: "service.loginRemoved"}, kit.StateGood)
		}
		u.m.post(func() {
			v.saving = false
			v.login = &st
			v.atLogin.Value = st.Enabled
		})
	}()
}

// systemStep runs one of the system service's steps, each through the
// administrator's prompt, and says done once it has.
func (u *ui) systemStep(step func() (app.SystemServiceLink, error), done message) {
	v := &u.settings.service
	v.busy = true
	src := u.app
	go func() {
		link, err := step()
		if err != nil {
			link = src.SystemServiceStatus()
		}
		if err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
		} else {
			u.m.tell(done, kit.StateGood)
		}
		u.m.post(func() {
			v.busy = false
			v.link = &link
			if err == nil {
				v.removing = false
			}
		})
	}()
}

// updateService reads what was done in the section.
func (u *ui) updateService(gtx C, f frame) {
	v := &u.settings.service
	if v.status == nil {
		if !v.reading && f.started {
			u.readService()
		}
		return
	}
	if v.background.Update(gtx) {
		on := v.background.Value
		u.applyService(func(c *service.Config) { c.RunInBackground = on })
	}
	if v.hidden.Update(gtx) {
		on := v.hidden.Value
		u.applyService(func(c *service.Config) { c.StartHidden = on })
	}
	if v.resume.Update(gtx) {
		on := v.resume.Value
		u.applyService(func(c *service.Config) { c.AutoResumeMonitors = on })
	}
	if v.traps.Update(gtx) {
		on := v.traps.Value
		u.applyService(func(c *service.Config) { c.AutoStartTrapListener = on })
	}
	if v.audit.Update(gtx) {
		on := v.audit.Value
		u.applyService(func(c *service.Config) { c.AuditFailedSets = on })
	}
	// The port is written as the webview's input writes it: on Enter, or
	// when the field is left.
	focused := gtx.Focused(&v.trapPort)
	if submitted(gtx, &v.trapPort) || (v.portFocused && !focused) {
		if port, ok := number(&v.trapPort, app.PortLimit); ok && port != v.status.Config.TrapPort {
			u.applyService(func(c *service.Config) { c.TrapPort = port })
		} else if !ok {
			v.trapPort.SetText(strconv.Itoa(v.status.Config.TrapPort))
		}
	}
	v.portFocused = focused
	if v.atLogin.Update(gtx) {
		u.setLogin(v.atLogin.Value)
	}

	src := u.app
	switch {
	case v.install.Clicked(gtx):
		u.systemStep(src.SystemServiceInstall, message{key: "service.system.installed"})
	case v.update.Clicked(gtx):
		u.systemStep(src.SystemServiceInstall, message{key: "service.system.updated"})
	case v.start.Clicked(gtx):
		u.systemStep(src.SystemServiceStart, message{key: "service.system.started"})
	case v.stop.Clicked(gtx):
		u.systemStep(src.SystemServiceStop, message{key: "service.system.stoppedDone"})
	case v.allow.Clicked(gtx):
		u.systemStep(src.SystemServiceAllow, message{key: "service.system.allowed"})
	case v.handOver.Clicked(gtx):
		u.systemStep(src.SystemServiceHandOver, message{key: "service.system.handedOver"})
	case v.remove.Clicked(gtx):
		v.removing = !v.removing
		if v.removing {
			v.bringBack.Value, v.purge.Value = true, false
		}
	case v.confirm.Clicked(gtx):
		back, purge := v.bringBack.Value, v.purge.Value
		u.systemStep(func() (app.SystemServiceLink, error) { return src.SystemServiceUninstall(back, purge) },
			message{key: "service.system.uninstalled"})
	}
}

// serviceSection draws the section, its blocks in the webview's order.
func (u *ui) serviceSection(gtx C) D {
	v := &u.settings.service
	th, tr := u.th, u.tr
	if v.status == nil {
		return th.Label(13, th.C.Muted, tr.T("common.loading")).Layout(gtx)
	}
	st := v.status
	gap := layout.Rigid(layout.Spacer{Height: 24}.Layout)
	// On a server, what supervises is the server: what is set here is what this
	// window does.
	joined := u.team.now.Joined
	var blocks []layout.FlexChild
	if v.link != nil && v.link.Supported && !joined {
		blocks = append(blocks, layout.Rigid(u.systemServiceBlock), gap)
	}
	blocks = append(blocks,
		layout.Rigid(func(gtx C) D {
			return u.block(gtx, tr.T("service.backgroundTitle"), tr.T("service.backgroundHint"),
				th.Checkbox(&v.background, tr.T("service.runInBackground")).Off(v.saving).Layout,
				func(gtx C) D { return u.trayNotes(gtx, st) },
				th.Checkbox(&v.hidden, tr.T("service.startHidden")).Off(v.saving || !st.Config.RunInBackground).Layout,
				u.sub(tr.T("service.startHiddenHint")),
			)
		}),
		gap,
		layout.Rigid(func(gtx C) D {
			return u.block(gtx, tr.T("service.loginTitle"), tr.T("service.loginHint"), u.loginRows()...)
		}),
		gap,
	)
	if joined {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, append(blocks, layout.Rigid(func(gtx C) D {
			return u.block(gtx, tr.T("service.stateTitle"), "",
				u.stateLine(tr.T("service.stateTray"), st.TrayAvailable))
		}))...)
	}
	blocks = append(blocks,
		layout.Rigid(func(gtx C) D {
			return u.block(gtx, tr.T("service.unattendedTitle"), tr.T("service.unattendedHint"),
				th.Checkbox(&v.resume, tr.T("service.autoResume")).Off(v.saving).Layout,
				th.Checkbox(&v.traps, tr.T("service.autoStartTraps")).Off(v.saving).Layout,
				func(gtx C) D {
					off := v.saving || !st.Config.AutoStartTrapListener
					_, ok := number(&v.trapPort, app.PortLimit)
					return u.labelled(gtx, tr.T("service.trapPort"), func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(th.Field(&v.trapPort, "").Wide(110).Wrong(!ok).Off(off).Layout),
							layout.Rigid(layout.Spacer{Width: 10}.Layout),
							layout.Flexed(1, th.Label(12, th.C.Muted, tr.T("service.trapPortHint")).Wrapped(3).Layout),
						)
					})
				},
			)
		}),
		gap,
		layout.Rigid(func(gtx C) D {
			return u.block(gtx, tr.T("service.auditTitle"), tr.T("service.auditHint"),
				th.Checkbox(&v.audit, tr.T("service.auditFailedSets")).Off(v.saving).Layout,
			)
		}),
		gap,
		layout.Rigid(func(gtx C) D {
			return u.block(gtx, tr.T("service.stateTitle"), "",
				u.stateLine(tr.T("service.stateTray"), st.TrayAvailable),
				u.stateLine(tr.T("service.stateTraps"), st.TrapListenerRunning),
				u.note(tr.T("service.restartNote"), false),
			)
		}),
	)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, blocks...)
}

// trayNotes say why background mode is not in effect while it is asked for:
// Go refuses to hide a window with nowhere to find it again.
func (u *ui) trayNotes(gtx C, st *app.ServiceStatus) D {
	tr := u.tr
	if !st.Config.RunInBackground || st.TrayAvailable {
		return D{}
	}
	if st.BackgroundPortal {
		return u.note(tr.T("service.backgroundPortal"), false)(gtx)
	}
	rows := []layout.Widget{u.note(tr.T("service.noTray", "platform", st.Platform), true)}
	switch st.TrayHint {
	case "gnome-extension-off":
		rows = append(rows, u.note(tr.T("service.noTrayGnomeOff", "extension", st.TrayExtension), false))
	case "gnome-extension-missing":
		rows = append(rows, u.note(tr.T("service.noTrayGnomeMissing"), false))
	}
	return u.rows(gtx, 6, rows...)
}

// loginRows are the login entry's: its switch and where it is, or that this
// platform has none.
func (u *ui) loginRows() []layout.Widget {
	v := &u.settings.service
	th, tr := u.th, u.tr
	if v.login == nil || !v.login.Supported {
		return []layout.Widget{u.note(tr.T("service.loginUnsupported"), false)}
	}
	rows := []layout.Widget{
		th.Checkbox(&v.atLogin, tr.T("service.startAtLogin")).Off(v.saving).Layout,
		u.sub(tr.T("service.loginLocation", "location", v.login.Location)),
	}
	if v.login.Error != "" {
		rows = append(rows, u.note(v.login.Error, true))
	}
	if v.login.Enabled && !v.status.Config.StartHidden {
		rows = append(rows, u.note(tr.T("service.loginWindowNote"), false))
	}
	return rows
}

// systemServiceBlock is SystemService.svelte's: the service's state, what
// stands between this window and driving it, and the steps it can take.
func (u *ui) systemServiceBlock(gtx C) D {
	v := &u.settings.service
	th, tr := u.th, u.tr
	l := v.link
	var state string
	switch {
	case !l.Installed:
		state = tr.T("service.system.notInstalled")
	case l.Driving:
		state = tr.T("service.system.driving", "version", l.ServiceVersion)
	case l.State == "running":
		state = tr.T("service.system.runningElsewhere")
	default:
		state = tr.T("service.system.stopped")
	}
	rows := []layout.Widget{u.stateDot(state, l.Installed && l.State == "running")}
	if l.Installed && !l.Driving && l.Reason != "" {
		why := u.reasonText(l.Reason)
		if l.Detail != "" {
			why += " — " + l.Detail
		}
		rows = append(rows, u.note(why, true))
		if l.Idle {
			rows = append(rows, u.note(tr.T("service.system.idle"), false))
		}
	}
	if l.Driving && l.CanHandOver {
		rows = append(rows,
			u.note(tr.T("service.system.handOverHint"), false),
			th.Button(&v.handOver, kit.Primary, tr.T("service.system.handOver")).Smaller().Off(v.busy).Layout)
	}
	if l.Location != "" && (!l.Installed || l.Driving) {
		key := tr.T("service.system.location")
		if l.Platform == "linux" {
			key = tr.T("service.system.locationLinux")
		}
		rows = append(rows, u.note(key, true))
	}
	rows = append(rows, func(gtx C) D {
		var buttons []func(C) D
		if !l.Installed {
			buttons = append(buttons, th.Button(&v.install, kit.Primary, tr.T("service.system.install")).
				WithIcon("shield-check").Smaller().Off(v.busy || l.Location != "").Layout)
		} else {
			if l.Reason == "denied" {
				buttons = append(buttons, th.Button(&v.allow, kit.Primary, tr.T("service.system.allow")).Smaller().Off(v.busy).Layout)
			}
			if l.State == "running" {
				buttons = append(buttons, th.Button(&v.stop, kit.Secondary, tr.T("service.system.stop")).Smaller().Off(v.busy).Layout)
			} else {
				buttons = append(buttons, th.Button(&v.start, kit.Primary, tr.T("service.system.start")).Smaller().Off(v.busy).Layout)
			}
			if l.Driving || l.Reason == "version" {
				buttons = append(buttons, th.Button(&v.update, kit.Secondary, tr.T("service.system.update")).
					Smaller().Off(v.busy || l.Location != "").Layout)
			}
			buttons = append(buttons, th.Button(&v.remove, kit.Danger, tr.T("service.system.uninstall")).Smaller().Off(v.busy).Layout)
		}
		return kit.Flow(gtx, 8, buttons...)
	})
	if !l.Installed {
		rows = append(rows, u.sub(tr.T("service.system.installHint")))
	}
	if v.removing && l.Installed {
		rows = append(rows, func(gtx C) D {
			return th.Card(gtx, 12, func(gtx C) D {
				return u.rows(gtx, 8,
					th.Checkbox(&v.bringBack, tr.T("service.system.bringBack")).Off(v.busy).Layout,
					th.Checkbox(&v.purge, tr.T("service.system.purge")).Off(v.busy).Layout,
					th.Button(&v.confirm, kit.Danger, tr.T("service.system.uninstallConfirm")).Smaller().Off(v.busy).Layout,
				)
			})
		})
	}
	return u.block(gtx, tr.T("service.system.title"), tr.T("service.system.hint"), rows...)
}

// reasonText is why this window does not drive the service.
func (u *ui) reasonText(reason string) string {
	tr := u.tr
	switch reason {
	case "stopped":
		return tr.T("service.system.reason.stopped")
	case "denied":
		return tr.T("service.system.reason.denied")
	case "version":
		return tr.T("service.system.reason.version")
	case "notService":
		return tr.T("service.system.reason.notService")
	default:
		return tr.T("service.system.reason.unreachable")
	}
}

// block is one of the section's <section>s: its title, its hint, then its
// rows.
func (u *ui) block(gtx C, title, hint string, rows ...layout.Widget) D {
	th := u.th
	head := []layout.Widget{th.Label(15, th.C.Text, title).Medium().Layout}
	if hint != "" {
		head = append(head, th.Label(12, th.C.Muted, hint).Wrapped(6).Layout)
	}
	return u.rows(gtx, 8, append(head, rows...)...)
}

// rows stacks widgets with gap between them, leaving none for a widget that
// draws nothing.
func (u *ui) rows(gtx C, gap unit.Dp, rows ...layout.Widget) D {
	children := make([]layout.FlexChild, 0, 2*len(rows))
	for _, w := range rows {
		children = append(children, layout.Rigid(func(gtx C) D {
			m := op.Record(gtx.Ops)
			dims := w(gtx)
			call := m.Stop()
			if dims.Size.Y == 0 {
				return dims
			}
			call.Add(gtx.Ops)
			dims.Size.Y += gtx.Dp(gap)
			return dims
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// sub is a line of small print under what it explains.
func (u *ui) sub(s string) layout.Widget {
	return u.th.Label(12, u.th.C.Muted, s).Wrapped(4).Layout
}

// note is .note, or .note.warn with its triangle.
func (u *ui) note(s string, warn bool) layout.Widget {
	th := u.th
	return func(gtx C) D {
		col := th.C.TextLight
		if warn {
			col = th.C.Warn
		}
		return layout.Flex{}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				if !warn {
					return D{}
				}
				return layout.Inset{Top: 2, Right: 6}.Layout(gtx, func(gtx C) D {
					return icon.Layout(gtx, "triangle-alert", 14, col)
				})
			}),
			layout.Flexed(1, th.Label(12, col, s).Wrapped(8).Layout),
		)
	}
}

// stateDot is a line led by the state's dot: green when on.
func (u *ui) stateDot(s string, on bool) layout.Widget {
	th := u.th
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return u.dot(gtx, on) }),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, th.Label(13, th.C.Text, s).Wrapped(4).Layout),
		)
	}
}

// stateLine is one of "Current state"'s lines: its dot, what, then active or
// not.
func (u *ui) stateLine(what string, on bool) layout.Widget {
	th, tr := u.th, u.tr
	return func(gtx C) D {
		word := tr.T("service.inactive")
		if on {
			word = tr.T("service.active")
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return u.dot(gtx, on) }),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(th.Label(13, th.C.Text, what).Layout),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(th.Label(13, th.C.Text, word).Bold().Layout),
		)
	}
}

// dot is .dot: green when on, muted otherwise.
func (u *ui) dot(gtx C, on bool) D {
	col := u.th.C.Muted
	if on {
		col = u.th.C.Good
	}
	return u.dotIn(gtx, col)
}

func (u *ui) dotIn(gtx C, col color.NRGBA) D {
	d := gtx.Dp(8)
	kit.Fill(gtx, col, image.Rect(0, 0, d, d), d/2)
	return D{Size: image.Pt(d, d)}
}
