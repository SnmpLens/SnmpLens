// giodash is a THROWAWAY prototype (design/native-ui.md, step 1): SnmpLens's
// Dashboard drawn with Gio in immediate mode, in a window that drives a
// supervision running in another process through internal/remote, and loads
// the MIBs itself.
//
//	giodash                      the window; starts `giodash serve --demo` if nothing answers
//	giodash serve [--demo]       the supervision, listening on a Unix socket
//	giodash shot --out x.png     the same frame drawn to a PNG with no window
//
// A module of its own, so that nothing of it reaches SnmpLens's go.mod, CI or
// a release. Linux and macOS (a Unix socket).
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

func main() {
	if len(os.Args) > 1 {
		var err error
		switch os.Args[1] {
		case "serve":
			err = serve(os.Args[2:])
		case "shot":
			err = shot(os.Args[2:])
		default:
			window(os.Args[1:])
			return
		}
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	window(nil)
}

func window(args []string) {
	fs := flag.NewFlagSet("giodash", flag.ExitOnError)
	socket := fs.String("socket", "", "the supervision's socket (default: the demo's, started if nothing answers)")
	_ = fs.Parse(args)

	go func() {
		w := new(app.Window)
		w.Option(app.Title("SnmpLens — Gio prototype"), app.Size(unit.Dp(1360), unit.Dp(900)), app.Decorated(false))
		err := run(w, *socket)
		if err != nil {
			log.Print(err)
		}
		os.Exit(0)
	}()
	app.Main()
}

func run(w *app.Window, socket string) error {
	m := newModel(w.Invalidate)
	n := &names{}
	u := newUI(m, n)
	go n.load(findRepoDir("mibs", "IF-MIB"), w.Invalidate)

	child := make(chan *exec.Cmd, 1)
	go func() {
		cmd, err := ensureBackend(socket)
		child <- cmd
		if err == nil {
			s := socket
			if s == "" {
				s = demoSocket()
			}
			err = m.connect(s)
		}
		if err != nil {
			m.mu.Lock()
			m.lost = err
			m.mu.Unlock()
			w.Invalidate()
		}
	}()
	defer func() {
		// The demo supervision dies with the window that started it.
		if cmd := <-child; cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Signal(os.Interrupt)
			done := make(chan struct{})
			go func() { _ = cmd.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				_ = cmd.Process.Kill()
			}
		}
	}()

	// GNOME offers no server-side decorations, so Gio draws the title bar
	// itself — Material blue unless told otherwise. Drawn here instead, in the
	// application's colours, whenever the platform does not.
	const title = "SnmpLens — Gio prototype"
	var deco widget.Decorations
	decoTheme := *u.th
	decoTheme.Palette.ContrastBg = rgb(0x181818)
	decoTheme.Palette.ContrastFg = colText
	platformDecorates := false

	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.ConfigEvent:
			platformDecorates = e.Config.Decorated
			deco.Maximized = e.Config.Mode == app.Maximized
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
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

func demoSocket() string { return filepath.Join(defaultDemoDir(), "control.sock") }

// ensureBackend starts `giodash serve --demo` when no socket was named and the
// demo's does not answer, and waits for it to.
func ensureBackend(socket string) (*exec.Cmd, error) {
	if socket != "" {
		return nil, nil
	}
	socket = demoSocket()
	if c, err := net.DialTimeout("unix", socket, time.Second); err == nil {
		c.Close()
		return nil, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	logPath := filepath.Join(os.TempDir(), fmt.Sprintf("giodash-%d-serve.log", os.Getuid()))
	logFile, err := os.Create(logPath)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, "serve", "--demo")
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if c, err := net.DialTimeout("unix", socket, 200*time.Millisecond); err == nil {
			c.Close()
			return cmd, nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return cmd, errors.New("the demo supervision did not start; see " + logPath)
}

// findRepoDir finds the repository's directory name, holding marker, above the
// working directory or the executable.
func findRepoDir(name, marker string) string {
	var starts []string
	if wd, err := os.Getwd(); err == nil {
		starts = append(starts, wd)
	}
	if exe, err := os.Executable(); err == nil {
		starts = append(starts, filepath.Dir(exe))
	}
	for _, dir := range starts {
		for {
			p := filepath.Join(dir, name)
			if _, err := os.Stat(filepath.Join(p, marker)); err == nil {
				return p
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return ""
}
