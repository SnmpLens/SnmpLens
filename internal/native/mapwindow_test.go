package native

import (
	"slices"
	"strings"
	"testing"
	"time"

	gioapp "gioui.org/app"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/topology"
)

// asideShell drives the map's window beside SnmpLens's own, as asideLoop does.
type asideShell struct {
	*shell
	r       input.Router
	g       C
	raised  int
	actions []system.Action
	options int
	hear    listener
}

func (w *asideShell) Perform(a system.Action)   { w.actions = append(w.actions, a) }
func (w *asideShell) Invalidate()               {}
func (w *asideShell) Option(o ...gioapp.Option) { w.options += len(o) }

// besides opens the map's window.
func besides(t *testing.T) (*asideShell, *topoPage) {
	t.Helper()
	s, p := openMap(t)
	w := &asideShell{shell: s}
	w.g = layout.Context{Ops: new(op.Ops), Source: w.r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
	begun := ""
	s.u.aside.begin = func(title string) { begun = title }
	s.u.aside.raise = func() { w.raised++ }
	s.frame()
	s.fromPanel(p, panelMore, &s.u.aside.detach)
	if s.frame(); !s.u.aside.open || begun != "Network — SnmpLens" {
		t.Fatalf("opened as %q", begun)
	}
	w.asideFrame()
	return w, p
}

func (w *asideShell) asideFrame() {
	w.g.Reset()
	w.g.Now = time.Now()
	w.g.Constraints = layout.Exact(w.size)
	w.hear.hears(w.u.aside.th, w.g)
	w.u.asideFrame(w.g)
	w.r.Frame(w.g.Ops)
	w.hear.heard(w.t, w.u.aside.th, &w.r, w.g, w.size)
	for _, f := range w.u.aside.asked {
		f(w)
	}
	w.u.aside.asked = nil
}

func (w *asideShell) asidePress(name key.Name, mods key.Modifiers) {
	w.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
	w.asideFrame()
}

func (w *asideShell) asidePush(c *widget.Clickable) {
	w.g.Execute(key.FocusCmd{Tag: c})
	w.asideFrame()
	w.r.Queue(key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release})
	w.asideFrame()
}

// The map is in one window at a time, and nothing of it is lost on the way: the tab
// says where it is, and closing the window brings it back.
func TestTheMapHasItsOwnWindow(t *testing.T) {
	w, p := besides(t)
	w.frame()
	w.wants("“Network” is in its own window", "Bring it back here")
	if strings.Contains(w.drawn(), "core-sw-01") {
		t.Error("the map is still in the tab")
	}
	node := p.graph.Nodes[0].ID
	w.asidePush(&p.bar.opens[panelLook])
	if !p.panelOpen(panelLook) {
		t.Error("the toolbar does nothing in the window")
	}
	w.asidePush(&p.views.row("infra").open)
	if !p.shown().Core {
		t.Error("a view asked for in the window is not shown")
	}
	p.choose(chosen{node: node})
	w.frame()
	w.asideFrame()

	w.push(&w.u.aside.back)
	w.asideFrame()
	if !slices.Contains(w.actions, system.ActionClose) {
		t.Fatalf("asked of the window: %v", w.actions)
	}
	w.u.attachMap() // as asideLoop does once it is gone
	w.frame()
	if p.selected != node || !p.shown().Core || w.u.aside.open {
		t.Errorf("back with %q chosen", p.selected)
	}
	if strings.Contains(w.drawn(), "“Network” is in its own window") {
		t.Error("the tab still says it is away")
	}
}

// What the map opens elsewhere opens in SnmpLens's own window, which is brought to the
// front, and said to have in this one.
func TestWhatTheMapOpensIsInTheMainWindow(t *testing.T) {
	w, p := besides(t)
	i := slices.IndexFunc(p.graph.Nodes, func(n topology.Node) bool { return n.Address != "" })
	p.choose(chosen{node: p.graph.Nodes[i].ID})
	w.asideFrame()
	if w.raised != 0 {
		t.Fatal("raised for a device chosen on the map")
	}
	w.asidePush(&p.sheet)
	if w.raised != 1 || !w.u.sheet.open {
		t.Errorf("raised %d times, the sheet open: %v", w.raised, w.u.sheet.open)
	}
	if n := w.u.aside.toasts.Len(); n != 1 {
		t.Errorf("%d messages in the map's window", n)
	}
	// What is said is said in both.
	w.u.m.tell(message{text: "hello"}, kit.StateGood)
	w.asideFrame()
	if a, b := w.u.aside.toasts.Len(), w.u.toasts.Len(); a != 2 || b == 0 {
		t.Errorf("said %d times in the map's window, %d in the other", a, b)
	}
}

// The keys of the map are its window's while it is there, and Escape undoes one thing
// at a time.
func TestTheKeysOfTheMapsWindow(t *testing.T) {
	w, p := besides(t)
	w.asidePush(&p.bar.opens[panelMore])
	w.asidePush(&p.out.toggle)
	if !p.out.open {
		t.Fatal("the export is not open")
	}
	w.press(key.NameEscape, 0)
	if !p.out.open {
		t.Error("Escape in the other window closed the export")
	}
	w.asidePress(key.NameEscape, 0)
	if p.out.open {
		t.Error("Escape does not close the export")
	}
	w.asidePress(key.NameF11, 0)
	if w.options != 1 {
		t.Errorf("%d options asked for", w.options)
	}
	w.u.aside.mode(true) // the system says so
	w.asideFrame()
	w.asideFrame()
	if !w.u.aside.bare {
		t.Error("the toolbar is still there in full screen")
	}
	w.asidePress(key.NameEscape, 0)
	if w.options != 2 {
		t.Error("Escape does not leave the full screen")
	}
	w.u.aside.mode(false)
	if w.u.aside.bare {
		t.Error("the toolbar does not come back")
	}
	was := w.u.anon.on
	if w.asidePress("A", key.ModShortcut|key.ModShift); w.u.anon.on == was {
		t.Error("Anonymous Mode is not switched")
	}
}
