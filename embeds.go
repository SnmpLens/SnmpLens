package main

import "embed"

// Everything the binary carries is embedded at the root and only there:
// //go:embed cannot reach above the directory of the file it sits in, and
// frontend/dist, mibs/, presets/ and build/ all sit here. The application
// itself is internal/app; its windows are internal/native, the default, and
// internal/webview, the classic one, opened when Settings > General chooses it
// (internal/windowpref) or as `SnmpLens webview`. What only the webview needs — the built
// interface, the GTK window's icon — is embedded in webview.go, which a build
// tagged nowebview leaves out with Wails, as the browser's (main_js.go) does.

//go:embed mibs
var mibs embed.FS

// The example presets, extracted on FIRST RUN only — see ensureBundledPresets.
//
//go:embed presets
var presets embed.FS

// Tray artwork. Windows needs an .ico; the other desktops want a .png. Both
// are a couple of kilobytes, so embedding both beats a build-tagged file.
//
//go:embed build/appicon.png
var iconPNG []byte

//go:embed build/windows/icon.ico
var iconICO []byte

// The interface's translations, which the webview bundles and the native
// window reads from here: one set of files for both windows.
//
//go:embed frontend/src/i18n/*.json
var locales embed.FS
