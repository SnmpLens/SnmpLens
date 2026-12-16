// Package cli is every way of starting the executable other than the desktop
// application. One binary rather than several, because they must always be the
// same version: the supervision reads what the window wrote.
//
//	SnmpLens                          the desktop application, in the window chosen
//	SnmpLens ui | webview             the desktop application, in that window this once
//	SnmpLens --headless [--data-dir DIR]
//	                                  the supervision alone, in the foreground
//	SnmpLens service <command>        the system service, and managing it
package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"SnmpLens/internal/headless"
	"SnmpLens/internal/sysvc"
	"SnmpLens/internal/windowpref"
	"SnmpLens/pkg/dirlock"
	"SnmpLens/pkg/updater"
)

const usageText = `SnmpLens %s

Usage:
  SnmpLens                           open the application, in the interface
                                     chosen in Settings > General: the one
                                     SnmpLens draws itself unless the classic
                                     one was chosen
  SnmpLens ui                        open it in the interface SnmpLens draws
                                     itself, this once
  SnmpLens webview                   open it in the classic interface, drawn
                                     in a webview, this once
  SnmpLens --headless [--data-dir DIR]
                                     supervise with no window, in the
                                     foreground, until interrupted (for a
                                     terminal, systemd or launchd): poll the
                                     monitoring sessions, evaluate their
                                     thresholds, receive traps and send the
                                     notifications. DIR defaults to the
                                     desktop application's own directory,
                                     whose service.json says whether the trap
                                     listener starts and the sessions resume.
  SnmpLens service status            show the system service's state
  SnmpLens service install [--bundle FILE --db FILE] [--operator SID | --operator-self]
                                     install it, or update it, and start it;
                                     without a bundle it starts empty, on the
                                     defaults, until a window hands it a
                                     configuration
  SnmpLens service allow --operator SID
                                     let an account drive it from its window
  SnmpLens service uninstall [--export DIR] [--purge]
                                     remove it; --export first writes its
                                     history and credentials into DIR
  SnmpLens service start | stop      start or stop it

The service is normally installed from Settings > Background, which prepares
what to hand over and asks for administrator rights itself. Once it runs, the
window of an allowed account drives it: its sessions, its journal, its
notifications.
`

// Run handles args when they are not the desktop application's. handled is
// false when the desktop application should start, in the window Window
// names.
func Run(args []string) (handled bool, code int) {
	// Started by the service manager: nothing else applies.
	if sysvc.IsService() {
		if err := sysvc.Run(updater.Version); err != nil {
			return true, 1
		}
		return true, 0
	}
	if len(args) == 0 {
		return false, 0
	}
	switch args[0] {
	case "service":
		attachConsole()
		return true, serviceCommand(args[1:], os.Stdout, os.Stderr)
	case "--headless", "headless":
		attachConsole()
		return true, headlessCommand(args[1:], os.Stderr)
	case "--help", "-h", "help", "/?":
		attachConsole()
		fmt.Fprintf(os.Stdout, usageText, updater.Version)
		return true, 0
	case updater.AfterUpdateFlag:
		// Started by the copy that has just updated itself, or that is
		// starting again in the other window: it holds the single-instance
		// lock and the window's until it exits, and a window opened before
		// then would hand over to it and vanish, or find it still open. Its
		// process when it is named, then its window's lock, which is all of it
		// a copy started in another Flatpak sandbox can see.
		deadline := time.Now().Add(afterUpdateWait)
		if pid, ok := afterUpdatePID(args); ok {
			updater.WaitForExit(pid, afterUpdateWait)
		}
		if dir, err := windowDir(); err == nil {
			dirlock.WaitFree(filepath.Join(dir, windowpref.LockName), time.Until(deadline))
		}
		return false, 0
	}
	return false, 0
}

// windowDir is where the window's lock is: the desktop application's
// directory. A test points it elsewhere.
var windowDir = headless.DefaultDataDir

// afterUpdateWait bounds the wait for the copy that started this one: a copy
// that never exits must not keep the updated one from opening at all.
const afterUpdateWait = 30 * time.Second

// afterUpdatePID returns the process given with --after-update.
func afterUpdatePID(args []string) (int, bool) {
	for i, a := range args {
		if a == updater.AfterUpdateFlag && i+1 < len(args) {
			pid, err := strconv.Atoi(args[i+1])
			return pid, err == nil && pid > 0
		}
	}
	return 0, false
}

func headlessCommand(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("headless", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data-dir", "", "the data directory (default: the desktop application's)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dir := *dataDir
	if dir == "" {
		d, err := headless.DefaultDataDir()
		if err != nil {
			fmt.Fprintln(stderr, "SnmpLens:", err)
			return 1
		}
		dir = d
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := headless.Run(ctx, headless.Options{DataDir: dir, Version: updater.Version}); err != nil {
		fmt.Fprintln(stderr, "SnmpLens:", err)
		return 1
	}
	return 0
}

// Desktop is a window the desktop application can open.
type Desktop int

const (
	// Native is the interface SnmpLens draws itself: the default.
	Native Desktop = iota
	// WebView is the classic interface, drawn in a webview, kept while the
	// native one is new (design/native-ui.md).
	WebView
)

// Window says which window the desktop application opens for args, when Run
// did not handle them: the one the arguments name, this once, or the one
// chosen in the settings.
func Window(args []string, chosen Desktop) Desktop {
	if len(args) > 0 {
		switch args[0] {
		case "ui":
			return Native
		case "webview":
			return WebView
		}
	}
	return chosen
}
