//go:build !nowebview && !js && !serveronly

package main

import (
	"embed"
	"io/fs"

	"SnmpLens/internal/app"
	"SnmpLens/internal/webview"
)

// withWebview says this build carries the webview window, the classic one.
const withWebview = true

//go:embed all:frontend/dist
var assets embed.FS

// The Linux window's icon: square, and small enough for X11 to carry
// (internal/webview/run.go says why the tray's is not).
//
//go:embed build/linux/snmplens.png
var iconWindow []byte

// webviewReady says whether this computer has what the window is drawn by, and
// webviewKept whether one kept anything here before.
func webviewReady() bool { return webview.Ready() }
func webviewKept() bool  { return webview.Kept() }

// runWebview runs the application in the classic window; started is false when
// that window never opened. opened is called once it has drawn its page.
func runWebview(opts app.Options, tr fs.FS, opened func()) (started bool, err error) {
	return webview.Run(webview.Options{App: opts, Assets: assets, WindowIcon: iconWindow, Locales: tr, Opened: opened})
}
