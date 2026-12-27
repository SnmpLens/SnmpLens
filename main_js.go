package main

import (
	"log"
	"os"
	"syscall/js"

	"SnmpLens/internal/app"
	"SnmpLens/internal/demo"
	"SnmpLens/internal/native"
	"SnmpLens/internal/windowpref"
)

// main is SnmpLens in a browser (design/wasm-demo.md): the native window drawn
// in the page's canvas, over the application itself — its files in the page's
// memory, its database SQLite's own WebAssembly build, its devices simulated on
// Go's in-memory network — holding internal/demo's bench from the first frame.
func main() {
	log.SetOutput(os.Stderr)
	opts := app.Options{
		MIBs:    mibs,
		Presets: presets,
		Docs:    docs(),
		TrayPNG: iconPNG,
		TrayICO: iconICO,
		Window:  string(windowpref.Native),
		Started: started,
	}
	// It returns with what kept the window from opening, and never otherwise.
	println("Error:", native.Run(opts, sentences()).Error())
}

// started makes the demo's bench on the first visit, then says so to the
// page: what tools/nativedemo.mjs --check waits for before it looks, and
// whether the bench was made now or kept from a visit before.
func started(a *app.App, l *app.Lifecycle) {
	js.Global().Set("snmplensBenchMade", demo.Seed(a, l))
	js.Global().Set("snmplensStarted", true)
}
