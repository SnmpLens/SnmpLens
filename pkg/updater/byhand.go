//go:build !js

package updater

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"SnmpLens/pkg/flatpak"
)

// byHand is the command that installs a package, "" when it was opened for them.
func byHand(path string) (string, error) {
	if strings.HasSuffix(path, ".dmg") {
		// As a browser would: the image shows what to do with it.
		return "", exec.Command("open", path).Run()
	}
	return installing(path, func(program string) bool {
		_, err := exec.LookPath(program)
		return err == nil
	}, flatpak.ForUser()), nil
}

// installing is the command for a package of Linux on a computer that has some programs. By
// its path, which is whole: apt takes anything else for the name of one it looks for.
func installing(path string, has func(string) bool, user bool) string {
	path = quoted(path)
	switch filepath.Ext(strings.Trim(path, "'")) {
	case ".deb":
		return "sudo apt install " + path
	case ".rpm":
		switch {
		case has("dnf"):
			return "sudo dnf install " + path
		case has("zypper"):
			return "sudo zypper install --allow-unsigned-rpm " + path
		}
		return "sudo rpm -U " + path
	case ".flatpak":
		if user {
			return "flatpak install --user " + path
		}
		return "flatpak install " + path
	}
	return ""
}

var plain = regexp.MustCompile(`^[A-Za-z0-9_./+,:@%-]+$`)

// quoted is a path as a shell reads it.
func quoted(path string) string {
	if plain.MatchString(path) {
		return path
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// Downloads is where a person looks for what they downloaded.
func Downloads() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return os.TempDir()
	}
	if runtime.GOOS == "linux" {
		// Its name is in their language. In a Flatpak, XDG_CONFIG_HOME is the sandbox's.
		if raw, err := os.ReadFile(filepath.Join(home, ".config", "user-dirs.dirs")); err == nil {
			if dir := downloadsIn(string(raw), home); dir != "" {
				if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
					return dir
				}
			}
		}
	}
	if dir := filepath.Join(home, "Downloads"); dirExists(dir) {
		return dir
	}
	return home
}

// downloadsIn reads it of what xdg-user-dirs writes.
func downloadsIn(raw, home string) string {
	for line := range strings.Lines(raw) {
		dir, ok := strings.CutPrefix(strings.TrimSpace(line), `XDG_DOWNLOAD_DIR="`)
		if !ok {
			continue
		}
		dir = strings.TrimSuffix(dir, `"`)
		if rest, ok := strings.CutPrefix(dir, "$HOME"); ok {
			return filepath.Join(home, rest)
		}
		if filepath.IsAbs(dir) {
			return dir
		}
	}
	return ""
}
