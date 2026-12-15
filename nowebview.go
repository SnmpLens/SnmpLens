//go:build nowebview

package main

import "SnmpLens/internal/app"

// withWebview says this build was made without the webview: no Wails, no
// WebKit, no frontend/dist to build first. The window is the native one
// whatever the command line asks, which is what SnmpLens becomes once every
// page is drawn without the webview (design/native-ui.md); until then, the
// build that proves nothing else still needs it.
const withWebview = false

func runWebview(app.Options) error { panic("unreachable: built without the webview") }
