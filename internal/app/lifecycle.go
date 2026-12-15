package app

import (
	"context"
	"io/fs"
	"log"
	"os"
	"path/filepath"

	"SnmpLens/pkg/service"
)

// Options is what package main hands over: the files embedded in the binary.
// They are embedded there because //go:embed cannot reach above the directory
// of the file it sits in, and mibs/, presets/ and build/ are all at the root.
type Options struct {
	// MIBs holds mibs/, the standard MIBs restored on every startup.
	MIBs fs.FS
	// Presets holds presets/, the example presets written out on first run.
	Presets fs.FS
	// TrayPNG and TrayICO are the tray artwork: Windows needs an .ico, the
	// other desktops want a .png.
	TrayPNG, TrayICO []byte
}

// New makes the application, and the Lifecycle the window running it drives
// it through.
//
// Two values, on purpose. Every EXPORTED method of App is bound to the
// renderer, so App cannot carry its own lifecycle — starting, stopping, the
// close decision — as methods the window could call; a renderer able to call
// Shutdown is a page able to end the supervision. Lifecycle is never bound.
func New(opts Options) (*App, *Lifecycle) {
	// The background-mode preferences have to be read before the window
	// exists, so they live in a small JSON file rather than localStorage.
	cfgDir := ""
	if dir, err := os.UserConfigDir(); err == nil {
		cfgDir = filepath.Join(dir, "SnmpLens")
	}
	svcCfg, err := service.Load(cfgDir)
	if err != nil {
		log.Printf("WARNING: could not read %s, using defaults: %v", service.Path(cfgDir), err)
	}

	a := NewApp(opts.MIBs, opts.Presets)
	a.configDir = cfgDir
	a.serviceCfg = svcCfg
	a.trayIcons = trayIcons{png: opts.TrayPNG, ico: opts.TrayICO}
	return a, &Lifecycle{a: a}
}

// Lifecycle is the application as the window running it sees it: started in
// it, asked what a close means, stopped.
type Lifecycle struct{ a *App }

// StartHidden says whether the window should open hidden, for a login item
// that starts to the tray. If no tray materialises, Start shows the window
// anyway rather than leaving a process nobody can reach.
func (l *Lifecycle) StartHidden() bool { return l.a.serviceCfg.StartHidden }

// Start runs the application in the window desk: the MIBs, the secret store,
// the supervision, the simulated devices, the tray. ctx is the application's
// for as long as it runs.
func (l *Lifecycle) Start(ctx context.Context, desk Desktop) { l.a.startup(ctx, desk) }

// HideOnClose says whether closing the window should merely hide it: true while
// background mode is on and the window can be found again, by a tray or, in a
// Flatpak, the desktop's list of background applications.
func (l *Lifecycle) HideOnClose() bool { return l.a.hideInsteadOfClosing() }

// SecondInstance is a second launch of the application, which shows the first
// one's window: relaunching is how a hidden window is found again on a desktop
// with no usable tray.
func (l *Lifecycle) SecondInstance() { l.a.RevealWindow() }

// Stop ends the application: the simulated devices, the tray, then the
// supervision, its producers before its consumers.
func (l *Lifecycle) Stop() { l.a.shutdown() }
