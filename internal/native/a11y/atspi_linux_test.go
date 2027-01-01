//go:build linux

package a11y

import (
	"bufio"
	"fmt"
	"image"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// listening is a screen reader's side of a bus of the test's own, with the registry every
// application joins.
type listening struct {
	t      *testing.T
	conn   *dbus.Conn
	joined chan ref
	heard  chan *dbus.Signal
	app    string
}

type registrySocket struct{ joined chan ref }

func (r registrySocket) Embed(app ref) (ref, *dbus.Error) {
	r.joined <- app
	return ref{registry, rootPath}, nil
}

// aBus starts one and has Connect find it.
func aBus(t *testing.T) *listening {
	t.Helper()
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("no dbus-daemon here")
	}
	cmd := exec.Command(daemon, "--session", "--nofork", "--print-address=1", "--address=unix:tmpdir="+t.TempDir())
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	address = strings.TrimSpace(address)
	t.Setenv("AT_SPI_BUS_ADDRESS", address)
	conn, err := dbus.Connect(address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	l := &listening{t: t, conn: conn, joined: make(chan ref, 1), heard: make(chan *dbus.Signal, 500)}
	if err := conn.Export(registrySocket{l.joined}, rootPath, atspi+"Socket"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.RequestName(registry, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	if err := conn.AddMatchSignal(dbus.WithMatchPathNamespace("/org/a11y/atspi")); err != nil {
		t.Fatal(err)
	}
	conn.Signal(l.heard)
	return l
}

// ask calls a method of an object of the application, and stores what it answers.
func (l *listening) ask(at dbus.ObjectPath, method string, into any, args ...any) {
	l.t.Helper()
	if err := l.conn.Object(l.app, at).Call(atspi+method, 0, args...).Store(into); err != nil {
		l.t.Errorf("%s of %s: %v", method, at, err)
	}
}

func (l *listening) property(at dbus.ObjectPath, iface, name string) any {
	l.t.Helper()
	var v dbus.Variant
	if err := l.conn.Object(l.app, at).Call(propsIf+".Get", 0, atspi+iface, name).Store(&v); err != nil {
		l.t.Errorf("%s of %s: %v", name, at, err)
	}
	return v.Value()
}

// until hears what is said of the window up to one that begins so, and gives all of it.
func (l *listening) until(last string) []string {
	l.t.Helper()
	var said []string
	for end := time.After(30 * time.Second); ; {
		select {
		case s := <-l.heard:
			if !strings.HasPrefix(s.Name, atspi+"Event.") || len(s.Body) < 4 {
				continue
			}
			line := fmt.Sprintf("%s %s %v %v %v", strings.TrimPrefix(s.Name, atspi+"Event."), s.Body[0], s.Body[1], s.Body[2], s.Body[3].(dbus.Variant).Value())
			said = append(said, line)
			if strings.HasPrefix(line, last) {
				return said
			}
		case <-end:
			l.t.Fatalf("nothing that begins with %q was said, but %q", last, said)
		}
	}
}

// page is a window made by hand, each node with the number it is given.
func page(focus uint32, root *Node) *Page {
	p := &Page{Root: root, byID: map[uint32]*Node{}}
	root.each(func(n *Node) {
		p.byID[n.ID] = n
		for _, k := range n.Kids {
			k.Up = n
		}
	})
	p.Focus = p.byID[focus]
	return p
}

// A window is asked about, and says what changes, as Orca asks and is told.
func TestAScreenReaderIsGivenTheWindow(t *testing.T) {
	l := aBus(t)
	deeds := make(chan Deed, 4)
	b, err := Connect("SnmpLens", "v1", func(d Deed) { deeds <- d })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	l.app = (<-l.joined).Bus

	tag := new(int)
	window := func(focus uint32, typed Typed, ticked State, more ...*Node) *Page {
		return page(focus, &Node{ID: 1, Role: Window, Name: "SnmpLens", Kids: append([]*Node{
			{ID: 2, Role: Entry, Name: "OID", Typed: &typed, tag: tag, Box: image.Rect(10, 20, 110, 50)},
			{ID: 3, Role: Button, Name: "Execute", tag: tag, press: true, Box: image.Rect(120, 20, 200, 50)},
			{ID: 4, Role: Checkbox, Name: "Every target", State: Ticks | ticked, tag: tag, press: true},
			{ID: 5, Role: Password, Name: "Community", Typed: &Typed{Text: "••••••"}, tag: tag},
			{ID: 6, Role: Button, Name: "Write", State: Off, tag: tag, press: true},
		}, more...)})
	}
	b.Show("main", window(2, Typed{Text: "sysName.0", Caret: 9, Start: 9, End: 9}, 0), true)
	said := l.until("Object.StateChanged focused 1")
	for _, want := range []string{"Object.ChildrenChanged add 0", "Window.Activate", "Object.StateChanged active 1"} {
		if !slices.ContainsFunc(said, func(s string) bool { return strings.HasPrefix(s, want) }) {
			t.Errorf("%q is not in %q", want, said)
		}
	}

	var kids []ref
	l.ask(rootPath, "Accessible.GetChildren", &kids)
	if len(kids) != 1 || kids[0].Bus != l.app {
		t.Fatalf("the application has %v", kids)
	}
	l.ask(kids[0].Path, "Accessible.GetChildren", &kids)
	if len(kids) != 5 {
		t.Fatalf("the window has %v", kids)
	}
	oid, button, box, secret, off := kids[0].Path, kids[1].Path, kids[2].Path, kids[3].Path, kids[4].Path
	has := func(at dbus.ObjectPath, state int) bool {
		var words []uint32
		l.ask(at, "Accessible.GetState", &words)
		return len(words) == 2 && stateSet(uint64(words[1])<<32|uint64(words[0])).has(state)
	}
	if name := l.property(oid, "Accessible", "Name"); name != "OID" {
		t.Errorf("the field is called %v", name)
	}
	var role uint32
	if l.ask(oid, "Accessible.GetRole", &role); role != 79 || !has(oid, stFocused) || !has(oid, stEditable) || has(button, stFocused) {
		t.Errorf("the field has the role %d, and the keyboard %v", role, has(oid, stFocused))
	}
	if !has(box, stCheckable) || has(box, stChecked) || has(off, stEnabled) {
		t.Error("a box that is not ticked is, or what is off is not")
	}
	var text string
	if l.ask(oid, "Text.GetText", &text, int32(0), int32(-1)); text != "sysName.0" {
		t.Errorf("the field holds %q", text)
	}
	if l.ask(secret, "Text.GetText", &text, int32(0), int32(-1)); text != "••••••" {
		t.Errorf("a secret is said as %q", text)
	}
	var at struct{ X, Y, W, H int32 }
	if l.ask(button, "Component.GetExtents", &at, uint32(0)); at != struct{ X, Y, W, H int32 }{120, 20, 80, 30} {
		t.Errorf("the button is at %v", at)
	}

	// What is done there is done in the window.
	var done bool
	if l.ask(button, "Action.DoAction", &done, int32(0)); !done {
		t.Error("the button is not pressed")
	}
	if d := <-deeds; d != (Deed{Node: 3, Kind: Press}) {
		t.Errorf("pressing it asks for %+v", d)
	}
	if l.ask(off, "Component.GrabFocus", &done); done {
		t.Error("the keyboard goes to what is off")
	}

	// What changes is said, and nothing else.
	b.Show("main", window(2, Typed{Text: "sysDescr.0", Caret: 8, Start: 8, End: 8}, Ticked, &Node{ID: 7, Role: Alert, Name: "3 answers"}), true)
	said = l.until("Object.Announcement")
	for _, want := range []string{
		"Object.TextChanged delete 3 4 Name", "Object.TextChanged insert 3 5 Descr", "Object.TextCaretMoved  8",
		"Object.StateChanged checked 1", "Object.ChildrenChanged add 5", "Object.Announcement  1 0 3 answers",
	} {
		if !slices.ContainsFunc(said, func(s string) bool { return strings.HasPrefix(s, want) }) {
			t.Errorf("%q is not in %q", want, said)
		}
	}
	if slices.ContainsFunc(said, func(s string) bool { return strings.Contains(s, "focused") }) {
		t.Errorf("the keyboard did not move, and it is said that it did: %q", said)
	}

	told := window(3, Typed{Text: "sysDescr.0", Caret: 8, Start: 8, End: 8}, Ticked)
	told.Told = []string{"sysDescr.0 = a switch"}
	b.Show("main", told, true)
	said = l.until("Object.StateChanged focused 1")
	if !slices.Contains(said, "Object.Announcement  1 0 sysDescr.0 = a switch") || !slices.Contains(said, "Object.StateChanged focused 0 0 0") {
		t.Errorf("what is told at once, and where the keyboard was, are not in %q", said)
	}
	b.Gone("main")
	l.until("Object.ChildrenChanged remove 0")
	if l.ask(rootPath, "Accessible.GetChildren", &kids); len(kids) != 0 {
		t.Errorf("a window that was closed is still there: %v", kids)
	}
}

// A word goes to where the next one begins and a line to its end, whatever they are made of.
func TestPiecesOfAText(t *testing.T) {
	all := []rune("été 10.0.0.1\nfin")
	for _, tc := range []struct {
		at   int
		kind uint32
		want string
	}{
		{1, 0, "t"}, {16, 0, ""}, {0, 1, "été "}, {2, 1, "été "}, {5, 1, "10.0.0.1"}, {14, 1, "fin"},
		{2, 3, "été 10.0.0.1\n"}, {13, 3, "fin"}, {16, 3, "fin"},
	} {
		from, to := pieceAt(all, tc.at, tc.kind)
		if got := string(all[from:to]); got != tc.want {
			t.Errorf("at %d, kind %d: %q, want %q", tc.at, tc.kind, got, tc.want)
		}
	}
	if from, to := pieceAt(nil, 0, 1); from != 0 || to != 0 {
		t.Errorf("in nothing, %d to %d", from, to)
	}
}
