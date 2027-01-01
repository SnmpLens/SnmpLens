package a11y

import (
	"image"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// UI Automation, what Narrator, NVDA and JAWS read: a window is asked for its root by a
// message, and everything in it is an object of COM's with a type, a name and what can be
// done with it (uiobjects_windows_amd64.go). What changes is said by calls to its library.

var (
	user32        = windows.NewLazySystemDLL("user32.dll")
	uiacore       = windows.NewLazySystemDLL("uiautomationcore.dll")
	getWindowLong = user32.NewProc("GetWindowLongPtrW")
	setWindowLong = user32.NewProc("SetWindowLongPtrW")
	callWindow    = user32.NewProc("CallWindowProcW")
	defWindow     = user32.NewProc("DefWindowProcW")
	clientToWorld = user32.NewProc("ClientToScreen")
	parametersOf  = user32.NewProc("SystemParametersInfoW")

	returnProvider = uiacore.NewProc("UiaReturnRawElementProvider")
	hostOf         = uiacore.NewProc("UiaHostProviderFromHwnd")
	notSupported   = uiacore.NewProc("UiaGetReservedNotSupportedValue")
	clientsListen  = uiacore.NewProc("UiaClientsAreListening")
	raiseEvent     = uiacore.NewProc("UiaRaiseAutomationEvent")
	raiseProperty  = uiacore.NewProc("UiaRaiseAutomationPropertyChangedEvent")
	raiseStructure = uiacore.NewProc("UiaRaiseStructureChangedEvent")
	raiseNotice    = uiacore.NewProc("UiaRaiseNotificationEvent") // since Windows 10 1709
)

const (
	wmDestroy   = 0x0002
	wmGetObject = 0x003D
	wmNCDestroy = 0x0082

	// rootAsked is what a window is asked for with wmGetObject: its root.
	rootAsked = -25

	spiGetScreenReader = 0x0046

	focusMoved      = 20005
	elementSelected = 20012
	selectionMoved  = 20014
	textChanged     = 20015
	childrenChanged = 2 // StructureChangeType_ChildrenInvalidated
)

// uia is the application's side, one for all its windows: a window is known by its handle
// alone to whoever asks it.
type uia struct {
	mu      sync.Mutex
	windows map[uintptr]*window
	do      func(Deed)
	next    *pending
	done    chan struct{}

	// asked is when somebody last asked anything, in seconds, and woken says so to Watch.
	asked atomic.Int64
	woken chan struct{}
}

// window is one that is asked, and old what answered its messages before.
type window struct {
	name string
	old  uintptr
	shown
}

var here = &uia{windows: map[uintptr]*window{}, woken: make(chan struct{}, 1)}

// Attach has the window answer a reader that asks it. Nothing says that Narrator runs but
// its asking, so each window is listened to from the start, and is worked out only then.
func Attach(name string, handle uintptr) {
	if handle == 0 || uiacore.Load() != nil {
		return
	}
	here.mu.Lock()
	defer here.mu.Unlock()
	if w := here.windows[handle]; w != nil {
		w.name = name
		return
	}
	old, _, _ := getWindowLong.Call(handle, ^uintptr(3)) // GWLP_WNDPROC
	if old == 0 {
		return
	}
	here.windows[handle] = &window{name: name, old: old}
	setWindowLong.Call(handle, ^uintptr(3), answers())
}

// answers is what answers the messages of a window in the place of what did.
var answers = sync.OnceValue(func() uintptr { return windows.NewCallback(here.message) })

func (b *uia) message(handle, msg, w, l uintptr) uintptr {
	b.mu.Lock()
	win := b.windows[handle]
	b.mu.Unlock()
	if win == nil {
		r, _, _ := defWindow.Call(handle, msg, w, l)
		return r
	}
	switch uint32(msg) {
	case wmGetObject:
		if int32(l) == rootAsked {
			b.question()
			root := newObject(handle, 0)
			defer root.release()
			r, _, _ := returnProvider.Call(handle, w, l, root.face(fSimple))
			return r
		}
	case wmDestroy:
		returnProvider.Call(handle, 0, 0, 0) // what was said of it is forgotten
	case wmNCDestroy:
		b.mu.Lock()
		delete(b.windows, handle)
		b.mu.Unlock()
	}
	r, _, _ := callWindow.Call(win.old, handle, msg, w, l)
	return r
}

// question is told that somebody asks something.
func (b *uia) question() {
	b.asked.Store(time.Now().Unix())
	select {
	case b.woken <- struct{}{}:
	default:
	}
}

// flagged says whether a reader says of itself that it runs: NVDA and JAWS do.
func flagged() bool {
	var on int32
	r, _, _ := parametersOf.Call(spiGetScreenReader, 0, uintptr(unsafe.Pointer(&on)), 0)
	return r != 0 && on != 0
}

func listened() bool {
	r, _, _ := clientsListen.Call()
	return uint32(r) != 0
}

// quietFor is how long nobody has asked anything, with nobody waiting to be told, when the
// windows are no longer worked out.
const quietFor = 2 * time.Minute

// Watch says whether anybody wants to be told of the windows: a reader that says it runs,
// and anything that asks one what it shows.
func Watch(changed func(on bool)) (stop func(), err error) {
	if err := uiacore.Load(); err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		on := flagged()
		changed(on)
		look := time.NewTicker(5 * time.Second)
		defer look.Stop()
		for {
			now := on
			select {
			case <-done:
				return
			case <-here.woken:
				now = true
			case <-look.C:
				quiet := time.Since(time.Unix(here.asked.Load(), 0)) > quietFor
				now = flagged() || on && (!quiet || listened())
			}
			if now != on {
				on = now
				changed(on)
			}
		}
	}()
	return sync.OnceFunc(func() { close(done) }), nil
}

type bridge struct{ done chan struct{} }

// Connect gives the windows that were attached to whoever asks; do is asked for what a
// person does through their reader, from another goroutine than the window's.
func Connect(_, _ string, do func(Deed)) (Bridge, error) {
	if err := uiacore.Load(); err != nil {
		return nil, err
	}
	b := bridge{make(chan struct{})}
	next := newPending()
	here.mu.Lock()
	here.do, here.next = do, next
	here.mu.Unlock()
	go func() {
		// The library calls whoever listens from here.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED) == nil {
			defer windows.CoUninitialize()
		}
		next.each(b.done, here.tell)
	}()
	return b, nil
}

func (bridge) Show(name string, p *Page, front bool) {
	here.mu.Lock()
	next := here.next
	here.mu.Unlock()
	if next != nil {
		next.put(name, &shown{p, front})
	}
}

// Gone has nothing to do: a window that is destroyed says so itself.
func (bridge) Gone(string) {}

func (b bridge) Close() {
	close(b.done)
	here.mu.Lock()
	defer here.mu.Unlock()
	here.do, here.next = nil, nil
	for _, w := range here.windows {
		w.shown = shown{}
	}
}

// find is a node of a window, by its number: 0 is the window itself, which is there before
// anything was read of it.
func (b *uia) find(handle uintptr, id uint32) (*Node, shown) {
	b.mu.Lock()
	defer b.mu.Unlock()
	w := b.windows[handle]
	switch {
	case w == nil:
		return nil, shown{}
	case w.page == nil && id == 0:
		return &Node{Role: Window}, w.shown
	case w.page == nil:
		return nil, shown{}
	case id == 0:
		return w.page.Root, w.shown
	}
	return w.page.Node(id), w.shown
}

// numberOf is the number a node is known by to whoever asks.
func numberOf(n *Node) uint32 {
	if n.Up == nil {
		return 0
	}
	return n.ID
}

func (b *uia) ask(d Deed) {
	b.mu.Lock()
	do := b.do
	b.mu.Unlock()
	if do != nil {
		do(d)
	}
}

// tell keeps what a window shows, and says what is no longer what it was.
func (b *uia) tell(name string, is *shown) {
	if is == nil {
		return
	}
	b.mu.Lock()
	var handle uintptr
	var was shown
	for h, w := range b.windows {
		if w.name == name {
			handle, was, w.shown = h, w.shown, *is
		}
	}
	b.mu.Unlock()
	if handle == 0 || !listened() {
		return
	}
	about := func(n *Node, say func(o *object)) {
		o := newObject(handle, numberOf(n))
		defer o.release()
		say(o)
	}
	event := func(n *Node, id uintptr) {
		about(n, func(o *object) { raiseEvent.Call(o.face(fSimple), id) })
	}
	root := is.page.Root
	invalid := func(n *Node) {
		about(n, func(o *object) { raiseStructure.Call(o.face(fSimple), childrenChanged, 0, 0) })
	}
	told := slices.Clone(is.page.Told)
	if was.page == nil {
		invalid(root)
	} else {
		var moved []*Node
		is.page.Each(func(n *Node) {
			old := was.page.Node(n.ID)
			if old == nil {
				if n.Role == Alert {
					told = append(told, n.Name)
				}
				return
			}
			if !slices.EqualFunc(old.Kids, n.Kids, func(a, b *Node) bool { return a.ID == b.ID }) {
				moved = append(moved, n)
			}
			for _, p := range heardOf {
				before, after := p.of(old, was), p.of(n, *is)
				if before == after {
					continue
				}
				about(n, func(o *object) {
					x, y := before.variant(), after.variant()
					raiseProperty.Call(o.face(fSimple), uintptr(p.id), uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y)))
					x.free()
					y.free()
				})
			}
			if n.State.Has(Selected) && !old.State.Has(Selected) {
				event(n, elementSelected)
			}
			if n.Typed != nil && old.Typed != nil {
				if n.Typed.Text != old.Typed.Text {
					event(n, textChanged)
				}
				if n.Typed.Caret != old.Typed.Caret || n.Typed.Start != old.Typed.Start || n.Typed.End != old.Typed.End {
					event(n, selectionMoved)
				}
			}
		})
		if len(moved) > 8 {
			moved = []*Node{root} // another page: all of it is to be read again
		}
		for _, n := range moved {
			invalid(n)
		}
	}
	for _, t := range told {
		about(root, func(o *object) { notice(o, t) })
	}
	if f := is.page.Focus; is.front && f != root && (!was.front || was.page == nil || was.page.Focus.ID != f.ID) {
		event(f, focusMoved)
	}
}

// notice has a reader say something at once.
func notice(o *object, text string) {
	if raiseNotice.Find() != nil {
		return
	}
	said, what := newBSTR(text), newBSTR("SnmpLens")
	defer freeBSTR(said)
	defer freeBSTR(what)
	const other, all = 4, 2
	raiseNotice.Call(o.face(fSimple), other, all, said, what)
}

// onScreen is where a box of a window is on the screen.
func onScreen(handle uintptr, r image.Rectangle) image.Rectangle {
	var at struct{ X, Y int32 }
	clientToWorld.Call(handle, uintptr(unsafe.Pointer(&at)))
	return r.Add(image.Pt(int(at.X), int(at.Y)))
}
