//go:build linux

package updater

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"SnmpLens/pkg/flatpak"
)

const (
	linuxDebAsset     = "SnmpLens-linux-amd64.deb"
	linuxRPMAsset     = "SnmpLens-linux-amd64.rpm"
	linuxFlatpakAsset = "SnmpLens-linux-amd64.flatpak"
	linuxBinaryAsset  = "SnmpLens-linux-amd64"
	// packageInstallPath is where the .deb and the .rpm both install the
	// binary (see the release workflow). A copy running from there is
	// system-managed.
	packageInstallPath = "/usr/local/bin/snmplens"
	// dpkgRecord is the file list dpkg keeps for the installed package. The two
	// packages install the same path, so the path cannot say which one put it
	// there, and sending an rpm system to the .deb is a download that installs
	// nothing.
	dpkgRecord = "/var/lib/dpkg/info/snmplens.list"
	// pacmanLocal is pacman's database of installed packages: a directory
	// <name>-<pkgver>-<pkgrel> per package, each with a "files" list.
	pacmanLocal = "/var/lib/pacman/local"
)

// rpmDatabases are where rpm keeps its database: /var/lib/rpm, and
// /usr/lib/sysimage/rpm where Fedora and openSUSE moved it (/var/lib/rpm is
// then a link to it, or gone).
var rpmDatabases = []string{"/var/lib/rpm", "/usr/lib/sysimage/rpm"}

// linuxHost is what the decision asks of the system. Behind functions, so the
// decision is tested without a system, and asked lazily, so a copy in the home
// directory never reads pacman's database.
type linuxHost struct {
	sandboxed bool
	dpkgOwns  func() bool             // snmplens's .deb is installed
	pacman    func(exe string) string // the pacman package listing exe, or ""
	rpm       func() bool             // an rpm database exists
	writable  func(dir string) bool   // the user may create files in dir
}

// target self-replaces a portable binary, defers our own packages to the
// browser since replacing a system-managed file needs root (and a Flatpak's,
// since /app is read-only), and leaves a copy another package manager owns to
// that manager.
func target() route {
	exe, err := os.Executable()
	if err != nil {
		exe = ""
	}
	return targetFor(exe, systemHost())
}

// systemHost answers targetFor's questions from this system.
func systemHost() linuxHost {
	return linuxHost{
		sandboxed: flatpak.Sandboxed(),
		dpkgOwns: func() bool {
			_, err := os.Stat(dpkgRecord)
			return err == nil
		},
		pacman: func(exe string) string { return pacmanOwner(pacmanLocal, exe) },
		rpm: func() bool {
			for _, db := range rpmDatabases {
				if dirExists(db) {
					return true
				}
			}
			return false
		},
		// access(2) asks the kernel and creates nothing; a read-only file
		// system answers EROFS, which is the immutable /usr of Silverblue.
		writable: func(dir string) bool { return unix.Access(dir, unix.W_OK) == nil },
	}
}

// targetFor is target's decision. In this order:
//
//   - A Flatpak is sent to the release's bundle. Only SnmpLens's own bundle is a
//     Flatpak without a Channel: Flathub's build sets one (managed.go).
//   - The .deb, as before, first: on a Debian system dpkg's record says so.
//   - A copy a pacman package lists is that package's — the AUR's snmplens-bin
//     in /usr/bin, or the .deb repackaged at /usr/local/bin. Before the .rpm,
//     which /usr/local/bin used to be taken for on any system without dpkg.
//   - The .rpm only where rpm keeps a database.
//   - Anything else under /usr, or in a directory this user cannot write, is a
//     package's, or root's: replacing it fails, or, run as root, leaves the
//     package manager's record naming files that are no longer there.
//   - The rest is a portable copy, which replaces itself.
func targetFor(exe string, h linuxHost) route {
	if h.sandboxed {
		return route{asset: linuxFlatpakAsset, mode: applyBrowser}
	}
	if exe == "" {
		return route{asset: linuxBinaryAsset, mode: applyReplace}
	}
	dir := filepath.Dir(exe)
	system := pathUnder(exe, "/usr")
	if exe == packageInstallPath && h.dpkgOwns() {
		return route{asset: linuxDebAsset, mode: applyBrowser}
	}
	readOnly := !h.writable(dir)
	if system || readOnly {
		if pkg := h.pacman(exe); pkg != "" {
			return managedBy(managerPacman, pkg, "")
		}
	}
	if exe == packageInstallPath && h.rpm() {
		return route{asset: linuxRPMAsset, mode: applyBrowser}
	}
	if system || readOnly {
		return managedBy("", "", "")
	}
	return route{asset: linuxBinaryAsset, mode: applyReplace}
}

// pathUnder reports whether path is base or lies under it.
func pathUnder(path, base string) bool {
	path, base = filepath.Clean(path), filepath.Clean(base)
	return path == base || strings.HasPrefix(path, base+string(os.PathSeparator))
}

// pacmanOwner returns the name of the pacman package whose file list names
// exe, or "". Only packages whose name says snmplens are read: a full scan
// reads every file list of the system, tens of megabytes, and a package of
// SnmpLens under any other name still ends up managed, by the /usr rule, only
// without its name.
func pacmanOwner(localDB, exe string) string {
	entries, err := os.ReadDir(localDB)
	if err != nil {
		return ""
	}
	want := strings.TrimPrefix(filepath.Clean(exe), "/")
	for _, e := range entries {
		if !e.IsDir() || !strings.Contains(strings.ToLower(e.Name()), "snmplens") {
			continue
		}
		if pacmanLists(filepath.Join(localDB, e.Name(), "files"), want) {
			return pacmanName(e.Name())
		}
	}
	return ""
}

// pacmanLists reports whether a package's "files" list names path (relative,
// as pacman writes it) in its %FILES% section.
func pacmanLists(list, path string) bool {
	f, err := os.Open(list)
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	inFiles := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "%") && strings.HasSuffix(line, "%") {
			inFiles = line == "%FILES%"
			continue
		}
		if inFiles && line == path {
			return true
		}
	}
	return false
}

// pacmanName is the package name in a database directory's name,
// <name>-<pkgver>-<pkgrel>: neither pkgver nor pkgrel may hold a hyphen, so
// the name is everything before the last two.
func pacmanName(dir string) string {
	parts := strings.Split(dir, "-")
	if len(parts) < 3 {
		return dir
	}
	return strings.Join(parts[:len(parts)-2], "-")
}
