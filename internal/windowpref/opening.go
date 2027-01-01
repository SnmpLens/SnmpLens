package windowpref

import (
	"os"
	"path/filepath"

	"SnmpLens/pkg/dirlock"
)

// The classic window needs something SnmpLens does not carry: on Windows, the
// WebView2 runtime. Without it, or with one that does not start, the webview's
// library ends the process — before the window exists, or half way through, and
// a GUI program has nowhere to say why. So which window opens is decided here,
// from what the computer has, and the native window, which needs nothing, says
// what happened to the other one.

// Instead is why the native window opened where the classic one was to.
type Instead string

const (
	// Missing is a computer without what the classic window is drawn by.
	Missing Instead = "missing"
	// Failed is a classic window that ended before it had drawn anything, the
	// last time it was opened.
	Failed Instead = "failed"
	// NotHandedOver is an installation 1.11 or earlier left, whose settings
	// only the classic window can read, and could not.
	NotHandedOver Instead = "notHandedOver"
)

// Start is what a start of the desktop application knows before it opens a
// window. The functions are asked only where the answer matters.
type Start struct {
	// Named is the window the command line names, "" for none.
	Named Window
	// Chosen is the one chosen in the settings.
	Chosen Window
	// Carried says this build has the classic window at all.
	Carried bool
	// Reader says a screen reader runs, which reads all of the classic window.
	Reader func() bool
	// Ready says the computer has what the classic window is drawn by.
	Ready func() bool
	// Failed says the classic window did not open the last time.
	Failed func() bool
	// Due says that what an earlier version kept is still to be handed over
	// (app.HandOverDue), and Kept that there is anything where it kept it.
	Due, Kept func() bool
}

// Opening is what to open.
type Opening struct {
	Window Window
	// HandOver opens the classic window hidden, for what it kept.
	HandOver bool
	// Instead is why the classic window is not the one opened, "" when it was
	// not wanted.
	Instead Instead
	// Reader says a screen reader runs, which is why the classic window opens or
	// what somebody who chose it would lose with it.
	Reader bool
}

// Decide says which window a start opens.
func Decide(s Start) Opening {
	if !s.Carried {
		return Opening{Window: Native}
	}
	wanted := s.Named
	if wanted == "" {
		wanted = s.Chosen
		if wanted != WebView && s.Reader() {
			wanted = WebView
		}
	}
	if wanted == WebView {
		switch {
		case s.Reader():
			// Not all of the other window is read: this one is opened whatever is
			// known of it, and asks to install what it needs in a system
			// dialog, which is read.
			return Opening{Window: WebView, Reader: true}
		case !s.Ready():
			return Opening{Window: Native, Instead: Missing}
		case s.Named == "" && s.Failed():
			return Opening{Window: Native, Instead: Failed}
		}
		return Opening{Window: WebView}
	}
	if !s.Due() {
		return Opening{Window: Native}
	}
	if s.Ready() && !s.Failed() {
		return Opening{Window: WebView, HandOver: true}
	}
	if !s.Kept() {
		// Used without a window, by --headless say: nothing to hand over.
		return Opening{Window: Native}
	}
	return Opening{Window: Native, Instead: NotHandedOver}
}

// Refused is what to open once the classic window said it would not open at
// all.
func (o Opening) Refused() Opening {
	if o.HandOver {
		return Opening{Window: Native, Instead: NotHandedOver}
	}
	return Opening{Window: Native, Instead: Missing}
}

// openingName is the file that is there while the classic window is opening,
// and openingLock the lock the process opening it holds. One that dies leaves
// the first and gives up the second.
const (
	openingName = "classic.opening"
	openingLock = "classic.lock"
)

// Open marks dir as opening the classic window. opened is to be called once the
// window has drawn its page, and may be called again. A directory that cannot
// be marked is one whose window is not watched, and opens all the same; so is
// one where SnmpLens has a window already, open or opening: this start is about
// to be sent to it, and ends without drawing one.
func Open(dir string) (opened func()) {
	if !dirlock.WaitFree(filepath.Join(dir, LockName), 0) {
		return func() {}
	}
	release, err := dirlock.LockFile(filepath.Join(dir, openingLock))
	if err != nil {
		return func() {}
	}
	mark := filepath.Join(dir, openingName)
	if err := os.WriteFile(mark, nil, 0o600); err != nil {
		release()
		return func() {}
	}
	return func() {
		// The file first: seen without the lock, it is a window that died.
		_ = os.Remove(mark)
		release()
	}
}

// DidNotOpen says whether the classic window ended while it was opening, the
// last time it was opened.
func DidNotOpen(dir string) bool {
	mark := filepath.Join(dir, openingName)
	marked := func() bool { _, err := os.Stat(mark); return err == nil }
	// Asked again once the lock is known to be free: the window may have opened
	// in between.
	return marked() && dirlock.WaitFree(filepath.Join(dir, openingLock), 0) && marked()
}

// TryAgain forgets that it did not open.
func TryAgain(dir string) error {
	err := os.Remove(filepath.Join(dir, openingName))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
