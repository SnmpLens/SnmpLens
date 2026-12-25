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

	if len(os.Args) > 1 && os.Args[1] == "server" {
		os.Exit(serve(os.Args[2:]))
	}

	// The supervision with no window, and the help: before anything of the
	// desktop application exists.
	if handled, code := cli.Run(os.Args[1:]); handled {
		os.Exit(code)
	}
	if err := open(); err != nil {
		println("Error:", err.Error())
	}
}

// open opens the desktop application's window and returns once it has exited,
// or says why it could not.
func open() error {
	opts := app.Options{
		MIBs:    mibs,
		Presets: presets,
		TrayPNG: iconPNG,
		TrayICO: iconICO,
	}
	var err error
	if opts.Server, err = joined(os.Args[1:]); err != nil {
		return err
	}
	tr, err := fs.Sub(locales, "frontend/src/i18n")
	if err != nil {
		return err // a broken build
	}
	// The window chosen in the settings, unless the arguments name one; the
	// classic one while a screen reader runs, since nothing reads the other
	// (internal/screenreader); and the native one wherever the classic one
	// would not open (internal/windowpref, Decide).
	dir, dirErr := headless.DefaultDataDir()
	if dirErr != nil {
		log.Printf("WARNING: no configuration directory: %v", dirErr)
	}
	o := decide(dir, dirErr == nil)
	opts.Webview, opts.WebviewReady = withWebview, webviewReady
	if o.Window == windowpref.WebView {
		opts.Window, opts.HandOver = string(windowpref.WebView), o.HandOver
		opened := func() {}
		if dirErr == nil && !generatingBindings {
			opened = windowpref.Open(dir)
		}
		started, err := runWebview(opts, tr, opened)
		if err == nil || started || generatingBindings {
			return err
		}
		// Refused before there was a window: nothing of the application ran.
		log.Printf("the classic window did not open: %v", err)
		opened()
		o, opts.HandOver = o.Refused(), false
	}
	if dirErr == nil {
		keep := windowpref.Settle
		if o.Instead == windowpref.NotHandedOver {
			keep = windowpref.Owe
		}
		if err := keep(dir); err != nil {
			log.Printf("WARNING: could not record the window chosen: %v", err)
		}
	}
	if o.Instead != "" {
		log.Printf("opening the native window instead of the classic one: %s", o.Instead)
	}
	opts.Window, opts.Instead = string(windowpref.Native), o.Instead
	return native.Run(opts, tr)
}

// decide says which window this start opens. known says whether there is a
// configuration directory to read a choice in.
func decide(dir string, known bool) windowpref.Opening {
	if generatingBindings {
		return windowpref.Opening{Window: windowpref.WebView}
	}
	s := windowpref.Start{
		Named:   cli.Window(os.Args[1:]),
		Chosen:  windowpref.Native,
		Carried: withWebview,
		Reader:  screenreader.Active,
		Ready:   webviewReady,
		Failed:  func() bool { return known && windowpref.DidNotOpen(dir) },
		Due:     func() bool { return known && app.HandOverDue(dir) },
		Kept:    webviewKept,
	}
	if known {
		s.Chosen = windowpref.Load(dir).Window
	}
	return windowpref.Decide(s)
}
