//go:build darwin

package updater

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheBundleIsWhereTheExecutableRunsFrom(t *testing.T) {
	for exe, want := range map[string]string{
		"/Applications/SnmpLens.app/Contents/MacOS/SnmpLens": "/Applications/SnmpLens.app",
		"/Users/op/Downloads/SnmpLens.APP/Contents/MacOS/x":  "/Users/op/Downloads/SnmpLens.APP",
		"/usr/local/bin/snmplens":                            "",
		"/Applications/SnmpLens/Contents/MacOS/SnmpLens":     "",
		"": "",
	} {
		if got := bundleOf(exe); got != want {
			t.Errorf("%s: bundle %q, want %q", exe, got, want)
		}
	}
}

// A copy Homebrew installed is Homebrew's to update: replaced from the disk
// image, the bundle is no longer the version the Caskroom names. Only the
// bundle the cask put in an Applications folder is Homebrew's.
func TestACopyHomebrewInstalledIsLeftToHomebrew(t *testing.T) {
	root := t.TempDir()
	apps := filepath.Join(root, "Applications")
	userApps := filepath.Join(root, "Users", "op", "Applications")
	arm := filepath.Join(root, "opt", "homebrew")
	intel := filepath.Join(root, "usr", "local")
	if err := os.MkdirAll(filepath.Join(intel, "Caskroom", "snmplens", "1.11.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(arm, "Caskroom", "other"), 0o755); err != nil {
		t.Fatal(err)
	}
	exeIn := func(dir string) string { return filepath.Join(dir, "SnmpLens.app", "Contents", "MacOS", "SnmpLens") }
	appDirs := []string{apps, userApps}
	brew := managedBy(managerBrew, "", "brew upgrade --cask snmplens")
	dmg := route{asset: macAsset, mode: applyBrowser}

	for _, c := range []struct {
		name     string
		exe      string
		prefixes []string
		want     route
	}{
		{"the cask, Intel", exeIn(apps), []string{arm, intel}, brew},
		{"the cask, in the user's Applications", exeIn(userApps), []string{arm, intel}, brew},
		{"the cask, the folder spelt in another case", exeIn(strings.ToLower(apps)), []string{intel}, brew},
		{"a copy in Downloads beside the cask", exeIn(filepath.Join(root, "Users", "op", "Downloads")), []string{arm, intel}, dmg},
		{"no cask", exeIn(apps), []string{arm}, dmg},
		{"executable unknown", "", []string{arm, intel}, dmg},
	} {
		if got := targetFor(c.exe, appDirs, c.prefixes); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}
