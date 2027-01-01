package native

import (
	"testing"

	"gioui.org/io/key"

	"SnmpLens/internal/app"

	"SnmpLens/internal/native/a11y"
)

// The tabs are one stop, whose arrows go from one to the next and open none.
func TestAChoiceIsOneStop(t *testing.T) {
	s := newShell(t, 1400)
	first := s.u.tab.Option(0)
	s.gtx.Execute(key.FocusCmd{Tag: first})
	s.frame()
	s.press(key.NameRightArrow, 0)
	s.frame()
	if !s.gtx.Focused(s.u.tab.Option(1)) || s.u.tab.Selected != 0 {
		t.Fatal("the arrow does not go to the next tab, or opened it")
	}
	s.press(key.NameEnd, 0)
	s.frame()
	if !s.gtx.Focused(s.u.tab.Option(len(tabs) - 1)) {
		t.Fatal("End does not go to the last tab")
	}
	s.press(key.NameTab, 0)
	s.frame()
	if !s.gtx.Focused(s.u.ops.tab.Option(s.u.ops.tab.Selected)) {
		t.Fatal("Tab does not leave the tabs for the page")
	}
	s.press(key.NameTab, key.ModShift)
	s.frame()
	if !s.gtx.Focused(first) {
		t.Fatal("Tab does not come back to the tab that is open")
	}
}

// "/" goes to the tree's filter from wherever nothing is typed, unfolding the panel, and is
// a character where something is.
func TestASlashGoesToTheFilter(t *testing.T) {
	s := newShell(t, 1400)
	s.press("/", key.ModShift) // as a French keyboard has it
	s.frame()
	if !s.gtx.Focused(&s.u.mib.search) {
		t.Fatal("it does not go to the filter")
	}
	oid := &s.u.ops.oid[opGet]
	s.gtx.Execute(key.FocusCmd{Tag: oid})
	s.frame()
	s.press("/", 0)
	s.frame()
	if !s.gtx.Focused(oid) {
		t.Error("it leaves the field that is typed in")
	}
	s.gtx.Execute(key.FocusCmd{Tag: &s.u.hdr.settings})
	s.press("B", key.ModShortcut)
	s.frame()
	s.press("/", 0)
	s.frame()
	if !s.gtx.Focused(&s.u.mib.search) {
		t.Error("it does not unfold the panel")
	}
}

// F6 goes from one part of the window to the next, and round.
func TestF6GoesFromPartToPart(t *testing.T) {
	s := newShell(t, 1400)
	want := []any{&s.u.hdr.targets, &s.u.mib.search, s.u.tab.Option(0), s.u.ops.tab.Option(0), &s.u.hdr.targets}
	for i, w := range want {
		s.press(key.NameF6, 0)
		s.frame()
		if !s.gtx.Focused(w) {
			t.Fatalf("F6 number %d is not where it should be", i+1)
		}
	}
	s.press(key.NameF6, key.ModShift)
	s.frame()
	if !s.gtx.Focused(s.u.ops.tab.Option(0)) {
		t.Fatal("Shift+F6 does not go back")
	}
}

// Tab goes round a dialog and never behind it, and the keyboard goes back where it was.
func TestADialogKeepsTheKeyboard(t *testing.T) {
	s := newShell(t, 1400)
	settings := &s.u.hdr.settings
	s.gtx.Execute(key.FocusCmd{Tag: settings})
	s.frame()
	if !s.gtx.Focused(settings) {
		t.Fatal("the button does not take the keyboard")
	}
	s.u.welcome.open = true
	s.frame()
	s.frame()
	if s.gtx.Focused(settings) {
		t.Fatal("what is behind the dialog still has the keyboard: Return would press it")
	}
	in := func() string {
		w := &s.u.welcome
		switch {
		case s.gtx.Focused(&w.report):
			return "report"
		case s.gtx.Focused(&w.ok):
			return "continue"
		case s.gtx.Focused(settings):
			return "behind"
		}
		return "close"
	}
	for _, want := range []string{"close", "report", "continue", "close", "report"} {
		s.press(key.NameTab, 0)
		s.frame()
		if got := in(); got != want {
			t.Fatalf("Tab went to %q, and not to %q", got, want)
		}
	}
	s.press(key.NameTab, key.ModShift)
	s.press(key.NameTab, key.ModShift)
	s.frame()
	if got := in(); got != "continue" {
		t.Fatalf("Shift+Tab went to %q", got)
	}
	s.u.welcome.open = false
	s.frame()
	s.frame()
	if !s.gtx.Focused(settings) {
		t.Fatal("the keyboard did not go back to the button")
	}
}

// Execute is Stop while an operation runs, and the keyboard was nowhere after it, then at
// the top of the window: it is kept where it was.
func TestTheKeyboardKeepsItsPlace(t *testing.T) {
	s := newShell(t, 1400)
	o := &s.u.ops
	let := make(chan struct{})
	s.app.hold = func(app.Operation, *app.OpRun) (app.Ran, error) {
		<-let
		return app.Ran{}, nil
	}
	o.oid[opGet].SetText("1.3.6.1.2.1.1.5.0")
	s.push(&o.run)
	s.frame()
	if !o.busy || s.gtx.Focused(&o.run) {
		t.Fatalf("running %v, and the keyboard is still on what is no longer there", o.busy)
	}
	s.press(key.NameTab, 0)
	s.frame()
	if !s.gtx.Focused(&o.bar.ask) {
		t.Error("Tab does not go on from where the keyboard was")
	}
	s.press(key.NameTab, key.ModShift)
	s.frame()
	if s.gtx.Focused(&s.u.hdr.targets) {
		t.Error("Shift+Tab goes to the top of the window")
	}
	close(let)
	s.settle("the end", func() bool { return !o.busy })

	// Somebody who sees nothing is where they were once it is back.
	let = make(chan struct{})
	s.push(&o.run)
	s.frame()
	close(let)
	s.settle("the end", func() bool { return !o.busy })
	s.frame()
	s.frame()
	if !s.gtx.Focused(&o.run) {
		t.Error("the button is back, and the keyboard is not on it")
	}
}

// What a list drops over is not gone to: the keyboard stays in the list, where the arrows
// go from tool to tool, and the tool opened is what has it next.
func TestTheListOfToolsKeepsTheKeyboard(t *testing.T) {
	s := newShell(t, 1400)
	s.ear.always = true
	s.press("5", key.ModShortcut)
	s.frame()
	l := &s.u.network.list
	s.gtx.Execute(key.FocusCmd{Tag: &l.find})
	s.frame()
	if !l.open {
		t.Fatal("the list is not open")
	}
	if at := s.listen().page.Focus; at.Role != a11y.Entry {
		t.Errorf("its field is a %v, %q", at.Role, at.Name)
	}
	s.press(key.NameDownArrow, 0)
	tool := s.listen().page.Focus
	if tool.Role != a11y.Button || tool.Name == "" || tool.About == "" {
		t.Errorf("Down is read as a %v, %q", tool.Role, tool.Name)
	}
	s.press(key.NameTab, 0)
	s.frame()
	if at := s.listen().page.Focus; at.Box.Min.Y > s.gtx.Dp(headerHeight) {
		t.Errorf("Tab goes behind the list, to a %v, %q", at.Role, at.Name)
	}
	s.gtx.Execute(key.FocusCmd{Tag: &l.find})
	s.frame()
	s.press(key.NameReturn, 0)
	s.frame()
	s.frame()
	if at := s.listen().page.Focus; l.open || at.Name != tool.Name {
		t.Errorf("%q opened, the keyboard is on a %v, %q", tool.Name, at.Role, at.Name)
	}
}
