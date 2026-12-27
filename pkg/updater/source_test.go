//go:build linux

package updater

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// signedFolder is a release in a folder, signed by a key that is trusted for the test.
func signedFolder(t *testing.T, version string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	list := "version " + version + "\n"
	for name, content := range files {
		put(t, filepath.Join(dir, name), content)
		list += fmt.Sprintf("%x", sha256.Sum256([]byte(content))) + "  " + name + "\n"
	}
	key, raw, signature := signedManifest(t, list)
	withKeys(t, key)
	put(t, filepath.Join(dir, ListFile), string(raw))
	put(t, filepath.Join(dir, SignatureFile), string(signature))
	return dir
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func running(t *testing.T, version string) {
	t.Helper()
	was := Version
	t.Cleanup(func() { Version = was })
	Version = version
}

// A release is taken from wherever it is, by the same rules: newer than this one, with a
// package for this computer, and as it was signed.
func TestAReleaseOfAnotherSource(t *testing.T) {
	running(t, "v1.0.0")
	asset := plan().asset
	if plan().mode == applyManaged {
		t.Skip("a package manager owns the test")
	}
	dir := signedFolder(t, "v1.1.0", map[string]string{asset: "the program", NotesFile: "It is **new**."})
	s := NewService("SnmpLens", "SnmpLens")
	info, err := s.Check(FromServer, Folder(dir))
	if err != nil || !info.Available || info.From != FromServer || info.LatestVersion != "1.1.0" || info.ReleaseNotes != "It is **new**." || info.AssetURL != "" {
		t.Fatalf("%+v, %v", info, err)
	}
	var told []any
	s.SetHooks(Hooks{Emit: func(_ string, data ...any) { told = append(told, data...) }})
	to := t.TempDir()
	at, err := s.fetch(t.Context(), s.waiting(), to)
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(at); string(raw) != "the program" || len(told) == 0 || told[len(told)-1] != 100 {
		t.Errorf("%q, said %v", raw, told)
	}
	os.Remove(at)

	// What is not what was signed is neither kept nor installed.
	put(t, filepath.Join(dir, asset), "another program")
	if _, err := s.fetch(t.Context(), s.waiting(), to); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Errorf("%v", err)
	}
	if left, _ := os.ReadDir(to); len(left) != 0 {
		t.Errorf("%v is left", left)
	}
	// Nor another release than the one that was announced.
	other := signedFolder(t, "v1.0.5", map[string]string{asset: "an older program"})
	s.pending.src = Folder(other)
	if _, err := s.fetch(t.Context(), s.waiting(), to); err == nil || !strings.Contains(err.Error(), "replayed") {
		t.Errorf("%v", err)
	}

	none := signedFolder(t, "v1.1.0", map[string]string{"SnmpLens-plan9.tar": "x", NotesFile: "n"})
	put(t, filepath.Join(none, NotesFile), "something else")
	if info, err = s.Check(FromServer, Folder(none)); !errors.Is(err, ErrNoPackage) || !info.NoPackage || info.Available || info.LatestVersion != "1.1.0" || info.ReleaseNotes != "" {
		t.Errorf("no package: %+v, %v", info, err)
	}
	for _, version := range []string{"v1.0.0", "v0.9.0"} {
		if info, err := s.Check(FromServer, Folder(signedFolder(t, version, map[string]string{asset: "x"}))); err != nil || info.Available || info.NoPackage {
			t.Errorf("%s: %+v, %v", version, info, err)
		}
	}
}

// A package that takes somebody's rights is put where they look for it, under its version,
// with what they type.
func TestAPackageInstalledByHand(t *testing.T) {
	running(t, "v1.0.0")
	dir := signedFolder(t, "v1.1.0", map[string]string{linuxDebAsset: "a package"})
	s := NewService("SnmpLens", "SnmpLens")
	s.pending = &pending{src: Folder(dir), version: "v1.1.0", assetName: linuxDebAsset, mode: applyBrowser}
	to := filepath.Join(t.TempDir(), "Mes téléchargements")
	if err := os.Mkdir(to, 0o755); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second takes the place of the first
		got, err := s.Fetch(to)
		want := filepath.Join(to, "SnmpLens-v1.1.0-linux-amd64.deb")
		if err != nil || got.Path != want || got.Command != "sudo apt install '"+want+"'" {
			t.Fatalf("%+v, %v", got, err)
		}
		if raw, _ := os.ReadFile(want); string(raw) != "a package" {
			t.Errorf("%q", raw)
		}
	}
	if left, _ := os.ReadDir(to); len(left) != 1 {
		t.Errorf("%v", left)
	}
}

func TestTheCommandOfAPackage(t *testing.T) {
	has := func(names ...string) func(string) bool {
		return func(p string) bool { return strings.Contains(strings.Join(names, " "), p) }
	}
	for _, c := range []struct {
		path string
		has  func(string) bool
		user bool
		want string
	}{
		{"/d/a.deb", has(), false, "sudo apt install /d/a.deb"},
		{"/d/a.rpm", has("dnf"), false, "sudo dnf install /d/a.rpm"},
		{"/d/a.rpm", has("zypper"), false, "sudo zypper install --allow-unsigned-rpm /d/a.rpm"},
		{"/d/a.rpm", has(), false, "sudo rpm -U /d/a.rpm"},
		{"/d/a.flatpak", has(), true, "flatpak install --user /d/a.flatpak"},
		{"/d/a.flatpak", has(), false, "flatpak install /d/a.flatpak"},
		{"/d/l'été/a.deb", has(), false, `sudo apt install '/d/l'\''été/a.deb'`},
	} {
		if got := installing(c.path, c.has, c.user); got != c.want {
			t.Errorf("%s: %q, want %q", c.path, got, c.want)
		}
	}
}

func TestWhereDownloadsGo(t *testing.T) {
	for raw, want := range map[string]string{
		"# comment\nXDG_DESKTOP_DIR=\"$HOME/Bureau\"\nXDG_DOWNLOAD_DIR=\"$HOME/Téléchargements\"\n": "/home/bob/Téléchargements",
		"XDG_DOWNLOAD_DIR=\"/srv/down\"\n": "/srv/down",
		"XDG_DOWNLOAD_DIR=\"$HOME/\"\n":    "/home/bob",
		"XDG_DOWNLOAD_DIR=\"down\"\n":      "",
		"":                                 "",
	} {
		if got := downloadsIn(raw, "/home/bob"); got != want {
			t.Errorf("%q: %q, want %q", raw, got, want)
		}
	}
}
