//go:build linux

package updater

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// host is a linuxHost answering from fixed facts, and failing the test when
// asked what the decision had no reason to ask.
type host struct {
	sandboxed, dpkg, rpm, readOnly bool
	pacman                         string
}

func (f host) linux(t *testing.T, exe string) linuxHost {
	return linuxHost{
		sandboxed: f.sandboxed,
		dpkgOwns:  func() bool { return f.dpkg },
		pacman: func(got string) string {
			if got != exe {
				t.Errorf("pacman asked about %q, not the executable %q", got, exe)
			}
			return f.pacman
		},
		rpm: func() bool { return f.rpm },
		writable: func(dir string) bool {
			if dir != filepath.Dir(exe) {
				t.Errorf("asked whether %q is writable, not the executable's directory", dir)
			}
			return !f.readOnly
		},
	}
}

func TestEachLinuxInstallIsSentToItsOwnFormat(t *testing.T) {
	cases := []struct {
		name string
		exe  string
		host host
		want route
	}{
		{"portable binary", "/home/u/Apps/SnmpLens", host{}, route{asset: linuxBinaryAsset, mode: applyReplace}},
		{"the .deb", packageInstallPath, host{dpkg: true}, route{asset: linuxDebAsset, mode: applyBrowser}},
		{"the .rpm", packageInstallPath, host{rpm: true}, route{asset: linuxRPMAsset, mode: applyBrowser}},
		// A portable copy on a Debian system is still a portable copy.
		{"portable binary beside the .deb", "/opt/SnmpLens", host{dpkg: true}, route{asset: linuxBinaryAsset, mode: applyReplace}},
		// Inside the sandbox the path is /app/bin, read-only, and whatever the
		// host's dpkg says is about the host.
		{"flatpak", "/app/bin/snmplens", host{sandboxed: true, dpkg: true, readOnly: true}, route{asset: linuxFlatpakAsset, mode: applyBrowser}},
		{"executable unknown", "", host{}, route{asset: linuxBinaryAsset, mode: applyReplace}},

		// The AUR's package puts the binary in /usr/bin, never /usr/local.
		{"the AUR's snmplens-bin", "/usr/bin/snmplens", host{readOnly: true, pacman: "snmplens-bin"},
			managedBy(managerPacman, "snmplens-bin", "")},
		// Run as root, /usr/bin is writable, and still pacman's.
		{"the AUR's, run as root", "/usr/bin/snmplens", host{pacman: "snmplens-bin"},
			managedBy(managerPacman, "snmplens-bin", "")},
		// The .deb repackaged for pacman (debtap): the path is the .deb's, and
		// pacman, not rpm, owns it.
		{"the .deb under pacman", packageInstallPath, host{readOnly: true, pacman: "snmplens", rpm: true},
			managedBy(managerPacman, "snmplens", "")},
		// An AUR package that installs to /opt with a link in /usr/bin: the
		// kernel gives the executable's real path, in /opt, which root owns.
		{"a package in /opt", "/opt/snmplens/SnmpLens", host{readOnly: true, pacman: "snmplens-bin"},
			managedBy(managerPacman, "snmplens-bin", "")},
		// /usr/local/bin with no package of ours on the system: not the .rpm,
		// which it was taken for on an Arch system.
		{"/usr/local/bin with no package", packageInstallPath, host{readOnly: true},
			managedBy("", "", "")},
		{"a package nothing names", "/usr/bin/snmplens", host{readOnly: true}, managedBy("", "", "")},
		{"under /usr, run as root", "/usr/bin/snmplens", host{}, managedBy("", "", "")},
		{"a directory the user cannot write", "/opt/SnmpLens/snmplens", host{readOnly: true}, managedBy("", "", "")},
		// /usr is a prefix of the path, not of the string.
		{"/usrlocal is not /usr", "/usrlocal/snmplens", host{}, route{asset: linuxBinaryAsset, mode: applyReplace}},
	}
	for _, c := range cases {
		if got := targetFor(c.exe, c.host.linux(t, c.exe)); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

// A copy in the home directory is decided without reading pacman's database.
func TestAPortableCopyDoesNotReadPacmansDatabase(t *testing.T) {
	h := host{}.linux(t, "/home/u/SnmpLens")
	h.pacman = func(string) string {
		t.Error("pacman's database read for a portable copy")
		return ""
	}
	targetFor("/home/u/SnmpLens", h)
}

func TestPacmanSaysWhichPackageOwnsTheExecutable(t *testing.T) {
	db := t.TempDir()
	write := func(pkg, files string) {
		t.Helper()
		dir := filepath.Join(db, pkg)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if files != "" {
			if err := os.WriteFile(filepath.Join(dir, "files"), []byte(files), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	write("snmplens-bin-1.11.0-1", "%FILES%\nusr/\nusr/bin/\nusr/bin/snmplens\nusr/share/applications/snmplens.desktop\n\n%BACKUP%\n")
	// A package that only MENTIONS the path, outside %FILES%.
	write("snmplens-docs-1.0-2", "%BACKUP%\nopt/snmplens/SnmpLens\n")
	// Another package of the system, which is not read at all.
	write("bash-5.2.037-1", "%FILES%\nopt/snmplens/SnmpLens\n")
	write("snmplens-git-r123.abc-1", "")

	for _, c := range []struct{ exe, want string }{
		{"/usr/bin/snmplens", "snmplens-bin"},
		{"/usr/bin/../bin/snmplens", "snmplens-bin"},
		{"/usr/share/applications", ""},
		{"/opt/snmplens/SnmpLens", ""},
		{"/home/u/snmplens", ""},
	} {
		if got := pacmanOwner(db, c.exe); got != c.want {
			t.Errorf("%s: owner %q, want %q", c.exe, got, c.want)
		}
	}
	if got := pacmanOwner(filepath.Join(db, "absent"), "/usr/bin/snmplens"); got != "" {
		t.Errorf("no pacman database: owner %q", got)
	}
}

func TestAPacmanPackagesNameIsItsDirectoryLessVersionAndRelease(t *testing.T) {
	for dir, want := range map[string]string{
		"snmplens-bin-1.11.0-1":   "snmplens-bin",
		"snmplens-1.11.0-2":       "snmplens",
		"snmplens-git-r12.ab3-1":  "snmplens-git",
		"snmplens-bin-1:1.11.0-1": "snmplens-bin",
		"odd":                     "odd",
	} {
		if got := pacmanName(dir); got != want {
			t.Errorf("%s: name %q, want %q", dir, got, want)
		}
	}
}

// An asset the updater asks for and the release does not carry is a failure
// that only shows on the first update after the release that dropped it: from a
// version already in users' hands, with nothing anyone can change on their side.
func TestEveryLinuxAssetTheUpdaterAsksForIsPublished(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	_, published, found := strings.Cut(string(body), "name: Create GitHub Release")
	if !found {
		t.Fatal("release.yml has no \"Create GitHub Release\" step -- the test cannot find what is published")
	}
	for _, asset := range []string{linuxBinaryAsset, linuxDebAsset, linuxRPMAsset, linuxFlatpakAsset} {
		if !strings.Contains(published, "artifacts/"+asset+"\n") {
			t.Errorf("the updater asks for %s, and release.yml does not publish it", asset)
		}
	}
}

// What target asks of the system, on a real directory: a portable copy in a
// directory of its own is writable, one root owns is not.
func TestTheWritableCheckWritesNothing(t *testing.T) {
	dir := t.TempDir()
	h := systemHost()
	if !h.writable(dir) {
		t.Errorf("%s: a directory of the user's own reads as not writable", dir)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("the check left %d files behind", len(entries))
	}
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere; the read-only case needs another user")
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if h.writable(dir) {
		t.Errorf("%s: a read-only directory reads as writable", dir)
	}
}
