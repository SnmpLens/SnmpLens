package native

import (
	"image"

	gioapp "gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/a11y"
	"SnmpLens/internal/native/kit"
)

// SnmpLens has windows beside its own: the map's (mapwindow.go) and the documentation's
// (docswindow.go). They lay out the one ui, one after the other and under its lock (loop,
// sideLoop), each with a theme of its own.

// sideWindow is what the interface keeps of one of them.
type sideWindow struct {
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
	// full is a full screen.
	full bool
}

// asideGio is what is asked of Gio's window.
type asideGio interface {
	gioWindow
	Option(...gioapp.Option)
}

func (a *sideWindow) ask(f func(asideGio)) {
	a.asked = append(a.asked, f)
	if a.wake != nil {
		a.wake()
	}
}

// start opens it.
func (a *sideWindow) start(main *kit.Theme, title string) {
	a.open, a.full, a.asked, a.toasts = true, false, nil, kit.Toasts{}
	if a.th == nil {
		a.th = main.Twin()
	}
	a.title = title
	a.begin(title)
}

// end is the window gone, however it was closed.
func (a *sideWindow) end() { a.open, a.drawing, a.asked = false, false, nil }

// called gives it its title, when it is another.
func (a *sideWindow) called(title string) {
	if title != a.title {
		a.title = title
		a.ask(func(w asideGio) { w.Option(gioapp.Title(title)) })
	}
}

// front brings it before the others, where a program may.
func (a *sideWindow) front() { a.ask(func(w asideGio) { w.Perform(system.ActionRaise) }) }

// sideFrame begins a frame of it, and gives what ends it.
func (u *ui) sideFrame(gtx C, a *sideWindow) func() {
	a.drawing = true
	main := u.th
	u.th = a.th
	u.dress()
	root := u.th.Root(gtx)
	return func() {
		root.Pop()
		u.th.KeepKeyboard(gtx)
		u.th, a.drawing = main, false
	}
}

// sides are the windows beside this one.
func (u *ui) sides() []*sideWindow { return []*sideWindow{&u.aside.sideWindow, &u.docs.sideWindow} }

// saysHere is where the window being laid out says what was done in it.
func (u *ui) saysHere() *kit.Toasts {
	for _, a := range u.sides() {
		if a.drawing {
			return &a.toasts
		}
	}
	return &u.toasts
}

const sideBarHeight = 44 // dp

// sideBar is such a window's title, with what is asked of it, and the window's buttons
// where the system draws none.
func (u *ui) sideBar(gtx C, what string, buttons ...layout.Widget) D {
	th, c := u.th, u.th.C
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(sideBarHeight))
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
				layout.Rigid(th.Label(14, c.Text, what).Bold().Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Label(13, c.Muted, title).Layout))
		})
	}
	children := []layout.FlexChild{layout.Flexed(1, func(gtx C) D {
		if u.deco == nil {
			return name(gtx)
		}
		return u.deco.LayoutMove(gtx, name)
	})}
	for i, b := range buttons {
		if i > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Width: 4}.Layout))
		}
		children = append(children, layout.Rigid(b))
	}
	children = append(children, layout.Rigid(layout.Spacer{Width: 10}.Layout))
	if u.deco != nil {
		children = append(children, layout.Rigid(u.windowButtons))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// sideLaid is a window beside, as its loop needs it.
type sideLaid struct {
	*sideWindow
	// name is which it is, for the program.
	name string
	size image.Point // dp
	// frame lays it out, gone is told that it is no more, and mode whether it fills the
	// screen.
	frame func(gtx C)
	gone  func()
	mode  func(full bool)
}

// sideLoop draws a window beside until it is gone.
func sideLoop(w *gioapp.Window, u *ui, s sideLaid) error {
	var deco widget.Decorations
	platformDecorates, front := false, false
	var ops op.Ops
	var view gioapp.ViewEvent
	for {
		e := w.Event()
		switch e := e.(type) {
		case gioapp.DestroyEvent:
			u.hearing.gone(s.name)
			u.frames.Lock()
			s.gone()
			main := u.view
			u.frames.Unlock()
			if main != nil {
				takeView(main) // a dialog of a window that is gone would not open
			}
			return e.Err
		case gioapp.ViewEvent:
			view = e
			a11y.Attach(s.name, handleOf(e))
		case gioapp.ConfigEvent:
			platformDecorates, front = e.Config.Decorated, e.Config.Focused
			deco.Maximized = e.Config.Mode == gioapp.Maximized
			if e.Config.Focused && view != nil {
				takeView(view)
			}
			u.frames.Lock()
			s.mode(e.Config.Mode == gioapp.Fullscreen)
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
			u.hearing.heeds(gtx, s.name, s.th)
			s.frame(gtx)
			said, told, title := s.th.Heard(), s.th.Told(), s.title
			u.frames.Unlock()
			e.Frame(gtx.Ops)
			u.hearing.drew(s.name, title, gtx.Source, said, told, e.Size, front)
		}
		u.frames.Lock()
		asked := s.asked
		s.asked = nil
		u.frames.Unlock()
		for _, f := range asked {
			f(w)
		}
	}
}

// openSide opens such a window, in a goroutine of its own as every window is.
func (ws *windows) openSide(u *ui, title string, s sideLaid) {
	go func() {
		w := new(gioapp.Window)
		w.Option(gioapp.Title(title), gioapp.Size(unit.Dp(s.size.X), unit.Dp(s.size.Y)), gioapp.Decorated(false))
		ws.beside(w, true)
		err := sideLoop(w, u, s)
		ws.beside(w, false)
		if err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
		}
		ws.invalidate() // what it showed is elsewhere again
	}()
}
