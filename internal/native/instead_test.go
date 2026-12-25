package native

import (
	"testing"

	"gioui.org/io/key"

	"SnmpLens/internal/windowpref"
)

// Opened in the classic window's place, this one says why and where what is
// missing is found, looks again when asked, and starts the other only once it
// would open.
func TestAMissingRuntimeIsSaidAndLookedForAgain(t *testing.T) {
	s := newShell(t, 1280)
	urls := s.opened()
	f := &s.app.fakeInterface
	f.noRuntime = true
	s.u.openInstead(windowpref.Missing, false)
	s.frame()
	s.wants("The classic window needs WebView2", "Get WebView2", "Try again", "Keep this window")
	s.push(&s.u.instead.left)
	if len(*urls) != 1 || (*urls)[0] != webview2Page {
		t.Errorf("Get WebView2 opened %q", *urls)
	}
	s.push(&s.u.instead.again)
	s.settle("the second look", func() bool { return s.u.instead.looked && !s.u.instead.busy })
	s.frame()
	s.wants("WebView2 is still not found on this computer.")
	if _, tried := f.answered(); tried != 0 {
		t.Fatal("the classic window was started without what it needs")
	}
	f.installRuntime()
	s.push(&s.u.instead.again)
	s.settle("the classic window", func() bool { _, tried := f.answered(); return tried == 1 })
}

func TestThisWindowIsKeptOnlyWhenAsked(t *testing.T) {
	s := newShell(t, 1280)
	f := &s.app.fakeInterface
	for _, why := range []windowpref.Instead{windowpref.Missing, windowpref.Failed, windowpref.NotHandedOver} {
		before, _ := f.answered()
		s.u.openInstead(why, why == windowpref.Failed)
		s.frame()
		s.press(key.NameEscape, 0)
		s.frame()
		if n, _ := f.answered(); s.u.instead.reason != "" || n != before {
			t.Fatalf("%s: Escape chose something, or closed nothing", why)
		}
		s.u.openInstead(why, why == windowpref.Failed)
		s.frame()
		s.push(&s.u.instead.keep)
		s.settle("the answer", func() bool { n, _ := f.answered(); return n == before+1 })
	}
}

// The classic window cannot be chosen where it would not open: a person who
// picked it was sent back to this one at every start.
func TestAWindowThatWouldNotOpenIsNotChosen(t *testing.T) {
	s := newShell(t, 1280)
	f := &s.app.fakeInterface
	f.noRuntime = true
	s.u.goClassic()
	s.frame()
	if w, _, restarts := f.state(); w != "" || restarts != 0 || s.u.instead.reason != windowpref.Missing {
		t.Errorf("chose %q, started %d times, said %q", w, restarts, s.u.instead.reason)
	}
}
