// Package tray puts SnmpLens in the system notification area so it can keep
// polling and listening for traps with no window open.
//
// Everything here is deliberately fail-soft. A tray is not guaranteed to exist:
// a bare Linux session may run no StatusNotifierItem host at all, and a locked
// down desktop can refuse the registration. So Start reports whether an icon
// actually appeared, and the caller uses that answer to decide whether closing
// the window is allowed to merely hide it. Getting this wrong produces the
// worst possible outcome — an application the user cannot quit — so the
// failure path is the one designed first.
package tray

import "fmt"

// Options describes the menu to build. Every callback is optional.
type Options struct {
	// Icon is the image bytes: an .ico on Windows, a .png elsewhere.
	Icon []byte
	// Tooltip is the hover text on the icon itself.
	Tooltip string
	// Labels are the menu entries, in English. The renderer replaces them
	// once svelte-i18n knows the user's locale — Go has no translations of
	// its own and inventing a second catalogue would guarantee drift.
	Labels Labels
	// OnShow restores the main window.
	OnShow func()
	// OnQuit really exits, as opposed to hiding.
	OnQuit func()
}

// Labels are the tray menu strings.
type Labels struct {
	Show   string
	Quit   string
	Status string
}

// DefaultLabels are the English fallbacks used until the renderer reports a
// locale.
func DefaultLabels() Labels {
	return Labels{Show: "Open SnmpLens", Quit: "Quit", Status: "Idle"}
}

// StatusLine renders the read-out shown in the menu.
func StatusLine(monitors int, trapsOn bool) string {
	traps := "off"
	if trapsOn {
		traps = "on"
	}
	return fmt.Sprintf("Monitors: %d · Traps: %s", monitors, traps)
}
