//go:build linux

package sysvc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The server for several people (internal/server) is a unit of its own, apart from the
// system service: that one is this computer's, driven by its own accounts, and both may
// run, each with its directory and its user.
const (
	serverUnit     = "snmplens-server.service"
	serverUnitPath = "/etc/systemd/system/" + serverUnit
	serverUser     = "snmplens-server"
	serverDir      = "/var/lib/snmplens-server"
)

// listens is what comes before where the server listens in its unit.
const listens = " --listen "

// ServerListens is where the server this computer runs as a service was installed to
// listen, "" when there is none.
func ServerListens() string {
	unit, _ := os.ReadFile(serverUnitPath)
	return listenOf(string(unit))
}

func listenOf(unit string) string {
	_, after, _ := strings.Cut(unit, listens)
	at, _, _ := strings.Cut(after, "\n")
	at = strings.ReplaceAll(at, "%%", "%")
	if was, err := strconv.Unquote(at); err == nil {
		return was
	}
	return at
}

// ServerDir is where the server this computer runs as a service keeps everything,
// "" when there is none.
func ServerDir() string {
	if _, err := os.Stat(serverUnitPath); err != nil {
		return ""
	}
	return serverDir
}

// serverEnvironment is where an administrator gives the server its variables, as those of its
// log: the unit is written again by each update.
const serverEnvironment = "/etc/snmplens/server.env"

// serverUnitFile is the server's unit.
func serverUnitFile(exe, listen string) string {
	return unit{about: "SnmpLens server", by: "server install",
		command: quoteExec(exe) + " server --data-dir " + serverDir + listens + strings.ReplaceAll(quoteExec(listen), "%", "%%"),
		user:    serverUser, state: serverUser,
		more: "ProtectClock=yes\nProtectHostname=yes\nProtectKernelLogs=yes\nProtectProc=invisible\nRemoveIPC=yes\nRestrictRealtime=yes\nRestrictSUIDSGID=yes\n" +
			"SystemCallFilter=@system-service\nSystemCallErrorNumber=EPERM\nUMask=0077\n" +
			"EnvironmentFile=-" + serverEnvironment + "\n"}.file()
}

// InstallServer installs the server as a service, or updates one that is installed, and
// starts it. It must run as root. credentials are the names of what systemd may give it,
// prepare fills the directory of a new one, the first account in it, and answers says whether
// it is well.
func InstallServer(exe, listen string, credentials []string, prepare func(dir string) error, answers func() error) error {
	if !IsElevated() {
		return errors.New("installing the server needs root: run it with sudo")
	}
	if !Supported() {
		return ErrServerByHand
	}
	if err := CheckLocation(exe); err != nil {
		return err
	}
	uid, gid, err := ensureUser(serverUser, serverDir)
	if err != nil {
		return err
	}
	// Only a new directory is written to, and it is root's until all is in it: one the
	// server has been running on belongs to its account, which could have left a link
	// for root to write through.
	err = os.Mkdir(serverDir, 0o700)
	if err == nil {
		if err = prepare(serverDir); err == nil {
			err = chownTree(serverDir, uid, gid)
		}
		if err != nil {
			return errors.Join(err, os.RemoveAll(serverDir))
		}
	} else if !errors.Is(err, fs.ErrExist) {
		return err
	}
	if err := makeProgramsDir(); err != nil {
		return err
	}
	if err := os.WriteFile(serverUnitPath, []byte(serverUnitFile(exe, listen)), 0o644); err != nil {
		return fmt.Errorf("write the unit: %w", err)
	}
	if err := passCredentials(credentials); err != nil {
		return err
	}
	for _, args := range [][]string{{"enable", serverUnit}, {"restart", serverUnit}} {
		if err := systemctl(args...); err != nil {
			return err
		}
	}
	return awaited(answers)
}

// awaited waits for the server to answer, or says that it does not.
func awaited(answers func() error) (err error) {
	for end := time.Now().Add(startTimeout); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if err = answers(); err == nil {
			return nil
		}
		if out, _ := exec.Command("systemctl", "is-failed", serverUnit).Output(); strings.TrimSpace(string(out)) == "failed" {
			break
		}
	}
	return fmt.Errorf("the server does not answer; see journalctl -u %s: %w", serverUnit, err)
}

// UninstallServer stops and removes the server's service. What it keeps, what systemd gives
// it and its account go only when purge is set.
func UninstallServer(purge bool, credentials []string) error {
	if !IsElevated() {
		return errors.New("removing the server needs root: run it with sudo")
	}
	if ServerDir() != "" {
		if err := systemctl("disable", "--now", serverUnit); err != nil {
			return err
		}
		if err := errors.Join(os.Remove(serverUnitPath), dropCredentials()); err != nil {
			return err
		}
		if err := systemctl("daemon-reload"); err != nil {
			return err
		}
	}
	if info, err := Query(); err != nil || !info.Installed {
		removeProgramsDir() // the service has it too
	}
	if !purge {
		return nil
	}
	if err := os.RemoveAll(serverDir); err != nil {
		return err
	}
	for _, name := range credentials {
		for _, name := range []string{name, name + setAside} {
			if err := os.Remove(filepath.Join(credstore, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	return removeUser(serverUser)
}
