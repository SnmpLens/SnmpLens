//go:build darwin

package updater

import (
	"os"
	"path/filepath"
	"strings"
)

// macAsset is offered via the browser: self-replacing an unsigned, un-notarized
// .app bundle triggers Gatekeeper quarantine, so we let the user install the
// signed disk image manually.
const macAsset = "SnmpLens-macos-universal.dmg"

// brewPrefixes are Homebrew's prefixes: Apple silicon's, then Intel's.
var brewPrefixes = []string{"/opt/homebrew", "/usr/local"}

// target leaves a copy Homebrew installed to Homebrew and sends every other to
// the disk image. Homebrew keeps what it installed in its Caskroom and moves
// the bundle itself into an Applications folder; replaced from the disk image,
// the bundle is no longer the version the Caskroom names, and `brew upgrade`
// then works from the wrong one.
func target() route {
	exe, err := os.Executable()
	if err != nil {
		exe = ""
	} else if real, rerr := filepath.EvalSymlinks(exe); rerr == nil {
		exe = real
	}
	appDirs := []string{"/Applications"}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		appDirs = append(appDirs, filepath.Join(home, "Applications"))
	}
	return targetFor(exe, appDirs, brewPrefixes)
}

func targetFor(exe string, appDirs, prefixes []string) route {
	if brewOwns(bundleOf(exe), appDirs, prefixes) {
		return managedBy(managerBrew, "", brewCommand)
	}
	return route{asset: macAsset, mode: applyBrowser}
}

// bundleOf is the .app bundle an executable runs from
// (<bundle>.app/Contents/MacOS/<exe>), or "".
func bundleOf(exe string) string {
	if exe == "" {
		return ""
	}
	macOS := filepath.Dir(exe)
	contents := filepath.Dir(macOS)
	bundle := filepath.Dir(contents)
	if filepath.Base(macOS) != "MacOS" || filepath.Base(contents) != "Contents" ||
		!strings.HasSuffix(strings.ToLower(bundle), ".app") {
		return ""
	}
	return bundle
}

// brewOwns reports whether Homebrew installed the bundle: its cask is in a
// Caskroom, and the bundle is where a cask puts it, an Applications folder. A
// copy run from Downloads on a machine that also has the cask is its own.
func brewOwns(bundle string, appDirs, prefixes []string) bool {
	if bundle == "" {
		return false
	}
	inApps := false
	for _, d := range appDirs {
		// The file system ignores case, and so does this.
		if d != "" && strings.EqualFold(filepath.Clean(filepath.Dir(bundle)), filepath.Clean(d)) {
			inApps = true
			break
		}
	}
	if !inApps {
		return false
	}
	for _, p := range prefixes {
		if dirExists(filepath.Join(p, "Caskroom", "snmplens")) {
			return true
		}
	}
	return false
}
