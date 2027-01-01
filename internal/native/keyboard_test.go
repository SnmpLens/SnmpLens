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

// A button that opens another page in the place of its own is gone with it: the keyboard goes
// on in the page that is there, and not from the top of the window. Somebody who sees
// nothing is told of it by being there at once.
func TestTheKeyboardGoesOnInThePageThatCame(t *testing.T) {
	for _, hears := range []bool{false, true} {
		s := maintained(t)
		s.ear.always, s.ear.never = hears, !hears
		s.u.tab.Selected = indexOf(tabEvents)
		s.frame()
		b := &s.u.maint.toAll
		s.gtx.Execute(key.FocusCmd{Tag: b})
		s.frame()
		s.push(b)
		s.frame()
		if s.gtx.Focused(b) || s.u.maint.all == nil {
			t.Fatal("the page did not open")
		}
		if !hears {
			s.press(key.NameTab, 0)
		}
		s.frame()
		s.frame()
		if !s.gtx.Focused(&s.u.maint.all.back) {
			t.Errorf("hearing %v, the keyboard is not at the start of the page", hears)
		}
	}
}

// A panel that drops under a button is next after it, and gives it the keyboard back.
func TestAPanelGivesTheKeyboardBack(t *testing.T) {
	for _, hears := range []bool{false, true} {
		s, p := openMap(t)
		s.ear.always, s.ear.never = hears, !hears
		b := &p.bar.opens[panelLook]
		s.push(b)
		s.frame()
		if !p.bar.pop.IsOpen() || !s.gtx.Focused(b) {
			t.Fatal("the panel did not open")
		}
		s.press(key.NameTab, 0)
		s.frame()
		if s.gtx.Focused(b) || s.gtx.Focused(&p.bar.opens[panelLook+1]) {
			t.Fatal("Tab does not go in the panel")
		}
		s.press(key.NameTab, key.ModShift)
		s.frame()
		if !s.gtx.Focused(b) {
			t.Error("Shift+Tab does not go back to the button")
		}
		s.press(key.NameTab, 0)
		s.frame()
		s.press(key.NameEscape, 0)
		for range 4 {
			s.frame()
		}
		if p.bar.pop.IsOpen() || hears && !s.gtx.Focused(b) {
			t.Error("it is closed, and the keyboard is not on its button")
		}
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
