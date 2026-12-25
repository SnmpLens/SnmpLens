//go:build bindings && !nowebview && !serveronly

package main

// generatingBindings says this is the build `wails build` and `wails dev`
// compile with the bindings tag and run, once, to write frontend/wailsjs: its
// Run writes them and returns, before any window. Only the webview's path
// reaches it, so this run takes that path whatever the settings choose.
const generatingBindings = true
