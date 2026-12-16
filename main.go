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
	"SnmpLens/internal/screenreader"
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
	// The window chosen in the settings, unless the arguments name one; the
	// classic one while a screen reader runs, since nothing reads the other
	// (internal/screenreader).
	dir, dirErr := headless.DefaultDataDir()
	chosen := cli.Native
	if dirErr == nil && windowpref.Load(dir).Window == windowpref.WebView {
		chosen = cli.WebView
	}
	if withWebview && chosen == cli.Native && screenreader.Active() {
		log.Print("a screen reader is running: opening the classic window, which it reads")
		chosen = cli.WebView
	}
	drawn := (cli.Window(os.Args[1:], chosen) == cli.Native || !withWebview) && !generatingBindings
	// An installation 1.11 or earlier used opens the classic window once,
	// hidden, for what it kept in localStorage to reach Go, and the native
	// window after (app.HandOverDue).
	if drawn && withWebview && dirErr == nil && app.HandOverDue(dir) {
		log.Print("handing what the classic window kept over before the native window opens")
		drawn, opts.HandOver = false, true
	} else if drawn && dirErr == nil {
		if err := windowpref.Settle(dir); err != nil {
			log.Printf("WARNING: could not record the window chosen: %v", err)
		}
	}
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
