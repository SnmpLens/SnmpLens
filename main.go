//go:build !js

package main

import (
	"io/fs"
	"log"
	"os"

	"SnmpLens/internal/app"
	"SnmpLens/internal/cli"
	"SnmpLens/internal/headless"
	"SnmpLens/internal/native"
	"SnmpLens/internal/windowpref"
)

func main() {
	// Gio's package initialisation sends the log to the debugger on Windows
	// whenever the process has no standard error, which a GUI program never
	// has: linked in, it moved the webview window's log, and --headless's
	// when its output was redirected. Where the log goes is decided here,
	// before anything is written, and cli.Run attaches a console as it did.
	log.SetOutput(os.Stderr)

	// The supervision with no window, and the help: before anything of the
	// desktop application exists.
	if handled, code := cli.Run(os.Args[1:]); handled {
		os.Exit(code)
	}
	opts := app.Options{
		MIBs:    mibs,
		Presets: presets,
		TrayPNG: iconPNG,
		TrayICO: iconICO,
	}
	// The window chosen in the settings, unless the arguments name one.
	chosen := cli.Native
	if dir, err := headless.DefaultDataDir(); err == nil && windowpref.Load(dir).Window == windowpref.WebView {
		chosen = cli.WebView
	}
	drawn := (cli.Window(os.Args[1:], chosen) == cli.Native || !withWebview) && !generatingBindings
	opts.Webview, opts.Window = withWebview, string(windowpref.WebView)
	if drawn {
		opts.Window = string(windowpref.Native)
	}
	var err error
	if drawn {
		var tr fs.FS
		if tr, err = fs.Sub(locales, "frontend/src/i18n"); err == nil {
			err = native.Run(opts, tr)
		}
	} else {
		err = runWebview(opts)
	}
	if err != nil {
		println("Error:", err.Error())
	}
}
