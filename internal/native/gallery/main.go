// Command gallery shows every component of the native window's kit, in each
// of its states: what a component looks like is checked here, in both themes
// and at any width, before a page uses it. Run from the repository's root:
//
//	go run ./internal/native/gallery [-lang fr]
//	go run ./internal/native/gallery -shot kit.png [-light] [-width 900]
//
// -shot draws one frame off screen into a PNG, through EGL, and exits.
package main

import (
	"flag"
	"image"
	"image/png"
	"log"
	"os"
	"time"

	gioapp "gioui.org/app"
	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"SnmpLens/internal/native/i18n"
)

func main() {
	lang := flag.String("lang", "", "the language to speak (en, fr, de, es, zh); the system's by default")
	shot := flag.String("shot", "", "draw one frame into this PNG and exit")
	light := flag.Bool("light", false, "the light theme")
	width := flag.Int("width", 1100, "the width of the shot, in dp")
	height := flag.Int("height", 1400, "the height of the shot, in dp")
	scale := flag.Float64("scale", 1, "pixels per dp in the shot")
	flag.Parse()

	locale := *lang
	if locale == "" {
		locale = i18n.Choose("", i18n.System())
	}
	tr, err := i18n.Load(os.DirFS("frontend/src/i18n"), locale)
	if err != nil {
		log.Fatalf("%v (run it from the repository's root)", err)
	}
	p := newPage(tr)
	if *light {
		p.theme.Selected = 1
		p.th.SetDark(false)
	}
	if *shot != "" {
		if err := screenshot(p, *shot, *width, *height, float32(*scale)); err != nil {
			log.Fatal(err)
		}
		return
	}
	go func() {
		w := new(gioapp.Window)
		w.Option(gioapp.Title("SnmpLens kit"), gioapp.Size(unit.Dp(1100), unit.Dp(900)))
		var ops op.Ops
		for {
			switch e := w.Event().(type) {
			case gioapp.DestroyEvent:
				if e.Err != nil {
					log.Print(e.Err)
				}
				os.Exit(0)
			case gioapp.FrameEvent:
				gtx := gioapp.NewContext(&ops, e)
				p.Layout(gtx)
				e.Frame(gtx.Ops)
			}
		}
	}()
	gioapp.Main()
}

// screenshot draws the page twice, as a window would — the first frame lays
// it out, the second has what the first measured — and writes the second.
func screenshot(p *page, path string, wDp, hDp int, scale float32) error {
	size := image.Pt(int(float32(wDp)*scale), int(float32(hDp)*scale))
	win, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		return err
	}
	defer win.Release()
	var r input.Router
	var ops op.Ops
	for i := 0; i < 2; i++ {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Now:         time.Now(),
			Metric:      unit.Metric{PxPerDp: scale, PxPerSp: scale},
			Constraints: layout.Exact(size),
			Source:      r.Source(),
		}
		p.Layout(gtx)
		r.Frame(&ops)
		if err := win.Frame(&ops); err != nil {
			return err
		}
	}
	img := image.NewRGBA(image.Rectangle{Max: size})
	if err := win.Screenshot(img); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
