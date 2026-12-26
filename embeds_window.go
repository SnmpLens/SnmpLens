//go:build !serveronly

package main

import "embed"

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
