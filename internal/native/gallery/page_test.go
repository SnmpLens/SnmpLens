package main

import (
	"image"
	"os"
	"path/filepath"
	"testing"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"SnmpLens/internal/native/i18n"
)

// Every component is drawn, in both themes, in every language, from a phone's
// width to a wide screen's — with no GPU, through Gio's router: what this
// catches is a component that panics, or one that takes more width than it is
// given.
func TestTheGalleryDrawsEverywhere(t *testing.T) {
	locales := os.DirFS(filepath.Join("..", "..", "..", "frontend", "src", "i18n"))
	for _, lang := range i18n.Supported {
		tr, err := i18n.Load(locales, lang)
		if err != nil {
			t.Fatal(err)
		}
		p := newPage(tr)
		for _, dark := range []bool{true, false} {
			p.th.SetDark(dark)
			for _, width := range []int{360, 800, 1600} {
				var r input.Router
				gtx := layout.Context{
					Ops:         new(op.Ops),
					Source:      r.Source(),
					Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
					Constraints: layout.Exact(image.Pt(width, 900)),
				}
				for frame := 0; frame < 2; frame++ {
					gtx.Reset()
					dims := p.Layout(gtx)
					r.Frame(gtx.Ops)
					if dims.Size.X > width {
						t.Errorf("%s, %d px: the page took %d", lang, width, dims.Size.X)
					}
				}
			}
		}
	}
}
