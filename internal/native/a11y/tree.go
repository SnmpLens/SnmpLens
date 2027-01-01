package a11y

import (
	"image"
	"strings"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/widget"
)

// Node is something of the window as a screen reader is told of it.
type Node struct {
	// ID is its number for as long as it is there.
	ID          uint32
	Role        Role
	State       State
	Name, About string
	Value       string
	Typed       *Typed
	Range       *Range
	Place       Place
	// Aside is a text that is read where one goes, and not with the dialog it is in, and
	// Long a dialog that has such texts: a page, and no question.
	Aside, Long bool
	// Box is where it is in the window, in pixels.
	Box  image.Rectangle
	Up   *Node
	Kids []*Node

	// tag is what takes its presses and the keyboard, and takes what takes the keyboard
	// for it, a tree for its line. press says that it can be pressed.
	tag, takes event.Tag
	press      bool
	key        any
	picture    string
	// raw is what Gio says of something no component of ours said anything of.
	raw bool
}

// Presses says whether it can be pressed, and Takes whether the keyboard can go to it.
func (n *Node) Presses() bool { return n.press && n.State&Off == 0 }
func (n *Node) Takes() bool   { return (n.tag != nil || n.takes != nil) && n.State&Off == 0 }

// Handler is what the keyboard is given to when it goes to it.
func (n *Node) Handler() event.Tag {
	if n.takes != nil {
		return n.takes
	}
	return n.tag
}

// Index is its place among those of what it is in, -1 for the window.
func (n *Node) Index() int {
	if n.Up != nil {
		for i, k := range n.Up.Kids {
			if k == n {
				return i
			}
		}
	}
	return -1
}

// Press presses it, as a click would: whoever draws it finds the click at its next frame.
func (n *Node) Press() {
	if b, ok := n.tag.(*widget.Clickable); ok && n.Presses() {
		b.Click()
	}
}

func (n *Node) each(f func(*Node)) {
	f(n)
	for _, k := range n.Kids {
		k.each(f)
	}
}

// Page is the window at one frame. It is made once and never changed.
type Page struct {
	Root *Node
	// Focus is where the keyboard is: the window when it is nowhere.
	Focus *Node
	// Mute is where what can be pressed says nothing of itself, and is left out.
	Mute []image.Rectangle
	// Told is what is to be said at once, whatever is being read.
	Told []string
	byID map[uint32]*Node
}

// Node is the node of that number, nil once it is gone.
func (p *Page) Node(id uint32) *Node { return p.byID[id] }

// Each goes through all of it, in the order it is read.
func (p *Page) Each(f func(*Node)) { p.Root.each(f) }

// Reader makes the pages of a window, and keeps what each node is from one to the next.
type Reader struct {
	ids map[any]uint32
}

// under is who a node with nothing of its own is: by where it is and what it says.
type under struct {
	up   uint32
	role Role
	name string
}

type known struct {
	key  any
	role Role
}

type again struct {
	key any
	nth int
}

// Read makes the tree of the last frame of a router: r and src are of the same window,
// said what its components said while it was laid out.
func (rd *Reader) Read(r *input.Router, src input.Source, said []Said, title string, size image.Point) *Page {
	nodes := r.AppendSemantics(nil)
	b := build{tags: tagsOf(r), said: said}
	root := &Node{Role: Window, Name: title, Box: image.Rectangle{Max: size}}
	if len(nodes) > 0 {
		root.Kids = b.inside(&nodes[0])
	}
	t := &Page{byID: map[uint32]*Node{}}
	root.Kids = settle(root.Kids, t)
	modal(root)
	label(root, "")
	asides(root)
	rd.number(root, src, t)
	if t.Focus == nil {
		t.Focus = root
		for _, k := range root.Kids {
			if k.Role == Dialog {
				t.Focus = k
				break
			}
		}
	}
	return t
}

type build struct {
	tags tags
	said []Said
}

func (b *build) inside(n *input.SemanticNode) []*Node {
	var out []*Node
	for i := range n.Children {
		out = append(out, b.nodes(&n.Children[i])...)
	}
	return out
}

// nodes is what an area is, with what is in it: itself, or what it holds when it is
// nothing by itself.
func (b *build) nodes(n *input.SemanticNode) []*Node {
	kids := b.inside(n)
	i, ours := marked(n.Desc.Description)
	if ours && i < len(b.said) {
		return b.ours(b.said[i], n, kids)
	}
	out := &Node{Name: n.Desc.Label, Box: n.Desc.Bounds, Kids: kids, raw: true}
	out.tag, _ = b.tags.of(n)
	out.State |= Off.When(n.Desc.Disabled)
	switch {
	case n.Desc.Class != 0 && n.Desc.Gestures&input.ClickGesture == 0 && n.Desc.Label == "":
		out.Role = Entry // Gio's editor, the only class it gives by itself
	case button(out.tag):
		out.Role, out.press = Button, true
	case n.Desc.Label != "":
		out.Role, out.tag = Text, nil
	default:
		return kids
	}
	return []*Node{out}
}

// button says that what takes the presses of an area is a button, pressed as a whole. The
// rest takes them for what it holds: a list to scroll, a menu to close it.
func button(tag event.Tag) bool {
	_, ok := tag.(*widget.Clickable)
	return ok
}

func (b *build) ours(s Said, n *input.SemanticNode, kids []*Node) []*Node {
	switch s.Role {
	case Hidden:
		return nil
	case Nothing:
		tip(kids, s.Name)
		return kids
	}
	out := &Node{
		Role: s.Role, State: s.State, Name: s.Name, About: s.About, Value: s.Value,
		Typed: s.Typed, Range: s.Range, Place: s.Place, Kids: kids, key: s.Key, takes: s.Takes, picture: s.Picture,
	}
	at := box(n.Desc.Bounds)
	out.Box = image.Rectangle{Min: at.Min, Max: at.Min.Add(s.size)}
	// Its own handler, which Gio says apart: a button is an area pressed inside the one
	// that says it is a button.
	switch s.Role {
	case Group, Dialog, TabList, List, Menu, Tree, Table, Text, Heading, Image:
	default:
		for i, k := range kids {
			if k.raw && k.tag != nil {
				out.tag, out.press = k.tag, k.press
				out.State |= k.State & Off
				out.Kids = append(append(append([]*Node{}, kids[:i]...), k.Kids...), kids[i+1:]...)
				break
			}
		}
	}
	return []*Node{out}
}

// tip gives what a tip says to the first thing under it that can be used: its name when it
// has none, what is said after it otherwise. Several things to choose among are one thing.
func tip(kids []*Node, text string) bool {
	for _, k := range kids {
		if k.Name == "" && (k.Role == List || k.Role == TabList || k.Role == Table || k.Role == Tree) {
			k.Name = text
			return true
		}
		if k.press || k.tag != nil || k.Role.typed() || k.State&Off != 0 {
			if k.Name == "" && len(texts(k.Kids)) == 0 && !k.Role.typed() {
				k.Name = text
			} else if k.About == "" && k.Name != text {
				k.About = text
			}
			return true
		}
		if tip(k.Kids, text) {
			return true
		}
	}
	return false
}

// texts is what is written in them, in order, and not what the buttons among them are
// called: those are read by themselves.
func texts(kids []*Node) []string {
	var out []string
	for _, k := range kids {
		switch {
		case k.Role == Button && k.Name+k.picture != "":
		case k.Name != "":
			out = append(out, k.Name)
		default:
			out = append(out, texts(k.Kids)...)
		}
	}
	return out
}

// oneLine is a name as it is read: what a device says of itself is often on several lines.
func oneLine(s string) string {
	if strings.ContainsAny(s, "\r\n\t") {
		return strings.Join(strings.Fields(s), " ")
	}
	return strings.TrimSpace(s)
}

// settle names what has no name by what is written in it, and keeps inside a node only
// what is read apart from it.
func settle(kids []*Node, t *Page) []*Node {
	var out []*Node
	for _, k := range kids {
		if k.Role.holds() {
			if k.Role == Row && k.Name == "" {
				k.Name = strings.Join(texts(k.Kids), ", ")
			}
			k.Name = oneLine(k.Name)
			k.Kids = settle(k.Kids, t)
			out = append(out, k)
			continue
		}
		if k.Name == "" && !k.Role.typed() {
			k.Name = strings.Join(texts(k.Kids), " ")
		}
		if k.Name = oneLine(k.Name); k.Name == "" {
			k.Name = k.picture
		}
		var apart []*Node
		for _, in := range settle(k.Kids, t) {
			if in.Role != Text && in.Role != Heading && in.Role != Image {
				apart = append(apart, in)
			}
		}
		k.Kids = nil
		// What is named by nobody is not there, unless the keyboard may be on it.
		if k.Name == "" && k.Value == "" && !k.Role.typed() && k.Role != Checkbox && k.State&Active == 0 {
			if k.press && len(apart) == 0 {
				t.Mute = append(t.Mute, k.Box)
			}
			out = append(out, apart...)
			continue
		}
		out = append(append(out, k), apart...)
	}
	return out
}

// modal leaves, under a dialog, only the dialog and what is over it: what it covers takes
// no press, and is not there for whoever is told of it.
func modal(root *Node) {
	var order []*Node
	root.each(func(n *Node) { order = append(order, n) })
	last := -1
	for i, n := range order {
		if n.Role == Dialog {
			last = i
		}
	}
	if last < 0 {
		return
	}
	top := order[last]
	in := 0
	top.each(func(*Node) { in++ })
	kept := []*Node{top}
	for i := last + in; i < len(order); {
		n, size := order[i], 0
		n.each(func(*Node) { size++ })
		kept = append(kept, n)
		i += size
	}
	root.Kids = kept
}

// questionAtMost is how many controls a dialog has that asks something: what is written in
// one is read when it opens. What is written anywhere else, the hints of the settings, the
// counts over a list, is read where one goes: a page of it at once is what nobody listens to.
const questionAtMost = 6

func asides(root *Node) {
	root.each(func(n *Node) { n.Aside = n.Role == Text })
	root.each(func(d *Node) {
		if d.Role != Dialog {
			return
		}
		controls := 0
		d.each(func(n *Node) {
			if n.Takes() || n.Role.typed() {
				controls++
			}
		})
		if d.Long = controls > questionAtMost; !d.Long {
			d.each(func(n *Node) { n.Aside = false })
		}
	})
}

// How far a name is from what it names, at most: beside it on its line, or just above it.
const (
	besideAtMost = 360
	aboveAtMost  = 40
	// closeAbove is for a field that says by itself what it is for, in hundredths of its
	// height: only what is right above it is its label.
	closeAbove = 30
	// aSentence explains, and names nothing.
	aSentence = 90
)

// label names the fields by the text that is written beside each or over it, in the same
// part of the window: how whoever sees them knows which is which.
func label(in *Node, part string) {
	if (in.Role == Group || in.Role == Dialog) && in.Name != "" {
		part = in.Name
	}
	for _, f := range in.Kids {
		label(f, part)
		if f.Role == Table && f.Name == "" {
			f.Name = part
			continue
		}
		if f.Name != "" || !f.Role.typed() && f.Role != Checkbox && f.Role != Toggle && f.Role != List && f.Role != TabList {
			continue
		}
		best, far := (*Node)(nil), 1<<30
		for _, w := range in.Kids {
			if w.Role != Text && w.Role != Heading {
				continue
			}
			d, mid := 1<<30, (f.Box.Min.Y+f.Box.Max.Y)/2
			switch {
			case w.Box.Max.X <= f.Box.Min.X+4 && w.Box.Min.Y <= mid && mid <= w.Box.Max.Y+4:
				if d = f.Box.Min.X - w.Box.Max.X; d > besideAtMost {
					continue
				}
			case w.Box.Max.Y <= f.Box.Min.Y+4 && w.Box.Min.X < f.Box.Max.X && w.Box.Max.X > f.Box.Min.X-4:
				d = f.Box.Min.Y - w.Box.Max.Y
				if d > aboveAtMost || f.About != "" && (w.Role == Heading || d > closeAbove*f.Box.Dy()/100 || len(w.Name) > aSentence) {
					continue
				}
			default:
				continue
			}
			if d < far {
				best, far = w, d
			}
		}
		if best != nil {
			f.Name = strings.TrimRight(best.Name, " :")
		} else if f.Name, f.About = f.About, ""; f.Name == "" && f.Role.holds() {
			f.Name = part // at least where it is
		}
	}
	for _, f := range in.Kids {
		if f.Typed != nil && f.Typed.Text != "" {
			f.About = "" // the example, which is not written there any more
		}
	}
}

// number gives each node its number, the one it had when it was there already, and finds
// where the keyboard is.
func (rd *Reader) number(root *Node, src input.Source, t *Page) {
	ids := make(map[any]uint32, len(rd.ids))
	give := func(key any) uint32 {
		for n := 1; ; n++ {
			if _, taken := ids[key]; !taken {
				break
			}
			if a, ok := key.(again); ok {
				key = again{a.key, n}
			} else {
				key = again{key, n}
			}
		}
		id, ok := rd.ids[key]
		if !ok {
			id = shared.next()
		}
		ids[key] = id
		return id
	}
	var walk func(n, up *Node)
	walk = func(n, up *Node) {
		n.Up = up
		switch {
		case up == nil:
			n.ID = give(under{role: Window})
		case n.key != nil:
			n.ID = give(known{n.key, n.Role})
		case n.tag != nil:
			n.ID = give(known{n.tag, n.Role})
		default:
			n.ID = give(under{up.ID, n.Role, n.Name})
		}
		t.byID[n.ID] = n
		if h := n.Handler(); h != nil && n.takes == nil && src.Focused(h) {
			n.State |= Active
		}
		if n.State&Active != 0 {
			t.Focus = n
		}
		for _, k := range n.Kids {
			walk(k, n)
		}
	}
	walk(root, nil)
	rd.ids, t.Root = ids, root
}

// Rate is how often a tree is made at most: a window that moves is drawn sixty times a
// second, and nobody is told anything as fast.
const Rate = 50 * time.Millisecond
