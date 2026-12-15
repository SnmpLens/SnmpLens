//go:build windows

package updater

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	windowsSetupAsset  = "SnmpLens-windows-amd64-setup.exe"
	windowsBinaryAsset = "SnmpLens-windows-amd64.exe"
)

// target picks the asset and apply strategy for Windows: nothing for a copy
// Scoop or Chocolatey installed, which they update; the NSIS installer for
// installed copies; an in-place self-replace for the portable executable.
//
// The installer is what updates an all-users copy safely: it stops the Windows
// service that runs the same executable, replaces it, and starts the service
// again. winget installs that same installer, and the installer keeps the
// uninstall entry winget reads, so a copy winget installed is updated by it
// like any other.
func target() route {
	dir := exeDir()
	installed := dir != "" && installedAt(dir, installLocations(), os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"))
	return targetFor(dir, installed, os.Getenv("ChocolateyInstall"),
		os.Getenv("SCOOP_GLOBAL"), filepath.Join(os.Getenv("ProgramData"), "scoop"))
}

// targetFor is target's decision for the directory of the running executable.
// The package managers come before the installer: a Chocolatey package may
// install SnmpLens BY running the installer, and the copy is then both.
func targetFor(dir string, installed bool, chocoRoot string, scoopGlobal ...string) route {
	if dir == "" {
		return route{asset: windowsBinaryAsset, mode: applyReplace}
	}
	if cmd, ok := scoopCommand(dir, scoopGlobal...); ok {
		return managedBy(managerScoop, "", cmd)
	}
	if chocoOwns(dir, installed, chocoRoot) {
		return managedBy(managerChoco, "", chocoCommand)
	}
	if installed {
		return route{asset: windowsSetupAsset, mode: applyInstaller}
	}
	return route{asset: windowsBinaryAsset, mode: applyReplace}
}

// exeDir is the directory of the running executable, links resolved, or "".
func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, rerr := filepath.EvalSymlinks(exe); rerr == nil {
		exe = real
	}
	return filepath.Dir(exe)
}

// scoopRecords are the two files Scoop writes beside an app's files in each
// version directory: scoop-manifest.json and scoop-install.json today,
// manifest.json and install.json before. Both of one pair, never one of each:
// a manifest.json alone is a name any program may use.
var scoopRecords = [][2]string{
	{"scoop-manifest.json", "scoop-install.json"},
	{"manifest.json", "install.json"},
}

// scoopCommand returns the command that updates the copy in dir, if Scoop
// installed it.
//
// Scoop keeps an app in <root>\apps\<app>\<version>, with <root>\apps\<app>\current
// a junction to the version in use; through either, the app's directory is
// the parent, and its name is what Scoop knows the app as. A root among
// scoopGlobal is a global install, which only `-g` updates. Nothing in the
// records is read: their presence decides, and what they say would not change
// the command.
func scoopCommand(dir string, scoopGlobal ...string) (string, bool) {
	found := false
	for _, pair := range scoopRecords {
		if fileExists(filepath.Join(dir, pair[0])) && fileExists(filepath.Join(dir, pair[1])) {
			found = true
			break
		}
	}
	if !found {
		return "", false
	}
	app := "snmplens"
	appDir := filepath.Dir(dir)
	if strings.EqualFold(filepath.Base(filepath.Dir(appDir)), "apps") && scoopAppName(filepath.Base(appDir)) {
		app = filepath.Base(appDir)
	}
	for _, root := range scoopGlobal {
		if root != "" && pathUnder(dir, root) {
			return "scoop update -g " + app, true
		}
	}
	return "scoop update " + app, true
}

// scoopAppName reports whether name reads as a Scoop app's name, as Scoop
// itself names them, so that the command shown is one a person can type.
func scoopAppName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_.", r)) {
			return false
		}
	}
	return true
}

// chocoOwns reports whether Chocolatey installed the copy in dir: a package of
// that name is installed (%ChocolateyInstall%\lib\snmplens), and the copy is
// either under Chocolatey's root — a portable package unpacks into its lib
// folder — or the installed copy, which a package installs by running the
// installer. A portable copy elsewhere on the same machine is its own.
func chocoOwns(dir string, installed bool, chocoRoot string) bool {
	if chocoRoot == "" || !dirExists(filepath.Join(chocoRoot, "lib", "snmplens")) {
		return false
	}
	return installed || pathUnder(dir, chocoRoot)
}

func fileExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

// installedAt reports whether the RUNNING executable is the NSIS-installed
// copy, from its directory, not merely that an install exists somewhere: a
// portable executable on a machine that also has an installed copy must
// replace itself, not launch the installer against the other copy — and an
// all-users installer, against the copy the service runs.
//
// A per-user and an all-users copy can both be registered, so the executable
// is installed when it lives under any registered location; with none
// registered, a copy under Program Files is taken for installed.
func installedAt(dir string, registered []string, programFiles ...string) bool {
	if len(registered) > 0 {
		for _, loc := range registered {
			if pathUnder(dir, loc) {
				return true
			}
		}
		return false
	}
	for _, pf := range programFiles {
		if pf != "" && pathUnder(dir, pf) {
			return true
		}
	}
	return false
}

// installLocations returns the install directories the NSIS installer recorded:
// the per-user one (HKCU) and the all-users one (HKLM), whichever exist. Both
// can. Both registry views are read: the installer is a 32-bit program, and
// until it said otherwise (SetRegView 64) it wrote the all-users entry where
// Windows redirects a 32-bit program — WOW6432Node — which this 64-bit process
// does not see by default.
func installLocations() []string {
	const uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\SnmpLens`
	var locs []string
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		for _, view := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
			k, err := registry.OpenKey(root, uninstallKey, registry.QUERY_VALUE|view)
			if err != nil {
				continue
			}
			if loc, _, err := k.GetStringValue("InstallLocation"); err == nil && loc != "" {
				locs = append(locs, loc)
			}
			k.Close()
		}
	}
	return locs
}
