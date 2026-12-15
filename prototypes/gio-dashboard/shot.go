package main

import (
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"time"

	giohl "gioui.org/gpu/headless"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// shot draws the window's frame to a PNG with Gio's headless renderer: no
// window, no display, no browser. What the site's captures would become
// (design/native-ui.md, step 7) in place of tools/screenshots.mjs and Chrome.
func shot(args []string) error {
	fs := flag.NewFlagSet("shot", flag.ExitOnError)
	out := fs.String("out", "giodash.png", "the PNG to write")
	socket := fs.String("socket", "", "the supervision's socket (default: the demo's, started if nothing answers)")
	width := fs.Int("width", 1360, "width in dp")
	height := fs.Int("height", 900, "height in dp")
	scale := fs.Float64("scale", 1, "pixels per dp")
	session := fs.Int("session", 0, "which dashboard, from 0")
	wait := fs.Duration("wait", 20*time.Second, "how long to collect samples first")
	hover := fs.String("hover", "", "x,y in dp: draw as if the pointer were there (for a chart's tooltip)")
	_ = fs.Parse(args)

	cmd, err := ensureBackend(*socket)
	if cmd != nil {
		defer func() { _ = cmd.Process.Signal(os.Interrupt); _ = cmd.Wait() }()
	}
	if err != nil {
		return err
	}
	s := *socket
	if s == "" {
		s = demoSocket()
	}
	m := newModel(func() {})
	if err := m.connect(s); err != nil {
		return err
	}
	n := &names{}
	n.load(findRepoDir("mibs", "IF-MIB"), func() {})
	time.Sleep(*wait)

	u := newUI(m, n)
	u.sel = *session
	size := image.Pt(int(float64(*width)**scale), int(float64(*height)**scale))
	win, err := giohl.NewWindow(size.X, size.Y)
	if err != nil {
		return err
	}
	defer win.Release()

	metric := unit.Metric{PxPerDp: float32(*scale), PxPerSp: float32(*scale)}
	var ops op.Ops
	gtx := layout.Context{Ops: &ops, Metric: metric, Now: time.Now(), Constraints: layout.Exact(size)}
	if *hover != "" {
		var hx, hy float32
		if _, err := fmt.Sscanf(*hover, "%f,%f", &hx, &hy); err != nil {
			return fmt.Errorf("--hover: %w", err)
		}
		// No pointer reaches a headless window: every chart is told the
		// pointer is at that place in its own coordinates.
		u.forceHover = &hoverAt{x: hx * float32(*scale), y: hy * float32(*scale)}
	}
	u.layout(gtx)
	if err := win.Frame(&ops); err != nil {
		return err
	}
	img := image.NewRGBA(image.Rectangle{Max: win.Size()})
	if err := win.Screenshot(img); err != nil {
		return err
	}
	f, err := os.Create(*out)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		return err
	}
	fmt.Println("wrote", *out)
	return nil
}

type hoverAt struct{ x, y float32 }
