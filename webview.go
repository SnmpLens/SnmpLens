//go:build !nowebview && !js

package main

import (
	"embed"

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

func runWebview(opts app.Options) error {
	return webview.Run(webview.Options{App: opts, Assets: assets, WindowIcon: iconWindow})
}
