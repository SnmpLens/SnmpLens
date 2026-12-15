// Package native is SnmpLens drawn by SnmpLens itself, with Gio, without a
// webview: `SnmpLens ui`. It runs the very application the webview window runs
// (internal/app) in the same process, and is its Desktop.
//
// It draws the Dashboard and nothing else yet; the pages come over one at a
// time, in the order design/native-ui.md gives, and the webview stays the
// default window until they have all come.
package native

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"SnmpLens/internal/app"
	"SnmpLens/internal/windowid"
	"SnmpLens/pkg/updater"

	gioapp "gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

const title = "SnmpLens"

// Run opens the window and runs the application in it until it is closed or
// the application quits. It does not return: Gio's main loop owns the main
// thread, which macOS requires of anything drawing.
func Run(opts app.Options) error {
	// What the desktop matches the window against its desktop file by: the
	// Wayland app_id and X11's WM_CLASS, the name the webview window goes by.
	gioapp.ID = windowid.Name()

	a, life := app.New(opts)
	w := new(gioapp.Window)
	w.Option(gioapp.Title(title), gioapp.Size(unit.Dp(1280), unit.Dp(860)), gioapp.Decorated(false))

	m := newModel(w.Invalidate)
	n := &names{}
	u := newUI(m, n, updater.Version)

	release, err := life.Claim()
	if err != nil {
		// The window opens all the same, to say so: started from a menu,
		// there is no terminal to read a message in.
		m.setStatus(err.Error())
		go func() {
			_ = loop(w, u)
			os.Exit(1)
		}()
		gioapp.Main()
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		life.Start(ctx, desktop{w: w, m: m})
		m.setSource(a)
		// The renderer loads the MIBs the person switched on, a list it keeps
		// itself; until that list is Go's, this window loads the whole MIB
		// folder, for names alone.
		if _, err := a.LoadAllMibs(); err != nil {
			log.Printf("native: loading the MIBs: %v", err)
		}
		n.ready(life.NameOIDs)
		w.Invalidate()
	}()

	go func() {
		if err := loop(w, u); err != nil {
			log.Printf("native: %v", err)
		}
		life.Stop()
		release()
		cancel()
		os.Exit(0)
	}()
	gioapp.Main()
	return nil
}

// loop draws the window until it is destroyed.
func loop(w *gioapp.Window, u *ui) error {
	// GNOME offers no server-side decorations, so Gio draws the title bar
	// itself — Material blue unless told otherwise. It is drawn here instead,
	// in the application's colours, whenever the platform does not draw one.
	var deco widget.Decorations
	decoTheme := *u.th
	decoTheme.Palette.ContrastBg = rgb(0x181818)
	decoTheme.Palette.ContrastFg = colText
	platformDecorates := false

	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case gioapp.DestroyEvent:
			return e.Err
		case gioapp.ConfigEvent:
			platformDecorates = e.Config.Decorated
			deco.Maximized = e.Config.Mode == gioapp.Maximized
		case gioapp.FrameEvent:
			gtx := gioapp.NewContext(&ops, e)
			if platformDecorates {
				u.layout(gtx)
			} else {
				if a := deco.Update(gtx); a != 0 {
					w.Perform(a)
				}
				style := material.Decorations(&decoTheme, &deco,
					system.ActionMinimize|system.ActionMaximize|system.ActionUnmaximize|system.ActionClose, title)
				style.Title.TextSize = 13
				layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(style.Layout),
					layout.Flexed(1, u.layout))
			}
			e.Frame(gtx.Ops)
		}
	}
}

// desktop is app.Desktop for a Gio window.
type desktop struct {
	w *gioapp.Window
	m *model
}

var _ app.Desktop = desktop{}

// errNoDialog is what a file dialog answers until this window has them: no
// page drawn here asks for one yet.
var errNoDialog = errors.New("this window has no file dialogs yet")

func (d desktop) Emit(name string, data ...interface{})      { d.m.onEvent(name, data...) }
func (desktop) OpenFile(app.FileDialog) (string, error)      { return "", errNoDialog }
func (desktop) OpenFiles(app.FileDialog) ([]string, error)   { return nil, errNoDialog }
func (desktop) OpenDirectory(app.FileDialog) (string, error) { return "", errNoDialog }
func (desktop) SaveFile(app.FileDialog) (string, error)      { return "", errNoDialog }
func (desktop) OpenURL(url string)                           { openURL(url) }
func (d desktop) Show()                                      { d.w.Perform(system.ActionRaise) }
func (d desktop) Hide()                                      { d.w.Perform(system.ActionMinimize) }
func (d desktop) Quit()                                      { d.w.Perform(system.ActionClose) }

// PreferDark does nothing: this window draws its title bar itself, dark.
func (desktop) PreferDark(bool) {}

// openURL opens a web address in the person's browser. Only a web address: the
// system's opener runs whatever handler a scheme names, and what reaches here
// may come from a release's metadata.
func openURL(url string) {
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		log.Printf("native: not opening %q: not a web address", url)
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		log.Printf("native: opening %s: %v", url, err)
		return
	}
	go func() { _ = cmd.Wait() }()
}
