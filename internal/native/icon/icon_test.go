package icon

import (
	"image/color"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	gioop "gioui.org/op"
	"gioui.org/unit"
)

// lucide_gen.go is icons.js's, the webview's: an icon added there and not here
// is a button that has its glyph in one window and not the other.
func TestTheIconsAreTheWebviews(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "frontend", "src", "icons.js"))
	if err != nil {
		t.Fatal(err)
	}
	icons, err := ParseIconsJS(string(src))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(icons, sources) {
		t.Fatal("lucide_gen.go is not icons.js's: run go run ./internal/native/icon/gen from the repository's root")
	}
}

// Every icon is drawn from what it says, inside its square: a command or an
// element this does not read would draw nothing, or something else.
func TestEveryIconIsRead(t *testing.T) {
	for name, src := range sources {
		figs, err := parseSVG(src)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(figs) == 0 {
			t.Errorf("%s: nothing to draw", name)
		}
		for _, f := range figs {
			for _, o := range f.ops {
				for _, q := range []pt{o.to, o.c1, o.c2} {
					// Arcs' control points may stand a little outside.
					if q.x < -2 || q.x > 26 || q.y < -2 || q.y > 26 {
						t.Errorf("%s: a point at %v, outside the 24-unit square", name, q)
					}
				}
			}
		}
	}
}

func TestPathsAreReadAsSVGReadsThem(t *testing.T) {
	ops, err := parsePath("M5 12h14m-7-7v14")
	if err != nil {
		t.Fatal(err)
	}
	want := []op{
		{kind: opMove, to: pt{5, 12}}, {kind: opLine, to: pt{19, 12}},
		{kind: opMove, to: pt{12, 5}}, {kind: opLine, to: pt{12, 19}},
	}
	if !reflect.DeepEqual(ops, want) {
		t.Errorf("got %v, want %v", ops, want)
	}
	// Numbers that touch: ".25.25" is two, "-.48" one; a flag touches what
	// follows it.
	ops, err = parsePath("M9.24 2.18a.25.25 0 0 0-.48 0")
	if err != nil {
		t.Fatal(err)
	}
	if last := ops[len(ops)-1]; abs(last.to.x-8.76) > 1e-9 || abs(last.to.y-2.18) > 1e-9 {
		t.Errorf("the arc ends at %v, want 8.76,2.18", last.to)
	}
	ops, err = parsePath("M2 2a10 10 0 011 1")
	if err != nil {
		t.Fatal(err)
	}
	if last := ops[len(ops)-1]; last.to != (pt{3, 3}) {
		t.Errorf("an arc with touching flags ends at %v", last.to)
	}
	// After a move, numbers are lines.
	ops, err = parsePath("M1 1 2 2 3 3")
	if err != nil || len(ops) != 3 || ops[2].kind != opLine {
		t.Errorf("implicit lines: %v %v", ops, err)
	}
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

// The spinner turns as .icon-spin turns it, and asks for the next frame while
// it is drawn; any other icon stays still and asks for nothing.
func TestTheSpinnerTurns(t *testing.T) {
	at := time.Unix(1_700_000_000, 0)
	if a := spinAngle(at); a != 0 {
		t.Errorf("at a whole turn: %v", a)
	}
	if a := spinAngle(at.Add(spinTurn / 4)); math.Abs(float64(a)-math.Pi/2) > 1e-4 {
		t.Errorf("a quarter of a turn later: %v", a)
	}
	for _, c := range []struct {
		name string
		wake bool
	}{{Spinner, true}, {"refresh-cw", false}} {
		r := new(input.Router)
		gtx := layout.Context{Ops: new(gioop.Ops), Source: r.Source(), Now: at, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
		Layout(gtx, c.name, 16, color.NRGBA{A: 0xff})
		r.Frame(gtx.Ops)
		if _, wake := r.WakeupTime(); wake != c.wake {
			t.Errorf("%s asks for another frame: %v", c.name, wake)
		}
	}
}
