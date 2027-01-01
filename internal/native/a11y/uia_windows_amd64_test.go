package a11y

import (
	"bufio"
	"fmt"
	"image"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The reader is this test's own binary, run a second time: what Windows carries from one
// process to another is what is tried, as with Narrator or NVDA.

const readerOf = "SNMPLENS_TEST_READER_OF"

func TestMain(m *testing.M) {
	if of := os.Getenv(readerOf); of != "" {
		handle, _ := strconv.ParseUint(of, 10, 64)
		read(uintptr(handle))
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// iface is an interface of an object of the system's.
type iface struct{ at unsafe.Pointer }

func (i iface) call(method int, args ...uintptr) uint32 {
	table := *(*unsafe.Pointer)(i.at)
	f := *(*uintptr)(unsafe.Add(table, method*8))
	r, _, _ := syscall.SyscallN(f, append([]uintptr{uintptr(i.at)}, args...)...)
	return uint32(r)
}

// lent is what the reader was given and gives back once it has answered a line.
var lent []iface

func (i iface) get(method int, args ...uintptr) iface {
	var out iface
	if r := i.call(method, append(args, uintptr(unsafe.Pointer(&out.at)))...); r != 0 {
		fmt.Printf("! method %d answers %#x\n", method, r)
		return iface{}
	}
	if out.at != nil {
		lent = append(lent, out)
	}
	return out
}

func giveBack() {
	for _, i := range lent {
		i.call(2) // Release
	}
	lent = nil
}

func (i iface) whole(method int, args ...uintptr) int32 {
	var out int32
	if r := i.call(method, append(args, uintptr(unsafe.Pointer(&out)))...); r != 0 {
		fmt.Printf("! method %d answers %#x\n", method, r)
	}
	return out
}

func (i iface) text(method int, args ...uintptr) string {
	var out *uint16
	if r := i.call(method, append(args, uintptr(unsafe.Pointer(&out)))...); r != 0 {
		return fmt.Sprintf("! %#x", r)
	}
	defer freeBSTR(uintptr(unsafe.Pointer(out)))
	return windows.UTF16PtrToString(out)
}

func (i iface) real(method int) float64 {
	var out float64
	i.call(method, uintptr(unsafe.Pointer(&out)))
	return out
}

// has is a property of an element, as it reads.
func (i iface) has(id int) string {
	var v variant
	if r := i.call(10, uintptr(id), uintptr(unsafe.Pointer(&v))); r != 0 {
		return fmt.Sprintf("! %#x", r)
	}
	defer v.free()
	switch v.vt {
	case vtText:
		return windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&v.is)))
	case vtInt:
		return strconv.Itoa(int(int32(v.is)))
	case vtBool:
		return strconv.FormatBool(int16(v.is) != 0)
	}
	return ""
}

var typeNames = map[string]string{
	"50032": "window", "50026": "group", "50020": "text", "50000": "button", "50002": "check box", "50018": "tab", "50019": "tab item",
	"50004": "edit", "50003": "combo box", "50008": "list", "50007": "list item", "50009": "menu", "50011": "menu item", "50023": "tree",
	"50024": "tree item", "50028": "data grid", "50035": "header item", "50029": "data item", "50015": "slider", "50006": "image", "50033": "pane",
}

// describe is an element in a line.
func (i iface) describe() string {
	kind := i.has(30003)
	out := fmt.Sprintf("%s %q", typeNames[kind], i.has(30005))
	add := func(word, v, unless string) {
		if v != unless && v != "" {
			out += " " + word + "=" + v
		}
	}
	add("help", i.has(30013), "")
	add("enabled", i.has(30010), "true")
	add("password", i.has(30019), "false")
	add("focus", i.has(30008), "false")
	add("at", i.has(30152), "0")
	add("of", i.has(30153), "0")
	add("level", i.has(30154), "0")
	add("heading", i.has(30173), "80050")
	add("dialog", i.has(30174), "false")
	add("valid", i.has(30103), "true")
	add("status", i.has(30026), "")
	if p := i.get(16, 10002); p.at != nil {
		out += fmt.Sprintf(" value=%q fixed=%d", p.text(4), p.whole(5))
	}
	if p := i.get(16, 10003); p.at != nil {
		out += fmt.Sprintf(" range=%v of %v to %v by %v", p.real(4), p.real(7), p.real(6), p.real(9))
	}
	if p := i.get(16, 10005); p.at != nil {
		out += fmt.Sprintf(" open=%d", p.whole(5))
	}
	if p := i.get(16, 10010); p.at != nil {
		out += fmt.Sprintf(" selected=%d", p.whole(6))
	}
	if p := i.get(16, 10015); p.at != nil {
		out += fmt.Sprintf(" ticked=%d", p.whole(4))
	}
	if p := i.get(16, 10000); p.at != nil {
		out += " pressed"
	}
	return out
}

// told is a handler of what an application says, by the number of what it is given.
type told struct {
	methods *[4]uintptr
	id      windows.GUID
}

var kept []any // what the system holds, and Go would not know of

func handler(id windows.GUID, handle uintptr) uintptr {
	h := &told{&[4]uintptr{
		windows.NewCallback(func(h *told, id *windows.GUID, out *unsafe.Pointer) uintptr {
			if *id != iUnknown && *id != h.id {
				*out = nil
				return noInterface
			}
			*out = unsafe.Pointer(h)
			return 0
		}),
		windows.NewCallback(func(*told) uintptr { return 2 }),
		windows.NewCallback(func(*told) uintptr { return 1 }),
		handle,
	}, id}
	kept = append(kept, h)
	return uintptr(unsafe.Pointer(h))
}

// read answers the lines it is given, each with what it finds and a line with a dot.
func read(handle uintptr) {
	runtime.LockOSThread()
	_ = windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED)
	create := windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	var mu sync.Mutex
	say := func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Printf(format+"\n", args...)
	}
	client := func(class, id windows.GUID) iface {
		var out iface
		if r, _, _ := create.Call(uintptr(unsafe.Pointer(&class)), 0, 1, uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&out.at))); r != 0 {
			say("! no client: %#x", r)
		}
		return out
	}
	ui := client(guid(0xff48dba4, 0x60ef, 0x4201, 0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e), guid(0x30cbe57d, 0xd9d0, 0x452a, 0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee))
	root := ui.get(6, handle)
	walker := ui.get(16)
	var each func(e iface, depth int, f func(e iface, depth int) bool) bool
	each = func(e iface, depth int, f func(e iface, depth int) bool) bool {
		if !f(e, depth) {
			return false
		}
		for k := walker.get(4, uintptr(e.at)); k.at != nil; k = walker.get(6, uintptr(k.at)) {
			if !each(k, depth+1, f) {
				return false
			}
		}
		return true
	}
	find := func(name string) (found iface) {
		each(root, 0, func(e iface, _ int) bool {
			if e.has(30005) == name {
				found = e
			}
			return found.at == nil
		})
		if found.at == nil {
			say("! nothing is called %q", name)
		}
		return found
	}
	in := bufio.NewScanner(os.Stdin)
	lent = nil // the window, and what goes through it, are kept
	say("ready")
	for in.Scan() {
		what, name, _ := strings.Cut(in.Text(), " ")
		name, arg, _ := strings.Cut(name, "=")
		act := func(pattern, method int, args ...uintptr) {
			if e := find(name); e.at != nil {
				if p := e.get(16, uintptr(pattern)); p.at == nil {
					say("! %q has no such pattern", name)
				} else if r := p.call(method, args...); r != 0 {
					say("! %#x", r)
				}
			}
		}
		switch what {
		case "tree":
			each(root, 0, func(e iface, depth int) bool {
				say("%s%s", strings.Repeat("  ", depth), e.describe())
				return true
			})
		case "invoke":
			act(10000, 3)
		case "toggle":
			act(10015, 3)
		case "expand":
			act(10005, 3)
		case "collapse":
			act(10005, 4)
		case "select":
			act(10010, 3)
		case "focus":
			if e := find(name); e.at != nil {
				if r := e.call(3); r != 0 {
					say("! %#x", r)
				}
			}
		case "chosen":
			if e := find(name); e.at != nil {
				all := e.get(16, 10001).get(3)
				for i := range all.whole(3) {
					say("%s", all.get(4, uintptr(i)).describe())
				}
			}
		case "box":
			if e := find(name); e.at != nil {
				var r struct{ Left, Top, Right, Bottom int32 }
				e.call(43, uintptr(unsafe.Pointer(&r)))
				say("%d %d", r.Right-r.Left, r.Bottom-r.Top)
				at := uint64(uint32(r.Left+2)) | uint64(uint32(r.Top+2))<<32
				say("%s", ui.get(7, uintptr(at)).has(30005))
			}
		case "edit":
			// What a reader does with a field as somebody goes through it.
			if e := find(name); e.at != nil {
				p := e.get(16, 10014)
				caret := p.get(5).get(4, 0)
				for i, by := range []uintptr{0, 2, 3} { // a character, a word, a line
					r := caret.get(3)
					r.call(6, by)
					say("%s %q", []string{"character", "word", "line"}[i], r.text(12, ^uintptr(0)))
				}
				all := p.get(7)
				say("all %q", all.text(12, ^uintptr(0)))
				say("cut %q", all.text(12, 4))
				r := all.get(3)
				r.call(6, 2)
				say("went %d %q", r.whole(13, 2, 1), r.text(12, ^uintptr(0)))
				say("went %d", r.whole(13, 2, 100))
				say("compared %d", caret.whole(5, 0, uintptr(all.at), 0))
				f := all.get(8, newBSTR(arg), 0, 1)
				say("found %q", f.text(12, ^uintptr(0)))
			}
		case "listen":
			scope, self := uintptr(7), uintptr(root.at) // it and all that is in it
			event := handler(guid(0x146c3c17, 0xf12e, 0x4e22, 0x8c, 0x27, 0xf8, 0x94, 0xb9, 0xb7, 0x9c, 0x69),
				windows.NewCallback(func(_ *told, e iface, id uintptr) uintptr { say("event %d %s", id, e.has(30005)); return 0 }))
			for _, id := range []uintptr{elementSelected, selectionMoved, textChanged} {
				if r := ui.call(32, id, self, scope, 0, event); r != 0 {
					say("! listening to %d: %#x", id, r)
				}
			}
			if r := ui.call(39, 0, handler(guid(0xc270f6b5, 0x5c69, 0x4290, 0x97, 0x45, 0x7a, 0x7f, 0x97, 0x16, 0x94, 0x68),
				windows.NewCallback(func(_ *told, e iface) uintptr { say("focus %s", e.has(30005)); return 0 }))); r != 0 {
				say("! listening to the focus: %#x", r)
			}
			which := []int32{30005, 30045, 30047, 30070, 30079, 30086, 30010}
			if r := ui.call(34, self, scope, 0, handler(guid(0x40cd37d4, 0xc756, 0x4b0c, 0x8c, 0x6f, 0xbd, 0xdf, 0xee, 0xb1, 0x3b, 0x50),
				windows.NewCallback(func(_ *told, e iface, id uintptr, v *variant) uintptr {
					say("property %d of %s is %d", id, e.has(30005), v.vt)
					return 0
				})), uintptr(unsafe.Pointer(&which[0])), uintptr(len(which))); r != 0 {
				say("! listening to the properties: %#x", r)
			}
			if r := ui.call(37, self, scope, 0, handler(guid(0xe81d1b4e, 0x11c5, 0x42f8, 0x97, 0x54, 0xe7, 0x03, 0x6c, 0x79, 0xf0, 0x54),
				windows.NewCallback(func(_ *told, e iface, kind, _ uintptr) uintptr {
					say("structure %d of %s", kind, e.has(30005))
					return 0
				}))); r != 0 {
				say("! listening to the structure: %#x", r)
			}
			five := client(guid(0xe22ad333, 0xb25f, 0x460c, 0x83, 0xd0, 0x05, 0x81, 0x10, 0x73, 0x95, 0xc9), guid(0x25f700c8, 0xd816, 0x4057, 0xa9, 0xdc, 0x3c, 0xbd, 0xee, 0x77, 0xe2, 0x56))
			if five.at != nil {
				window := five.get(6, handle)
				if r := five.call(68, uintptr(window.at), scope, 0, handler(guid(0xc7cb2637, 0xe6c2, 0x4d0c, 0x85, 0xde, 0x49, 0x48, 0xc0, 0x21, 0x75, 0xc7),
					windows.NewCallback(func(_ *told, e iface, kind, how uintptr, said, _ *uint16) uintptr {
						say("told %s", windows.UTF16PtrToString(said))
						return 0
					}))); r != 0 {
					say("! listening to what is told: %#x", r)
				}
			}
		}
		giveBack()
		say(".")
	}
}

// aWindow is one of the test's own, with nothing in it, and the thread its messages are
// answered by.
func aWindow(t *testing.T, name string) uintptr {
	t.Helper()
	made, gone := make(chan uintptr, 1), make(chan struct{})
	go func() {
		defer close(gone)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		class, _ := windows.UTF16PtrFromString("SnmpLensReaderTest")
		type wndClass struct {
			style                        uint32
			proc                         uintptr
			extra, more                  int32
			instance, icon, cursor, back uintptr
			menu, name                   *uint16
		}
		c := wndClass{proc: defWindow.Addr(), name: class}
		user32.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&c)))
		title, _ := windows.UTF16PtrFromString("a window")
		h, _, err := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)),
			0x10CF0000, 40, 40, 800, 600, 0, 0, 0, 0) // WS_OVERLAPPEDWINDOW | WS_VISIBLE
		if h == 0 {
			t.Errorf("no window: %v", err)
		}
		made <- h
		var msg [48]byte
		for {
			if r, _, _ := user32.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0); int32(r) <= 0 {
				return
			}
			user32.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&msg)))
		}
	}()
	h := <-made
	if h == 0 {
		t.FailNow()
	}
	Attach(name, h)
	t.Cleanup(func() {
		const wmClose = 0x10
		user32.NewProc("PostMessageW").Call(h, wmClose, 0, 0)
		for end := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			here.mu.Lock()
			_, there := here.windows[h]
			here.mu.Unlock()
			if !there {
				return
			}
			if time.Now().After(end) {
				t.Error("the window is still known once it is closed")
				return
			}
		}
	})
	return h
}

// aReader is the second process.
type aReader struct {
	t     *testing.T
	ends  func()
	in    *bufio.Writer
	lines chan string
	heard []string
}

func startReader(t *testing.T, window uintptr) *aReader {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), readerOf+"="+strconv.FormatUint(uint64(window), 10))
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ends := sync.OnceFunc(func() { in.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() })
	t.Cleanup(ends)
	r := &aReader{t: t, ends: ends, in: bufio.NewWriter(in), lines: make(chan string, 1000)}
	go func() {
		defer close(r.lines)
		for s := bufio.NewScanner(out); s.Scan(); {
			r.lines <- s.Text()
		}
	}()
	r.until(func(s string) bool { return s == "ready" })
	return r
}

func (r *aReader) until(last func(s string) bool) (out []string) {
	r.t.Helper()
	for end := time.After(60 * time.Second); ; {
		select {
		case s, ok := <-r.lines:
			if !ok {
				r.t.Fatalf("the reader ended, after %q", out)
			}
			if last(s) {
				return out
			}
			out = append(out, s)
		case <-end:
			r.t.Fatalf("the reader says no more, after %q", out)
		}
	}
}

// does is what the reader answers to a line.
func (r *aReader) does(line string) []string {
	r.t.Helper()
	fmt.Fprintln(r.in, line)
	r.in.Flush()
	out := r.until(func(s string) bool { return s == "." })
	var answer []string
	for _, s := range out {
		if what, _, _ := strings.Cut(s, " "); slices.Contains([]string{"event", "focus", "property", "structure", "told"}, what) {
			r.heard = append(r.heard, s)
		} else {
			answer = append(answer, s)
		}
	}
	return answer
}

// hears waits for something the window says by itself.
func (r *aReader) hears(line string) {
	r.t.Helper()
	if slices.Contains(r.heard, line) {
		return
	}
	r.heard = append(r.heard, r.until(func(s string) bool { return s == line })...)
}

// things is a window with something of each kind.
func things() *Node {
	tag := new(int)
	return &Node{ID: 9001, Role: Window, Name: "SnmpLens", Box: image.Rect(0, 0, 780, 560), Kids: []*Node{
		{ID: 1, Role: TabList, Name: "Pages", Kids: []*Node{
			{ID: 2, Role: Tab, Name: "Operations", State: Selects | Selected, Place: Place{At: 1, Of: 2}, press: true, tag: tag},
			{ID: 3, Role: Tab, Name: "Traps", State: Selects, Place: Place{At: 2, Of: 2}, press: true, tag: tag},
		}},
		{ID: 4, Role: Entry, Name: "OID", About: "a name or numbers", Typed: &Typed{Text: "sysDescr été 𝔘ne\nsuite", Caret: 10, Start: 10, End: 10}, tag: tag, Box: image.Rect(10, 50, 210, 80)},
		{ID: 5, Role: Password, Name: "Community", Typed: &Typed{Text: "••••", Caret: 4, Start: 4, End: 4}, tag: tag},
		{ID: 6, Role: Button, Name: "Execute", press: true, tag: tag, Box: image.Rect(10, 100, 110, 130)},
		{ID: 7, Role: Button, Name: "Stop", State: Off, press: true, tag: tag},
		{ID: 8, Role: Combo, Name: "Version", Value: "v2c", State: Opens, press: true, tag: tag},
		{ID: 9, Role: Checkbox, Name: "Anonymous", State: Ticks | Ticked, press: true, tag: tag},
		{ID: 10, Role: Slider, Name: "Width", Range: &Range{Min: 10, Max: 90, Step: 5, At: 30}, tag: tag},
		{ID: 11, Role: Heading, Name: "Results"},
		{ID: 12, Role: Table, Name: "Values", tag: tag, Kids: []*Node{
			{ID: 13, Role: Header, Name: "Name", Value: "ascending", press: true, tag: tag},
			{ID: 14, Role: Row, Name: "sysDescr, a switch", State: Selects, Place: Place{At: 1, Of: 40}, press: true, tag: tag, Kids: []*Node{
				{ID: 15, Role: Cell, Name: "sysDescr"}, {ID: 16, Role: Cell, Name: "a switch"},
			}},
		}},
		{ID: 17, Role: Tree, Name: "MIB", tag: tag, Kids: []*Node{
			{ID: 18, Role: TreeItem, Name: "system", State: Selects | Opens | Open, Place: Place{At: 1, Of: 2, Level: 2}, press: true, tag: tag},
			{ID: 19, Role: TreeItem, Name: "sysDescr", State: Selects, Place: Place{At: 1, Of: 1, Level: 3}, press: true, tag: tag},
			{ID: 20, Role: TreeItem, Name: "interfaces", State: Selects | Opens, Place: Place{At: 2, Of: 2, Level: 2}, press: true, tag: tag},
		}},
	}}
}

func TestAWindowIsReadByAnotherProcess(t *testing.T) {
	h := aWindow(t, "main")
	asked := make(chan Deed, 10)
	on := make(chan bool, 10)
	stop, err := Watch(func(o bool) { on <- o })
	if err != nil {
		t.Skipf("no UI Automation here: %v", err)
	}
	defer stop()
	r := startReader(t, h)
	for end := time.After(30 * time.Second); ; {
		select {
		case o := <-on:
			if !o {
				continue // nobody had asked anything yet
			}
		case <-end:
			t.Fatal("a window that is asked what it shows did not say so")
		}
		break
	}
	if got := r.does("tree"); len(got) == 0 || !strings.HasPrefix(got[0], "window ") {
		t.Errorf("before anything was read of it, the window is %q", got)
	}

	b, err := Connect("SnmpLens", "1", func(d Deed) { asked <- d })
	if err != nil {
		t.Fatal(err)
	}
	r.does("listen")
	b.Show("main", page(4, things()), true)
	r.hears("focus OID")
	want := []string{
		`window "SnmpLens"`,
		`  tab "Pages"`,
		`    tab item "Operations" at=1 of=2 selected=1`,
		`    tab item "Traps" at=2 of=2 selected=0`,
		`  edit "OID" help=a name or numbers focus=true value="sysDescr été 𝔘ne\nsuite" fixed=0`,
		`  edit "Community" password=true value="••••" fixed=0`,
		`  button "Execute" pressed`,
		`  button "Stop" enabled=false pressed`,
		`  combo box "Version" value="v2c" fixed=1 open=0 pressed`,
		`  check box "Anonymous" ticked=1`,
		`  slider "Width" range=30 of 10 to 90 by 5`,
		`  text "Results" heading=80052`,
		`  data grid "Values"`,
		`    header item "Name" status=ascending pressed`,
		`    data item "sysDescr, a switch" at=1 of=40 selected=0`,
		`      text "sysDescr"`,
		`      text "a switch"`,
		`  tree "MIB"`,
		`    tree item "system" at=1 of=2 level=2 open=1 selected=0`,
		`      tree item "sysDescr" at=1 of=1 level=3 selected=0`,
		`    tree item "interfaces" at=2 of=2 level=2 open=0 selected=0`,
	}
	got := r.does("tree")
	if at := slices.Index(got, want[1]); at > 1 { // after the title bar, which is the system's
		got = slices.Delete(got, 1, at)
	}
	for i := range max(len(got), len(want)) {
		g, w := "", ""
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			t.Errorf("line %d\n  is   %s\n  want %s", i, g, w)
		}
	}

	for _, tc := range []struct {
		line string
		want Deed
	}{
		{"invoke Execute", Deed{Node: 6, Kind: Press}},
		{"toggle Anonymous", Deed{Node: 9, Kind: Press}},
		{"expand Version", Deed{Node: 8, Kind: Press}},
		{"select Traps", Deed{Node: 3, Kind: Press}},
		{"collapse system", Deed{Node: 18, Kind: Press}},
		{"focus Community", Deed{Node: 5, Kind: Focus}},
	} {
		if out := r.does(tc.line); len(out) != 0 {
			t.Errorf("%s: %q", tc.line, out)
		}
		// Windows gives the keyboard to what it is to press first.
		for d := (Deed{}); d != tc.want; {
			select {
			case d = <-asked:
				if d != tc.want && d != (Deed{Node: tc.want.Node, Kind: Focus}) {
					t.Errorf("%s asks for %+v, want %+v", tc.line, d, tc.want)
				}
			case <-time.After(30 * time.Second):
				t.Fatalf("%s does not ask for %+v", tc.line, tc.want)
			}
		}
	}
	for _, line := range []string{"invoke Stop", "collapse Version"} {
		if out := r.does(line); len(out) != 1 || !strings.HasPrefix(out[0], "! ") {
			t.Errorf("%s is not refused: %q", line, out)
		}
	}
	if out := r.does("chosen Pages"); len(out) != 1 || !strings.Contains(out[0], `"Operations"`) {
		t.Errorf("chosen among the pages: %q", out)
	}
	if out := r.does("box Execute"); !slices.Equal(out, []string{"100 30", "Execute"}) {
		t.Errorf("where Execute is, and what is there: %q", out)
	}
	if out, want := r.does("edit OID=ÉTÉ"), []string{
		`character "t"`, `word "été "`, `line "sysDescr été 𝔘ne\n"`, `all "sysDescr été 𝔘ne\nsuite"`, `cut "sysD"`,
		`went 1 "été "`, `went 3`, `compared 10`, `found "été"`,
	}; !slices.Equal(out, want) {
		t.Errorf("the field is read as\n%q\nwant\n%q", out, want)
	}

	// What changes is said, and nothing else is.
	r.heard = nil
	next := things()
	next.Kids[0].Kids[0].State, next.Kids[0].Kids[1].State = Selects, Selects|Selected
	next.Kids[1].Typed = &Typed{Text: "sysDescr", Caret: 8, Start: 8, End: 8}
	next.Kids[6].State = Ticks
	next.Kids = append(next.Kids, &Node{ID: 30, Role: Alert, Name: "saved"})
	p := page(6, next)
	p.Told = []string{"three answers"}
	b.Show("main", p, true)
	r.hears("focus Execute")
	r.does("")
	for _, line := range []string{
		"event 20012 Traps", "event 20014 OID", "event 20015 OID", "property 30086 of Anonymous is 3", "property 30045 of OID is 8",
		"property 30079 of Traps is 11", "structure 2 of SnmpLens", "told three answers", "told saved",
	} {
		r.hears(line)
	}
	for _, line := range r.heard {
		if strings.Contains(line, "Community") || strings.Contains(line, "Width") {
			t.Errorf("said of what did not change: %s", line)
		}
	}

	// What a reader gives back is not kept, however long it reads.
	held := alive.Load()
	for range 20 {
		r.does("tree")
	}
	for end := time.Now().Add(30 * time.Second); alive.Load() > held+5; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Errorf("%d objects are held after the window was read twenty times, %d before", alive.Load(), held)
			break
		}
	}
	t.Logf("%d objects were held, then %d", held, alive.Load())

	b.Close()
	if got := r.does("invoke Execute"); len(got) == 0 {
		t.Error("something is pressed in a window nobody works out any more")
	}
}
