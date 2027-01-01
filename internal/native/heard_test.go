package native

import (
	"fmt"
	"image"
	"strings"
	"testing"

	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"

	"SnmpLens/internal/native/a11y"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
)

// listener reads what a test draws, every other frame, as a screen reader is given it: on
// every page a test opens, what can be pressed or filled in has a name. The other frames
// are drawn for nobody, as most windows are.
type listener struct {
	always bool // a reader runs, and the keys are also for it
	never  bool // none runs
	// was is what had the keyboard as the frame began, and unsaid what had it at the last
	// one that was heard, and was not said.
	was, unsaid event.Tag
	mute        int // for how many of them
	frames      int
	rd          a11y.Reader
	page        *a11y.Page
	told        []string
	wrong       map[string]bool
}

// hears is asked before a frame, which it has say what it is or not.
func (l *listener) hears(th *kit.Theme, gtx layout.Context) {
	l.frames++
	l.was = l.keyboard(gtx)
	th.Hear(l.always || !l.never && l.frames%2 == 1)
}

func (l *listener) heard(t *testing.T, th *kit.Theme, r *input.Router, gtx layout.Context, size image.Point) {
	t.Helper()
	l.told = append(l.told, th.Told()...)
	if !th.Hears() {
		return
	}
	l.page = l.rd.Read(r, gtx.Source, th.Heard(), "SnmpLens", size)
	if l.page == nil {
		t.Fatal("what is drawn is no longer read: see a11y/router.go")
	}
	if l.wrong == nil {
		l.wrong = map[string]bool{}
	}
	say := func(what string) {
		if !l.wrong[what] {
			l.wrong[what] = true
			t.Error(what)
		}
	}
	for _, at := range l.page.Mute {
		say(fmt.Sprintf("a screen reader is not told of what is pressed at %v, %s", at, l.near(at)))
	}
	// What it has just come to is said at the next frame.
	on := l.keyboard(gtx)
	if on != nil && l.page.Focus.Role != a11y.Window && l.page.Focus.Role != a11y.Dialog {
		on = nil
	}
	if on == nil || on != l.unsaid || on != l.was {
		l.mute = 0
	} else if l.mute++; l.mute > 1 { // not while a dialog opens, which takes it a frame later
		at, _ := a11y.Where(gtx.Source, on)
		say(fmt.Sprintf("the keyboard is on a %T at %v that nobody is told of, %s", on, at, l.near(at)))
	}
	l.unsaid = on
	l.page.Each(func(n *a11y.Node) {
		switch n.Role {
		case a11y.Text, a11y.Heading, a11y.Image, a11y.Cell, a11y.Header, a11y.Row, a11y.Option, a11y.Group, a11y.Menu, a11y.Alert:
			return
		}
		if n.Name == "" {
			say(fmt.Sprintf("a screen reader is given a %v with no name at %v, %s", n.Role, n.Box, l.near(n.Box)))
		}
	})
}

// keyboard is what has the keyboard.
func (l *listener) keyboard(gtx layout.Context) event.Tag {
	order, _ := a11y.Order(gtx.Source, nil)
	for _, tag := range order {
		if gtx.Source.Focused(tag) {
			return tag
		}
	}
	return nil
}

// near is what is read beside at.
func (l *listener) near(at image.Rectangle) string {
	out := []string{"near"}
	l.page.Each(func(n *a11y.Node) {
		if n.Name != "" && len(out) < 8 && n.Box.Dy() < 60 && n.Box.Overlaps(at.Inset(-40)) {
			out = append(out, fmt.Sprintf("%v %q", n.Role, n.Name))
		}
	})
	return strings.Join(out, " ")
}

// find is the first of that role, and of that name unless it is empty.
func (l *listener) find(role a11y.Role, name string) *a11y.Node {
	var out *a11y.Node
	l.page.Each(func(n *a11y.Node) {
		if out == nil && n.Role == role && (name == "" || n.Name == name) {
			out = n
		}
	})
	return out
}

// listen draws what is there until it has been read.
func (s *shell) listen() *listener {
	s.frame()
	for s.frame(); !s.u.th.Hears(); {
		s.frame()
	}
	return &s.ear
}

// The window is said by its parts, in the order it is read, each thing for what it is.
func TestTheWindowIsSaid(t *testing.T) {
	s := newShell(t, 1400)
	l := s.listen()
	var parts []string
	for _, n := range l.page.Root.Kids {
		parts = append(parts, fmt.Sprint(n.Role, " ", n.Name))
	}
	if got := strings.Join(parts, ", "); got != "group Title bar, group MIB tree, tabs Pages, group SNMP Operations, group Status bar" {
		t.Errorf("the window is %s", got)
	}
	pages := l.find(a11y.TabList, "Pages")
	if pages == nil || len(pages.Kids) != len(tabs) {
		t.Fatalf("its tabs are %v", pages)
	}
	for i, tab := range pages.Kids {
		if on := tab.State&a11y.Selected != 0; on != (i == 0) || tab.Place != (a11y.Place{At: i + 1, Of: len(tabs)}) {
			t.Errorf("tab %d is %q, %v, %v", i, tab.Name, tab.State, tab.Place)
		}
	}
	version := l.find(a11y.List, "Default SNMP version")
	if version == nil || len(version.Kids) != 3 || version.Kids[1].Name != "v2c" {
		t.Errorf("the versions are %v", version)
	}
	field := l.find(a11y.Entry, "")
	if field == nil || !strings.HasPrefix(field.Name, "Filter by name or OID") {
		t.Errorf("the first field is %v", field)
	}
}

// What the keyboard is on is what is read, a row of the tree when it is the tree that has
// the keys.
func TestWhatHasTheKeyboardIsRead(t *testing.T) {
	s := newShell(t, 1400)
	s.gtx.Execute(key.FocusCmd{Tag: &s.u.ops.oid[opGet]})
	if at := s.listen().page.Focus; at.Role != a11y.Entry || at.Typed == nil {
		t.Errorf("on the field of the OID, %v %q is read", at.Role, at.Name)
	}
	s.u.m.setMibs(1)
	s.u.m.post(func() { s.u.mib.load(mib.MibLoadResponse{Tree: testTree()}) })
	s.frame()
	s.gtx.Execute(key.FocusCmd{Tag: &s.u.mib.search})
	s.frame()
	s.press(key.NameDownArrow, 0)
	if at := s.listen().page.Focus; at.Role != a11y.TreeItem || at.State&a11y.Selected == 0 {
		t.Errorf("the arrow under the filter goes to %v %q", at.Role, at.Name)
	}
}

// Under a dialog, only the dialog is there.
func TestOnlyTheDialogIsSaid(t *testing.T) {
	s := newShell(t, 1400)
	s.u.openSettings()
	l := s.listen()
	if n := l.page.Root.Kids; len(n) != 1 || n[0].Role != a11y.Dialog || n[0].Name != "Settings" {
		t.Fatalf("with the settings open, the window holds %d things, first %v", len(n), n[0].Name)
	}
	if l.find(a11y.TabList, "Pages") != nil {
		t.Error("the tabs it covers are said too")
	}
}

// What an operation found is told by itself: whoever sees the page sees it come.
func TestWhatIsFoundIsTold(t *testing.T) {
	s := newShell(t, 1400)
	s.ear.always = true // what there is to say while nobody listens is said to nobody
	s.u.ops.oid[opGet].SetText("1.3.6.1.2.1.2.2.1.2.1")
	s.u.runOperation(opGet, "v2c")
	s.settle("the answers", func() bool { return s.u.ops.shown != nil })
	s.listen()
	if told := strings.Join(s.ear.told, "\n"); !strings.HasPrefix(told, "127.0.0.1: sysUpTime.0 = 1d") || !strings.HasSuffix(told, "10.9.0.1: request timeout") {
		t.Errorf("told %q", told)
	}
}

// A table is read line by line, and cell by cell with the title of each; and the menu of a
// line opens without a pointer.
func TestATableIsReadByItsCells(t *testing.T) {
	s := newShell(t, 1400)
	s.u.openTargets(true)
	s.frame()
	table := &s.u.targets.table
	s.ear.always = true
	s.gtx.Execute(key.FocusCmd{Tag: table})
	s.frame()
	s.press(key.NameDownArrow, 0)
	line := s.listen().page.Focus
	if line.Role != a11y.Row || line.Place.At != 1 || line.State&a11y.Selected == 0 {
		t.Fatalf("on the first line, %v %q is read, %v", line.Role, line.Name, line.Place)
	}
	var cells []string
	for range 3 {
		s.press(key.NameRightArrow, 0)
		at := s.listen().page.Focus
		if at.Role != a11y.Cell {
			t.Fatalf("Right goes to %v %q", at.Role, at.Name)
		}
		if at.Name != "" && !strings.Contains(line.Name, at.Name) {
			t.Errorf("the cell %q is not of the line %q", at.Name, line.Name)
		}
		cells = append(cells, at.About+" "+at.Name)
	}
	if cells[0] == cells[1] || cells[1] == cells[2] {
		t.Errorf("the cells are %q", cells)
	}
	s.press(key.NameDownArrow, 0)
	if at := s.listen().page.Focus; at.Role != a11y.Cell || at.About == "" || !strings.HasPrefix(cells[2], at.About) {
		t.Errorf("Down leaves the column: %v, %q after %q", at.Role, at.About, cells[2])
	}
	s.press(key.NameF10, key.ModShift)
	if s.listen().find(a11y.MenuItem, "") == nil {
		t.Error("the menu of the line does not open from the keyboard")
	}
}

// Tab goes through each page, and everything it stops on is read.
func TestEveryStopIsRead(t *testing.T) {
	for _, tab := range tabs {
		t.Run(tab.key, func(t *testing.T) {
			s := newShell(t, 1400)
			s.ear.always = true
			s.press(key.Name(tab.shortcut), key.ModShortcut)
			s.frame()
			said := map[uint32]bool{}
			for range 40 {
				s.press(key.NameTab, 0)
				s.frame() // the keyboard has moved
				at := s.ear.page.Focus
				t.Logf("%v %q", at.Role, at.Name)
				if at.Name == "" && at.Value == "" {
					t.Errorf("a %v with no name has the keyboard at %v", at.Role, at.Box)
				}
				if said[at.ID] && len(said) < 6 {
					t.Errorf("Tab goes round %d things", len(said))
				}
				said[at.ID] = true
			}
		})
	}
}
