package webview

import (
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/go-webview2/webviewloader"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

// minimumRuntime is the oldest WebView2 runtime Wails opens a window with
// (its internal/wv2installer), held to it by TestTheOldestRuntimeIsWailss.
const minimumRuntime = "94.0.992.31"

// Ready says whether this computer has the WebView2 runtime the window is
// drawn by. Wails asks the same of the same loader when it starts, and where
// the answer is no offers to download the runtime and ends the process when
// that fails: on a computer with no Internet access, SnmpLens closed at once
// without a word.
func Ready() bool {
	v, err := webviewloader.GetAvailableCoreWebView2BrowserVersionString("")
	if err != nil {
		log.Printf("WARNING: looking for the WebView2 runtime: %v", err)
		return false
	}
	if v == "" {
		return false
	}
	order, err := webviewloader.CompareBrowserVersions(v, minimumRuntime)
	return err == nil && order >= 0
}

// Kept says whether a webview of SnmpLens's kept anything on this computer:
// WebView2 keeps what a page stores in a folder named after the executable, and
// a copy may have been renamed.
func Kept() bool {
	dir := os.Getenv("AppData")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return true // not known: a person is asked rather than told nothing was there
	}
	own := "snmplens"
	if exe, err := os.Executable(); err == nil {
		own = strings.ToLower(filepath.Base(exe))
	}
	for _, e := range entries {
		name := strings.ToLower(e.Name())
		if !strings.HasSuffix(name, ".exe") || name != own && !strings.Contains(name, "snmplens") {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, e.Name(), "EBWebView")); err == nil {
			return true
		}
	}
	return false
}

// platformOptions has Wails say in the application's language what it asks when
// the runtime is missing. Only a start with a screen reader gets there
// (windowpref.Decide), and a system dialog is what the reader reads.
//
// Given nothing else: with Windows options at all, those left at zero replace
// Wails's defaults, the zoom by Ctrl and the wheel among them.
func platformOptions(o *options.App, t func(string) string) {
	if Ready() {
		return
	}
	m := windows.DefaultMessages()
	m.InstallationRequired = t("native.classic.readerInstall")
	m.UpdateRequired = m.InstallationRequired
	m.MissingRequirements = "SnmpLens"
	m.FailedToInstall = t("native.classic.readerFailed")
	o.Windows = &windows.Options{Messages: m, IsZoomControlEnabled: true}
}
