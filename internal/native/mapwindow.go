package native

import (
	"image"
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
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// The map can leave the Topology tab for a window of its own: on another screen, or
// alone on the wall of a room. It is the same page, with the same map and what was
// chosen of it, drawn in one place at a time: the tab says where it went. Both windows
// lay out the one ui, one after the other (loop, asideLoop).

// mapWindow is what the interface keeps of it.
type mapWindow struct {
	// begin opens the window, and is nil where there can be only one; raise brings
	// SnmpLens's own to the front.
	begin func(title string)
	raise func()
	// wake has a window told something look at what it was told.
	wake func()

	// open is true from when it is asked for until it is gone, and drawing while a
	// frame of it is being laid out.
	open, drawing bool
	// th is its theme: what a theme knows of the pointer and of the window's size is one
	// window's.
	th     *kit.Theme
	toasts kit.Toasts
	title  string
	// asked is what is to be done to the window, by its own goroutine and once the
	// frame is over.
	asked []func(asideGio)
	// full is a full screen, and bare the map with neither its toolbar nor its help.
	full, bare bool

	detach, show, back widget.Clickable
	tools, screen      widget.Clickable
	toolsTip           kit.Tip
	screenTip          kit.Tip
}

// asideGio is what is asked of Gio's window.
type asideGio interface {
	gioWindow
	Option(...gioapp.Option)
}

func (a *mapWindow) ask(f func(asideGio)) {
	a.asked = append(a.asked, f)
	if a.wake != nil {
		a.wake()
	}
}

// mapHere says that the map is part of the window being laid out.
func (u *ui) mapHere() bool {
	if u.aside.open {
		return u.aside.drawing
	}
	return tabs[u.tab.Selected].id == tabNetwork && u.network.view.Selected == netTopology
}

// detachMap opens the window.
func (u *ui) detachMap() {
	a := &u.aside
	if a.open || a.begin == nil {
		return
	}
	a.open, a.full, a.bare, a.asked = true, false, false, nil
	u.network.topo.bar.pop.Close()
	a.toasts = kit.Toasts{}
	if a.th == nil {
		a.th = u.th.Twin()
	}
	a.title = u.asideTitle()
	u.network.topo.menu.Close()
	a.begin(a.title)
}

// attachMap is the window gone, however it was closed: the map is in its tab again.
func (u *ui) attachMap() {
	a := &u.aside
	a.open, a.drawing, a.asked = false, false, nil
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
}

func (u *ui) mainShows() mainShown {
	return mainShown{u.tab.Selected, u.network.view.Selected, u.sheet.open, u.targets.open, u.settings.open, u.sim.open, u.m.assist.open, u.m.assist.attached}
}

// asideFrame lays out the map's window.
func (u *ui) asideFrame(gtx C) {
	a := &u.aside
	a.drawing = true
	main := u.th
	u.th = a.th
	defer func() { u.th, a.drawing = main, false }()
	u.dress()
	defer u.th.Root(gtx).Pop()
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
	if t := u.asideTitle(); t != a.title {
		a.title = t
		a.ask(func(w asideGio) { w.Option(gioapp.Title(t)) })
	}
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

const asideBarHeight = 44 // dp

// asideBar is the window's title: the map, and the window's buttons where the system
// draws none.
func (u *ui) asideBar(gtx C) D {
	a := &u.aside
	th, tr := u.th, u.tr
	c := th.C
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(asideBarHeight))
	paint.FillShape(gtx.Ops, c.Cell, clip.Rect{Max: size}.Op())
	paint.FillShape(gtx.Ops, c.Border, clip.Rect{Min: image.Pt(0, size.Y-gtx.Dp(1)), Max: size}.Op())
	gtx.Constraints = layout.Exact(size)
	name := func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		return layout.W.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min = image.Point{}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(layout.Spacer{Width: 14}.Layout),
				layout.Rigid(func(gtx C) D { return th.Mark(gtx, c.Accent, 10) }),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Label(14, c.Text, u.mapName(u.network.topo.shown())).Bold().Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Label(13, c.Muted, title).Layout))
		})
	}
	tools, toolsIcon := tr.T("native.map.window.bare"), "chevrons-down-up"
	if a.bare {
		tools, toolsIcon = tr.T("native.map.window.tools"), "chevrons-up-down"
	}
	screen, screenIcon := tr.T("native.map.window.full"), "maximize"
	if a.full {
		screen, screenIcon = tr.T("native.map.window.windowed"), "minimize"
	}
	children := []layout.FlexChild{
		layout.Flexed(1, func(gtx C) D {
			if u.deco == nil {
				return name(gtx)
			}
			return u.deco.LayoutMove(gtx, name)
		}),
		layout.Rigid(func(gtx C) D {
			return th.Tip(&a.toolsTip, tools).Layout(gtx, th.IconButton(&a.tools, toolsIcon).On(a.bare && !a.full).Layout)
		}),
		layout.Rigid(layout.Spacer{Width: 4}.Layout),
		layout.Rigid(func(gtx C) D {
			return th.Tip(&a.screenTip, screen+" (F11)").Layout(gtx, th.IconButton(&a.screen, screenIcon).Layout)
		}),
		layout.Rigid(layout.Spacer{Width: 10}.Layout),
	}
	if u.deco != nil {
		children = append(children, layout.Rigid(u.windowButtons))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// asideKeys reads the keys of the map's window: those the map has in its tab, F11,
// Anonymous Mode, and Escape one thing at a time.
func (u *ui) asideKeys(gtx C) {
	a, p := &u.aside, &u.network.topo
	filters := append([]event.Filter{
		key.Filter{Required: key.ModShortcut | key.ModShift, Name: "A"},
		key.Filter{Name: key.NameF11},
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
		case p.out.open:
			if e.Name == key.NameEscape {
				p.out.escape()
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

// asideLoop draws the map's window until it is gone.
func asideLoop(w *gioapp.Window, u *ui) error {
	var deco widget.Decorations
	platformDecorates := false
	var ops op.Ops
	var view gioapp.ViewEvent
	for {
		e := w.Event()
		switch e := e.(type) {
		case gioapp.DestroyEvent:
			u.frames.Lock()
			u.attachMap()
			main := u.view
			u.frames.Unlock()
			if main != nil {
				takeView(main) // a dialog of a window that is gone would not open
			}
			return e.Err
		case gioapp.ViewEvent:
			view = e
		case gioapp.ConfigEvent:
			platformDecorates = e.Config.Decorated
			deco.Maximized = e.Config.Mode == gioapp.Maximized
			if e.Config.Focused && view != nil {
				takeView(view)
			}
			u.frames.Lock()
			u.aside.mode(e.Config.Mode == gioapp.Fullscreen)
			u.frames.Unlock()
		case gioapp.FrameEvent:
			gtx := gioapp.NewContext(&ops, e)
			if !platformDecorates {
				if a := deco.Update(gtx); a != 0 {
					w.Perform(a)
				}
			}
			u.frames.Lock()
			u.deco = nil
			if !platformDecorates {
				u.deco = &deco
			}
			u.asideFrame(gtx)
			u.frames.Unlock()
			e.Frame(gtx.Ops)
		}
		u.frames.Lock()
		asked := u.aside.asked
		u.aside.asked = nil
		u.frames.Unlock()
		for _, f := range asked {
			f(w)
		}
	}
}

// openAside opens the map's window, in a goroutine of its own as every window is.
func (ws *windows) openAside(u *ui, title string) {
	go func() {
		w := new(gioapp.Window)
		w.Option(gioapp.Title(title), gioapp.Size(unit.Dp(1200), unit.Dp(820)), gioapp.Decorated(false))
		ws.setAside(w)
		err := asideLoop(w, u)
		ws.setAside(nil)
		if err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
		}
		ws.invalidate() // the map is in its tab again
	}()
}
