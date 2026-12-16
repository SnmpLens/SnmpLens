// Package screenreader says whether a screen reader is running, before a
// window is chosen.
//
// The window SnmpLens draws itself is read by none: Gio gives its semantic
// tree to Android's accessibility alone (design/native-ui.md). The classic
// window's webview is read by every one of them, so a person who reads the
// screen that way is given the classic window whatever the choice says, unless
// the command line names one (main.go) — the native window's own welcome,
// which says where the classic one is, would be read to nobody.
package screenreader

// Active says whether a screen reader runs in this session. What cannot be
// asked answers false, and the window chosen opens.
func Active() bool { return active() }
