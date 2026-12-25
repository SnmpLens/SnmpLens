package main

import "embed"

// Everything the binary carries is embedded at the root and only there:
// //go:embed cannot reach above the directory of the file it sits in, and
// frontend/dist, mibs/, presets/ and build/ all sit here. The application
// itself is internal/app; its windows are internal/native, the default, and
// internal/webview, the classic one, opened when Settings > General chooses it
// (internal/windowpref) or as `SnmpLens webview`. What only the webview needs — the built
// interface, the GTK window's icon — is embedded in webview.go, which a build
// tagged nowebview leaves out with Wails, as the browser's (main_js.go) does; and
// what only a window needs in embeds_window.go, which the server alone
// (main_server.go) leaves out.

//go:embed mibs
var mibs embed.FS

// The example presets, extracted on FIRST RUN only — see ensureBundledPresets.
//
//go:embed presets
var presets embed.FS
