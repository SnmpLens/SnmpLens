//go:build !windows

package native

import gioapp "gioui.org/app"

// takeView keeps what a dialog needs of the window's handle: nothing, here.
func takeView(gioapp.ViewEvent) {}
