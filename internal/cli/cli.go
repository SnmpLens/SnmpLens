// Package cli is every way of starting the executable other than the desktop
// application. One binary rather than several, because they must always be the
// same version: the supervision reads what the window wrote.
//
//	SnmpLens                          the desktop application, in the window chosen
//	SnmpLens ui | webview             the desktop application, in that window this once
//	SnmpLens --headless [--data-dir DIR]
//	                                  the supervision alone, in the foreground
//	SnmpLens service <command>        the system service, and managing it
//	SnmpLens mcp                      the server an AI agent's program starts
//	SnmpLens server <command>         one SnmpLens for several people (server.go)
package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"SnmpLens/internal/agent"
	"SnmpLens/internal/app"
	"SnmpLens/internal/headless"
	"SnmpLens/internal/mcpserver"
	"SnmpLens/internal/sysvc"
	"SnmpLens/internal/windowpref"
	"SnmpLens/pkg/datadir"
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
                                     in a webview, this once; the next
                                     update removes it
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
  SnmpLens mcp [--data-dir DIR]      answer an AI agent over its standard input
                                     and output (Model Context Protocol). The
                                     agent's program starts it; it reads the
                                     targets granted in Settings > Agent, and
                                     answers nothing until that is switched on.
  SnmpLens server [...]              one SnmpLens for several people, reached
                                     from their windows: SnmpLens server --help
  SnmpLens version                   say which version this is

The service is normally installed from Settings > Background, which prepares
what to hand over and asks for administrator rights itself. Once it runs, the
window of an allowed account drives it: its sessions, its journal, its
notifications.
`

// Run handles args when they are not the desktop application's. handled is
// false when the desktop application should start, in the window Window
// names. files are what the binary carries, which a server needs.
func Run(args []string, files app.Options) (handled bool, code int) {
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
	case "mcp":
		attachConsole()
		return true, mcpCommand(args[1:], files, os.Stdin, os.Stderr)
	case "server":
		attachConsole()
		c := serverCommand{files: files, in: os.Stdin, out: os.Stdout, errs: os.Stderr, read: terminal(os.Stdout), ask: asker(os.Stdin, os.Stderr)}
		return true, c.run(args[1:])
	case "version", "--version":
		attachConsole()
		fmt.Fprintln(os.Stdout, updater.Version)
		return true, 0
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

// terminal says that f is a person's to read and not a file or a pipe.
func terminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// windowDir is where the window's lock is: the desktop application's
// directory. A test points it elsewhere.
var windowDir = datadir.Default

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
	dir, err := dataDirectory(*dataDir)
	if err != nil {
		fmt.Fprintln(stderr, "SnmpLens:", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := headless.Run(ctx, headless.Options{DataDir: dir, Version: updater.Version}); err != nil {
		fmt.Fprintln(stderr, "SnmpLens:", err)
		return 1
	}
	return 0
}

// dataDirectory is the directory named, or the desktop application's own, so
// that a headless run on the same account supervises what the window set up.
func dataDirectory(named string) (string, error) {
	if named != "" {
		return named, nil
	}
	return datadir.Default()
}

// mcpCommand answers an AI agent until its program closes stdin
// (internal/mcpserver). Standard output is the protocol's and nothing else's:
// the server is given the real one, and whatever else would print is sent to
// stderr, which the agent's program keeps as a log.
func mcpCommand(args []string, files app.Options, stdin *os.File, stderr io.Writer) int {
	flags := flag.NewFlagSet("mcp", flag.ContinueOnError)
	flags.SetOutput(stderr)
	dataDir := flags.String("data-dir", "", "the data directory (default: the desktop application's)")
	proposes := flags.Bool(agent.AssistantFlag, false, "started by SnmpLens's own Assistant: offer the tools that propose a change to its window")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	dir, err := dataDirectory(*dataDir)
	if err != nil {
		fmt.Fprintln(stderr, "SnmpLens:", err)
		return 1
	}
	out := os.Stdout
	os.Stdout = os.Stderr
	log.SetOutput(stderr)
	if terminal(stdin) {
		fmt.Fprintln(stderr, "SnmpLens: this is the server an AI agent's program starts, and it waits for that program on its standard input. Settings > Agent shows how to connect one. Ctrl+C to stop.")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	readers := app.NewAgentReaders(dir)
	defer readers.Close()
	err = mcpserver.Serve(ctx, readers, mcpserver.Options{Version: updater.Version, Proposes: *proposes, Locales: files.Locales, Docs: files.Docs}, stdin, out)
	if err != nil && ctx.Err() == nil {
		fmt.Fprintln(stderr, "SnmpLens:", err)
		return 1
	}
	return 0
}

// Window is the window args name for this once, when Run did not handle them:
// "" where they name none, and the start decides (windowpref.Decide).
func Window(args []string) windowpref.Window {
	if len(args) > 0 {
		switch args[0] {
		case "ui":
			return windowpref.Native
		case "webview":
			return windowpref.WebView
		}
	}
	return ""
}
