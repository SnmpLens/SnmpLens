//go:build nowebview

package main

import (
	"io/fs"

	"SnmpLens/internal/app"
)

// withWebview says this build was made without the webview: no Wails, no
// WebKit, no frontend/dist to build first. The window is the native one
// whatever the command line or the settings ask, which is what SnmpLens
// becomes once the classic window is removed (design/native-ui.md); until
// then, the build that proves nothing else still needs it.
const withWebview = false

func webviewReady() bool { return false }
func webviewKept() bool  { return false }

func runWebview(app.Options, fs.FS, func()) (bool, error) {
	panic("unreachable: built without the webview")
}
