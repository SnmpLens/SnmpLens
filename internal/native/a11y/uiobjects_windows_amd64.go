package a11y

import (
	"image"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// An object is what a reader holds of a window: memory of the system's, with no pointer of
// Go's in it, that says which node of which window it is of. What it answers is read of
// the page the window shows at that moment, and one whose node is gone says so.
type object struct {
	faces [faceCount]slot
	refs  int32
	id    uint32
	hwnd  uintptr
	// span says that it is a part of what is typed in a field, and from where to where.
	span     bool
	from, to int32
}

// slot is an interface of an object: what somebody holds points at it, and finds there the
// table of its methods.
type slot struct {
	methods *methods
	face    uintptr
}

type methods [21]uintptr

const (
	fSimple = iota
	fFragment
	fRoot
	fInvoke
	fValue
	fRange
	fToggle
	fExpand
	fSelection
	fSelectionItem
	fText
	fTextRange
	faceCount
)

func guid(a uint32, b, c uint16, d ...byte) windows.GUID {
	return windows.GUID{Data1: a, Data2: b, Data3: c, Data4: [8]byte(d)}
}

// What the interfaces are known by (uiautomationcore.h).
var (
	iUnknown   = guid(0, 0, 0, 0xc0, 0, 0, 0, 0, 0, 0, 0x46)
	interfaces = [faceCount]windows.GUID{
		fSimple:        guid(0xd6dd68d1, 0x86fd, 0x4332, 0x86, 0x66, 0x9a, 0xbe, 0xde, 0xa2, 0xd2, 0x4c),
		fFragment:      guid(0xf7063da8, 0x8359, 0x439c, 0x92, 0x97, 0xbb, 0xc5, 0x29, 0x9a, 0x7d, 0x87),
		fRoot:          guid(0x620ce2a5, 0xab8f, 0x40a9, 0x86, 0xcb, 0xde, 0x3c, 0x75, 0x59, 0x9b, 0x58),
		fInvoke:        guid(0x54fcb24b, 0xe18e, 0x47a2, 0xb4, 0xd3, 0xec, 0xcb, 0xe7, 0x75, 0x99, 0xa2),
		fValue:         guid(0xc7935180, 0x6fb3, 0x4201, 0xb1, 0x74, 0x7d, 0xf7, 0x3a, 0xdb, 0xf6, 0x4a),
		fRange:         guid(0x36dc7aef, 0x33e6, 0x4691, 0xaf, 0xe1, 0x2b, 0xe7, 0x27, 0x4b, 0x3d, 0x33),
		fToggle:        guid(0x56d00bd0, 0xc4f4, 0x433c, 0xa8, 0x36, 0x1a, 0x52, 0xa5, 0x7e, 0x08, 0x92),
		fExpand:        guid(0xd847d3a5, 0xcab0, 0x4a98, 0x8c, 0x32, 0xec, 0xb4, 0x5c, 0x59, 0xad, 0x24),
		fSelection:     guid(0xfb8b03af, 0x3bdf, 0x48d4, 0xbd, 0x36, 0x1a, 0x65, 0x79, 0x3b, 0xe1, 0x68),
		fSelectionItem: guid(0x2acad808, 0xb2d4, 0x452d, 0xa4, 0x07, 0x91, 0xff, 0x1a, 0xd1, 0x67, 0xb2),
		fText:          guid(0x3589c92c, 0x63f3, 0x4367, 0x99, 0xbb, 0xad, 0xa6, 0x53, 0xb7, 0x7c, 0xf2),
		fTextRange:     guid(0x5347ad7b, 0xc355, 0x46f8, 0xaf, 0xf5, 0x90, 0x90, 0x33, 0x58, 0x2f, 0x63),
	}
)

// What a call answers.
const (
	done         = 0
	noInterface  = 0x80004002
	notDone      = 0x80004001
	badArgument  = 0x80070057
	isGone       = 0x80040201 // UIA_E_ELEMENTNOTAVAILABLE
	isOff        = 0x80040200 // UIA_E_ELEMENTNOTENABLED
	cannotBeDone = 0x80131509 // UIA_E_INVALIDOPERATION
)

var (
	tables [faceCount]methods
	filled sync.Once
)

// alive counts the objects somebody holds.
var alive atomic.Int32

func newObject(hwnd uintptr, id uint32) *object {
	filled.Do(fill)
	at, err := windows.LocalAlloc(windows.LPTR, uint32(unsafe.Sizeof(object{})))
	if err != nil {
		panic(err) // no memory is left
	}
	o := *(**object)(unsafe.Pointer(&at))
	for i := range o.faces {
		o.faces[i] = slot{&tables[i], uintptr(i)}
	}
	o.refs, o.id, o.hwnd = 1, id, hwnd
	alive.Add(1)
	return o
}

func newSpan(hwnd uintptr, id uint32, from, to int) *object {
	o := newObject(hwnd, id)
	o.span, o.from, o.to = true, int32(from), int32(to)
	return o
}

func (o *object) release() uintptr {
	n := atomic.AddInt32(&o.refs, -1)
	if n == 0 {
		alive.Add(-1)
		_, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(o)))
	}
	return uintptr(n)
}

// face is an interface of it, as a call takes it.
func (o *object) face(i int) uintptr { return uintptr(unsafe.Pointer(&o.faces[i])) }

// object is whose interface it is.
func (s *slot) object() *object {
	return (*object)(unsafe.Add(unsafe.Pointer(s), -int(s.face)*int(unsafe.Sizeof(slot{}))))
}

// node is what it is of, nil once it is gone.
func (s *slot) node() (*object, *Node, shown) {
	here.asked.Store(time.Now().Unix())
	o := s.object()
	n, w := here.find(o.hwnd, o.id)
	return o, n, w
}

// give answers with a node of the same window, or with nothing.
func (o *object) give(out *uintptr, n *Node, face int) {
	*out = 0
	if n != nil {
		*out = newObject(o.hwnd, numberOf(n)).face(face)
	}
}

func query(s *slot, id *windows.GUID, out *uintptr) uintptr {
	o := s.object()
	*out = 0
	if *id == iUnknown {
		if o.span {
			*out = o.face(fTextRange)
		} else {
			*out = o.face(fSimple)
		}
	}
	for i := range interfaces {
		if *id == interfaces[i] && o.span == (i == fTextRange) && (i != fRoot || o.id == 0) {
			*out = o.face(i)
		}
	}
	if *out == 0 {
		return noInterface
	}
	atomic.AddInt32(&o.refs, 1)
	return done
}

// asks answers with something read of the node.
func asks[T any](read func(n *Node, w shown) T) uintptr {
	return windows.NewCallback(func(s *slot, out *T) uintptr {
		_, n, w := s.node()
		if n == nil {
			return isGone
		}
		*out = read(n, w)
		return done
	})
}

// does has the window do something, which it does when it is next drawn: nobody here waits
// for that.
func does(what func(n *Node) (DeedKind, bool)) uintptr {
	return windows.NewCallback(func(s *slot) uintptr {
		_, n, _ := s.node()
		switch {
		case n == nil:
			return isGone
		case n.State&Off != 0:
			return isOff
		}
		kind, can := what(n)
		if !can {
			return cannotBeDone
		}
		here.ask(Deed{Node: n.ID, Kind: kind})
		return done
	})
}

func presses(n *Node) (DeedKind, bool) { return Press, n.Presses() }

func truth(on bool) int32 {
	if on {
		return 1
	}
	return 0
}

// fill makes the tables of the methods, in the order of uiautomationcore.h.
func fill() {
	known := [3]uintptr{
		windows.NewCallback(query),
		windows.NewCallback(func(s *slot) uintptr { return uintptr(atomic.AddInt32(&s.object().refs, 1)) }),
		windows.NewCallback(func(s *slot) uintptr { return s.object().release() }),
	}
	set := func(face int, rest ...uintptr) {
		copy(tables[face][copy(tables[face][:], known[:]):], rest)
	}
	no := windows.NewCallback(func(*slot) uintptr { return cannotBeDone })
	nothing := windows.NewCallback(func(_ *slot, out *uintptr) uintptr { *out = 0; return done })

	set(fSimple,
		asks(func(*Node, shown) int32 { return 2 }), // ProviderOptions_ServerSideProvider
		windows.NewCallback(func(s *slot, pattern int32, out *uintptr) uintptr {
			*out = 0
			o, n, _ := s.node()
			if n == nil {
				return isGone
			}
			if face, ok := patterns[pattern]; ok && face.of(n) {
				atomic.AddInt32(&o.refs, 1)
				*out = o.face(face.at)
			}
			return done
		}),
		windows.NewCallback(func(s *slot, id int32, out *variant) uintptr {
			*out = variant{}
			_, n, w := s.node()
			if n == nil {
				return isGone
			}
			if p, ok := properties[id]; ok {
				*out = p(n, w).variant()
			}
			return done
		}),
		windows.NewCallback(func(s *slot, out *uintptr) uintptr {
			*out = 0
			if o := s.object(); o.id == 0 {
				r, _, _ := hostOf.Call(o.hwnd, uintptr(unsafe.Pointer(out)))
				return r
			}
			return done
		}),
	)
	set(fFragment,
		windows.NewCallback(func(s *slot, to int32, out *uintptr) uintptr {
			*out = 0
			o, n, _ := s.node()
			if n == nil {
				return isGone
			}
			o.give(out, towards(n, to), fFragment)
			return done
		}),
		windows.NewCallback(func(s *slot, out *uintptr) uintptr {
			*out = 0
			if o := s.object(); o.id != 0 { // the window's own is the system's
				const appended = 3 // after what the window is known by
				*out = arrayOf(vtInt, []int32{appended, int32(o.id)})
			}
			return done
		}),
		windows.NewCallback(func(s *slot, out *[4]float64) uintptr {
			o, n, _ := s.node()
			if n == nil {
				return isGone
			}
			*out = boxOf(onScreen(o.hwnd, n.Box))
			return done
		}),
		nothing, // GetEmbeddedFragmentRoots
		does(func(n *Node) (DeedKind, bool) { return Focus, n.Takes() || n.Up == nil }),
		windows.NewCallback(func(s *slot, out *uintptr) uintptr {
			*out = newObject(s.object().hwnd, 0).face(fRoot)
			return done
		}),
	)
	pointAsked = windows.NewCallback(func(s *slot, x, y uintptr, out *uintptr) uintptr {
		*out = 0
		o, n, _ := s.node()
		if n == nil {
			return isGone
		}
		off := onScreen(o.hwnd, image.Rectangle{}).Min
		at := image.Pt(int(math.Float64frombits(uint64(x))), int(math.Float64frombits(uint64(y)))).Sub(off)
		hit := n
		n.each(func(k *Node) {
			if at.In(k.Box) {
				hit = k
			}
		})
		o.give(out, hit, fFragment)
		return done
	})
	set(fRoot,
		fromPointAt,
		windows.NewCallback(func(s *slot, out *uintptr) uintptr {
			*out = 0
			o, n, w := s.node()
			if n == nil {
				return isGone
			}
			if w.page != nil && w.page.Focus != n {
				o.give(out, w.page.Focus, fFragment)
			}
			return done
		}),
	)

	set(fInvoke, does(presses))
	set(fToggle,
		does(func(n *Node) (DeedKind, bool) { return Press, n.Role != Row && n.Presses() }),
		asks(func(n *Node, _ shown) int32 { return ticked(n) }),
	)
	set(fExpand,
		does(func(n *Node) (DeedKind, bool) { return Press, n.State&Open == 0 && n.Presses() }),
		does(func(n *Node) (DeedKind, bool) { return Press, n.State&Open != 0 && n.Presses() }),
		asks(func(n *Node, _ shown) int32 { return truth(n.State.Has(Open)) }),
	)
	set(fValue,
		windows.NewCallback(func(_ *slot, _ *uint16) uintptr { return cannotBeDone }),
		asks(func(n *Node, _ shown) uintptr { return newBSTR(valueOf(n)) }),
		asks(func(n *Node, _ shown) int32 { return truth(n.Typed == nil || n.State&(Fixed|Off) != 0) }),
	)
	valueSet = windows.NewCallback(func(s *slot, to uintptr) uintptr {
		_, n, _ := s.node()
		v := math.Float64frombits(uint64(to))
		switch {
		case n == nil:
			return isGone
		case n.State&Off != 0:
			return isOff
		case n.Range == nil || math.IsNaN(v) || v < n.Range.Min || v > n.Range.Max:
			return badArgument
		}
		here.ask(Deed{Node: n.ID, Kind: Put, To: v})
		return done
	})
	ranged := func(read func(r Range) float64) uintptr {
		return asks(func(n *Node, _ shown) float64 {
			if n.Range == nil {
				return 0
			}
			return read(*n.Range)
		})
	}
	step := ranged(func(r Range) float64 { return r.Step })
	set(fRange,
		setValueAt,
		ranged(func(r Range) float64 { return r.At }),
		asks(func(n *Node, _ shown) int32 { return truth(n.State&Off != 0) }),
		ranged(func(r Range) float64 { return r.Max }),
		ranged(func(r Range) float64 { return r.Min }),
		step, step,
	)
	never := asks(func(*Node, shown) int32 { return 0 })
	set(fSelection,
		windows.NewCallback(func(s *slot, out *uintptr) uintptr {
			*out = 0
			o, n, _ := s.node()
			if n == nil {
				return isGone
			}
			var chosen []uintptr
			n.each(func(k *Node) {
				if k.State.Has(Selected) && choiceOf(k) == n {
					chosen = append(chosen, newObject(o.hwnd, numberOf(k)).face(fSimple))
				}
			})
			*out = arrayOf(vtUnknown, chosen)
			return done
		}),
		never, never,
	)
	choose := does(presses)
	set(fSelectionItem,
		choose, choose, no,
		asks(func(n *Node, _ shown) int32 { return truth(n.State.Has(Selected)) }),
		windows.NewCallback(func(s *slot, out *uintptr) uintptr {
			*out = 0
			o, n, _ := s.node()
			if n == nil {
				return isGone
			}
			o.give(out, choiceOf(n), fSimple)
			return done
		}),
	)
	fillText(set, no)
}

// What the processor is given the address of (uia_windows_amd64.s).
var (
	pointAsked, valueSet    uintptr
	fromPointAt, setValueAt uintptr
)

// inside is what a node is in for a reader. The lines of a tree are drawn one after the other
// and come so, each with its level; here one is in the line it hangs from, since that is what
// its level is counted by.
func inside(n *Node) *Node {
	if n.Role == TreeItem && n.Up != nil {
		for i := n.Index() - 1; i >= 0; i-- {
			if k := n.Up.Kids[i]; k.Role == TreeItem && k.Place.Level < n.Place.Level {
				return k
			}
		}
	}
	return n.Up
}

// within is what is in a node, in order.
func within(n *Node) (in []*Node) {
	for _, k := range n.Kids {
		if k.Role != TreeItem || inside(k) == n {
			in = append(in, k)
		}
	}
	if n.Role == TreeItem && n.Up != nil {
		for _, k := range n.Up.Kids[n.Index()+1:] {
			if k.Role == TreeItem && k.Place.Level <= n.Place.Level {
				break
			}
			if inside(k) == n {
				in = append(in, k)
			}
		}
	}
	return in
}

// towards is the node that way: the one it is in, those beside it, the first and the last
// in it.
func towards(n *Node, to int32) *Node {
	at := func(in []*Node, i int) *Node {
		if i < 0 || i >= len(in) {
			return nil
		}
		return in[i]
	}
	up := inside(n)
	switch to {
	case 0:
		return up
	case 1, 2:
		if up == nil {
			return nil
		}
		beside := within(up)
		i := slices.Index(beside, n)
		if to == 1 {
			return at(beside, i+1)
		}
		return at(beside, i-1)
	case 3:
		return at(within(n), 0)
	case 4:
		in := within(n)
		return at(in, len(in)-1)
	}
	return nil
}

// choiceOf is what a node is one of several of.
func choiceOf(n *Node) *Node {
	for up := n.Up; up != nil; up = up.Up {
		switch up.Role {
		case List, TabList, Tree, Table, Menu:
			return up
		}
	}
	return nil
}

func ticked(n *Node) int32 {
	if n.State.Has(Some) {
		return 2
	}
	return truth(n.State.Has(Ticked))
}

func valueOf(n *Node) string {
	if n.Typed != nil {
		return n.Typed.Text
	}
	return n.Value
}

func boxOf(r image.Rectangle) [4]float64 {
	return [4]float64{float64(r.Min.X), float64(r.Min.Y), float64(r.Dx()), float64(r.Dy())}
}

// pattern is something that can be done with a node, and the interface it is done by.
type pattern struct {
	at int
	of func(n *Node) bool
}

var patterns = map[int32]pattern{
	10000: {fInvoke, func(n *Node) bool { return n.press && n.State&(Ticks|Selects) == 0 && n.Role != Toggle }},
	10001: {fSelection, func(n *Node) bool {
		return n.Role == List || n.Role == TabList || n.Role == Tree || n.Role == Table
	}},
	10002: {fValue, func(n *Node) bool { return n.Typed != nil || n.Role == Combo }},
	10003: {fRange, func(n *Node) bool { return n.Range != nil }},
	10005: {fExpand, func(n *Node) bool { return n.State.Has(Opens) }},
	10010: {fSelectionItem, func(n *Node) bool { return n.State.Has(Selects) }},
	10014: {fText, func(n *Node) bool { return n.Typed != nil }},
	10015: {fToggle, func(n *Node) bool { return n.State.Has(Ticks) || n.Role == Toggle }},
}

var controlOf = [roles]int32{
	Window: 50032, Group: 50026, Dialog: 50032, Text: 50020, Heading: 50020, Alert: 50020, Button: 50000, Toggle: 50000,
	Checkbox: 50002, TabList: 50018, Tab: 50019, Entry: 50004, Password: 50004, Combo: 50003, List: 50008, Option: 50007,
	Menu: 50009, MenuItem: 50011, Tree: 50023, TreeItem: 50024, Table: 50028, Header: 50035, Row: 50029, Cell: 50020,
	Slider: 50015, Image: 50006,
}

// property is what is asked of a node by a number.
type property func(n *Node, w shown) value

var properties = map[int32]property{
	30003: func(n *Node, _ shown) value { return number(controlOf[n.Role]) },
	30005: func(n *Node, _ shown) value { return words(n.Name) },
	30008: func(n *Node, w shown) value { return yes(w.front && w.page != nil && w.page.Focus == n) },
	30009: func(n *Node, _ shown) value { return yes(n.Takes() || n.Role == Dialog || n.Role == MenuItem) },
	30010: func(n *Node, _ shown) value { return yes(n.State&Off == 0) },
	30013: func(n *Node, _ shown) value { return words(n.About) },
	30016: func(*Node, shown) value { return yes(true) },
	30017: func(*Node, shown) value { return yes(true) },
	30019: func(n *Node, _ shown) value { return yes(n.Role == Password) },
	30022: func(*Node, shown) value { return yes(false) },
	30024: func(*Node, shown) value { return words("Gio") },
	30026: func(n *Node, _ shown) value { // what a header sorts by
		if n.Role != Header {
			return value{}
		}
		return words(n.Value)
	},
	30103: func(n *Node, _ shown) value { return yes(n.State&Wrong == 0) },
	30152: func(n *Node, _ shown) value { return counted(n.Place.At) },
	30153: func(n *Node, _ shown) value { return counted(n.Place.Of) },
	30154: func(n *Node, _ shown) value { return counted(n.Place.Level) },
	30173: func(n *Node, _ shown) value { // HeadingLevel2
		if n.Role != Heading {
			return value{}
		}
		return number(80052)
	},
	30174: func(n *Node, _ shown) value { return yes(n.Role == Dialog && !n.Long) }, // one is read whole as it opens
}

// heardOf is what is said when it changes.
var heardOf = []struct {
	id int32
	of property
}{
	{30005, properties[30005]},
	{30010, properties[30010]},
	{30013, properties[30013]},
	{30026, properties[30026]},
	{30045, func(n *Node, _ shown) value { return words(valueOf(n)) }},
	{30047, func(n *Node, _ shown) value {
		if n.Range == nil {
			return value{}
		}
		return value{vt: vtDouble, at: n.Range.At}
	}},
	{30070, func(n *Node, _ shown) value { return number(truth(n.State.Has(Open))) }},
	{30079, func(n *Node, _ shown) value { return yes(n.State.Has(Selected)) }},
	{30086, func(n *Node, _ shown) value { return number(ticked(n)) }},
}

// value is one before it is handed over: two that are alike say that nothing changed.
type value struct {
	vt   uint16
	text string
	n    int32
	at   float64
}

const (
	vtInt     = 3
	vtDouble  = 5
	vtText    = 8
	vtBool    = 11
	vtUnknown = 13
)

func number(n int32) value { return value{vt: vtInt, n: n} }
func words(s string) value { return value{vt: vtText, text: s} }
func yes(on bool) value    { return value{vt: vtBool, n: truth(on)} }
func counted(n int) value {
	if n <= 0 {
		return value{}
	}
	return number(int32(n))
}

// variant is a value as COM hands one over.
type variant struct {
	vt uint16
	_  [3]uint16
	is uint64
	_  uint64
}

func (v value) variant() variant {
	out := variant{vt: v.vt}
	switch v.vt {
	case vtInt:
		out.is = uint64(uint32(v.n))
	case vtDouble:
		out.is = math.Float64bits(v.at)
	case vtText:
		out.is = uint64(newBSTR(v.text))
	case vtBool:
		out.is = uint64(uint16(-v.n))
	}
	return out
}

func (v *variant) free() {
	if v.vt == vtText {
		freeBSTR(uintptr(v.is))
	}
	*v = variant{}
}

var (
	oleaut32    = windows.NewLazySystemDLL("oleaut32.dll")
	allocText   = oleaut32.NewProc("SysAllocStringLen")
	freeText    = oleaut32.NewProc("SysFreeString")
	createArray = oleaut32.NewProc("SafeArrayCreateVector")
	openArray   = oleaut32.NewProc("SafeArrayAccessData")
	closeArray  = oleaut32.NewProc("SafeArrayUnaccessData")
)

// newBSTR is a text as COM hands one over, which whoever is given it frees.
func newBSTR(s string) uintptr {
	all := utf16.Encode([]rune(s))
	if len(all) == 0 {
		all = []uint16{0}
		r, _, _ := allocText.Call(uintptr(unsafe.Pointer(&all[0])), 0)
		return r
	}
	r, _, _ := allocText.Call(uintptr(unsafe.Pointer(&all[0])), uintptr(len(all)))
	return r
}

func freeBSTR(s uintptr) { freeText.Call(s) }

// arrayOf is several values as COM hands them over.
func arrayOf[T int32 | float64 | uintptr](vt uintptr, of []T) uintptr {
	array, _, _ := createArray.Call(vt, 0, uintptr(len(of)))
	if array == 0 || len(of) == 0 {
		return array
	}
	var at *T
	if r, _, _ := openArray.Call(array, uintptr(unsafe.Pointer(&at))); r == 0 {
		copy(unsafe.Slice(at, len(of)), of)
		closeArray.Call(array)
	}
	return array
}
