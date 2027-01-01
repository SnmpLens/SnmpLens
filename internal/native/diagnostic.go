package native

import (
	"image"
	"image/color"
	"os"
	"strconv"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/vitals"
)

// The Diagnostic of the settings (design/diagnostic.md): which processes SnmpLens runs on this
// computer and what each costs, what it does, what it keeps, and a text to paste for whoever
// helps. Everything is read while it is drawn, and forgotten with the page.

// selfSource reads SnmpLens itself. Both take a while and are asked off the window's
// goroutine.
type selfSource interface {
	Vitals() vitals.Reading
	Diagnosis() app.Diagnosis
}

// weighEvery is how often what is done and kept is read again.
const weighEvery = 15 * time.Second

type diagnosticPage struct {
	// on is set while the page is drawn, and gen tells an answer to a page that was left.
	on  bool
	gen int

	meter  vitals.Meter
	costs  vitals.Costs
	next   time.Time
	asking bool
	// is is the last that was read, nil before the first.
	is       *app.Diagnosis
	weighAt  time.Time
	weighing bool

	// text is what is about to be copied, shown first: "" when it was not asked for.
	text string
	tips [8]kit.Tip

	copy, yes, no, folder, change, debug widget.Clickable
}

// updateDiagnostic reads the page's buttons and has SnmpLens read while the page is shown: a
// page that is not drawn asks nothing, and is begun again when one comes back to it.
func (u *ui) updateDiagnostic(gtx C, shown bool) {
	p := &u.settings.diagnostic
	if !shown {
		if p.on {
			*p = diagnosticPage{gen: p.gen + 1}
		}
		return
	}
	p.on = true
	src, gen := u.app, p.gen
	if !p.asking && !gtx.Now.Before(p.next) {
		p.asking = true
		p.next = gtx.Now.Add(vitals.Every)
		if p.costs.At.IsZero() {
			p.next = gtx.Now.Add(vitals.Every / 2) // the first share takes two
		}
		go func() {
			r := src.Vitals()
			u.m.post(func() {
				if p.gen == gen {
					p.asking = false
					p.meter.Add(r)
					p.costs = p.meter.Costs()
				}
			})
		}()
	}
	if !p.weighing && !gtx.Now.Before(p.weighAt) {
		p.weighing = true
		go func() {
			d := src.Diagnosis()
			u.m.post(func() {
				if p.gen == gen {
					p.weighing, p.weighAt = false, time.Now().Add(weighEvery)
					p.is = &d
				}
			})
		}()
	}
	if !p.asking {
		gtx.Execute(op.InvalidateCmd{At: p.next})
	}
	if p.debug.Clicked(gtx) {
		u.showDebug(!u.debug.shown)
	}
	if p.copy.Clicked(gtx) && p.is != nil {
		p.text = p.is.Report(p.costs)
	}
	if p.yes.Clicked(gtx) && p.text != "" {
		u.copy(gtx, p.text, "native.diag.copied")
		p.text = ""
	}
	if p.no.Clicked(gtx) {
		p.text = ""
	}
	if p.folder.Clicked(gtx) && p.is != nil {
		dir := p.is.Kept.Dir
		go func() {
			if err := src.OpenFolder(dir); err != nil {
				u.failed(err)
			}
		}()
	}
	if p.change.Clicked(gtx) {
		u.settings.choose("general")
		u.settings.toward = towardRetention
		u.m.invalidate()
	}
}

// --- What is drawn ---

const (
	diagFigure = 84  // a figure's column, in dp
	diagCurve  = 150 // the last quarter of an hour's
	diagNarrow = 560 // under this there is no room for it
)

func (u *ui) diagnosticSection(gtx C) D {
	p := &u.settings.diagnostic
	tr := u.tr
	gap := layout.Rigid(layout.Spacer{Height: 16}.Layout)
	parts := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			return u.block(gtx, tr.T("settings.tabs.diagnostic"), tr.T("native.diag.lead"), u.diagProcesses)
		}), gap,
	}
	if p.is != nil {
		parts = append(parts,
			layout.Rigid(func(gtx C) D { return u.block(gtx, tr.T("native.diag.does"), "", u.diagWork) }), gap,
			layout.Rigid(func(gtx C) D { return u.block(gtx, tr.T("native.diag.keeps"), "", u.diagKept) }), gap,
			layout.Rigid(func(gtx C) D {
				return u.block(gtx, tr.T("native.diag.help"), tr.T("native.diag.helpLead"), u.diagHelp)
			}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
}

// shareSaid writes a share of the computer, which is not known yet, or not at all.
func (u *ui) shareSaid(v *float64, soon bool) string {
	switch {
	case v != nil:
		return strconv.FormatFloat(*v, 'f', 1, 64) + " %"
	case soon:
		return "…"
	}
	return u.tr.T("native.diag.unavailable")
}

func (u *ui) sizeSaid(v *uint64) string {
	if v == nil {
		return u.tr.T("native.diag.unavailable")
	}
	return vitals.Size(*v)
}

// coresSaid is a share as so many cores.
func coresSaid(share float64, cores int) string {
	n := vitals.Cores(share, cores)
	digits := 1
	if n < 0.095 {
		digits = 2
	}
	return strconv.FormatFloat(n, 'f', digits, 64)
}

// processSaid is what a line is, its picture and what is said under it.
func (u *ui) processSaid(r vitals.Row, watchedByAnother bool) (glyph, name, about string) {
	p, tr := &u.settings.diagnostic, u.tr
	lasted := func() string {
		if r.Started == nil {
			return ""
		}
		d := p.costs.At.Sub(time.UnixMilli(*r.Started))
		if d >= time.Minute {
			d = d.Truncate(time.Minute)
		}
		return lengthText(max(d, 0))
	}
	pid := ""
	if len(r.PIDs) == 1 {
		pid = strconv.Itoa(r.PIDs[0])
	}
	if t := lasted(); t != "" && pid != "" {
		about = tr.T("native.diag.since", "pid", pid, "time", t)
	} else if t != "" {
		about = tr.T("native.diag.oldest", "time", t)
	}
	switch r.Mode {
	case vitals.Window:
		glyph, name = "monitor", tr.T("native.diag.window")
		switch {
		case pid != strconv.Itoa(os.Getpid()):
			name = tr.T("native.diag.windowOther")
		case !watchedByAnother && p.is != nil && p.is.Work != nil:
			name = tr.T("native.diag.windowWatches")
		}
	case vitals.Service:
		glyph, name = "server-cog", tr.T("native.diag.service")
		if r.Started == nil {
			about = tr.T("native.diag.unasked")
		}
	case vitals.Headless:
		glyph, name = "activity", tr.T("native.diag.headless")
	case vitals.Server:
		glyph, name = "server", tr.T("native.diag.server")
	case vitals.Agent:
		glyph, name = "plug", tr.T("native.diag.agent", "count", len(r.PIDs))
	default:
		glyph, name = "terminal", tr.T("native.diag.command")
	}
	return glyph, name, about
}

func (u *ui) diagProcesses(gtx C) D {
	p, th, tr := &u.settings.diagnostic, u.th, u.tr
	c := th.C
	costs := p.costs
	wide := gtx.Constraints.Max.X >= gtx.Dp(diagNarrow)
	if costs.At.IsZero() {
		return th.Label(13, c.Muted, "…").Layout(gtx)
	}
	figure := func(s string, size unit.Sp, col color.NRGBA, w font.Weight) layout.FlexChild {
		return column(gtx.Dp(diagFigure), func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return u.label(gtx, size, col, s, w, text.End)
		})
	}
	curve := func(w layout.Widget) layout.FlexChild {
		if !wide {
			return layout.Rigid(func(C) D { return D{} })
		}
		return column(gtx.Dp(diagCurve+18), func(gtx C) D { return layout.Inset{Left: 18}.Layout(gtx, w) })
	}
	rows := []layout.FlexChild{
		layout.Rigid(layout.Spacer{Height: 4}.Layout),
		layout.Rigid(func(gtx C) D {
			return layout.Flex{}.Layout(gtx, layout.Flexed(1, th.Label(11, c.Muted, tr.T("native.diag.runs")).Layout),
				figure(tr.T("native.diag.cpu"), 11, c.Muted, font.Normal), figure(tr.T("native.diag.memory"), 11, c.Muted, font.Normal),
				curve(th.Label(11, c.Muted, tr.T("native.diag.last")).Layout))
		}),
		layout.Rigid(layout.Spacer{Height: 4}.Layout), layout.Rigid(th.Rule),
	}
	watched := false
	top := 1.0
	for _, r := range costs.Rows {
		watched = watched || r.Mode == vitals.Service || r.Mode == vitals.Headless
		for _, pt := range r.Points {
			if pt.Share != nil {
				top = max(top, *pt.Share)
			}
		}
	}
	tip := func(i int, r vitals.Row, w layout.Widget) layout.Widget {
		if r.Share == nil || r.Peak == nil || r.Average == nil || i >= len(p.tips) {
			return w
		}
		said := tr.T("native.diag.tip", "used", coresSaid(*r.Share, costs.Machine.Cores), "count", costs.Machine.Cores,
			"peak", u.shareSaid(r.Peak, false), "time", u.clockTime(costs.Since, gtx.Now), "average", u.shareSaid(r.Average, false))
		return func(gtx C) D { return th.Tip(&p.tips[i], said).Layout(gtx, w) }
	}
	for i, r := range costs.Rows {
		glyph, name, about := u.processSaid(r, watched)
		ink := c.Text
		if r.Share == nil && !r.Soon {
			ink = c.Muted
		}
		line := func(gtx C) D {
			return layout.Inset{Top: 7, Bottom: 7}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 16, c.TextLight) }),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Flexed(1, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(th.Label(13, c.Text, name).Medium().Wrapped(2).Layout),
							layout.Rigid(func(gtx C) D {
								if about == "" {
									return D{}
								}
								return th.Label(11, c.Muted, about).Wrapped(2).Layout(gtx)
							}))
					}),
					figure(u.shareSaid(r.Share, r.Soon), 13, ink, font.Normal), figure(u.sizeSaid(r.Memory), 13, ink, font.Normal),
					curve(func(gtx C) D {
						return loadLine(gtx, image.Pt(gtx.Constraints.Max.X, gtx.Dp(20)), r.Points, costs.At, top, c.Accent)
					}))
			})
		}
		rows = append(rows, layout.Rigid(tip(i, r, line)), layout.Rigid(th.Rule))
	}
	if t := costs.Total; t != nil {
		cores := ""
		if t.Share != nil {
			cores = tr.T("native.diag.cores", "used", coresSaid(*t.Share, costs.Machine.Cores), "count", costs.Machine.Cores)
		}
		rows = append(rows, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 7}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, th.Label(13, c.Text, tr.T("native.diag.all")).Bold().Layout),
					figure(u.shareSaid(t.Share, t.Soon), 13, c.Text, font.Bold), figure(u.sizeSaid(t.Memory), 13, c.Text, font.Bold),
					curve(th.Label(12, c.Muted, cores).Layout))
			})
		}))
	}
	busy, m := u.shareSaid(costs.Busy, costs.Machine.Busy != nil), costs.Machine
	rows = append(rows, layout.Rigid(layout.Spacer{Height: 6}.Layout),
		layout.Rigid(th.Label(12, c.Muted, tr.T("native.diag.computer", "cpu", busy, "used", u.sizeSaid(m.Used), "all", u.sizeSaid(m.Memory))).Wrapped(2).Layout))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

// loadLine draws what something cost over the last quarter of an hour. Every line of the page
// goes from nothing to the same top, so that they compare.
func loadLine(gtx C, size image.Point, points []vitals.Point, now time.Time, top float64, col color.NRGBA) D {
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	from := now.Add(-vitals.Kept)
	at := func(p vitals.Point) f32.Point {
		return f32.Pt(float32(p.At.Sub(from))/float32(vitals.Kept)*float32(size.X), float32(size.Y)*(0.95-0.9*float32(*p.Share/top)))
	}
	var line clip.Path
	line.Begin(gtx.Ops)
	drawn := false
	for i, p := range points {
		// A window that was covered has read nothing meanwhile.
		if p.Share == nil || i > 0 && p.At.Sub(points[i-1].At) > 4*vitals.Every {
			drawn = false
			if p.Share == nil {
				continue
			}
		}
		if pt := at(p); drawn {
			line.LineTo(pt)
		} else {
			line.MoveTo(pt)
			line.LineTo(pt.Add(f32.Pt(0.5, 0)))
		}
		drawn = true
	}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: line.End(), Width: float32(gtx.Dp(1)) * 1.5}.Op())
	return D{Size: size}
}

func (u *ui) diagWork(gtx C) D {
	p, th, tr := &u.settings.diagnostic, u.th, u.tr
	c := th.C
	w := p.is.Work
	if w == nil {
		said := tr.T("native.diag.elsewhere")
		if !p.is.Elsewhere {
			said = tr.T("native.diag.unread", "why", p.is.Why)
		}
		return th.Label(13, c.Muted, said).Wrapped(4).Layout(gtx)
	}
	figure := func(v float64, what string, ink color.NRGBA) layout.FlexChild {
		return layout.Flexed(1, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(th.Label(17, ink, grouped(v, v, tr.Locale())).Bold().Layout),
				layout.Rigid(th.Label(12, c.Muted, what).Wrapped(2).Layout))
		})
	}
	owed := c.Text
	if w.Owed > 0 {
		owed = c.Warn
	}
	space := layout.Rigid(layout.Spacer{Width: 8}.Layout)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				figure(float64(w.Devices), tr.T("native.diag.devices"), c.Text), space,
				figure(float64(int(w.PerMinute+0.5)), tr.T("native.diag.values"), c.Text), space,
				figure(float64(w.Traps), tr.T("native.diag.traps"), c.Text), space,
				figure(float64(w.Owed), tr.T("native.diag.owed"), owed))
		}),
		layout.Rigid(func(gtx C) D {
			if w.Late == 0 {
				return D{}
			}
			return layout.Inset{Top: 8}.Layout(gtx, u.note(tr.T("native.diag.late", "count", w.Late), true))
		}))
}

func (u *ui) diagKept(gtx C) D {
	p, th, tr := &u.settings.diagnostic, u.th, u.tr
	c, k := th.C, p.is.Kept
	type part struct {
		key string
		vitals.Part
		ink color.NRGBA
	}
	parts := []part{{tr.T("native.diag.measures"), k.Measures, c.Accent}, {tr.T("native.diag.mibs"), k.MIBs, c.Good},
		{tr.T("native.diag.backups"), k.Backups, c.Warn}, {tr.T("native.diag.other"), k.Other, c.Muted}}
	total, free := vitals.Size(k.Bytes), ""
	if k.Unread {
		total = tr.T("native.diag.unavailable")
	}
	if k.Free != nil {
		free = tr.T("native.diag.free", "size", vitals.Size(*k.Free))
	}
	bar := func(gtx C) D {
		w, h := gtx.Constraints.Max.X, gtx.Dp(10)
		if k.Bytes == 0 {
			return D{}
		}
		defer clip.UniformRRect(image.Rect(0, 0, w, h), gtx.Dp(3)).Push(gtx.Ops).Pop()
		kit.Fill(gtx, c.Cell, image.Rect(0, 0, w, h), 0)
		x := 0
		for _, q := range parts {
			if q.Bytes == 0 {
				continue
			}
			// What is there is seen, however little of the whole it is.
			n := max(int(float64(q.Bytes)/float64(k.Bytes)*float64(w)), gtx.Dp(3))
			kit.Fill(gtx, kit.Mix(q.ink, c.Card, 0.75), image.Rect(x, 0, max(x+n-gtx.Dp(2), x+1), h), 0)
			x += n
		}
		return D{Size: image.Pt(w, h)}
	}
	legend := func(gtx C) D {
		var of []func(C) D
		for _, q := range parts {
			size := vitals.Size(q.Bytes)
			if q.Unread || k.Unread {
				size = tr.T("native.diag.unavailable")
			}
			of = append(of, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return th.Mark(gtx, kit.Mix(q.ink, c.Card, 0.75), 9) }), layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(th.Label(12, c.TextLight, q.key).Layout), layout.Rigid(layout.Spacer{Width: 5}.Layout),
					layout.Rigid(th.Label(12, c.Text, size).Medium().Layout), layout.Rigid(layout.Spacer{Width: 10}.Layout))
			})
		}
		return kit.Flow(gtx, 6, of...)
	}
	kept := tr.T("native.diag.forever")
	if k.Days > 0 {
		kept = tr.T("native.diag.days", "count", k.Days)
	}
	return u.rows(gtx, 8,
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Label(17, c.Text, total).Bold().Layout), layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Flexed(1, th.Label(12, c.Muted, free).Layout),
				layout.Rigid(th.Button(&p.folder, kit.Tertiary, tr.T("settings.mibs.openFolder")).WithIcon("folder-open").Smaller().Layout))
		},
		bar, legend,
		func(gtx C) D {
			if !k.Partial {
				return D{}
			}
			return th.Label(12, c.Warn, tr.T("native.diag.partial", "count", grouped(k.Files, float64(k.Files), tr.Locale()))).Wrapped(3).Layout(gtx)
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Label(12, c.Muted, kept).Layout), layout.Rigid(layout.Spacer{Width: 4}.Layout),
				layout.Rigid(th.Button(&p.change, kit.Ghost, tr.T("native.diag.change")).Smaller().Layout))
		})
}

func (u *ui) diagHelp(gtx C) D {
	p, th, tr := &u.settings.diagnostic, u.th, u.tr
	c := th.C
	space := layout.Rigid(layout.Spacer{Width: 8}.Layout)
	if p.text == "" {
		return u.rows(gtx, 6, func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(th.Button(&p.copy, kit.Secondary, tr.T("native.diag.copy")).WithIcon("clipboard-list").Smaller().Layout), space,
				layout.Rigid(func(gtx C) D {
					if u.team.now.Joined {
						return D{} // what is sent is not this computer's
					}
					return th.Button(&p.debug, kit.Tertiary, tr.T("native.diag.exchanges")).WithIcon("bug").Smaller().On(u.debug.shown).Layout(gtx)
				}))
		}, func(gtx C) D {
			if !u.debug.shown || u.team.now.Joined {
				return D{}
			}
			return th.Label(12, c.Muted, tr.T("native.diag.below")).Wrapped(2).Layout(gtx)
		})
	}
	return u.rows(gtx, 10,
		func(gtx C) D {
			r := op.Record(gtx.Ops)
			d := layout.UniformInset(12).Layout(gtx, func(gtx C) D {
				var lines []layout.FlexChild
				for _, l := range strings.Split(strings.TrimRight(p.text, "\n"), "\n") {
					if l == "" {
						lines = append(lines, layout.Rigid(layout.Spacer{Height: 8}.Layout))
						continue
					}
					lines = append(lines, layout.Rigid(th.Code(11.5, c.TextLight, l).Wrapped(3).Layout))
				}
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
			})
			call := r.Stop()
			kit.Fill(gtx, c.Cell, image.Rectangle{Max: d.Size}, gtx.Dp(6))
			kit.Outline(gtx, c.Border, image.Rectangle{Max: d.Size}, gtx.Dp(6), gtx.Dp(1))
			call.Add(gtx.Ops)
			return d
		},
		func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(th.Button(&p.yes, kit.Primary, tr.T("common.copy")).WithIcon("copy").Smaller().Layout), space,
				layout.Rigid(th.Button(&p.no, kit.Ghost, tr.T("common.close")).Smaller().Layout))
		})
}
