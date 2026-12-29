package native

import (
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/storage"
)

// What every chart of the window shares: its colours, its units, and what goes round it.

// The series colours of chartPalette.js, light and dark: eight, never cycled.
var (
	lightSeries = []color.NRGBA{rgb(0x2a78d6), rgb(0xeb6834), rgb(0x1baf7a), rgb(0xeda100),
		rgb(0xe87ba4), rgb(0x008300), rgb(0x4a3aa7), rgb(0xe34948)}
	maxSeries = len(palette)
)

// seriesColour is seriesColor: slot i of the theme's palette, the last for
// anything past it.
func seriesColour(i int, dark bool) color.NRGBA {
	p := palette
	if !dark {
		p = lightSeries
	}
	return p[min(i, len(p)-1)]
}

// A chart draws what was read or, of a counter, how fast it goes up: what each is called
// in the name of an exported file.
const (
	modeRaw  = "raw"
	modeRate = "rate"
)

// shownChart is what a chart draws: its lines and how.
type shownChart struct {
	lines []line
	spec  plotSpec
	// unit is the CSV's unit column; mode names the file.
	unit, mode string
	// live says the chart follows the newest readings: LIVE and the
	// timebases are offered.
	live bool
	// capped is how many series the palette could not take.
	capped int
}

// liveButton is .ctl.live, lit while the chart follows the newest readings.
func (u *ui) liveButton(gtx C, click *widget.Clickable, on bool) D {
	return u.th.Button(click, kit.Secondary, "● "+u.tr.T("monitor.live")).Smaller().On(on).Layout(gtx)
}

// visibleCSV is exportVisibleCsv: every point of every line inside the
// window shown.
func visibleCSV(lines []line, from, to time.Time, mode, unitLabel string) string {
	rows := []string{"timestamp,target," + mode + ",unit"}
	for _, l := range lines {
		for _, p := range l.points {
			if p.at.Before(from) || p.at.After(to) {
				continue
			}
			v := ""
			if p.v != nil {
				v = strconv.FormatFloat(*p.v, 'f', -1, 64)
			}
			rows = append(rows, csvRow(p.at.UTC().Format("2006-01-02T15:04:05.000Z"), l.label, v, unitLabel))
		}
	}
	return strings.Join(rows, "\n")
}

// percentile interpolates linearly over sorted values.
func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 1 {
		return sorted[0]
	}
	idx := float64(len(sorted)-1) * p
	lo, hi := int(math.Floor(idx)), int(math.Ceil(idx))
	if lo == hi {
		return sorted[lo]
	}
	return sorted[lo] + (sorted[hi]-sorted[lo])*(idx-float64(lo))
}

// classify is thresholdAlerts.js's: a value below the band's minimum or
// above its maximum, when the band is armed.
func classify(v *float64, th *storage.Thresholds) bool {
	if th == nil || !th.AlertEnabled || v == nil || math.IsNaN(*v) {
		return false
	}
	return (th.Min != nil && *v < *th.Min) || (th.Max != nil && *v > *th.Max)
}

// sparkline draws values across size, scaled to their own range.
func (u *ui) sparkline(gtx C, values []float64, col color.NRGBA, size image.Point) {
	if len(values) < 2 {
		return
	}
	lo, hi := slices.Min(values), slices.Max(values)
	span := hi - lo
	if span == 0 {
		span = 1
	}
	step := float32(size.X) / float32(len(values)-1)
	h := float32(size.Y)
	var p clip.Path
	p.Begin(gtx.Ops)
	for i, v := range values {
		pt := f32.Pt(float32(i)*step, h*0.9-float32((v-lo)/span)*h*0.8)
		if i == 0 {
			p.MoveTo(pt)
		} else {
			p.LineTo(pt)
		}
	}
	paint.FillShape(gtx.Ops, alpha(col, 0xd8), clip.Stroke{Path: p.End(), Width: float32(gtx.Dp(1)) * 2}.Op())
}

// overrunBanner is .overrun-banner: a session that cannot keep its cadence,
// and the button that keeps it anyway.
func (u *ui) overrunBanner(gtx C, o monitor.Overrun, accept *widget.Clickable, tip *kit.Tip) D {
	th, tr := u.th, u.tr
	c := th.C
	body := tr.T("monitor.overrunBody", "interval", cadence(o.IntervalMs), "cycle", cadence(o.CycleMs), "effective", cadence(o.EffectiveMs))
	if o.Accepted {
		body = tr.T("monitor.overrunAccepted", "interval", cadence(o.IntervalMs), "cycle", cadence(o.CycleMs))
	}
	m := recordCard(gtx, kit.Mix(c.Warn, c.Card, 0.12), kit.Mix(c.Warn, c.Card, 0.45))
	dims := layout.UniformInset(10).Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "triangle-alert", 14, c.Warn) }),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(th.Label(13, c.Text, tr.T("monitor.overrunTitle")).Bold().Layout),
					layout.Rigid(th.Label(12, c.TextLight, body).Wrapped(3).Layout),
				)
			}),
			layout.Rigid(func(gtx C) D {
				if o.Accepted || !u.may(accounts.Operator) {
					return D{}
				}
				return layout.Inset{Left: 10}.Layout(gtx, func(gtx C) D {
					return th.Tip(tip, tr.T("monitor.overrunAcceptHint")).Layout(gtx, th.Button(accept, kit.Secondary, tr.T("monitor.overrunAccept")).Smaller().Layout)
				})
			}),
		)
	})
	return m(dims)
}

// recordCard draws a box of fill edged in edge behind what is laid out after
// it is called: hand it the dimensions of what was laid out.
func recordCard(gtx C, fill, edge color.NRGBA) func(D) D {
	m := op.Record(gtx.Ops)
	return func(dims D) D {
		call := m.Stop()
		r := image.Rectangle{Max: dims.Size}
		kit.Fill(gtx, fill, r, gtx.Dp(6))
		kit.Outline(gtx, edge, r, gtx.Dp(6), gtx.Dp(1))
		call.Add(gtx.Ops)
		return dims
	}
}

// bandNumber is a bound as it is written, nil for none and for what is no figure.
func bandNumber(s string) *float64 {
	if v, ok := readFigure(s); ok {
		return v
	}
	return nil
}

// sparkPoints is how many readings a tile's sparkline draws.
const sparkPoints = 40

// inlineTop is inline for what is several rows high: the label beside the
// first, down by drop.
func (u *ui) inlineTop(gtx C, label string, drop unit.Dp, w layout.Widget) D {
	return layout.Flex{}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Dp(90)
			return layout.Inset{Top: drop, Right: 10}.Layout(gtx, u.th.Label(13, u.th.C.TextLight, label).Layout)
		}),
		layout.Flexed(1, w),
	)
}

// checkBox is .chk: a box ticked when on.
func (u *ui) checkBox(gtx C, click *widget.Clickable, on bool) D {
	c := u.th.C
	return click.Layout(gtx, func(gtx C) D {
		sz := gtx.Dp(18)
		rr := clip.UniformRRect(image.Rect(0, 0, sz, sz), gtx.Dp(4))
		if on {
			paint.FillShape(gtx.Ops, c.Fill, rr.Op(gtx.Ops))
			off := (sz - gtx.Dp(13)) / 2
			stack := op.Offset(image.Pt(off, off)).Push(gtx.Ops)
			icon.Layout(gtx, "check", 13, c.OnFill)
			stack.Pop()
		} else {
			paint.FillShape(gtx.Ops, c.Border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: float32(gtx.Dp(1)) * 1.5}.Op())
		}
		return D{Size: image.Pt(sz, sz)}
	})
}
