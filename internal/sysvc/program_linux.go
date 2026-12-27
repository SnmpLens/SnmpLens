//go:build linux

package sysvc

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"

	"SnmpLens/pkg/dirlock"
	"SnmpLens/pkg/updater"
)

// The program the server runs from, which an update replaces the way it came and puts back
// when what follows does not go well (internal/cli, serverupdate.go).

// UpdateDir is where the program before is kept, and the new one until it is in its place.
// It is root's: what is in it is run by the server's account, or installed by root.
const UpdateDir = "/var/lib/snmplens-server-update"

const (
	beforeFile    = "before.json"
	beforeProgram = "snmplens.before"
)

// ServerProgram is what the server this computer runs as a service is run from.
func ServerProgram() string {
	unit, _ := os.ReadFile(serverUnitPath)
	return programOf(string(unit))
}

func programOf(unit string) string {
	_, after, _ := strings.Cut(unit, "\nExecStart=")
	exe, _, _ := strings.Cut(after, " server --data-dir ")
	if was, err := strconv.Unquote(exe); err == nil {
		return was
	}
	return exe
}

// Owner is the package a program came in, by the manager that knows it: "" for one that was
// put there by hand.
type Owner struct{ Manager, Package string }

// OwnerOf asks each package manager whose a file is. The updater's own way (pkg/updater,
// managed.go) is made for a window that must ask nobody, and takes what is not dpkg's for
// rpm's.
func OwnerOf(path string) Owner {
	for _, m := range []struct {
		manager string
		args    []string
		name    func(said string) string
	}{
		{"dpkg", []string{"dpkg-query", "-S", path}, func(s string) string { name, _, _ := strings.Cut(s, ":"); return name }},
		{"rpm", []string{"rpm", "-qf", "--queryformat", "%{NAME}\n", path}, func(s string) string { return s }},
		{"pacman", []string{"pacman", "-Qoq", path}, func(s string) string { return s }},
	} {
		c := exec.Command(m.args[0], m.args[1:]...)
		c.Env = append(os.Environ(), "LC_ALL=C")
		out, err := c.Output()
		first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
		if name := m.name(first); err == nil && name != "" {
			return Owner{m.manager, name}
		}
	}
	return Owner{}
}

// ServerAlone says that a program was built to be the server and nothing else.
func ServerAlone(path string) bool {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(info.Settings, func(s debug.BuildSetting) bool {
		return s.Key == "-tags" && slices.Contains(strings.Split(s.Value, ","), "serveronly")
	})
}

// VersionOf asks a program its version, "" when it does not say.
func VersionOf(path string) string {
	out, err := exec.Command(path, "version").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Before is the program an update took the place of, and what the database went through by then.
type Before struct {
	Version string         `json:"version"`
	Program string         `json:"program"`
	Steps   map[string]int `json:"steps"`
}

// BeginUpdate makes UpdateDir, for one update at a time.
func BeginUpdate() (done func(), err error) {
	if !IsElevated() {
		return nil, errors.New("updating the server needs root: run it with sudo")
	}
	if err := os.MkdirAll(UpdateDir, 0o700); err != nil {
		return nil, err
	}
	if err := CheckLocation(UpdateDir); err != nil {
		return nil, err
	}
	release, err := dirlock.Lock(UpdateDir)
	if err != nil {
		return nil, fmt.Errorf("another update is under way: %w", err)
	}
	return release, nil
}

// KeepBefore keeps the program there is, for GoBack.
func KeepBefore(b Before) error {
	if err := writeProgram(filepath.Join(UpdateDir, beforeProgram), b.Program); err != nil {
		return fmt.Errorf("the program there is cannot be kept: %w", err)
	}
	raw, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	return updater.WriteWhole(filepath.Join(UpdateDir, beforeFile), bytes.NewReader(raw))
}

// ErrNothingBefore is a server that was not updated by this command, or went back already.
var ErrNothingBefore = errors.New("no version before this one is kept here")

// KeptBefore is the program there was before the last update.
func KeptBefore() (b Before, err error) {
	raw, err := os.ReadFile(filepath.Join(UpdateDir, beforeFile))
	if errors.Is(err, fs.ErrNotExist) {
		return b, ErrNothingBefore
	}
	if err != nil {
		return b, err
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		return b, fmt.Errorf("%s: %w", filepath.Join(UpdateDir, beforeFile), err)
	}
	return b, nil
}

// PutBack has the program there was before be the server's again. A package manager goes on
// saying that the other is installed, until the next update.
func PutBack(b Before) error {
	if err := writeProgram(b.Program, filepath.Join(UpdateDir, beforeProgram)); err != nil {
		return err
	}
	return errors.Join(os.Remove(filepath.Join(UpdateDir, beforeFile)), os.Remove(filepath.Join(UpdateDir, beforeProgram)))
}

// PutProgram installs a package of a release, a file of UpdateDir, in the place of exe: by the
// manager exe came by, or as a file.
func PutProgram(exe string, by Owner, file string) error {
	var c *exec.Cmd
	switch by.Manager {
	case "dpkg":
		c = exec.Command("dpkg", "--install", file)
		c.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive", "LC_ALL=C")
	case "rpm":
		// After an update that was gone back from, rpm has that version as installed, and would
		// refuse it, or one between the two.
		c = exec.Command("rpm", "--upgrade", "--replacepkgs", "--oldpackage", file)
	default:
		if name, ok := strings.CutSuffix(file, ".tar.gz"); ok {
			if err := unpackProgram(file, name); err != nil {
				return err
			}
			defer os.Remove(name)
			file = name
		}
		return writeProgram(exe, file)
	}
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", c.Args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}

// unpackProgram writes the one file of an archive.
func unpackProgram(archive, to string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	zipped, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	all := tar.NewReader(zipped)
	if h, err := all.Next(); err != nil || h.Typeflag != tar.TypeReg {
		return errors.Join(fmt.Errorf("%s holds no program", archive), err)
	}
	return updater.WriteWhole(to, all)
}

// writeProgram writes a program whole, beside the one it takes the place of: it is then on the
// same disk, and has what the system lets run from there (SELinux).
func writeProgram(to, from string) error {
	f, err := os.Open(from)
	if err != nil {
		return err
	}
	defer f.Close()
	return errors.Join(updater.WriteWhole(to, f), os.Chmod(to, 0o755))
}

// StopServer and StartServer are the service's.
func StopServer() error { return systemctl("stop", serverUnit) }

func StartServer() error { return systemctl("start", serverUnit) }

// restarts is how many times systemd started the server again by itself.
func restarts() int {
	out, _ := exec.Command("systemctl", "show", "--property", "NRestarts", "--value", serverUnit).Output()
	n, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return n
}
