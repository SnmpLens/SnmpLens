package gvcode

import (
	"image"
	"image/color"
	"os"
	"runtime"
	"testing"

	"gioui.org/font/gofont"
	"gioui.org/gpu/headless"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"

	gvcolor "github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/textstyle/decoration"
	"github.com/oligo/gvcode/textstyle/syntax"
)

// A decoration's background is painted under the text, not over it: an
// opaque one hid the glyphs it was meant to mark (SNMPLENS.md). Drawn off
// screen, so skipped where there is no GPU to draw with, but on Linux in CI.
func TestADecorationsBackgroundIsUnderTheText(t *testing.T) {
	// With no display at all, as on a CI runner, Mesa's default platform is
	// X11 and eglInitialize fails without a server; surfaceless needs none.
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("EGL_PLATFORM") == "" {
		t.Setenv("EGL_PLATFORM", "surfaceless")
	}
	size := image.Pt(200, 60)
	win, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		// Linux in CI has Mesa: a skip there would be the check gone.
		if os.Getenv("CI") != "" && runtime.GOOS == "linux" {
			t.Fatalf("no headless window in CI: %v", err)
		}
		t.Skipf("no headless window: %v", err)
	}
	defer win.Release()

	ed := &Editor{}
	cs := syntax.ColorScheme{}
	cs.Foreground = gvcolor.MakeColor(color.NRGBA{A: 255})
	cs.Background = gvcolor.MakeColor(color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	cs.SelectColor = gvcolor.MakeColor(color.NRGBA{B: 255, A: 80})
	ed.WithOptions(WithTextSize(unit.Sp(20)), WithLineNumber(false), WithColorScheme(cs))
	ed.SetText("WWWW")
	red := color.NRGBA{R: 255, A: 255}
	if err := ed.AddDecorations(decoration.Decoration{
		Source: "test", Start: 0, End: 4, Background: &decoration.Background{Color: gvcolor.MakeColor(red)},
	}); err != nil {
		t.Fatal(err)
	}
	ops := new(op.Ops)
	gtx := layout.Context{Ops: ops, Constraints: layout.Exact(size), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
	paint.FillShape(ops, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, clip.Rect{Max: size}.Op())
	ed.Layout(gtx, text.NewShaper(text.WithCollection(gofont.Collection())))
	if err := win.Frame(ops); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rectangle{Max: size})
	if err := win.Screenshot(img); err != nil {
		t.Fatal(err)
	}
	var marked, inked int
	for y := range size.Y {
		for x := range size.X {
			c := img.RGBAAt(x, y)
			switch {
			case c.R > 200 && c.G < 60 && c.B < 60:
				marked++
			case c.R < 80 && c.G < 80 && c.B < 80:
				inked++
			}
		}
	}
	if marked == 0 {
		t.Fatal("the background was not painted")
	}
	if inked == 0 {
		t.Errorf("the text is hidden under its background: %d pixels of it, none of the text", marked)
	}
}
