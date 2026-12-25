//go:build !windows

package webview

import "github.com/wailsapp/wails/v2/pkg/options"

// Ready says whether this computer has what the window is drawn by. WebKit is
// linked into the executable's requirements on Linux and part of macOS: a copy
// that runs at all has it.
func Ready() bool { return true }

// Kept says whether a webview of SnmpLens's kept anything on this computer.
// Nobody asks where Ready is always true.
func Kept() bool { return true }

func platformOptions(*options.App, func(string) string) {}
