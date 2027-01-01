//go:build linux

package a11y

import (
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/godbus/dbus/v5"
)

// AT-SPI, what Orca reads: each application answers on a bus of its own, where everything
// of a window is an object with a role, a name and states, and says there what changes
// (at-spi2-core, xml/*.xml). GTK and Qt are read through the same.

const (
	atspi    = "org.a11y.atspi."
	registry = "org.a11y.atspi.Registry"
	basePath = "/org/a11y/atspi/accessible/"
	rootPath = dbus.ObjectPath(basePath + "root")
	nullPath = dbus.ObjectPath("/org/a11y/atspi/null")
	propsIf  = "org.freedesktop.DBus.Properties"
)

// ref names an object for whoever asks: whose, and where.
type ref struct {
	Bus  string
	Path dbus.ObjectPath
}

type extents struct{ X, Y, W, H int32 }

type linux struct {
	conn *dbus.Conn
	do   func(Deed)
	me   string

	mu      sync.Mutex
	order   []string
	windows map[string]*shown
	parent  ref
	id      int32
	// next is what each window shows now and was not said yet, nil for one that is gone.
	next map[string]*shown
	wake chan struct{}
}

type shown struct {
	page  *Page
	front bool
}

// Connect joins the accessibility bus as name and gives it the windows; do is asked for
// what a person does through their reader, from another goroutine than the window's.
func Connect(name, version string, do func(Deed)) (Bridge, error) {
	at, err := busAddress()
	if err != nil {
		return nil, err
	}
	b := &linux{do: do, windows: map[string]*shown{}, parent: ref{Path: nullPath}, next: map[string]*shown{}, wake: make(chan struct{}, 1)}
	conn, err := dbus.Dial(at, dbus.WithHandler(served{b, name, version}))
	if err != nil {
		return nil, err
	}
	if err = conn.Auth(nil); err == nil {
		err = conn.Hello()
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	b.conn, b.me = conn, conn.Names()[0]
	var parent ref
	call := conn.Object(registry, rootPath).Call(atspi+"Socket.Embed", 0, ref{b.me, rootPath})
	if err := call.Store(&parent); err != nil {
		conn.Close()
		return nil, fmt.Errorf("joining the accessibility registry: %w", err)
	}
	b.mu.Lock()
	b.parent = parent
	b.mu.Unlock()
	go b.say()
	return b, nil
}

// say says what changes, away from the windows: a bus that is held up holds none of them.
func (b *linux) say() {
	for {
		select {
		case <-b.conn.Context().Done():
			return
		case <-b.wake:
		}
		b.mu.Lock()
		next := b.next
		b.next = map[string]*shown{}
		b.mu.Unlock()
		for name, w := range next {
			if w == nil {
				b.leave(name)
			} else {
				b.tell(name, w.page, w.front)
			}
		}
	}
}

func (b *linux) later(window string, w *shown) {
	b.mu.Lock()
	if was := b.next[window]; was != nil && w != nil {
		w.page.Told = append(was.page.Told, w.page.Told...)
	}
	b.next[window] = w
	b.mu.Unlock()
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

func (b *linux) Show(window string, p *Page, front bool) { b.later(window, &shown{p, front}) }
func (b *linux) Gone(window string)                      { b.later(window, nil) }

func busAddress() (string, error) {
	// A Flatpak is given its way to it, and no session bus that says so.
	if at := os.Getenv("AT_SPI_BUS_ADDRESS"); at != "" {
		return at, nil
	}
	session, err := dbus.ConnectSessionBus()
	if err != nil {
		return "", err
	}
	defer session.Close()
	var at string
	c := session.Object("org.a11y.Bus", "/org/a11y/bus").Call("org.a11y.Bus.GetAddress", 0)
	if err := c.Store(&at); err != nil {
		return "", err
	}
	if at == "" {
		return "", errors.New("the accessibility bus has no address")
	}
	return at, nil
}

func (b *linux) Close() { b.conn.Close() }

func (b *linux) leave(window string) {
	b.mu.Lock()
	w := b.windows[window]
	i := -1
	for n, name := range b.order {
		if name == window {
			i = n
		}
	}
	if i >= 0 {
		b.order = append(b.order[:i:i], b.order[i+1:]...)
		delete(b.windows, window)
	}
	b.mu.Unlock()
	if w != nil {
		b.emit(pathOf(w.page.Root), "Window", "Destroy", "", 0, 0, w.page.Root.Name)
		b.emit(rootPath, "Object", "ChildrenChanged", "remove", int32(i), 0, b.ref(w.page.Root))
	}
}

func pathOf(n *Node) dbus.ObjectPath {
	return dbus.ObjectPath(basePath + strconv.FormatUint(uint64(n.ID), 10))
}

func (b *linux) ref(n *Node) ref {
	if n == nil {
		return ref{b.me, rootPath}
	}
	return ref{b.me, pathOf(n)}
}

// emit says that something changed. The bus takes it or not: nobody listening is no error.
func (b *linux) emit(at dbus.ObjectPath, class, name, detail string, one, two int32, what any) {
	_ = b.conn.Emit(at, atspi+"Event."+class+"."+name, detail, one, two, dbus.MakeVariant(what), map[string]dbus.Variant{})
}

// tell compares the window with what it was, and says the difference.
func (b *linux) tell(window string, p *Page, front bool) {
	b.mu.Lock()
	was := b.windows[window]
	b.windows[window] = &shown{p, front}
	at := len(b.order)
	if was == nil {
		b.order = append(b.order, window)
	}
	b.mu.Unlock()

	root := pathOf(p.Root)
	if was == nil {
		b.emit(rootPath, "Object", "ChildrenChanged", "add", int32(at), 0, b.ref(p.Root))
		b.emit(root, "Window", "Create", "", 0, 0, p.Root.Name)
		was = &shown{page: &Page{Root: &Node{}, Focus: &Node{}, byID: map[uint32]*Node{}}}
	} else {
		b.differences(was.page, p)
	}
	if front != was.front {
		name := "Deactivate"
		if front {
			name = "Activate"
		}
		b.emit(root, "Object", "StateChanged", "active", bit(front), 0, int32(0))
		b.emit(root, "Window", name, "", 0, 0, p.Root.Name)
	}
	for _, t := range p.Told {
		b.emit(root, "Object", "Announcement", "", 1, 0, t)
	}
	if front && (p.Focus.ID != was.page.Focus.ID || !was.front) && p.Focus != p.Root {
		if old := p.Node(was.page.Focus.ID); old != nil && old != p.Focus {
			b.emit(pathOf(old), "Object", "StateChanged", "focused", 0, 0, int32(0))
		}
		b.emit(pathOf(p.Focus), "Object", "StateChanged", "focused", 1, 0, int32(0))
	}
}

func bit(on bool) int32 {
	if on {
		return 1
	}
	return 0
}

func (b *linux) differences(was, is *Page) {
	is.Each(func(n *Node) {
		old := was.Node(n.ID)
		if old == nil {
			// Said by the one it is in, which was there: what is in it comes with it.
			if up := n.Up; up != nil && was.Node(up.ID) != nil {
				b.emit(pathOf(up), "Object", "ChildrenChanged", "add", int32(n.Index()), 0, b.ref(n))
			}
			if n.Role == Alert {
				b.emit(pathOf(is.Root), "Object", "Announcement", "", 1, 0, n.Name)
			}
			return
		}
		at := pathOf(n)
		if old.Name != n.Name {
			b.emit(at, "Object", "PropertyChange", "accessible-name", 0, 0, n.Name)
		}
		if old.About != n.About {
			b.emit(at, "Object", "PropertyChange", "accessible-description", 0, 0, n.About)
		}
		if old.Value != n.Value {
			b.emit(at, "Object", "PropertyChange", "accessible-value", 0, 0, n.Value)
			b.emit(at, "Object", "PropertyChange", "accessible-name", 0, 0, nameOf(n))
		}
		if n.Range != nil && old.Range != nil && n.Range.At != old.Range.At {
			b.emit(at, "Object", "PropertyChange", "accessible-value", 0, 0, n.Range.At)
		}
		if old.State != n.State {
			b.states(at, old, n)
		}
		if n.Typed != nil && old.Typed != nil {
			b.typed(at, old.Typed, n.Typed)
		}
	})
	was.Each(func(old *Node) {
		if is.Node(old.ID) == nil && old.Up != nil {
			if up := is.Node(old.Up.ID); up != nil {
				b.emit(pathOf(up), "Object", "ChildrenChanged", "remove", int32(old.Index()), 0, b.ref(old))
			}
			b.emit(pathOf(old), "Object", "StateChanged", "defunct", 1, 0, int32(0))
		}
	})
}

// states says each state that is no longer what it was, but the keyboard's place.
func (b *linux) states(at dbus.ObjectPath, old, n *Node) {
	was, is := statesOf(old, false), statesOf(n, false)
	for i, name := range stateNames {
		if was.has(i) != is.has(i) && i != stFocused {
			b.emit(at, "Object", "StateChanged", name, bit(is.has(i)), 0, int32(0))
		}
	}
}

// typed says what was typed or taken away, and where the caret went.
func (b *linux) typed(at dbus.ObjectPath, old, n *Typed) {
	was, is := []rune(old.Text), []rune(n.Text)
	if old.Text != n.Text {
		head := 0
		for head < len(was) && head < len(is) && was[head] == is[head] {
			head++
		}
		tail := 0
		for tail < len(was)-head && tail < len(is)-head && was[len(was)-1-tail] == is[len(is)-1-tail] {
			tail++
		}
		if gone := was[head : len(was)-tail]; len(gone) > 0 {
			b.emit(at, "Object", "TextChanged", "delete", int32(head), int32(len(gone)), string(gone))
		}
		if come := is[head : len(is)-tail]; len(come) > 0 {
			b.emit(at, "Object", "TextChanged", "insert", int32(head), int32(len(come)), string(come))
		}
	}
	if old.Caret != n.Caret {
		b.emit(at, "Object", "TextCaretMoved", "", int32(n.Caret), 0, int32(0))
	}
	if (old.Start != n.Start || old.End != n.End) && (old.Start != old.End || n.Start != n.End) {
		b.emit(at, "Object", "TextSelectionChanged", "", 0, 0, int32(0))
	}
}

// The roles and the states by the numbers of atspi-constants.h.
var roleOf = [roles]uint32{
	Window: 23, Group: 39, Dialog: 16, Text: 29, Heading: 83, Alert: 101, Button: 43, Toggle: 62,
	Checkbox: 7, TabList: 38, Tab: 37, Entry: 79, Password: 40, Combo: 11, List: 98, Option: 32,
	Menu: 33, MenuItem: 35, Tree: 65, TreeItem: 91, Table: 55, Header: 57, Row: 90, Cell: 56,
	Slider: 51, Image: 27,
}

var roleNames = map[uint32]string{
	23: "frame", 39: "panel", 16: "dialog", 29: "label", 83: "heading", 101: "notification", 43: "button", 62: "toggle button",
	7: "check box", 38: "page tab list", 37: "page tab", 79: "entry", 40: "password text", 11: "combo box", 98: "list box", 32: "list item",
	33: "menu", 35: "menu item", 65: "tree", 91: "tree item", 55: "table", 57: "table column header", 90: "table row", 56: "table cell",
	51: "slider", 27: "image", 75: "application", paragraph: "paragraph",
}

const paragraph = 73

const (
	stActive         = 1
	stChecked        = 4
	stCollapsed      = 5
	stEditable       = 7
	stEnabled        = 8
	stExpandable     = 9
	stExpanded       = 10
	stFocusable      = 11
	stFocused        = 12
	stModal          = 16
	stMultiLine      = 17
	stPressed        = 20
	stSelectable     = 22
	stSelected       = 23
	stSensitive      = 24
	stShowing        = 25
	stSingleLine     = 26
	stVisible        = 30
	stIndeterminate  = 32
	stInvalidEntry   = 36
	stSelectableText = 38
	stCheckable      = 41
	stReadOnly       = 43
)

var stateNames = map[int]string{
	stActive: "active", stChecked: "checked", stCollapsed: "collapsed", stEditable: "editable", stEnabled: "enabled",
	stExpandable: "expandable", stExpanded: "expanded", stFocusable: "focusable", stFocused: "focused", stModal: "modal",
	stMultiLine: "multi-line", stPressed: "pressed", stSelectable: "selectable", stSelected: "selected",
	stSensitive: "sensitive", stShowing: "showing", stSingleLine: "single-line", stVisible: "visible",
	stIndeterminate: "indeterminate", stInvalidEntry: "invalid-entry", stSelectableText: "selectable-text",
	stCheckable: "checkable", stReadOnly: "read-only",
}

type stateSet uint64

func (s stateSet) has(i int) bool { return s&(1<<i) != 0 }

func statesOf(n *Node, focused bool) stateSet {
	var out stateSet
	add := func(on bool, states ...int) {
		if on {
			for _, s := range states {
				out |= 1 << s
			}
		}
	}
	add(true, stShowing, stVisible)
	add(n.State&Off == 0, stEnabled, stSensitive)
	add(n.Takes() || n.Role == Dialog || n.Role == MenuItem || n.Role == Menu, stFocusable)
	add(focused, stFocused)
	add(n.Role == Dialog, stModal)
	add(n.State.Has(Ticks), stCheckable)
	add(n.State.Has(Ticked) && n.Role != Toggle, stChecked)
	add(n.State.Has(Ticked) && n.Role == Toggle, stPressed, stChecked)
	add(n.State.Has(Some), stIndeterminate)
	add(n.State.Has(Selects), stSelectable)
	add(n.State.Has(Selected), stSelected)
	add(n.State.Has(Opens), stExpandable)
	add(n.State.Has(Opens) && n.State.Has(Open), stExpanded)
	add(n.State.Has(Opens) && !n.State.Has(Open), stCollapsed)
	add(n.State.Has(Wrong), stInvalidEntry)
	if n.Typed != nil {
		add(n.State&(Fixed|Off) == 0, stEditable)
		add(n.State.Has(Fixed), stReadOnly)
		add(true, stSelectableText)
		add(n.State.Has(Lines), stMultiLine)
		add(!n.State.Has(Lines), stSingleLine)
	}
	return out
}

func (s stateSet) words() []uint32 { return []uint32{uint32(s), uint32(s >> 32)} }

// nameOf is what is read first: a list that drops is called by its name, and what is
// chosen in it is its value.
func nameOf(n *Node) string { return n.Name }

// find is a node of any window, and the window it is in.
func (b *linux) find(id uint32) (*Node, *shown) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, w := range b.windows {
		if n := w.page.Node(id); n != nil {
			return n, w
		}
	}
	return nil, nil
}

func (b *linux) roots() []*Node {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []*Node
	for _, name := range b.order {
		out = append(out, b.windows[name].page.Root)
	}
	return out
}

// served answers the bus: an object is found among what the windows show at that moment.
type served struct {
	b             *linux
	name, version string
}

func (s served) LookupObject(path dbus.ObjectPath) (dbus.ServerObject, bool) {
	if path == rootPath || path == "/org/a11y/atspi/cache" || path == "/" {
		return object{s: s, path: path}, true
	}
	id, err := strconv.ParseUint(strings.TrimPrefix(string(path), basePath), 10, 32)
	if err != nil || s.b == nil {
		return nil, false
	}
	n, w := s.b.find(uint32(id))
	if n == nil {
		return nil, false
	}
	return object{s: s, path: path, n: n, w: w}, true
}

type object struct {
	s    served
	path dbus.ObjectPath
	n    *Node
	w    *shown
}

func (o object) app() bool { return o.n == nil }

func (o object) interfaces() []string {
	if o.app() {
		return []string{atspi + "Accessible", atspi + "Application"}
	}
	out := []string{atspi + "Accessible", atspi + "Component"}
	if o.n.Presses() || o.n.Takes() {
		out = append(out, atspi+"Action")
	}
	if _, ok := o.text(); ok {
		out = append(out, atspi+"Text")
	}
	if o.n.Range != nil {
		out = append(out, atspi+"Value")
	}
	return out
}

func (o object) LookupInterface(name string) (dbus.Interface, bool) {
	if name == propsIf {
		return methods(o.properties()), true
	}
	if name == "org.freedesktop.DBus.Introspectable" {
		return methods{"Introspect": answer("<node/>")}, true
	}
	if name == atspi+"Cache" && o.path == "/org/a11y/atspi/cache" {
		return methods{"GetItems": answer([]cached{})}, true
	}
	for _, i := range o.interfaces() {
		if i == name {
			switch strings.TrimPrefix(name, atspi) {
			case "Accessible":
				return o.accessible(), true
			case "Application":
				return methods{"GetLocale": answer("", uint32(0)), "GetApplicationBusAddress": answer("")}, true
			case "Component":
				return o.component(), true
			case "Action":
				return o.action(), true
			case "Text":
				return o.texts(), true
			case "Value":
				return methods{}, true
			}
		}
	}
	return nil, false
}

// cached is what the cache would give of a node. It gives none: what is asked is always
// answered by what the window shows.
type cached struct {
	Self, App, Up ref
	Index, Count  int32
	Interfaces    []string
	Name          string
	Role          uint32
	About         string
	States        []uint32
}

// methods are an interface's, by name.
type methods map[string]method

func (m methods) LookupMethod(name string) (dbus.Method, bool) { f, ok := m[name]; return f, ok }

// method is one, with what it is given by example.
type method struct {
	in []any
	do func(in []any) ([]any, error)
}

func (m method) Call(args ...any) ([]any, error) {
	in := make([]any, len(args))
	for i, a := range args {
		in[i] = reflect.ValueOf(a).Elem().Interface()
	}
	return m.do(in)
}
func (m method) NumArguments() int       { return len(m.in) }
func (m method) NumReturns() int         { return 0 }
func (m method) ArgumentValue(i int) any { return m.in[i] }
func (m method) ReturnValue(int) any     { return nil }

// answer is a method whose answer is known, whatever it is given.
func answer(out any, in ...any) method {
	return method{in, func([]any) ([]any, error) { return []any{out}, nil }}
}

func (o object) accessible() methods {
	b := o.s.b
	kids := func() []*Node {
		if o.app() {
			return b.roots()
		}
		return o.n.Kids
	}
	m := methods{
		"GetChildAtIndex": {[]any{int32(0)}, func(in []any) ([]any, error) {
			k, i := kids(), int(in[0].(int32))
			if i < 0 || i >= len(k) {
				return []any{ref{"", nullPath}}, nil
			}
			return []any{b.ref(k[i])}, nil
		}},
		"GetChildren": {nil, func([]any) ([]any, error) {
			out := []ref{}
			for _, k := range kids() {
				out = append(out, b.ref(k))
			}
			return []any{out}, nil
		}},
		"GetIndexInParent": {nil, func([]any) ([]any, error) {
			if o.app() {
				return []any{int32(0)}, nil
			}
			if o.n.Up == nil {
				for i, r := range b.roots() {
					if r.ID == o.n.ID {
						return []any{int32(i)}, nil
					}
				}
			}
			return []any{int32(o.n.Index())}, nil
		}},
		"GetRelationSet": answer([]struct {
			Kind uint32
			To   []ref
		}{}),
		"GetApplication": answer(ref{b.me, rootPath}),
		"GetInterfaces":  answer(o.interfaces()),
		"GetAttributes":  answer(o.attributes()),
	}
	role, states := uint32(75), stateSet(0)
	if !o.app() {
		if role = roleOf[o.n.Role]; o.n.Aside {
			role = paragraph // a reader says the labels of a dialog as it opens
		}
		states = statesOf(o.n, o.w.front && o.w.page.Focus == o.n)
		if o.n.Role == Window && o.w.front {
			states |= 1 << stActive
		}
	}
	m["GetRole"], m["GetState"] = answer(role), answer(states.words())
	m["GetRoleName"], m["GetLocalizedRoleName"] = answer(roleNames[role]), answer(roleNames[role])
	return m
}

func (o object) attributes() map[string]string {
	out := map[string]string{"toolkit": "Gio"}
	if o.app() {
		return out
	}
	if p := o.n.Place; p.Of > 0 {
		out["posinset"], out["setsize"] = strconv.Itoa(p.At), strconv.Itoa(p.Of)
	}
	if p := o.n.Place; p.Level > 0 {
		out["level"] = strconv.Itoa(p.Level)
	}
	switch {
	case o.n.Value == "":
	case o.n.Role == Header:
		out["sort"] = o.n.Value
	default:
		out["valuetext"] = o.n.Value
	}
	return out
}

func (o object) component() methods {
	at := func() extents {
		r := o.n.Box
		return extents{int32(r.Min.X), int32(r.Min.Y), int32(r.Dx()), int32(r.Dy())}
	}
	return methods{
		"GetExtents":  {[]any{uint32(0)}, func([]any) ([]any, error) { return []any{at()}, nil }},
		"GetPosition": {[]any{uint32(0)}, func([]any) ([]any, error) { r := at(); return []any{r.X, r.Y}, nil }},
		"GetSize":     {nil, func([]any) ([]any, error) { r := at(); return []any{r.W, r.H}, nil }},
		"GetLayer":    answer(uint32(3)), "GetMDIZOrder": answer(int16(0)), "GetAlpha": answer(float64(1)),
		"Contains": {[]any{int32(0), int32(0), uint32(0)}, func(in []any) ([]any, error) {
			return []any{point(in).In(o.n.Box)}, nil
		}},
		"GetAccessibleAtPoint": {[]any{int32(0), int32(0), uint32(0)}, func(in []any) ([]any, error) {
			var hit *Node
			o.n.each(func(k *Node) {
				if point(in).In(k.Box) {
					hit = k
				}
			})
			if hit == nil {
				return []any{ref{"", nullPath}}, nil
			}
			return []any{o.s.b.ref(hit)}, nil
		}},
		"GrabFocus": {nil, func([]any) ([]any, error) {
			if !o.n.Takes() {
				return []any{false}, nil
			}
			o.s.b.do(Deed{Node: o.n.ID, Kind: Focus})
			return []any{true}, nil
		}},
		"ScrollTo":      answer(false, uint32(0)),
		"ScrollToPoint": answer(false, uint32(0), int32(0), int32(0)),
		"SetExtents":    answer(false, int32(0), int32(0), int32(0), int32(0), uint32(0)),
		"SetPosition":   answer(false, int32(0), int32(0), uint32(0)),
		"SetSize":       answer(false, int32(0), int32(0)),
	}
}

type deedSaid struct{ Name, About, Keys string }

func (o object) action() methods {
	name, kind := "click", Press
	if !o.n.Presses() {
		name, kind = "activate", Focus
	}
	return methods{
		"GetActions": answer([]deedSaid{{name, "", ""}}),
		"GetName":    answer(name, int32(0)), "GetLocalizedName": answer(name, int32(0)),
		"GetDescription": answer("", int32(0)), "GetKeyBinding": answer("", int32(0)),
		"DoAction": {[]any{int32(0)}, func(in []any) ([]any, error) {
			if in[0].(int32) != 0 {
				return []any{false}, nil
			}
			o.s.b.do(Deed{Node: o.n.ID, Kind: kind})
			return []any{true}, nil
		}},
	}
}

// text is what is read of it a character at a time: what is typed in a field, and what a
// text says. A button is its name.
func (o object) text() (Typed, bool) {
	switch {
	case o.n.Typed != nil:
		return *o.n.Typed, true
	case o.n.Role == Text || o.n.Role == Heading || o.n.Role == Cell || o.n.Role == Alert:
		return Typed{Text: o.n.Name, Caret: -1}, true
	}
	return Typed{}, false
}

func (o object) texts() methods {
	t, _ := o.text()
	all := []rune(t.Text)
	clamp := func(i int32) int { return min(max(int(i), 0), len(all)) }
	span := func(from, to int) []any { return []any{string(all[from:to]), int32(from), int32(to)} }
	whole := func() []any { r := o.n.Box; return []any{int32(r.Min.X), int32(r.Min.Y), int32(r.Dx()), int32(r.Dy())} }
	piece := func(at int32, kind uint32) []any {
		from, to := pieceAt(all, clamp(at), kind)
		return span(from, to)
	}
	none := map[string]string{}
	return methods{
		"GetText": {[]any{int32(0), int32(0)}, func(in []any) ([]any, error) {
			from, to := clamp(in[0].(int32)), len(all)
			if end := in[1].(int32); end >= 0 {
				to = clamp(end)
			}
			if to < from {
				from, to = to, from
			}
			return []any{string(all[from:to])}, nil
		}},
		"GetStringAtOffset": {[]any{int32(0), uint32(0)}, func(in []any) ([]any, error) { return piece(in[0].(int32), in[1].(uint32)), nil }},
		"GetTextAtOffset":   {[]any{int32(0), uint32(0)}, func(in []any) ([]any, error) { return piece(in[0].(int32), oldKind(in[1].(uint32))), nil }},
		"GetTextBeforeOffset": {[]any{int32(0), uint32(0)}, func(in []any) ([]any, error) {
			from, _ := pieceAt(all, clamp(in[0].(int32)), oldKind(in[1].(uint32)))
			if from == 0 {
				return span(0, 0), nil
			}
			return piece(int32(from-1), oldKind(in[1].(uint32))), nil
		}},
		"GetTextAfterOffset": {[]any{int32(0), uint32(0)}, func(in []any) ([]any, error) {
			_, to := pieceAt(all, clamp(in[0].(int32)), oldKind(in[1].(uint32)))
			if to >= len(all) {
				return span(len(all), len(all)), nil
			}
			return piece(int32(to), oldKind(in[1].(uint32))), nil
		}},
		"GetCharacterAtOffset": {[]any{int32(0)}, func(in []any) ([]any, error) {
			if i := int(in[0].(int32)); i >= 0 && i < len(all) {
				return []any{all[i]}, nil
			}
			return []any{int32(0)}, nil
		}},
		"GetNSelections": {nil, func([]any) ([]any, error) { return []any{bit(t.End > t.Start)}, nil }},
		"GetSelection": {[]any{int32(0)}, func(in []any) ([]any, error) {
			if in[0].(int32) != 0 || t.End <= t.Start {
				return []any{int32(-1), int32(-1)}, nil
			}
			return []any{int32(t.Start), int32(t.End)}, nil
		}},
		"GetCharacterExtents":  {[]any{int32(0), uint32(0)}, func([]any) ([]any, error) { return whole(), nil }},
		"GetRangeExtents":      {[]any{int32(0), int32(0), uint32(0)}, func([]any) ([]any, error) { return whole(), nil }},
		"GetAttributes":        {[]any{int32(0)}, func([]any) ([]any, error) { return []any{none, int32(0), int32(len(all))}, nil }},
		"GetAttributeRun":      {[]any{int32(0), false}, func([]any) ([]any, error) { return []any{none, int32(0), int32(len(all))}, nil }},
		"GetDefaultAttributes": answer(none), "GetDefaultAttributeSet": answer(none),
		"GetAttributeValue": answer("", int32(0), ""),
		"GetOffsetAtPoint":  answer(int32(-1), int32(0), int32(0), uint32(0)),
		"SetCaretOffset":    answer(false, int32(0)),
		"AddSelection":      answer(false, int32(0), int32(0)),
		"RemoveSelection":   answer(false, int32(0)),
		"SetSelection":      answer(false, int32(0), int32(0), int32(0)),
		"ScrollSubstringTo": answer(false, int32(0), int32(0), uint32(0)),
	}
}

// oldKind is a kind of piece as the older calls number them: a character, a word by its
// start or its end, a sentence, a line.
func oldKind(k uint32) uint32 {
	switch k {
	case 0:
		return 0
	case 1, 2:
		return 1
	case 3, 4:
		return 2
	}
	return 3
}

// pieceAt is the character, the word, the sentence or the line a place is in.
func pieceAt(all []rune, at int, kind uint32) (from, to int) {
	switch kind {
	case 0:
		return at, min(at+1, len(all))
	case 1:
		word := func(r rune) bool { return !unicode.IsSpace(r) }
		from, to = at, at
		for from > 0 && word(all[from-1]) && (at >= len(all) || word(all[min(at, len(all)-1)])) {
			from--
		}
		for to < len(all) && word(all[to]) {
			to++
		}
		for to < len(all) && !word(all[to]) && all[to] != '\n' {
			to++ // a word goes to the start of the next one
		}
		return from, to
	}
	from, to = at, at
	for from > 0 && all[from-1] != '\n' {
		from--
	}
	for to < len(all) && all[to] != '\n' {
		to++
	}
	if to < len(all) {
		to++
	}
	return from, to
}

func (o object) properties() methods {
	return methods{
		"Get": {[]any{"", ""}, func(in []any) ([]any, error) {
			v, ok := o.props(in[0].(string))[in[1].(string)]
			if !ok {
				return nil, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{in[1]})
			}
			return []any{v}, nil
		}},
		"GetAll": {[]any{""}, func(in []any) ([]any, error) { return []any{o.props(in[0].(string))}, nil }},
		"Set": {[]any{"", "", dbus.Variant{}}, func(in []any) ([]any, error) {
			switch in[1].(string) {
			case "Id":
				if id, ok := in[2].(dbus.Variant).Value().(int32); ok && o.app() {
					o.s.b.mu.Lock()
					o.s.b.id = id
					o.s.b.mu.Unlock()
				}
			case "CurrentValue":
				if to, ok := in[2].(dbus.Variant).Value().(float64); ok && !o.app() && o.n.Range != nil && !math.IsNaN(to) {
					o.s.b.do(Deed{Node: o.n.ID, Kind: Put, To: to})
				}
			}
			return nil, nil
		}},
	}
}

func (o object) props(iface string) map[string]dbus.Variant {
	b := o.s.b
	v := dbus.MakeVariant
	out := map[string]dbus.Variant{}
	switch strings.TrimPrefix(iface, atspi) {
	case "Accessible":
		out["Locale"], out["AccessibleId"], out["HelpText"], out["version"] = v(""), v(""), v(""), v(uint32(1))
		if o.app() {
			b.mu.Lock()
			out["Parent"] = v(b.parent)
			b.mu.Unlock()
			out["Name"], out["Description"], out["ChildCount"] = v(o.s.name), v(""), v(int32(len(b.roots())))
			break
		}
		out["Name"], out["Description"] = v(nameOf(o.n)), v(o.n.About)
		out["ChildCount"], out["Parent"] = v(int32(len(o.n.Kids))), v(b.ref(o.n.Up))
	case "Application":
		b.mu.Lock()
		out["Id"] = v(b.id)
		b.mu.Unlock()
		out["ToolkitName"], out["Version"], out["ToolkitVersion"], out["AtspiVersion"] = v("Gio"), v(o.s.version), v(o.s.version), v("2.1")
		out["InterfaceVersion"] = v(uint32(1))
	case "Action":
		out["NActions"] = v(int32(1))
	case "Component":
		out["version"] = v(uint32(1))
	case "Text":
		if t, ok := o.text(); ok {
			out["CharacterCount"], out["CaretOffset"] = v(int32(len([]rune(t.Text)))), v(int32(t.Caret))
		}
	case "Value":
		if r := o.n.Range; r != nil {
			out["MinimumValue"], out["MaximumValue"] = v(r.Min), v(r.Max)
			out["MinimumIncrement"], out["CurrentValue"], out["Text"] = v(r.Step), v(r.At), v("")
		}
	}
	return out
}

// Watch says whether anybody wants to be told of the windows, now and whenever that
// changes. A desktop says so of a screen reader it starts (ScreenReaderEnabled); one started
// by hand, or anything else that reads windows, has the accessibility of all of them on
// (IsEnabled), and Qt goes by both as well.
func Watch(changed func(on bool)) (stop func(), err error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, err
	}
	const at, iface = "/org/a11y/bus", "org.a11y.Status"
	if err := conn.AddMatchSignal(dbus.WithMatchObjectPath(at), dbus.WithMatchInterface(propsIf), dbus.WithMatchMember("PropertiesChanged")); err != nil {
		conn.Close()
		return nil, err
	}
	heard := make(chan *dbus.Signal, 8)
	conn.Signal(heard)
	ask := func() bool {
		all := map[string]dbus.Variant{}
		c := make(chan *dbus.Call, 1)
		conn.Object("org.a11y.Bus", at).Go(propsIf+".GetAll", 0, c, iface)
		select {
		case r := <-c:
			if r.Store(&all) != nil {
				return false
			}
		case <-time.After(2 * time.Second):
			return false
		}
		return all["ScreenReaderEnabled"].Value() == true || all["IsEnabled"].Value() == true
	}
	go func() {
		last := ask()
		changed(last)
		for range heard {
			if on := ask(); on != last {
				last = on
				changed(on)
			}
		}
	}()
	return func() { conn.Close() }, nil
}

func point(in []any) image.Point { return image.Pt(int(in[0].(int32)), int(in[1].(int32))) }
