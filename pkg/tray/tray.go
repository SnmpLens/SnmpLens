//go:build !js

package tray

import (
	"log"
	"runtime"
	"sync"
	"time"

	"fyne.io/systray"
)

// Controller manipulates a running tray icon.
type Controller struct {
	mu     sync.Mutex
	items  menuItems
	stop   func()
	live   bool
	closed bool
}

type menuItems struct {
	show   *systray.MenuItem
	status *systray.MenuItem
	quit   *systray.MenuItem
}

// readyTimeout bounds how long we wait for the desktop to accept the icon.
// Without it, a session with no tray host would hang startup: systray's
// registration simply never calls back rather than returning an error.
const readyTimeout = 5 * time.Second

// Start installs the tray icon.
//
// It reports ok=false when no icon could be shown, which is a normal outcome
// on some desktops and never an error worth interrupting startup for.
func Start(opts Options) (c *Controller, ok bool) {
	if opts.Labels.Show == "" {
		opts.Labels = DefaultLabels()
	}

	ctrl := &Controller{}
	ready := make(chan struct{})

	onReady := func() {
		// A panic in the toolkit callback would otherwise take the whole
		// process down for a cosmetic feature.
		defer func() {
			if r := recover(); r != nil {
				log.Printf("tray: registration panicked, continuing without a tray icon: %v", r)
			}
		}()

		if len(opts.Icon) > 0 {
			systray.SetIcon(opts.Icon)
		}
		if opts.Tooltip != "" {
			systray.SetTooltip(opts.Tooltip)
		}

		show := systray.AddMenuItem(opts.Labels.Show, "")
		systray.AddSeparator()
		status := systray.AddMenuItem(opts.Labels.Status, "")
		status.Disable() // a read-out, not a command
		systray.AddSeparator()
		quit := systray.AddMenuItem(opts.Labels.Quit, "")

		ctrl.mu.Lock()
		ctrl.items = menuItems{show: show, status: status, quit: quit}
		ctrl.live = true
		ctrl.mu.Unlock()

		go func() {
			for {
				select {
				case <-show.ClickedCh:
					if opts.OnShow != nil {
						opts.OnShow()
					}
				case <-quit.ClickedCh:
					if opts.OnQuit != nil {
						opts.OnQuit()
					}
					return
				}
			}
		}()

		close(ready)
	}

	start, end := systray.RunWithExternalLoop(onReady, func() {})
	ctrl.stop = end

	// start() blocks on some platforms and not others; a goroutine makes that
	// difference stop mattering.
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("tray: event loop panicked: %v", r)
			}
		}()
		start()
	}()

	select {
	case <-ready:
		return ctrl, true
	case <-time.After(readyTimeout):
		log.Printf("tray: no system tray answered within %s on %s; running without one", readyTimeout, runtime.GOOS)
		ctrl.Stop()
		return nil, false
	}
}

// SetStatus rewrites the disabled read-out line.
func (c *Controller) SetStatus(text string) {
	if c == nil || text == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.live && c.items.status != nil {
		c.items.status.SetTitle(text)
	}
}

// SetLabels replaces the menu wording, so the tray follows the language chosen
// in the app rather than being permanently English.
func (c *Controller) SetLabels(l Labels) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.live {
		return
	}
	if l.Show != "" && c.items.show != nil {
		c.items.show.SetTitle(l.Show)
	}
	if l.Quit != "" && c.items.quit != nil {
		c.items.quit.SetTitle(l.Quit)
	}
	if l.Status != "" && c.items.status != nil {
		c.items.status.SetTitle(l.Status)
	}
}

// Stop removes the icon. It is safe to call twice, and safe on a nil receiver
// so callers do not have to branch on whether the tray ever started.
func (c *Controller) Stop() {
	if c == nil {
		return
	}
	c.mu.Lock()
	already := c.closed
	c.closed = true
	stop := c.stop
	c.mu.Unlock()

	if already || stop == nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			log.Printf("tray: shutdown panicked: %v", r)
		}
	}()
	stop()
}
