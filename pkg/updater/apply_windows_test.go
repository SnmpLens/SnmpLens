//go:build windows

package updater

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// mkfiles creates dir and the named files in it.
func mkfiles(t *testing.T, dir string, names ...string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A copy Scoop installed is Scoop's to update: replaced in place, it runs the
// new version while Scoop's version directory and records name the old one,
// and Scoop's next update works from that.
func TestACopyScoopInstalledIsLeftToScoop(t *testing.T) {
	root := t.TempDir()
	user := filepath.Join(root, "Users", "op", "scoop")
	global := filepath.Join(root, "ProgramData", "scoop")
	exe := "SnmpLens.exe"

	cases := []struct {
		name string
		dir  string
		want string // "" for not Scoop's
	}{
		// What current Scoop writes (measured on windows-latest).
		{"scoop-manifest.json and scoop-install.json",
			mkfiles(t, filepath.Join(user, "apps", "snmplens", "1.11.0"), exe, "scoop-manifest.json", "scoop-install.json"),
			"scoop update snmplens"},
		// What earlier Scoop wrote.
		{"manifest.json and install.json",
			mkfiles(t, filepath.Join(user, "apps", "snmplens", "1.10.0"), exe, "manifest.json", "install.json"),
			"scoop update snmplens"},
		{"through current",
			mkfiles(t, filepath.Join(user, "apps", "snmplens", "current"), exe, "scoop-manifest.json", "scoop-install.json"),
			"scoop update snmplens"},
		{"an app installed under another name",
			mkfiles(t, filepath.Join(user, "apps", "snmplens-nightly", "1.12.0"), exe, "scoop-manifest.json", "scoop-install.json"),
			"scoop update snmplens-nightly"},
		{"a global install",
			mkfiles(t, filepath.Join(global, "apps", "snmplens", "1.11.0"), exe, "scoop-manifest.json", "scoop-install.json"),
			"scoop update -g snmplens"},
		// Outside Scoop's layout, the name is the manifest's own.
		{"records outside apps",
			mkfiles(t, filepath.Join(root, "Tools", "SnmpLens"), exe, "scoop-manifest.json", "scoop-install.json"),
			"scoop update snmplens"},

		{"one of each pair",
			mkfiles(t, filepath.Join(root, "mixed"), exe, "scoop-manifest.json", "install.json"), ""},
		{"a manifest.json alone",
			mkfiles(t, filepath.Join(root, "manifest-only"), exe, "manifest.json"), ""},
		{"a portable copy", mkfiles(t, filepath.Join(root, "Users", "op", "Downloads"), exe), ""},
	}
	// A directory that happens to bear a record's name is not the record.
	dirs := mkfiles(t, filepath.Join(root, "dirs"), exe)
	for _, n := range []string{"manifest.json", "install.json"} {
		if err := os.Mkdir(filepath.Join(dirs, n), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cases = append(cases, struct {
		name string
		dir  string
		want string
	}{"directories named like the records", dirs, ""})

	for _, c := range cases {
		// The global root as the environment may spell it: Windows paths
		// ignore case.
		got, ok := scoopCommand(c.dir, "", strings.ToUpper(global))
		if ok != (c.want != "") || got != c.want {
			t.Errorf("%s: got (%q, %v), want %q", c.name, got, ok, c.want)
		}
	}
}

// Scoop's current is a junction to the version in use; the records are found
// through it, and the app's name is the same either way.
func TestScoopIsFoundThroughItsJunction(t *testing.T) {
	app := filepath.Join(t.TempDir(), "scoop", "apps", "snmplens")
	version := mkfiles(t, filepath.Join(app, "1.11.0"), "SnmpLens.exe", "scoop-manifest.json", "scoop-install.json")
	current := filepath.Join(app, "current")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", current, version).CombinedOutput(); err != nil {
		t.Skipf("cannot make a junction here: %v %s", err, out)
	}
	if got, ok := scoopCommand(current); !ok || got != "scoop update snmplens" {
		t.Errorf("through the junction: (%q, %v)", got, ok)
	}
	if real, err := filepath.EvalSymlinks(filepath.Join(current, "SnmpLens.exe")); err == nil {
		if got, ok := scoopCommand(filepath.Dir(real)); !ok || got != "scoop update snmplens" {
			t.Errorf("resolved to %s: (%q, %v)", real, got, ok)
		}
	}
}

// Chocolatey owns a copy when its package is installed AND the copy is the
// package's: unpacked under Chocolatey's root, or the installed copy a package
// put there by running the installer. A portable copy elsewhere is its own.
func TestACopyChocolateyInstalledIsLeftToChocolatey(t *testing.T) {
	root := t.TempDir()
	choco := filepath.Join(root, "ProgramData", "chocolatey")
	tools := mkfiles(t, filepath.Join(choco, "lib", "snmplens", "tools"), "SnmpLens.exe")
	elsewhere := filepath.Join(root, "Users", "op", "Downloads")
	installedDir := filepath.Join(root, "Program Files", "SnmpLens")

	for _, c := range []struct {
		name      string
		dir       string
		installed bool
		root      string
		want      bool
	}{
		{"a portable package", tools, false, choco, true},
		{"the installed copy, installed by a package", installedDir, true, choco, true},
		{"a portable copy beside the package", elsewhere, false, choco, false},
		{"no ChocolateyInstall", tools, true, "", false},
		{"no snmplens package", installedDir, true, filepath.Join(root, "other"), false},
	} {
		if got := chocoOwns(c.dir, c.installed, c.root); got != c.want {
			t.Errorf("%s: owned = %v", c.name, got)
		}
	}
}

func TestEachWindowsInstallIsUpdatedByWhatInstalledIt(t *testing.T) {
	root := t.TempDir()
	choco := filepath.Join(root, "chocolatey")
	mkfiles(t, filepath.Join(choco, "lib", "snmplens"))
	scoop := mkfiles(t, filepath.Join(root, "scoop", "apps", "snmplens", "1.11.0"), "scoop-manifest.json", "scoop-install.json")
	installedDir := filepath.Join(root, "Program Files", "SnmpLens")
	portable := filepath.Join(root, "Downloads")

	for _, c := range []struct {
		name      string
		dir       string
		installed bool
		choco     string
		want      route
	}{
		{"scoop", scoop, false, "", managedBy(managerScoop, "", "scoop update snmplens")},
		{"chocolatey, through the installer", installedDir, true, choco, managedBy(managerChoco, "", chocoCommand)},
		// winget runs the same installer, which keeps the entry winget reads.
		{"the installer", installedDir, true, "", route{asset: windowsSetupAsset, mode: applyInstaller}},
		{"the portable executable", portable, false, choco, route{asset: windowsBinaryAsset, mode: applyReplace}},
		{"executable unknown", "", false, choco, route{asset: windowsBinaryAsset, mode: applyReplace}},
	} {
		if got := targetFor(c.dir, c.installed, c.choco); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}
