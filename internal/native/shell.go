package native

import (
	"image"
	"strconv"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"SnmpLens/internal/native/a11y"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// tabID is one of the webview's eight tabs.
type tabID int

const (
	tabOperations tabID = iota
	tabTraps
	tabHistory
	tabMonitor
	tabDashboard
	tabNetwork
	tabEvents
	tabMIB
)

// tabs are App.svelte's, in its order, each with its shortcut: Ctrl and the
// figure. The MIB tab shows no hint, as the webview's does not.
var tabs = []struct {
	id       tabID
	key      string
	shortcut string
	hint     bool
	icon     string
}{
	{id: tabOperations, key: "app.tabs.operations", shortcut: "1", hint: true},
	{id: tabTraps, key: "app.tabs.traps", shortcut: "2", hint: true},
	{id: tabHistory, key: "app.tabs.history", shortcut: "3", hint: true},
	{id: tabMonitor, key: "app.tabs.monitor", shortcut: "4", hint: true},
	{id: tabDashboard, key: "app.tabs.dashboard", shortcut: "8", hint: true},
	{id: tabNetwork, key: "app.tabs.network", shortcut: "5", hint: true},
	{id: tabEvents, key: "app.tabs.events", shortcut: "6", hint: true},
	{id: tabMIB, key: "app.tabs.mib", shortcut: "7", icon: "book-marked"},
}

func indexOf(t tabID) int {
	for i, tab := range tabs {
		if tab.id == t {
			return i
		}
	}
	return 0
}

// shortcuts reads the window's keys: Ctrl and a tab's figure, Ctrl+B for the
// MIB panel, Ctrl+, for the settings, Escape for the dialog or the drawer.
// Ctrl is the platform's shortcut key, Cmd on macOS. It is read once
// everything is laid out, so that what has the focus — an open list — takes
// a key first; what it changes is drawn at the next frame.
func (u *ui) shortcuts(gtx C, class widthClass) {
	filters := []event.Filter{
		key.Filter{Required: key.ModShortcut, Name: "B"},
		key.Filter{Required: key.ModShortcut, Name: ","},
		key.Filter{Required: key.ModShortcut, Name: "I"},
		key.Filter{Required: key.ModShortcut, Name: "L"},
		key.Filter{Required: key.ModShortcut | key.ModShift, Name: "A"},
		key.Filter{Name: key.NameF1},
		key.Filter{Name: "/", Optional: key.ModShift},
		key.Filter{Name: key.NameEscape},
	}
	filters = append(filters, mapKeys...)
	for _, t := range tabs {
		filters = append(filters, key.Filter{Required: key.ModShortcut, Name: key.Name(t.shortcut)})
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		if e.Name == "/" && u.th.Writes() {
			continue // a key goes to who asks for it, a field being typed in or not
		}
		gtx.Execute(op.InvalidateCmd{})
		u.th.Use(gtx.Now)
		if e.Name == "L" && u.team.now.Joined {
			u.lockNow()
			return
		}
		// Anonymous Mode is switched from anywhere, a dialog open or not,
		// as App.svelte reads Ctrl+Shift+A before anything else.
		if e.Name == "A" && e.Modifiers.Contain(key.ModShortcut|key.ModShift) {
			u.setAnonymous(!u.anon.on)
			continue
		}
		if e.Name == key.NameF1 {
			// What is said of the very place this is, whatever is over the page.
			u.openDocs(u.placeNow())
			continue
		}
		switch {
		case u.sure.open:
			if e.Name == key.NameEscape {
				u.sureGivenUp()
			}
		case u.team.door.open:
			if e.Name == key.NameEscape {
				u.team.door.open = false
			}
		case u.instead.reason != "":
			if e.Name == key.NameEscape {
				u.instead.reason = ""
			}
		case u.welcome.open:
			// Over everything, at start: Escape is Continue.
			if e.Name == key.NameEscape {
				u.escapeWelcome()
			}
		case u.editor.asking != nil || u.editor.fa.dialogOpen():
			// The editor's question and the file list's dialogs are
			// modal: Escape closes the one on top.
			if e.Name == key.NameEscape {
				u.escapeEditor()
			}
		case u.imp.report != nil:
			if e.Name == key.NameEscape {
				u.imp.report = nil
			}
		case u.finder.open:
			// The finder is opened over everything else: Escape closes it,
			// never while it fetches.
			if e.Name == key.NameEscape {
				u.closeFinder()
			}
		case u.mib.clearing:
			if e.Name == key.NameEscape {
				u.mib.clearing = false
			}
		case u.trial != nil:
			if e.Name == key.NameEscape {
				u.trial = nil
			}
		case u.watchModal():
			if e.Name == key.NameEscape {
				u.watchBack()
			}
		case u.network.topo.out.open && !u.aside.open:
			if e.Name == key.NameEscape {
				u.network.topo.out.escape()
			}
		case u.network.topo.modal() && !u.aside.open:
			if e.Name == key.NameEscape {
				u.network.topo.escape()
			}
		case u.sim.open:
			// Escape steps back: the export's question, what the editor
			// opened, the editor, then the dialog.
			if e.Name == key.NameEscape {
				u.sim.escape()
			}
		case u.maint.modal():
			if e.Name == key.NameEscape {
				u.maint.escape()
			}
		case u.sheet.open:
			if e.Name == key.NameEscape {
				u.sheet.escape()
			}
		case u.targets.open:
			// Escape steps back one thing at a time, then closes the window.
			if e.Name == key.NameEscape {
				u.escapeTargets(gtx)
			}
		case u.ops.destroying != nil || u.ops.newRow != nil:
			// A row's dialogs are modal: Escape closes them.
			if e.Name == key.NameEscape {
				u.ops.destroying, u.ops.newRow = nil, nil
			}
		case u.ops.set.asking != nil:
			// The SET's confirmation is modal: Escape cancels it.
			if e.Name == key.NameEscape {
				u.ops.set.asking = nil
			}
		case u.incidents.modal() && tabs[u.tab.Selected].id == tabEvents && !u.settings.open:
			if e.Name == key.NameEscape {
				u.incidents.escape()
			}
		case u.network.list.open && e.Name == key.NameEscape && !u.settings.open:
			u.network.list.open = false
		case u.network.repeats.modal() && u.network.view == netDiscovery && tabs[u.tab.Selected].id == tabNetwork:
			if e.Name == key.NameEscape {
				u.network.repeats.escape()
			}
		case u.watchHere():
			if e.Name == key.NameEscape {
				u.network.traffic.watch = nil
			}
		case u.network.topo.partly() && !u.settings.open && u.mapHere():
			// The whole map again.
			if e.Name == key.NameEscape {
				u.network.topo.showAll(gtx.Now)
			} else {
				u.mapKey(gtx, e)
			}
		case (u.dash.modal() || u.dash.full != "") && tabs[u.tab.Selected].id == tabDashboard:
			// What is over the page first, then the chart shown alone.
			if e.Name == key.NameEscape {
				u.dash.escape()
			}
		case u.settings.open:
			// The dialog is modal: Escape steps back out of what it opened,
			// then closes it as Cancel does, and the rest waits for it.
			if e.Name == key.NameEscape {
				u.settings.escape()
			}
		case u.mapKey(gtx, e):
		case !u.panel.drawer && u.watchEscapes(e):
		case e.Name == key.NameEscape:
			u.panel.drawer = false
		case e.Name == ",":
			u.openSettings()
		case e.Name == "/":
			if v := u.panel.view(class); v == panelRail || v == panelHidden && !u.panel.drawer {
				u.panel.switchIt(class)
			}
			u.mib.toSearch = true
		case e.Name == "I" && e.Modifiers.Contain(key.ModShortcut):
			u.toggleAssistant()
		case e.Name == "B" && e.Modifiers.Contain(key.ModShortcut):
			u.panel.switchIt(class)
		case e.Modifiers.Contain(key.ModShortcut):
			for i, t := range tabs {
				if string(e.Name) == t.shortcut {
					again := u.tab.Selected == i
					u.tab.Selected = i
					if u.th.Hears() { // or nothing would say that the page changed
						gtx.Execute(key.FocusCmd{Tag: u.tab.Option(i)})
					}
					u.tabPressed(again)
				}
			}
		}
	}
}

// tabBar is the row of tabs, with their badges and marks: the traps that
// arrived and whether the listener listens, whether a session polls, the
// events not acknowledged.
func (u *ui) tabBar(gtx C, h head, compact bool) D {
	row := make([]kit.Tab, len(tabs))
	for i, t := range tabs {
		row[i] = kit.Tab{Label: u.tr.T(t.key), Icon: t.icon}
		if t.hint && !compact {
			row[i].Hint = t.shortcut
		}
		switch t.id {
		case tabTraps:
			if h.traps > 0 {
				row[i].Badge = strconv.Itoa(h.traps)
			}
			row[i].Live = h.listening
		case tabMonitor:
			row[i].Live = h.polling > 0
		case tabNetwork:
			row[i].Opens = true
		case tabEvents:
			if h.unacked > 0 {
				row[i].Badge, row[i].BadgeState = capped(h.unacked), kit.StateBad
			}
		}
	}
	return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx C) D {
		if !u.anon.on {
			return u.th.Tabs(&u.tab, row).Called(u.tr.T("native.heard.pages")).Layout(gtx)
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, u.th.Tabs(&u.tab, row).Called(u.tr.T("native.heard.pages")).Layout),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(u.anonBadge),
		)
	})
}

// anonBadge is .anon-badge: ANON on the warning colour, at the end of the
// tabs, while Anonymous Mode is on.
func (u *ui) anonBadge(gtx C) D {
	return u.th.Tip(&u.anonTip, u.tr.T("settings.general.anonymousMode")+" (Ctrl+Shift+A)").Layout(gtx,
		u.th.Badge("ANON").WithState(kit.StateWarn).Layout)
}

// setAnonymous switches Anonymous Mode, which nothing writes down: what is
// drawn from the next frame is masked, or shown again.
func (u *ui) setAnonymous(on bool) { u.anon.on = on }

// capped is a count as the Events tab shows it: 99+ past 99.
func capped(n int) string {
	if n > 99 {
		return "99+"
	}
	return strconv.Itoa(n)
}

// notDrawn is the page of a tab this window does not draw yet.
func (u *ui) notDrawn(gtx C, t tabID) D {
	return layout.Center.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(460))
		return u.th.Card(gtx, 20, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "monitor", 18, u.th.C.Accent) }),
						layout.Rigid(layout.Spacer{Width: 10}.Layout),
						layout.Rigid(u.th.Label(16, u.th.C.Text, u.tr.T(tabs[indexOf(t)].key)).Bold().Layout),
					)
				}),
				layout.Rigid(layout.Spacer{Height: 12}.Layout),
				layout.Rigid(u.th.Label(13, u.th.C.Muted, u.tr.T("native.page.notYet")).Wrapped(6).Layout),
			)
		})
	})
}

// body is the panel and the page beside it, or the page alone with the
// panel's rail or nothing, as the width decides.
func (u *ui) body(gtx C, f frame, view panelView) D {
	return u.withAssistant(gtx, func(gtx C) D { return u.panelAndPage(gtx, f, view) })
}

func (u *ui) panelAndPage(gtx C, f frame, view panelView) D {
	page := func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(layout.Spacer{Height: 4}.Layout),
			layout.Rigid(func(gtx C) D {
				u.th.Part(gtx)
				return u.tabBar(gtx, f.head, u.panel.class == narrow)
			}),
			layout.Flexed(1, u.th.Is(a11y.Said{Role: a11y.Group, Name: u.tr.T(tabs[u.tab.Selected].key)}, func(gtx C) D {
				u.th.Part(gtx)
				// The pages come one at a time (design/native-ui.md, step 4);
				// the others say they are not drawn here yet.
				switch t := tabs[u.tab.Selected].id; t {
				case tabOperations:
					return u.operationsPage(gtx, f)
				case tabTraps:
					return u.trapsPage(gtx, f)
				case tabEvents:
					return u.eventsPageView(gtx)
				case tabHistory:
					return u.historyPageView(gtx)
				case tabMonitor:
					return u.watchingView(gtx, f)
				case tabDashboard:
					return u.dashboardPage(gtx, f)
				case tabNetwork:
					return u.networkPageView(gtx, f)
				case tabMIB:
					return u.mibTabPage(gtx)
				default:
					return u.notDrawn(gtx, t)
				}
			})),
		)
	}
	switch view {
	case panelDocked:
		return layout.Flex{}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return u.treeRegion(gtx, f) }),
			layout.Flexed(1, page))
	case panelRail:
		return layout.Flex{}.Layout(gtx, layout.Rigid(u.rail), layout.Flexed(1, page))
	}
	return page(gtx)
}

// announce shows a toast, and tells a test listening what it said.
func (u *ui) announce(gtx C, text string, state kit.State) {
	u.toasts.Add(text, state, gtx.Now)
	for _, s := range u.sides() {
		if s.open {
			s.toasts.Add(text, state, gtx.Now)
		}
	}
	if u.heard != nil {
		u.heard(text)
	}
}

// layout draws the window: the header, the panel and the page, the status
// bar, and the drawer over them on a narrow window.
func (u *ui) layout(gtx C) D {
	gtx = u.zoomed(gtx)
	defer u.th.Root(gtx).Pop()
	u.takeMessages(gtx)
	u.teamRead()
	u.watchIdle(gtx)
	if u.team.covered() || u.shut {
		dims := u.doorPage(gtx)
		u.th.Toasts(&u.toasts).Layout(gtx)
		return dims
	}
	u.docsArrived(u.m.takeDocs())
	u.filesArrived(gtx, u.m.takeFiles())
	u.trapsArrived(gtx, u.m.takeTraps())
	u.eventsArrived(gtx, u.m.takeEvents())
	u.journalFollowed(gtx)
	if tabs[u.tab.Selected].id != tabHistory {
		// Read again the next time it is opened: an operation since has
		// added to it.
		u.history.shown = false
	}
	if tabs[u.tab.Selected].id != tabMIB {
		// Asked again when it is shown again, as the webview's panel is
		// when it mounts.
		u.lib.visible = false
	}
	if tabs[u.tab.Selected].id != tabNetwork {
		u.network.list.open = false
	}
	f := u.snapshot()
	u.versionsRead(f)
	class := classOf(float32(gtx.Constraints.Max.X) / gtx.Metric.PxPerDp)
	u.update(gtx, f, class)
	u.updateUpdate(gtx)
	u.updateMibImport(gtx)
	u.panel.network = tabs[u.tab.Selected].id == tabNetwork
	view := u.panel.view(class)

	// A Flex child is not clipped to its own area, so the background is
	// painted once under everything.
	paint.FillShape(gtx.Ops, u.th.C.Bg, clip.Rect{Max: gtx.Constraints.Max}.Op())
	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return u.th.Region(gtx, u.tr.T("native.heard.bar"), func(gtx C) D { return u.header(gtx, f, class) })
		}),
		layout.Rigid(u.updateBannerView),
		layout.Rigid(u.teamBanner),
		layout.Flexed(1, func(gtx C) D {
			if view == panelHidden && u.panel.drawer {
				return u.th.Covered(gtx, func(gtx C) D { return u.body(gtx, f, view) })
			}
			return u.body(gtx, f, view)
		}),
		layout.Rigid(u.debugView),
		layout.Rigid(func(gtx C) D {
			return u.th.Region(gtx, u.tr.T("native.heard.status"), func(gtx C) D { return u.statusBar(gtx, f) })
		}),
	)
	if view == panelHidden && u.panel.drawer {
		top := gtx.Dp(headerHeight)
		st := op.Offset(image.Pt(0, top)).Push(gtx.Ops)
		g := gtx
		g.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Constraints.Max.Y-top))
		u.drawer(g, f)
		st.Pop()
	}
	if u.settings.open {
		u.settingsDialog(gtx, f)
	}
	if u.targets.open {
		u.targetsOverlay(gtx, f)
	}
	u.sheetOverlay(gtx) // over the targets, which open one
	if u.sim.open {
		u.simulatorOverlay(gtx)
	}
	u.mibOverlays(gtx)
	u.operationsOverlays(gtx)
	u.incidentsOverlay(gtx)
	u.watchOverlay(gtx, f)
	u.mapMenuOverlay(gtx)
	u.maintenanceOverlay(gtx) // asked for from the targets, the Monitoring page and the map
	if !u.aside.open {
		u.exportOverlay(gtx)
		u.planOverlays(gtx)
	}
	u.ruleTesterOverlay(gtx) // over the settings and the rule being written
	u.finderOverlay(gtx)
	u.mibImportOverlay(gtx)
	// Over the finder and the import's report, which open a file in the
	// editor: whether the one open there may go is asked over them.
	u.editorOverlays(gtx)
	u.welcomeDialog(gtx)
	u.insteadDialog(gtx)
	u.sureOverlay(gtx)
	u.docsOverlay(gtx)
	u.doorDialog(gtx)
	said := gtx
	if p := u.m.assist; p.open && !p.over {
		// Beside the assistant: its question is written in that corner.
		said.Constraints.Max.X -= p.drawnAt
	}
	u.th.Toasts(&u.toasts).Layout(said)
	u.shortcuts(gtx, class)
	u.th.KeepKeyboard(gtx)
	u.dialogs = append(u.dialogs[:0], u.th.Dialogs()...)
	u.docsFollows()
	return dims
}

// update reads what the last frame's input asked for.
func (u *ui) update(gtx C, f frame, class widthClass) {
	u.teamUpdate(gtx)
	u.updateSure(gtx)
	u.updateInstead(gtx)
	u.updateWelcome(gtx)
	if f.started {
		u.lookForAssistant()
	}
	u.updateAssistant(gtx)
	u.updateDebug(gtx)
	u.keepLayout(gtx)
	u.keepMaps(gtx)
	if u.hdr.docs.Clicked(gtx) {
		u.openDocs("")
	}
	if u.hdr.report.Clicked(gtx) {
		u.reportProblem()
	}
	if u.panel.toggle.Clicked(gtx) || u.hdr.drawer.Clicked(gtx) {
		u.panel.switchIt(class)
	}
	if u.panel.scrim.Clicked(gtx) {
		u.panel.drawer = false
	}
	if chosen := u.tab.Update(gtx); chosen || u.tab.Again() {
		u.tabPressed(!chosen)
	}
	if u.hdr.version.Update(gtx) {
		u.m.setVersion(u.app.SetSnmpVersion, versions[u.hdr.version.Selected])
	} else {
		// The switch follows the settings, which the header reads again.
		for i, v := range versions {
			if v == f.head.version {
				u.hdr.version.Selected = i
			}
		}
	}
	if u.hdr.targets.Clicked(gtx) {
		u.openTargets(f.started)
	}
	if u.hdr.release.Clicked(gtx) {
		u.endIsolation()
	}
	if u.hdr.simulator.Clicked(gtx) {
		u.openSimulator()
	}
	if u.hdr.settings.Clicked(gtx) {
		u.openSettings()
	}
}
