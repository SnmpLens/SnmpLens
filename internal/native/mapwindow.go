package native

import (
	"os"
	"runtime"

	gioapp "gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// The map can leave the Topology tab for a window of its own: on another screen, or
// alone on the wall of a room. It is the same page, with the same map and what was
// chosen of it, drawn in one place at a time: the tab says where it went.

// mapWindow is what the interface keeps of it.
type mapWindow struct {
	sideWindow
	// bare is the map with neither its toolbar nor its help.
	bare bool

	detach, show, back widget.Clickable
	tools, screen      widget.Clickable
	toolsTip           kit.Tip
	screenTip          kit.Tip
}

// mapHere says that the map is part of the window being laid out.
func (u *ui) mapHere() bool {
	if u.aside.open {
		return u.aside.drawing
	}
	return tabs[u.tab.Selected].id == tabNetwork && u.network.view == netTopology
}

// detachMap opens the window.
func (u *ui) detachMap() {
	a := &u.aside
	if a.open || a.begin == nil {
		return
	}
	a.bare = false
	u.network.topo.bar.pop.Close()
	u.network.topo.menu.Close()
	a.start(u.th, u.asideTitle())
}

// attachMap is the window gone, however it was closed: the map is in its tab again.
func (u *ui) attachMap() {
	a := &u.aside
	a.end()
	u.network.topo.bar.pop.Close()
	u.network.topo.menu.Close()
}

func (u *ui) asideTitle() string {
	return u.mapName(u.network.topo.shown()) + " — " + title
}

// awayView is the Topology tab while the map is in its window.
func (u *ui) awayView(gtx C) D {
	a := &u.aside
	th, tr := u.th, u.tr
	if a.show.Clicked(gtx) {
		a.ask(func(w asideGio) { w.Perform(system.ActionRaise) })
	}
	if a.back.Clicked(gtx) {
		a.ask(func(w asideGio) { w.Perform(system.ActionClose) })
	}
	return th.Card(gtx, 36, func(gtx C) D {
		return layout.Center.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "monitor", 34, th.C.Muted) }),
				layout.Rigid(layout.Spacer{Height: 14}.Layout),
				layout.Rigid(th.Label(15, th.C.Text, tr.T("native.map.window.away", "map", u.mapName(u.network.topo.shown()))).Wrapped(3).Layout),
				layout.Rigid(layout.Spacer{Height: 16}.Layout),
				layout.Rigid(func(gtx C) D {
					row := []layout.FlexChild{layout.Rigid(th.Button(&a.back, kit.Primary, tr.T("native.map.window.back")).WithIcon("arrow-right-to-line").Layout)}
					if canRaise() {
						row = append([]layout.FlexChild{
							layout.Rigid(th.Button(&a.show, kit.Secondary, tr.T("native.map.window.show")).WithIcon("eye").Layout),
							layout.Rigid(layout.Spacer{Width: 10}.Layout)}, row...)
					}
					return layout.Flex{}.Layout(gtx, row...)
				}))
		})
	})
}

// canRaise says that a program can bring its own window to the front: Wayland leaves
// that to the person.
func canRaise() bool {
	return runtime.GOOS != "linux" || os.Getenv("WAYLAND_DISPLAY") == ""
}

// mainShown is what the main window shows, to know that something pressed on the map
// opened there.
type mainShown struct {
	tab, view                                 int
	sheet, targets, settings, simulator, asst bool
	// about is what the assistant is asked about.
	about *attachment
	// adding and limits are what is asked of what is watched.
	adding *watchAdd
	limits *limitForm
}

func (u *ui) mainShows() mainShown {
	return mainShown{u.tab.Selected, u.network.view, u.sheet.open, u.targets.open, u.settings.open, u.sim.open, u.m.assist.open, u.m.assist.attached, u.watching.adding, u.watching.limits}
}

// asideFrame lays out the map's window.
func (u *ui) asideFrame(gtx C) {
	a := &u.aside
	defer u.sideFrame(gtx, &a.sideWindow)()
	gtx = u.zoomed(gtx)
	u.takeMessages(gtx)
	u.teamRead()
	u.watchIdle(gtx)
	if u.team.covered() {
		u.asideLocked(gtx)
		return
	}
	u.network.ensure()
	u.keepMaps(gtx)

	was := u.mainShows()
	u.topoUpdate(gtx, u.networkBook(gtx))
	u.asideUpdate(gtx)

	paint.FillShape(gtx.Ops, u.th.C.Bg, clip.Rect{Max: gtx.Constraints.Max}.Op())
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(u.asideBar),
		layout.Flexed(1, func(gtx C) D {
			return layout.Inset{Top: 12, Left: 16, Right: 16, Bottom: 12}.Layout(gtx, u.topoView)
		}))
	if w := u.network.traffic.watch; w != nil && w.aside {
		u.watchView(gtx)
	}
	u.mapMenuOverlay(gtx)
	u.exportOverlay(gtx)
	u.planOverlays(gtx)
	u.th.Toasts(&a.toasts).Layout(gtx)
	u.asideKeys(gtx)
	if now := u.mainShows(); now != was && a.open {
		// A sheet, a device's events or a ping opens in SnmpLens's own window.
		if a.raise != nil {
			a.raise()
		}
		a.toasts.Add(u.tr.T("native.map.window.there"), kit.StateValue, gtx.Now)
		gtx.Execute(op.InvalidateCmd{})
	}
	a.called(u.asideTitle())
}

// asideLocked is the map's window while nobody has said who they are, which they do in the
// other one.
func (u *ui) asideLocked(gtx C) {
	th := u.th
	paint.FillShape(gtx.Ops, th.C.Bg, clip.Rect{Max: gtx.Constraints.Max}.Op())
	layout.Center.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X-gtx.Dp(32), gtx.Dp(420))
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "key-round", 18, th.C.Muted) }),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Rigid(th.Label(14, th.C.TextLight, u.tr.T("native.map.window.locked")).Wrapped(4).Layout))
	})
}

func (u *ui) asideUpdate(gtx C) {
	a := &u.aside
	if a.tools.Clicked(gtx) {
		a.bare = !a.bare
	}
	if a.screen.Clicked(gtx) {
		u.asideFull(!a.full)
	}
}

// asideFull puts the map alone on its screen, or back in a window.
func (u *ui) asideFull(on bool) {
	mode := gioapp.Windowed
	if on {
		mode = gioapp.Fullscreen
	}
	u.aside.ask(func(w asideGio) { w.Option(mode.Option()) })
}

// mode is the window as the system has it now.
func (a *mapWindow) mode(full bool) {
	if full != a.full {
		a.full, a.bare = full, full
	}
}

// asideBar is the window's title: the map, and the window's buttons where the system
// draws none.
func (u *ui) asideBar(gtx C) D {
	a := &u.aside
	th, tr := u.th, u.tr
	tools, toolsIcon := tr.T("native.map.window.bare"), "chevrons-down-up"
	if a.bare {
		tools, toolsIcon = tr.T("native.map.window.tools"), "chevrons-up-down"
	}
	screen, screenIcon := tr.T("native.map.window.full"), "maximize"
	if a.full {
		screen, screenIcon = tr.T("native.map.window.windowed"), "minimize"
	}
	return u.sideBar(gtx, u.mapName(u.network.topo.shown()),
		func(gtx C) D {
			return th.Tip(&a.toolsTip, tools).Layout(gtx, th.IconButton(&a.tools, toolsIcon).On(a.bare && !a.full).Layout)
		},
		func(gtx C) D {
			return th.Tip(&a.screenTip, screen+" (F11)").Layout(gtx, th.IconButton(&a.screen, screenIcon).Layout)
		})
}

// asideKeys reads the keys of the map's window: those the map has in its tab, F11,
// Anonymous Mode, and Escape one thing at a time.
func (u *ui) asideKeys(gtx C) {
	a, p := &u.aside, &u.network.topo
	filters := append([]event.Filter{
		key.Filter{Required: key.ModShortcut | key.ModShift, Name: "A"},
		key.Filter{Name: key.NameF11},
		key.Filter{Name: key.NameF1},
		key.Filter{Name: key.NameEscape},
	}, mapKeys...)
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		gtx.Execute(op.InvalidateCmd{})
		watch := u.network.traffic.watch
		switch {
		case e.Name == "A":
			u.setAnonymous(!u.anon.on)
		case e.Name == key.NameF11:
			u.asideFull(!a.full)
		case e.Name == key.NameF1:
			u.openDocs(netPlace(netTopology))
		case p.out.open:
			if e.Name == key.NameEscape {
				p.out.escape()
			}
		case p.plan.modal():
			if e.Name == key.NameEscape {
				p.plan.escape()
			}
		case watch != nil && watch.aside:
			if e.Name == key.NameEscape {
				u.network.traffic.watch = nil
			}
		case e.Name != key.NameEscape:
			u.mapKey(gtx, e)
		case p.partly():
			p.showAll(gtx.Now)
		case a.full:
			u.asideFull(false)
		}
	}
}

// takeMessages does what other goroutines asked for and says what they told, in
// whichever window is drawn first.
func (u *ui) takeMessages(gtx C) {
	for _, f := range u.m.takePosted() {
		f()
	}
	for _, t := range u.m.takeTold() {
		u.announce(gtx, u.say(t.msg), t.state)
	}
}
