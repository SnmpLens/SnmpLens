// Package screenreader says whether a screen reader is running, before a
// window is chosen.
//
// The window SnmpLens draws itself is read on Linux and Windows so far, and its
// map and charts are not (internal/native/a11y, design/native-ui.md). The classic
// window's webview is read by every one of them, so a person who reads the
// screen that way is given the classic window whatever the choice says, unless
// the command line names one (main.go).
package screenreader

// Active says whether a screen reader runs in this session. What cannot be
// asked answers false, and the window chosen opens.
func Active() bool { return active() }
