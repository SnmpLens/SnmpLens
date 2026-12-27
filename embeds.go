package main

import (
	"embed"
	"io/fs"
)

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

// sentences is the folder of locales whose files are the interface's in each language, or in
// English alone in the server's build, which has them for an agent (embeds_server.go).
func sentences() fs.FS {
	sub, err := fs.Sub(locales, "frontend/src/i18n")
	if err != nil {
		panic(err) // the path above is not one
	}
	return sub
}

// The site's pages, which are the documentation SnmpLens shows and its agent reads
// without a network (pkg/guide). A folder a language has what is translated into it.
//
//go:embed docs/*.html
//go:embed docs/de/*.html
//go:embed docs/es/*.html
//go:embed docs/fr/*.html
//go:embed docs/zh/*.html
var pages embed.FS

// docs are the pages by their names.
func docs() fs.FS {
	f, err := fs.Sub(pages, "docs")
	if err != nil {
		panic(err) // a broken build
	}
	return f
}
