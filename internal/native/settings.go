package native

import (
	"cmp"
	"image"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/i18n"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/updater"
)

// The settings dialog is SettingsModal.svelte's: its sections down the side,
// across the top on a narrow window, the one chosen beside them, Cancel and
// Save. General and SNMP edit a copy: nothing of it is written until Save, and
// Escape, × and a click beside it are Cancel. The other sections write what is
// changed as it is.

// settingsSection is one of them, as the list names it.
type settingsSection = struct{ id, key, icon string }

// settingsSections are the webview's, in its order, with its icons, and Server and
// Agent, which are this window's alone: nothing is added to the window that goes.
var settingsSections = []settingsSection{
	{id: "general", key: "settings.tabs.general", icon: "sliders-horizontal"},
	{id: "mibs", key: "settings.tabs.mibs", icon: "book-marked"},
	{id: "presets", key: "settings.tabs.presets", icon: "layers"},
	{id: "snmp", key: "settings.tabs.snmp", icon: "globe"},
	{id: "notify", key: "settings.tabs.notify", icon: "bell"},
	{id: "server", key: "native.server.tab", icon: "server"},
	{id: "service", key: "settings.tabs.service", icon: "server-cog"},
	{id: "agent", key: "settings.tabs.agent", icon: "plug"},
	{id: "backup", key: "settings.tabs.backup", icon: "archive"},
}

// sections are those there are for whoever is here: every one in a window that works
// on its own. On a server, what the administrators decide is theirs to see, and what
// is of this computer alone is not offered.
func (u *ui) sections() []settingsSection {
	joined, admin := u.team.now.Joined, u.may(accounts.Admin)
	return slices.DeleteFunc(slices.Clone(settingsSections), func(s settingsSection) bool {
		switch s.id {
		case "server":
			return !app.CanJoin
		case "snmp", "notify":
			return !admin
		case "backup":
			return joined
		}
		return false
	})
}

type settingsDialog struct {
	open bool
	dlg  kit.Dialog
	// nav chooses among offered, the sections there were as of the last frame.
	nav          kit.Choice
	offered      []settingsSection
	list         widget.List
	save, cancel widget.Clickable
	// reset and debug are the footer's left: the settings to their defaults,
	// once asked, and the SNMP debug panel under the pages.
	reset, debug      widget.Clickable
	resetting         bool
	resetDlg          kit.Dialog
	resetYes, resetNo widget.Clickable
	general           generalForm
	iface             interfaceForm
	server            serverForm
	service           serviceForm
	agent             agentForm
	snmp              snmpForm
	mibs              mibsForm
	presets           presetsForm
	notify            notifyForm
	backup            backupForm
	// saving is a save under way: the SNMP section's is written on a
	// goroutine, since it seals and restarts what follows it.
	saving bool
	// toReferences has the General section shown from the servers of reference down.
	toReferences bool
}

// generalForm is GeneralSettings.svelte's: the fields as typed, read back
// into an app.GeneralSettings on Save.
type generalForm struct {
	loaded                           app.GeneralSettings
	port, trapPort, timeout, retries widget.Editor
	walkRep                          widget.Editor
	retention                        widget.Editor
	refTime, refDNS, refDHCP         widget.Editor
	watch                            timeWatchForm
	// opTimeouts are the operations' own, empty for the timeout above, in
	// OperationTabs.svelte's order, and walkMinutes the longest a walk takes.
	opTimeouts               [5]widget.Editor
	walkMinutes              widget.Editor
	confirmSet, trapNotify   widget.Bool
	monitorNotify, autoCheck widget.Bool
	// anon is Anonymous Mode, which is this window's and never in the
	// settings: the box opens on what the window shows and Save applies it.
	anon                        widget.Bool
	theme                       kit.Choice
	lang                        kit.Select
	cleanup, check, fromFile    widget.Clickable
	cleaning, checking, opening bool
	cleaned                     int64 // points deleted by the last cleanup, -1 for none
	// shown is the language the select opened on.
	shown string
}

// openSettings opens the dialog on the General section, filled from the
// settings as they are written.
func (u *ui) openSettings() {
	s := &u.settings
	s.open, s.nav.Selected, s.offered = true, 0, u.sections()
	s.list.Axis = layout.Vertical
	s.list.Position = layout.Position{}
	g := &s.general
	g.load(u.app.GeneralSettings(), u.tr.Locale())
	g.anon.Value = u.anon.on
	s.iface = interfaceForm{}
	s.iface.load(u.app.InterfaceGet())
	s.server.again()
	s.service = serviceForm{}
	s.agent = agentForm{gen: s.agent.gen + 1}
	s.snmp = snmpForm{}
	s.mibs = mibsForm{gen: s.mibs.gen + 1}
	s.presets = presetsForm{gen: s.presets.gen + 1}
	s.notify = notifyForm{gen: s.notify.gen + 1}
	if !s.backup.restoring {
		s.backup = backupForm{gen: s.backup.gen + 1}
	}
	s.saving = false
	s.resetting = false
	s.toReferences = false
}

// openSection opens the settings on one of its sections.
func (u *ui) openSection(id string) {
	u.openSettings()
	u.settings.choose(id)
}

// choose goes to a section, the first one when it is not offered.
func (s *settingsDialog) choose(id string) {
	s.nav.Selected = max(0, slices.IndexFunc(s.offered, func(x settingsSection) bool { return x.id == id }))
}

func (g *generalForm) load(v app.GeneralSettings, speaking string) {
	g.loaded = v
	for _, f := range []struct {
		ed *widget.Editor
		n  int
	}{{&g.port, v.Port}, {&g.trapPort, v.TrapPort}, {&g.timeout, v.Timeout}, {&g.retries, v.Retries}, {&g.walkRep, v.WalkRepetitions}, {&g.retention, v.RetentionDays}} {
		f.ed.SingleLine, f.ed.Filter, f.ed.MaxLen = true, "0123456789", 5
		f.ed.SetText(strconv.Itoa(f.n))
	}
	for ed, n := range g.ownTimeouts(&v.Timeouts) {
		ed.SingleLine, ed.Filter, ed.MaxLen = true, "0123456789", 4
		ed.SetText("")
		if *n > 0 {
			ed.SetText(strconv.Itoa(*n))
		}
	}
	g.refTime.SingleLine, g.refDNS.SingleLine, g.refDHCP.SingleLine = true, true, true
	g.refTime.SetText(v.References.Time)
	g.refDNS.SetText(v.References.DNS)
	g.refDHCP.SetText(v.References.DHCP)
	g.watch.load(v.TimeWatch)
	g.confirmSet.Value = !v.SkipSetConfirm
	g.trapNotify.Value = v.TrapNotifications
	g.monitorNotify.Value = v.MonitorNotifications
	g.autoCheck.Value = v.AutoCheckUpdates
	g.theme.Selected = max(0, indexIn(app.Themes, v.Theme))
	// The language named, or the one spoken when none is, as the webview's
	// select shows settings.locale || $locale.
	g.shown = v.Locale
	if g.shown == "" {
		g.shown = speaking
	}
	// Closed, as a dialog opened again shows nothing left open.
	g.lang = kit.Select{Selected: max(0, indexIn(i18n.Supported, g.shown))}
	g.cleaned = -1
}

// ownTimeouts are the fields of an operation's own timeouts, each with what it
// is of t.
func (g *generalForm) ownTimeouts(t *app.OpTimeouts) map[*widget.Editor]*int {
	return map[*widget.Editor]*int{
		&g.opTimeouts[opGet]: &t.Get, &g.opTimeouts[opSet]: &t.Set, &g.opTimeouts[opGetNext]: &t.GetNext,
		&g.opTimeouts[opGetBulk]: &t.GetBulk, &g.opTimeouts[opWalk]: &t.Walk, &g.walkMinutes: &t.WalkMinutes,
	}
}

// limitOf is what an own timeout may be, empty being always allowed.
func (g *generalForm) limitOf(ed *widget.Editor) app.Limit {
	if ed == &g.walkMinutes {
		return app.WalkMinutesLimit
	}
	return app.TimeoutLimit
}

// optional reads a field that may be left empty, as 0.
func optional(ed *widget.Editor, l app.Limit) (int, bool) {
	if strings.TrimSpace(ed.Text()) == "" {
		return 0, true
	}
	return number(ed, l)
}

func indexIn(list []string, v string) int {
	for i, s := range list {
		if s == v {
			return i
		}
	}
	return -1
}

// number reads a field, and says whether it holds a number within l.
func number(ed *widget.Editor, l app.Limit) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(ed.Text()))
	return n, err == nil && n >= l.Min && n <= l.Max
}

// read is what the form says, and whether every number in it is one.
func (g *generalForm) read(langChosen bool) (app.GeneralSettings, bool) {
	v := g.loaded
	ok := true
	for _, f := range []struct {
		ed   *widget.Editor
		l    app.Limit
		into *int
	}{
		{&g.port, app.PortLimit, &v.Port}, {&g.trapPort, app.PortLimit, &v.TrapPort},
		{&g.timeout, app.TimeoutLimit, &v.Timeout}, {&g.retries, app.RetriesLimit, &v.Retries},
		{&g.walkRep, app.RepetitionsLimit, &v.WalkRepetitions},
		{&g.retention, app.RetentionLimit, &v.RetentionDays},
	} {
		n, good := number(f.ed, f.l)
		ok = ok && good
		*f.into = n
	}
	for ed, into := range g.ownTimeouts(&v.Timeouts) {
		n, good := optional(ed, g.limitOf(ed))
		ok = ok && good
		*into = n
	}
	v.References = app.References{Time: g.refTime.Text(), DNS: g.refDNS.Text(), DHCP: g.refDHCP.Text()}
	ok = ok && app.CheckReferences(v.References.Time) == nil && app.CheckReferences(v.References.DNS) == nil && app.CheckAddresses(v.References.DHCP) == nil
	v.TimeWatch = g.watch.read(g.loaded.TimeWatch)
	v.SkipSetConfirm = !g.confirmSet.Value
	v.TrapNotifications = g.trapNotify.Value
	v.MonitorNotifications = g.monitorNotify.Value
	v.AutoCheckUpdates = g.autoCheck.Value
	v.Theme = app.Themes[g.theme.Selected]
	// A language is written only when one was picked: none kept is the
	// system's, as the webview leaves settings.locale alone.
	if langChosen {
		v.Locale = i18n.Supported[g.lang.Selected]
	}
	return v, ok
}

// saveSettings writes what the dialog holds and applies it to this window:
// the theme at once, the language by reading its translations again.
func (u *ui) saveSettings() {
	g := &u.settings.general
	v, ok := g.read(g.langChosen())
	if !ok {
		return
	}
	if err := u.app.SaveGeneralSettings(g.loaded, v); err != nil {
		u.failed(err)
		return
	}
	u.m.setTheme(v.Theme)
	u.setAnonymous(g.anon.Value)
	// What the desktop is told follows at once.
	u.m.refreshHead()
	u.speak(v.Locale)
	if u.settings.snmp.changed() {
		u.saveSnmp(func() { u.settings.open = false })
		return
	}
	u.settings.open = false
}

// unsaved says that closing the settings would lose something: what waits for Save, what
// is being written in a section, or what is being done.
func (u *ui) unsaved() bool {
	s := &u.settings
	v, ok := s.general.read(s.general.langChosen())
	return !ok || !reflect.DeepEqual(v, s.general.loaded) || s.general.anon.Value != u.anon.on || s.snmp.changed() || s.saving ||
		s.service.busy || s.service.saving || s.notify.sink != nil || s.notify.route != nil || s.backup.restoring || s.backup.summary != nil
}

// langChosen says whether the language differs from the one loaded, or was
// named: picking the language already spoken when none was named changes
// nothing, as the webview's select fires no change for it.
func (g *generalForm) langChosen() bool {
	return g.loaded.Locale != "" || i18n.Supported[g.lang.Selected] != g.shown
}

// settingsDialog draws the dialog over the window and reads what was done in
// it.
func (u *ui) settingsDialog(gtx C, f frame) {
	s := &u.settings
	if s.dlg.Dismissed(gtx) || s.cancel.Clicked(gtx) {
		s.open = false
		return
	}
	if s.nav.Update(gtx) {
		// Each section opens at its top, read again.
		s.list.Position = layout.Position{}
		s.server.again()
		if !s.service.busy && !s.service.saving {
			s.service = serviceForm{}
		}
		s.agent = agentForm{gen: s.agent.gen + 1}
		s.mibs = mibsForm{gen: s.mibs.gen + 1}
		s.presets = presetsForm{gen: s.presets.gen + 1}
		s.notify = notifyForm{gen: s.notify.gen + 1}
		if !s.backup.restoring {
			s.backup = backupForm{gen: s.backup.gen + 1}
		}
	}
	if is := u.sections(); !slices.Equal(is, s.offered) {
		// What somebody may do was changed while they were looking.
		at := ""
		if i := s.nav.Selected; i < len(s.offered) {
			at = s.offered[i].id
		}
		s.offered = is
		s.choose(at)
	}
	section := s.offered[s.nav.Selected].id
	switch section {
	case "server":
		u.updateServer(gtx)
	case "service":
		u.updateService(gtx, f)
	case "agent":
		u.updateAgent(gtx)
	case "snmp":
		u.updateSnmp(gtx, f)
	case "mibs":
		u.updateMibs(gtx)
	case "presets":
		u.updatePresets(gtx)
	case "notify":
		u.updateNotify(gtx)
	case "backup":
		u.updateBackup(gtx)
	}
	if s.debug.Clicked(gtx) {
		u.showDebug(!u.debug.shown)
	}
	if s.reset.Clicked(gtx) {
		s.resetting = true
	}
	if s.resetting {
		if s.resetNo.Clicked(gtx) || s.resetDlg.Dismissed(gtx) {
			s.resetting = false
		}
		if s.resetYes.Clicked(gtx) {
			s.resetting = false
			u.resetSettings()
		}
	}
	g := &s.general
	_, valid := g.read(true)
	valid = valid && !s.saving
	if s.save.Clicked(gtx) && valid {
		u.saveSettings()
		if !s.open {
			return
		}
	}
	u.generalActions(gtx, f)

	items := make([]kit.NavItem, len(s.offered))
	for i, sec := range s.offered {
		items[i] = kit.NavItem{Label: u.tr.T(sec.key), Icon: sec.icon}
	}
	u.th.Dialog(&s.dlg, u.tr.T("settings.title")).WithIcon("settings").Layout(gtx,
		func(gtx C) D {
			across := gtx.Metric.PxToDp(gtx.Constraints.Max.X) < 760
			nav := u.th.Nav(&s.nav, items)
			nav.Across = across
			content := func(gtx C) D {
				return material.List(u.th.Material(), &s.list).Layout(gtx, 1, func(gtx C, _ int) D {
					return layout.UniformInset(20).Layout(gtx, func(gtx C) D {
						switch section {
						case "general":
							return u.generalSection(gtx, f)
						case "snmp":
							return u.snmpSection(gtx)
						case "server":
							return u.serverSection(gtx)
						case "service":
							return u.serviceSection(gtx)
						case "agent":
							return u.agentSection(gtx)
						case "mibs":
							return u.mibsSection(gtx)
						case "presets":
							return u.presetsSection(gtx)
						case "notify":
							return u.notifySection(gtx)
						case "backup":
							return u.backupSection(gtx)
						}
						return D{}
					})
				})
			}
			if across {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return u.navBar(gtx, nav, true) }),
					layout.Flexed(1, content))
			}
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return u.navBar(gtx, nav, false) }),
				layout.Flexed(1, content))
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if u.team.now.Joined {
						return D{} // neither the settings nor what is sent is this computer's
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(u.th.Button(&s.reset, kit.Tertiary, u.tr.T("common.reset")).Layout),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(u.th.Button(&s.debug, kit.Tertiary, u.tr.T("debug.button")).WithIcon("bug").On(u.debug.shown).Layout))
				}),
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(u.th.Button(&s.cancel, kit.Secondary, u.tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(u.th.Button(&s.save, kit.Primary, u.tr.T("common.save")).Off(!valid).Layout),
			)
		},
	)
	if section == "snmp" && s.snmp.editor.open {
		u.profileEditorDialog(gtx)
	}
	if s.resetting {
		u.resetDialog(gtx)
	}
	if section == "mibs" && s.mibs.removing != "" {
		u.removeFolderDialog(gtx)
	}
	if section == "notify" && s.notify.sink != nil {
		u.sinkEditorDialog(gtx)
	}
	if section == "notify" && s.notify.route != nil {
		u.routeEditorDialog(gtx)
	}
	if section == "server" && s.server.asking {
		u.leaveDialog(gtx)
	}
	if section == "server" && s.server.people.edit != nil {
		u.accountDialog(gtx)
	}
	if e := cmp.Or(s.server.directory.edit, s.server.provider.edit); section == "server" && e != nil {
		u.giftDialog(gtx, e)
	}
}

// navBar is the sections' column, on the lighter background with a line
// beside it, or their row with a line under it.
func (u *ui) navBar(gtx C, nav kit.NavStyle, across bool) D {
	c := u.th.C
	if across {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
	} else {
		gtx.Constraints.Max.X = gtx.Dp(190)
		gtx.Constraints.Min = gtx.Constraints.Max
	}
	m := op.Record(gtx.Ops)
	dims := nav.Layout(gtx)
	call := m.Stop()
	if across {
		dims.Size.X = gtx.Constraints.Max.X
	} else {
		dims.Size = gtx.Constraints.Max
	}
	paint.FillShape(gtx.Ops, c.Cell, clip.Rect{Max: dims.Size}.Op())
	line := gtx.Dp(1)
	edge := image.Rect(dims.Size.X-line, 0, dims.Size.X, dims.Size.Y)
	if across {
		edge = image.Rect(0, dims.Size.Y-line, dims.Size.X, dims.Size.Y)
	}
	paint.FillShape(gtx.Ops, c.Border, clip.Rect(edge).Op())
	call.Add(gtx.Ops)
	return dims
}

// cleanupDays is how much history "Clean up now" keeps for a retention of
// days: 0 means keep everything, and the webview cleans up to its default,
// 30, rather than asking the database to delete every reading older than now.
func cleanupDays(days int) int {
	if days == 0 {
		return 30
	}
	return days
}

// generalActions starts what the General section's buttons ask for, on their
// own goroutines, whose answers come back through post and tell.
func (u *ui) generalActions(gtx C, f frame) {
	g := &u.settings.general
	u.updateInterface(gtx)
	// The theme picked is kept by the form and applied on Save, as the
	// webview's settings.theme is.
	g.theme.Update(gtx)
	if g.cleanup.Clicked(gtx) && f.started && !g.cleaning {
		days, ok := number(&g.retention, app.RetentionLimit)
		if ok {
			g.cleaning = true
			src := u.app
			go func() {
				n, err := src.MonitorCleanup(cleanupDays(days))
				if err != nil {
					u.failed(err)
				}
				u.m.post(func() {
					g.cleaning = false
					g.cleaned = n
					if err != nil {
						g.cleaned = -1
					}
				})
			}()
		}
	}
	if g.check.Clicked(gtx) && f.started && !g.checking && !u.upd.downloading {
		g.checking = true
		src := u.app
		go func() {
			info := src.FindUpdate(true)
			u.m.post(func() {
				b := &u.upd
				b.look++
				g.checking, b.looking = false, false
				b.away, b.find = "", src.FindUpdate
				b.checked(info)
			})
			switch {
			case info.Error != "":
				// A check that failed is said as one, never as up to date.
				u.m.tell(message{key: "update.checkFailed", args: []any{"error", info.Error}}, kit.StateBad)
			case info.Available:
				u.m.tell(message{key: "update.available", args: []any{"version", strings.TrimPrefix(info.LatestVersion, "v")}}, kit.StateValue)
			default:
				u.m.tell(message{key: "update.upToDate"}, kit.StateGood)
			}
		}()
	}
	if g.fromFile.Clicked(gtx) && f.started {
		u.openUpdate()
	}
}

// whoDecides says of some settings of a server that they are everybody's, and who may
// change them.
func (u *ui) whoDecides(gtx C) D {
	if !u.team.now.Joined {
		return D{}
	}
	s := u.tr.T("native.server.adminDecides")
	if u.may(accounts.Admin) {
		s = u.tr.T("native.server.forEverybody")
	}
	return layout.Inset{Bottom: 6}.Layout(gtx, u.th.Label(12, u.th.C.Muted, s).Wrapped(3).Layout)
}

// generalSection is GeneralSettings.svelte's fieldsets, in its order. On a server, some
// of them are the same for everybody and the others are of whoever is here.
func (u *ui) generalSection(gtx C, f frame) D {
	g := &u.settings.general
	th, tr := u.th, u.tr
	joined, theirs := u.team.now.Joined, !u.may(accounts.Admin)
	field := func(label string, ed *widget.Editor, l app.Limit) layout.Widget {
		if theirs {
			return func(gtx C) D { return u.labelled(gtx, label, th.Field(ed, "").Off(true).Layout) }
		}
		return u.numberField(label, ed, l)
	}
	gap := layout.Spacer{Height: 18}.Layout
	top := gtx.Constraints.Max.Y
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		// Which window opens first: the window is new, and the way back to
		// the classic one is what someone meeting a problem looks for.
		layout.Rigid(u.interfaceSection),
		layout.Rigid(gap),
		layout.Rigid(func(gtx C) D {
			return th.Section(gtx, tr.T("settings.general.networkTitle"), "", func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(u.whoDecides),
					layout.Rigid(func(gtx C) D {
						return u.formGrid(gtx,
							field(tr.T("settings.general.pollingPort"), &g.port, app.PortLimit),
							field(tr.T("settings.general.trapPort"), &g.trapPort, app.PortLimit),
							field(tr.T("settings.general.timeout"), &g.timeout, app.TimeoutLimit),
							field(tr.T("settings.general.retries"), &g.retries, app.RetriesLimit),
							field(tr.T("native.settings.walkRepetitions"), &g.walkRep, app.RepetitionsLimit),
						)
					}),
					layout.Rigid(layout.Spacer{Height: 14}.Layout),
					layout.Rigid(th.Checkbox(&g.confirmSet, tr.T("settings.general.confirmBeforeSet")).Layout),
				)
			})
		}),
		layout.Rigid(gap),
		layout.Rigid(u.ownTimeouts),
		layout.Rigid(gap),
		layout.Rigid(func(gtx C) D {
			if s := &u.settings; s.toReferences {
				// What the sections over it took is what is left to it of the height.
				s.toReferences = false
				at := layout.Position{BeforeEnd: true, Offset: top - gtx.Constraints.Max.Y}
				u.m.post(func() { s.list.Position = at })
			}
			return u.referencesSection(gtx)
		}),
		layout.Rigid(gap),
		layout.Rigid(func(gtx C) D {
			return th.Section(gtx, tr.T("settings.general.persistenceTitle"), "database", func(gtx C) D {
				_, ok := number(&g.retention, app.RetentionLimit)
				hint := tr.T("native.retention.alone")
				if joined {
					hint = tr.T("native.retention.server")
				}
				retention := func(gtx C) D {
					return u.labelled(gtx, tr.T("settings.general.retentionDays"), func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(th.Field(&g.retention, "").Wide(80).Wrong(!ok).Off(theirs).Layout),
							layout.Rigid(layout.Spacer{Width: 10}.Layout),
							layout.Flexed(1, th.Label(12, th.C.Muted, hint).Wrapped(3).Layout),
						)
					})
				}
				cleanup := func(gtx C) D {
					if theirs {
						return D{}
					}
					label := tr.T("settings.general.cleanupNow")
					if g.cleaning {
						label = "…"
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(th.Button(&g.cleanup, kit.Primary, label).Smaller().Off(g.cleaning || !ok || !f.started || u.away()).Layout),
						layout.Rigid(layout.Spacer{Width: 10}.Layout),
						layout.Flexed(1, func(gtx C) D {
							if g.cleaned < 0 {
								return D{}
							}
							return th.Label(12, th.C.Good, tr.T("settings.general.cleanupResult", "count", g.cleaned)).Layout(gtx)
						}),
					)
				}
				traps := th.Checkbox(&g.trapNotify, tr.T("settings.general.nativeNotifications")).Layout
				alerts := th.Checkbox(&g.monitorNotify, tr.T("settings.general.monitorNotifications")).Layout
				if joined {
					return u.rows(gtx, 8, traps, alerts, layout.Spacer{Height: 6}.Layout, retention, u.whoDecides, cleanup)
				}
				return u.rows(gtx, 8, retention,
					traps, alerts, cleanup)
			})
		}),
		layout.Rigid(gap),
		layout.Rigid(func(gtx C) D {
			return th.Section(gtx, tr.T("settings.general.updatesTitle"), "refresh-cw", func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						label, glyph := tr.T("settings.general.checkNow"), "refresh-cw"
						if g.checking {
							label, glyph = tr.T("update.checking"), "loader-circle"
						}
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, th.Label(13, th.C.TextLight, tr.T("update.currentVersion", "version", strings.TrimPrefix(u.version, "v"))).Layout),
							layout.Rigid(th.Button(&g.fromFile, kit.Secondary, tr.T("native.update.fromFile")).WithIcon("folder-open").Smaller().Off(g.opening || !f.started).Layout),
							layout.Rigid(layout.Spacer{Width: 8}.Layout),
							layout.Rigid(th.Button(&g.check, kit.Primary, label).WithIcon(glyph).Smaller().Off(g.checking || !f.started).Layout),
						)
					}),
					layout.Rigid(layout.Spacer{Height: 8}.Layout),
					layout.Rigid(th.Label(12, th.C.Muted, tr.T("native.update.fromFileHint", "name", updater.BundleFile)).Wrapped(3).Layout),
					layout.Rigid(layout.Spacer{Height: 12}.Layout),
					layout.Rigid(th.Checkbox(&g.autoCheck, tr.T("settings.general.autoCheck")).Layout),
				)
			})
		}),
		layout.Rigid(gap),
		layout.Rigid(func(gtx C) D {
			return th.Section(gtx, tr.T("settings.general.theme"), "palette", func(gtx C) D {
				return u.labelled(gtx, tr.T("settings.general.themeHint"), func(gtx C) D {
					gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(400))
					return th.Segmented(&g.theme,
						tr.T("settings.general.themeSystem"), tr.T("settings.general.themeDark"), tr.T("settings.general.themeLight"),
					).WithIcons("monitor", "moon", "sun").Stretched().Layout(gtx)
				})
			})
		}),
		layout.Rigid(gap),
		layout.Rigid(func(gtx C) D {
			return th.Section(gtx, tr.T("settings.general.language"), "globe", func(gtx C) D {
				return u.labelled(gtx, tr.T("settings.general.languageHint"), func(gtx C) D {
					names := make([]string, len(i18n.Supported))
					for i, l := range i18n.Supported {
						names[i] = i18n.Names[l]
					}
					return th.Select(&g.lang, names...).Wide(300).Layout(gtx)
				})
			})
		}),
		layout.Rigid(gap),
		layout.Rigid(func(gtx C) D {
			return th.Section(gtx, tr.T("settings.general.anonymousTitle"), "eye-off", func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(th.Checkbox(&g.anon, tr.T("settings.general.anonymousMode")).Layout),
					layout.Rigid(layout.Spacer{Height: 10}.Layout),
					layout.Rigid(th.Label(12, th.C.Muted, tr.T("settings.general.anonymousHint")).Wrapped(4).Layout),
					layout.Rigid(func(gtx C) D {
						if !g.anon.Value {
							return D{}
						}
						return layout.Inset{Top: 10}.Layout(gtx, u.anonActive)
					}),
				)
			})
		}),
	)
}

// anonActive is .anon-active: the warning washed in, its edge, and the
// sentence saying what is hidden.
func (u *ui) anonActive(gtx C) D {
	th := u.th
	col := th.C.Warn
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 13, Right: 10, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return th.Label(12, col, u.tr.T("settings.general.anonymousActive")).Wrapped(4).Layout(gtx)
	})
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, kit.Wash(col, 0.14), r, gtx.Dp(4))
	kit.Fill(gtx, col, image.Rect(0, 0, gtx.Dp(3), dims.Size.Y), 0)
	call.Add(gtx.Ops)
	return dims
}

// referencesSection is the servers a network refers to: the tools offer them, and the
// clocks are compared with the first of the time.
func (u *ui) referencesSection(gtx C) D {
	g := &u.settings.general
	th, tr := u.th, u.tr
	theirs := !u.may(accounts.Admin)
	field := func(label string, ed *widget.Editor, example string, check func(string) error) layout.Widget {
		return func(gtx C) D {
			return u.labelled(gtx, label, th.Field(ed, example).Code().Wrong(check(ed.Text()) != nil).Off(theirs).Layout)
		}
	}
	return th.Section(gtx, tr.T("native.settings.references"), "globe", func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(u.whoDecides),
			layout.Rigid(th.Label(12, th.C.Muted, tr.T("native.settings.referencesHint")).Wrapped(6).Layout),
			layout.Rigid(layout.Spacer{Height: 12}.Layout),
			layout.Rigid(field(tr.T("native.settings.timeServers"), &g.refTime, "ntp1.example.com, ntp2.example.com", app.CheckReferences)),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Rigid(u.timeWatchSection),
			layout.Rigid(layout.Spacer{Height: 14}.Layout),
			layout.Rigid(func(gtx C) D {
				return u.formGrid(gtx,
					field(tr.T("native.settings.dnsServers"), &g.refDNS, "192.0.2.53, 192.0.2.54", app.CheckReferences),
					field(tr.T("native.settings.dhcpServers"), &g.refDHCP, "192.0.2.1, 192.0.2.2", app.CheckAddresses),
				)
			}),
		)
	})
}

// ownTimeouts is how long each operation waits, for those that need longer than
// the rest: a walk of a large device, a SET that saves a configuration.
func (u *ui) ownTimeouts(gtx C) D {
	g := &u.settings.general
	th, tr := u.th, u.tr
	field := func(label string, ed *widget.Editor, empty string) layout.Widget {
		return func(gtx C) D {
			return u.labelled(gtx, label, func(gtx C) D {
				_, ok := optional(ed, g.limitOf(ed))
				return th.Field(ed, empty).Wrong(!ok).Layout(gtx)
			})
		}
	}
	return th.Section(gtx, tr.T("native.settings.opTimeouts"), "timer", func(gtx C) D {
		same := strings.TrimSpace(g.timeout.Text())
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(th.Label(12, th.C.Muted, tr.T("native.settings.opTimeoutsHint")).Wrapped(6).Layout),
			layout.Rigid(layout.Spacer{Height: 12}.Layout),
			layout.Rigid(func(gtx C) D {
				return u.formGrid(gtx,
					field(tr.T("operations.get"), &g.opTimeouts[opGet], same),
					field(tr.T("operations.set"), &g.opTimeouts[opSet], same),
					field(tr.T("operations.getNext"), &g.opTimeouts[opGetNext], same),
					field(tr.T("operations.getBulk"), &g.opTimeouts[opGetBulk], same),
					field(tr.T("operations.walk"), &g.opTimeouts[opWalk], same),
					field(tr.T("native.settings.walkMinutes"), &g.walkMinutes, tr.T("native.settings.walkNoLimit")),
				)
			}),
		)
	})
}

// numberField is a label over a field taking digits, its border in the error
// colour while what it holds is outside l.
func (u *ui) numberField(label string, ed *widget.Editor, l app.Limit) layout.Widget {
	return func(gtx C) D {
		return u.labelled(gtx, label, func(gtx C) D {
			_, ok := number(ed, l)
			return u.th.Field(ed, "").Wrong(!ok).Layout(gtx)
		})
	}
}

// labelled is .form-group: the label over what it names.
func (u *ui) labelled(gtx C, label string, w layout.Widget) D {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(u.th.Label(13, u.th.C.TextLight, label).Layout),
		layout.Rigid(layout.Spacer{Height: 5}.Layout),
		layout.Rigid(w),
	)
}

// grid lays cells out two to a row, as .settings-grid does, one to a row
// when there is not room for two.
func (u *ui) formGrid(gtx C, cells ...layout.Widget) D {
	cols := 2
	if gtx.Metric.PxToDp(gtx.Constraints.Max.X) < 360 {
		cols = 1
	}
	var rows []layout.FlexChild
	for i := 0; i < len(cells); i += cols {
		row := cells[i:min(i+cols, len(cells))]
		if i > 0 {
			rows = append(rows, layout.Rigid(layout.Spacer{Height: 15}.Layout))
		}
		rows = append(rows, layout.Rigid(func(gtx C) D {
			var children []layout.FlexChild
			for j, cell := range row {
				if j > 0 {
					children = append(children, layout.Rigid(layout.Spacer{Width: 20}.Layout))
				}
				children = append(children, layout.Flexed(1, cell))
			}
			for j := len(row); j < cols; j++ {
				children = append(children, layout.Rigid(layout.Spacer{Width: 20}.Layout), layout.Flexed(1, func(gtx C) D { return D{} }))
			}
			return layout.Flex{}.Layout(gtx, children...)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

// resetDialog asks before the settings go: the webview's Reset acts at once,
// and what it takes — the targets, their overrides, the profiles and the key
// their credentials are sealed with — is not brought back by Cancel.
func (u *ui) resetDialog(gtx C) {
	s := &u.settings
	th, tr := u.th, u.tr
	th.Dialog(&s.resetDlg, tr.T("common.reset")).WithIcon("refresh-cw").Wide(500).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, th.Label(14, th.C.Text, tr.T("native.reset.confirm")).Wrapped(8).Layout)
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
				layout.Rigid(th.Button(&s.resetNo, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&s.resetYes, kit.Danger, tr.T("common.reset")).Layout),
			)
		})
}

// resetSettings is settingsStore.reset: the settings document removed and
// the key sealing its credentials forgotten, then the window reads what it
// keeps of them again — the theme, the language, the targets.
func (u *ui) resetSettings() {
	src := u.app
	u.settings.open = false
	go func() {
		err := src.StateRemove("settings")
		if err == nil {
			err = src.SettingsForgetKey()
		}
		if err != nil {
			u.failed(err)
			return
		}
		g := src.GeneralSettings()
		u.m.post(func() {
			u.m.setTheme(g.Theme)
			u.speak(g.Locale)
			u.network.bookAt, u.monitor.bookAt = time.Time{}, time.Time{}
			u.network.book, u.monitor.book = nil, nil
		})
		u.m.refreshHead()
		u.m.tell(message{key: "native.reset.done"}, kit.StateGood)
	}()
}
