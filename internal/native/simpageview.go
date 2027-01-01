package native

import (
	"image"
	"image/color"
	"slices"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/simulator"
)

// simPageWide is the width from which the page has two columns, and simPageSide
// the second's.
const (
	simPageWide = 860
	simPageSide = 400
	// simChangesShown is how many changes are shown until all are asked for.
	simChangesShown = 12
)

func (u *ui) simPageBody(gtx C) D {
	d := &u.sim
	p := d.page
	th, tr := u.th, u.tr
	dev, ok := d.device(p.id)
	if !ok {
		return D{Size: gtx.Constraints.Max}
	}
	m := u.modelOf(dev.Model)
	parts := []layout.Widget{func(gtx C) D { return u.simPageHead(gtx, dev, m) }}
	if len(p.data.Controls) > 0 {
		parts = append(parts, func(gtx C) D { return u.simPilot(gtx, dev) })
	}
	if p.failed != "" {
		parts = append(parts, th.Label(13, th.C.Bad, p.failed).Wrapped(4).Layout)
	}
	if p.read && len(p.data.Controls) == 0 {
		parts = append(parts, u.iconNote("circle-help", tr.T("native.simpage.nothingToSet")))
	}
	if p.data.Changed || slices.ContainsFunc(p.data.Computed, func(x simulator.PageComputed) bool { return x.Group == "" || p.homeless(x) }) {
		parts = append(parts, func(gtx C) D { return u.simStates(gtx, m) })
	}
	for _, r := range p.data.Runs {
		parts = append(parts, func(gtx C) D { return u.simRun(gtx, m, r) })
	}
	parts = append(parts, func(gtx C) D {
		main, side := slices.Concat(u.simRoles(m), u.simGroups(m)), []layout.Widget{}
		if len(p.data.Controls) > 0 {
			side = append(side, func(gtx C) D { return u.simBreakdowns(gtx, dev, m) })
		}
		if slices.ContainsFunc(p.data.Links, func(l simulator.PageLink) bool { return len(l.From) > 0 }) {
			side = append(side, func(gtx C) D { return u.simLinks(gtx, m) })
		}
		side = append(side, func(gtx C) D { return u.faultsView(gtx, p, m) })
		if gtx.Metric.PxToDp(gtx.Constraints.Max.X) < simPageWide || len(main) == 0 {
			return u.column(gtx, 14, slices.Concat(main, side)...)
		}
		return layout.Flex{}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D { return u.column(gtx, 14, main...) }),
			layout.Rigid(layout.Spacer{Width: 14}.Layout),
			layout.Rigid(u.fixed(simPageSide, func(gtx C) D { return u.column(gtx, 14, side...) })),
		)
	})
	if len(p.data.Controls) > 0 {
		parts = append(parts, func(gtx C) D { return u.simChanges(gtx, dev, m) })
	}
	return material.List(th.Material(), &p.list).Layout(gtx, len(parts), func(gtx C, i int) D {
		return layout.Inset{Left: 20, Right: 20, Top: 7, Bottom: 7}.Layout(gtx, parts[i])
	})
}

// column lays parts out one under another with that much between two of them, and
// nothing after the last, which rows leaves. What draws nothing takes no room.
func (u *ui) column(gtx C, gap unit.Dp, parts ...layout.Widget) D {
	y, wide := 0, 0
	for _, w := range parts {
		g := gtx
		g.Constraints.Min.Y = 0
		m := op.Record(gtx.Ops)
		dims := w(g)
		call := m.Stop()
		if dims.Size.Y == 0 {
			continue
		}
		if y > 0 {
			y += gtx.Dp(gap)
		}
		at := op.Offset(image.Pt(0, y)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		at.Pop()
		y, wide = y+dims.Size.Y, max(wide, dims.Size.X)
	}
	return D{Size: image.Pt(max(wide, gtx.Constraints.Min.X), y)}
}

// whole gives w all the width there is, whatever it needs.
func whole(w layout.Widget) layout.Widget {
	return func(gtx C) D {
		d := w(gtx)
		d.Size.X = max(d.Size.X, gtx.Constraints.Max.X)
		return d
	}
}

// fixed lays w out over exactly that width.
func (u *ui) fixed(wide unit.Dp, w layout.Widget) layout.Widget {
	return func(gtx C) D {
		gtx.Constraints.Max.X = min(gtx.Dp(wide), gtx.Constraints.Max.X)
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		d := w(gtx)
		d.Size.X = gtx.Constraints.Max.X
		return d
	}
}

// simPageHead is who the device is and what is done with the whole of it.
func (u *ui) simPageHead(gtx C, dev app.SimulatedDevice, m *simulator.ModelInfo) D {
	p := u.sim.page
	th, tr := u.th, u.tr
	c := th.C
	busy := u.sim.busy[dev.ID]
	category := "other"
	if m != nil {
		category = m.Category
	}
	state, col := tr.T("simulator.stopped"), c.Muted
	if dev.Running {
		state, col = tr.T("native.simpage.running"), c.Good
	}
	var acts []func(C) D
	if dev.Running {
		acts = append(acts, th.Button(&p.stop, kit.Secondary, tr.T("common.stop")).WithIcon("square").Smaller().Off(busy).Layout)
	} else {
		acts = append(acts, th.Button(&p.start, kit.Primary, tr.T("common.start")).WithIcon("play").Smaller().Off(busy).Layout)
	}
	acts = append(acts,
		th.Button(&p.target, kit.Secondary, tr.T("simulator.addAsTarget")).WithIcon("target").Smaller().Layout,
		th.Button(&p.configure, kit.Secondary, tr.T("native.simpage.configure")).WithIcon("pencil").Smaller().Layout,
	)
	// One coded in the program is no file; one that is a file names itself.
	if m != nil && m.Name != "" {
		acts = append(acts, th.Button(&p.export, kit.Secondary, tr.T("native.simpage.export")).WithIcon("download").Smaller().Layout)
	}
	who := func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(th.IconButton(&p.back, "chevron-left").Layout),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(func(gtx C) D { return u.modelIcon(gtx, category, dev.Model, 34) }),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Flexed(1, func(gtx C) D {
				return u.column(gtx, 2,
					func(gtx C) D {
						return kit.Flow(gtx, 10, th.Label(17, c.Text, dev.Name).Bold().Layout, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx C) D { return th.Mark(gtx, col, 8) }),
								layout.Rigid(layout.Spacer{Width: 6}.Layout),
								layout.Rigid(th.Label(13, col, state).Medium().Layout),
							)
						})
					},
					func(gtx C) D {
						return kit.Flow(gtx, 6, th.Label(12, c.Muted, u.modelName(m, dev.Model)+" ·").Layout,
							th.Code(12, c.TextLight, dev.Address+":"+strconv.Itoa(dev.Port)).Layout)
					},
				)
			}),
		)
	}
	if gtx.Metric.PxToDp(gtx.Constraints.Max.X) < simPageWide {
		return u.column(gtx, 10, who, func(gtx C) D { return kit.Flow(gtx, 8, acts...) })
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, who),
		layout.Rigid(func(gtx C) D { return kit.Flow(gtx, 8, acts...) }),
	)
}

// simStates is what the device says of itself, which nobody sets: it follows from
// what is set.
func (u *ui) simStates(gtx C, m *simulator.ModelInfo) D {
	p := u.sim.page
	th, tr := u.th, u.tr
	c := th.C
	said := []func(C) D{}
	for _, x := range p.data.Computed {
		if x.Group != "" && !p.homeless(x) {
			continue
		}
		said = append(said, u.simComputed(m, x))
	}
	if len(said) > 0 {
		said = append([]func(C) D{th.Label(13, c.Muted, tr.T("native.simpage.says")).Layout}, said...)
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, whole(func(gtx C) D { return kit.Flow(gtx, 16, said...) })),
		layout.Rigid(func(gtx C) D {
			if !p.data.Changed {
				return D{}
			}
			return th.Button(&p.restore, kit.Secondary, tr.T("native.simpage.restore")).WithIcon("undo-2").Smaller().Layout(gtx)
		}),
	)
}

func (u *ui) simComputed(m *simulator.ModelInfo, x simulator.PageComputed) func(C) D {
	th := u.th
	c := th.C
	text, col := u.levelSays(x.Value, x.Unit, 1), c.Text
	if x.State != nil {
		text, col = u.simText(m, x.State.Name, simulator.Spot{}), c.Kind(toneState(x.State.Tone))
	}
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				if x.State == nil {
					return D{}
				}
				return layout.Inset{Right: 7}.Layout(gtx, func(gtx C) D { return th.Mark(gtx, col, 9) })
			}),
			layout.Rigid(th.Label(13, c.TextLight, u.simText(m, x.Name, x.Spot)).Layout),
			layout.Rigid(layout.Spacer{Width: 5}.Layout),
			layout.Rigid(th.Label(13, col, text).Bold().Layout),
		)
	}
}

// simRun is a breakdown under way: what it is doing, and when that ends.
func (u *ui) simRun(gtx C, m *simulator.ModelInfo, r simulator.PageRun) D {
	p := u.sim.page
	th, tr := u.th, u.tr
	c := th.C
	name := u.simNamed(m, r.Name, r.Spot)
	now := p.own(gtx.Now)
	what := tr.T("native.simpage.untilStopped")
	if r.Brought {
		what = tr.T("native.simpilot.untilWell")
	}
	share := -1.0
	switch {
	case r.Resting:
		what = tr.T("native.simpage.comesBack", "time", lastingText(r.Next.Sub(now)))
	case len(r.Moves) > 0:
		words := make([]string, len(r.Moves))
		longest := r.Moves[0]
		for i, x := range r.Moves {
			words[i] = u.simText(m, x.Name, x.Spot) + " → " + u.levelSays(x.To, x.Unit, 1)
			if x.By.After(longest.By) {
				longest = x
			}
		}
		what = tr.T("native.simpage.moving", "what", strings.Join(words, ", "), "time", lastingText(longest.By.Sub(now)))
		if whole := longest.By.Sub(longest.From); whole > 0 {
			share = min(max(float64(now.Sub(longest.From))/float64(whole), 0), 1)
		}
	case r.Ends:
		what = tr.T("native.simpilot.mendedIn", "time", lastingText(r.Next.Sub(now)))
	case !r.Next.IsZero():
		what = tr.T("native.simpage.goesOn", "time", lastingText(r.Next.Sub(now)))
	}
	if r.Ends && len(r.Moves) > 0 {
		what += " · " + tr.T("native.simpilot.mendedIn", "time", lastingText(r.Next.Sub(now)))
	}
	rec := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 14, Right: 14, Top: 9, Bottom: 9}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "triangle-alert", 17, c.Warn) }),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Flexed(1, func(gtx C) D {
				return u.column(gtx, 5,
					func(gtx C) D {
						return kit.Flow(gtx, 10, th.Label(14, c.Text, name).Bold().Layout, th.Label(13, c.TextLight, what).Wrapped(3).Layout)
					},
					func(gtx C) D {
						if share < 0 {
							return D{}
						}
						size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(5))
						kit.Fill(gtx, c.Border, image.Rectangle{Max: size}, size.Y/2)
						kit.Fill(gtx, c.Warn, image.Rect(0, 0, int(float64(size.X)*share), size.Y), size.Y/2)
						return D{Size: size}
					},
				)
			}),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Rigid(th.Button(made(p.mends, runKey(r)), kit.Secondary, tr.T("native.simpage.mend")).Smaller().Layout),
		)
	})
	call := rec.Stop()
	box := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, kit.Mix(c.Warn, c.Card, 0.1), box, gtx.Dp(6))
	kit.Outline(gtx, c.Warn, box, gtx.Dp(6), gtx.Dp(1))
	call.Add(gtx.Ops)
	return dims
}

// simSection is a panel of the page: its title, what is said beside it, and its
// lines.
func (u *ui) simSection(gtx C, glyph, title string, head layout.Widget, parts ...layout.Widget) D {
	th := u.th
	return th.Card(gtx, 14, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		top := func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if glyph == "" {
						return D{}
					}
					return layout.Inset{Right: 7}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, glyph, 15, th.C.TextLight) })
				}),
				layout.Rigid(th.Label(14, th.C.Text, title).Bold().Layout),
				layout.Flexed(1, func(gtx C) D {
					if head == nil {
						return D{}
					}
					return layout.Inset{Left: 12}.Layout(gtx, func(gtx C) D { return layout.E.Layout(gtx, head) })
				}),
			)
		}
		return u.column(gtx, 9, append([]layout.Widget{top}, parts...)...)
	})
}

// sliderRow is a level on one line: its name, the slider, where it is, and what is
// after it.
func (u *ui) sliderRow(label string, name, value unit.Dp, slider layout.Widget, at string, after layout.Widget) layout.Widget {
	th := u.th
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(u.fixed(name, th.Label(13, th.C.TextLight, label).Wrapped(2).Layout)),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Flexed(1, slider),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Rigid(u.fixed(value, th.Code(12, th.C.Text, at).Aligned(text.End).Layout)),
			layout.Rigid(func(gtx C) D {
				if after == nil {
					return D{}
				}
				return after(gtx)
			}),
		)
	}
}

// simGroups is a section for each group of what can be set, in the file's order:
// the levels one under another, then the states side by side. The levels that are shown
// by what they are to each other (simRoles) are left to that.
func (u *ui) simGroups(m *simulator.ModelInfo) []layout.Widget {
	p := u.sim.page
	var names []string
	for i := range p.data.Controls {
		if c := &p.data.Controls[i]; !p.inRole(c) && !slices.Contains(names, c.Group) {
			names = append(names, c.Group)
		}
	}
	var out []layout.Widget
	for _, g := range names {
		out = append(out, func(gtx C) D {
			var levels, states []layout.Widget
			var called []string
			walls := map[string]bool{}
			for i := range p.data.Controls {
				if c := &p.data.Controls[i]; c.Group != g || p.inRole(c) {
					continue
				} else if p.walled(c.Each, c.Rows, c.Spot) {
					if !walls[c.Each] {
						walls[c.Each] = true
						levels = append(levels, u.simWall(m, g, c.Each))
					}
				} else if c.Level != nil {
					levels = append(levels, u.simLevel(m, c))
				} else {
					states, called = append(states, u.simState(m, c)), append(called, u.simText(m, c.Name, c.Spot))
				}
			}
			if len(states) > 0 {
				levels = append(levels, func(gtx C) D { return u.filled(gtx, max(136, u.widest(gtx, called)+simMarkRoom), 10, states...) })
			}
			title := u.simText(m, g, simulator.Spot{})
			if g == "" {
				title = u.tr.T("native.simpage.settings")
			}
			var said []func(C) D
			for _, x := range p.data.Computed {
				if x.Group == g && g != "" && !p.walled(x.Each, x.Rows, x.Spot) {
					said = append(said, u.simComputed(m, x))
				}
			}
			var head layout.Widget
			if len(said) > 0 {
				head = func(gtx C) D { return kit.Flow(gtx, 14, said...) }
			}
			return u.simSection(gtx, "", title, head, levels...)
		})
	}
	return out
}

// simWallFrom is how many of one kind there are before they are a wall of numbered
// squares, one of them set at a time, rather than each its own setting; simStackFrom is
// the same for the members of a stack, where each has several.
const (
	simWallFrom  = 8
	simStackFrom = 4
)

// walled says whether what there are rows of is a wall, at being one of them.
func (p *simPage) walled(each string, rows int, at simulator.Spot) bool {
	if rows > simWallFrom || at.Of == 0 || rows <= simStackFrom {
		return rows > simWallFrom
	}
	n := 0
	for i := range p.data.Controls {
		if c := &p.data.Controls[i]; c.Each == each && c.Row == 1 {
			n++
		}
	}
	return n > 1
}

// shows says whether a setting is on the page: of a wall, only the chosen one's are.
func (p *simPage) shows(c *simulator.PageControl) bool {
	if !p.walled(c.Each, c.Rows, c.Spot) {
		return true
	}
	w := p.walls[c.Group+"/"+c.Each]
	return w != nil && min(w.Selected, c.Rows-1)+1 == c.Row
}

// squares are those of a wall, one for each there is of what the group has many of,
// coloured by what state it is in.
func (p *simPage) squares(group, each string) (cells []kit.WallCell, spots []simulator.Spot) {
	tone := func(row int, t string) {
		if row > 0 && row <= len(cells) {
			cells[row-1].Tone, cells[row-1].Hollow = toneState(t), t == simulator.ToneOff
		}
	}
	// Of the several states of one, what is wrong with it is said first, then the
	// first its file gives it: an access point that is lost, its radio being up.
	worse := map[string]int{simulator.ToneBad: 3, simulator.ToneWarn: 2}
	said := map[int]int{}
	for i := range p.data.Controls {
		x := &p.data.Controls[i]
		if x.Group != group || x.Each != each {
			continue
		}
		if x.Row > len(cells) {
			number := spotNumber(x.Spot)
			cells = append(cells, kit.WallCell{Text: number[strings.LastIndex(number, "/")+1:], Tone: kit.StateValue})
			spots = append(spots, x.Spot)
		}
		if k := stateAt(x.States, p.at(x)); k >= 0 {
			if t := x.States[k].Tone; max(worse[t], 1) > said[x.Row] {
				said[x.Row] = max(worse[t], 1)
				tone(x.Row, t)
			}
		}
	}
	// What is worked out of each says more than what it is set to: a port that is up,
	// of a member that is not there.
	for _, x := range p.data.Computed {
		if x.Group == group && x.Each == each && x.State != nil {
			tone(x.Row, x.State.Tone)
		}
	}
	return cells, spots
}

// simWall is all there is of each of the many of a group — the ports of a switch —
// as numbered squares, and the settings of the one that is chosen.
func (u *ui) simWall(m *simulator.ModelInfo, group, each string) layout.Widget {
	p := u.sim.page
	th := u.th
	c := th.C
	chosen := made(p.walls, group+"/"+each)
	cells, spots := p.squares(group, each)
	row := min(chosen.Selected, len(cells)-1) + 1
	var levels, states, said []layout.Widget
	for i := range p.data.Controls {
		if x := &p.data.Controls[i]; x.Group == group && x.Each == each && x.Row == row {
			if x.Level != nil {
				levels = append(levels, u.simLevel(m, x))
			} else {
				states = append(states, u.simState(m, x))
			}
		}
	}
	for _, x := range p.data.Computed {
		if x.Group == group && x.Each == each && x.Row == row {
			said = append(said, u.simComputed(m, x))
		}
	}
	return func(gtx C) D {
		var parts []layout.Widget
		for from := 0; from < len(cells); {
			to := from + 1
			for to < len(cells) && spots[to].Of == spots[from].Of {
				to++
			}
			line := th.Wall(chosen, from, cells[from:to])
			of := spots[from].Of
			member, _, _ := strings.Cut(spotNumber(spots[from]), "/")
			parts = append(parts, func(gtx C) D {
				if of == 0 {
					return line.Layout(gtx)
				}
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(u.fixed(22, func(gtx C) D {
						return layout.Inset{Top: 4}.Layout(gtx, th.Code(12, c.Muted, member).Layout)
					})),
					layout.Flexed(1, line.Layout),
				)
			})
			from = to
		}
		if len(said) > 0 {
			parts = append(parts, func(gtx C) D {
				flow := make([]func(C) D, len(said))
				for i, w := range said {
					flow[i] = w
				}
				return kit.Flow(gtx, 14, flow...)
			})
		}
		parts = append(parts, levels...)
		if len(states) > 0 {
			parts = append(parts, func(gtx C) D { return u.filled(gtx, 136, 10, states...) })
		}
		return u.column(gtx, 8, parts...)
	}
}

// simMarkRoom is what the mark before a state's name takes, and a little more.
const simMarkRoom = 16

// widest is the room the longest of names takes, no more than there is: a name cut
// short says no more which setting it is.
func (u *ui) widest(gtx C, names []string) unit.Dp {
	gtx.Constraints.Min = image.Point{}
	most := 0
	for _, n := range names {
		drawn := op.Record(gtx.Ops)
		most = max(most, u.th.Label(12, u.th.C.TextLight, n).Layout(gtx).Size.X)
		drawn.Stop()
	}
	return gtx.Metric.PxToDp(most)
}

// filled lays cells out side by side, as many to a row as there is room for at
// that width, all as wide.
func (u *ui) filled(gtx C, least unit.Dp, gap unit.Dp, cells ...layout.Widget) D {
	per := max(1, (gtx.Constraints.Max.X+gtx.Dp(gap))/(gtx.Dp(least)+gtx.Dp(gap)))
	var rows []layout.Widget
	for i := 0; i < len(cells); i += per {
		rows = append(rows, func(gtx C) D {
			var row []layout.FlexChild
			for j := range per {
				if j > 0 {
					row = append(row, layout.Rigid(layout.Spacer{Width: gap}.Layout))
				}
				row = append(row, layout.Flexed(1, func(gtx C) D {
					if i+j >= len(cells) {
						return D{Size: image.Pt(gtx.Constraints.Max.X, 0)}
					}
					return cells[i+j](gtx)
				}))
			}
			return layout.Flex{}.Layout(gtx, row...)
		})
	}
	return u.column(gtx, gap, rows...)
}

func (u *ui) simState(m *simulator.ModelInfo, c *simulator.PageControl) layout.Widget {
	p := u.sim.page
	th := u.th
	names := make([]string, len(c.States))
	for i, s := range c.States {
		names[i] = u.simText(m, s.Name, simulator.Spot{})
	}
	col := th.C.Muted
	if i := stateAt(c.States, p.at(c)); i >= 0 {
		col = th.C.Kind(toneState(c.States[i].Tone))
	}
	return func(gtx C) D {
		return u.column(gtx, 4,
			func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return th.Mark(gtx, col, 8) }),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Flexed(1, th.Label(12, th.C.TextLight, u.simText(m, c.Name, c.Spot)).Layout),
					layout.Rigid(func(gtx C) D {
						if !c.ByHand || c.Held != "" {
							return D{}
						}
						return th.Tip(made(p.tips, c.Key), u.tr.T("native.simpilot.releaseHint")).Layout(gtx, th.IconButton(made(p.modes, c.Key), "undo-2").Smaller().Layout)
					}),
				)
			},
			func(gtx C) D {
				return th.Select(made(p.states, c.Key), names...).Called(u.simText(m, c.Name, c.Spot)).Wide(gtx.Metric.PxToDp(gtx.Constraints.Max.X)).Layout(gtx)
			},
		)
	}
}

// simBreakdowns is what the device breaks down with, each started by a button.
func (u *ui) simBreakdowns(gtx C, dev app.SimulatedDevice, m *simulator.ModelInfo) D {
	p := u.sim.page
	th, tr := u.th, u.tr
	c := th.C
	var parts []layout.Widget
	if !dev.Running {
		parts = append(parts, u.sub(tr.T("native.simpage.startFirst")))
	}
	for i := range p.data.Breakdowns {
		b := &p.data.Breakdowns[i]
		r := made(p.breaks, b.ID)
		parts = append(parts, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					return u.column(gtx, 1, th.Label(13, c.Text, u.simText(m, b.Name, simulator.Spot{})).Medium().Wrapped(2).Layout,
						func(gtx C) D {
							if b.Note == "" {
								return D{}
							}
							return th.Label(12, c.Muted, u.simText(m, b.Note, simulator.Spot{})).Wrapped(3).Layout(gtx)
						})
				}),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(func(gtx C) D {
					if b.Rows < 2 {
						return D{}
					}
					rows := make([]string, b.Rows)
					for j := range rows {
						rows[j] = tr.T("native.simpage.nth", "n", spotNumber(b.Spot(j+1)))
					}
					return layout.Inset{Right: 6}.Layout(gtx, th.Select(&r.which, rows...).Wide(80).Called(tr.T("native.heard.which")).Layout)
				}),
				layout.Rigid(th.Button(&r.run, kit.Secondary, tr.T("native.simpage.run")).WithIcon("play").Smaller().Off(!dev.Running).Layout),
				layout.Rigid(func(gtx C) D {
					if m == nil || !m.Custom {
						return D{}
					}
					return layout.Inset{Left: 4}.Layout(gtx, func(gtx C) D {
						if p.dropping == b.ID {
							return th.Button(&r.drop, kit.Danger, tr.T("simulator.confirmDelete")).Smaller().Layout(gtx)
						}
						return th.IconButton(&r.drop, "trash-2").Smaller().Layout(gtx)
					})
				}),
			)
		})
	}
	if len(p.data.Breakdowns) > 0 {
		parts = append(parts, u.simMishaps)
	}
	return u.simSection(gtx, "zap", tr.T("native.simpage.breakdowns"),
		th.Button(&p.create, kit.Tertiary, tr.T("native.simpage.create")).WithIcon("plus").Smaller().Layout, parts...)
}

// simChanges is what changed, the newest first, as a manager that reads the device
// finds it.
func (u *ui) simChanges(gtx C, dev app.SimulatedDevice, m *simulator.ModelInfo) D {
	p := u.sim.page
	th, tr := u.th, u.tr
	c := th.C
	list := p.data.Changes
	var parts []layout.Widget
	if len(list) == 0 {
		parts = append(parts, u.sub(tr.T("native.simpage.noChange")))
	}
	shown := len(list)
	if !p.allChanges {
		shown = min(shown, simChangesShown)
	}
	for i := range shown {
		x := list[len(list)-1-i]
		parts = append(parts, func(gtx C) D {
			kind, col, name, said := u.simChange(dev, m, x)
			at := clockText(x.At, tr.Locale())
			if now := p.own(gtx.Now); x.At.Local().YearDay() != now.Local().YearDay() {
				at = u.dayAndTime(x.At)
			}
			why := u.simWhy(m, x.Why)
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(u.fixed(86, th.Code(12, c.Muted, at).Layout)),
				layout.Rigid(u.fixed(104, th.Label(12, col, kind).Medium().Layout)),
				layout.Flexed(1, func(gtx C) D {
					because := th.Label(12, c.Muted, why).Wrapped(2).Layout
					if why == "" {
						return name(gtx)
					} else if gtx.Metric.PxToDp(gtx.Constraints.Max.X) < 520 {
						return u.column(gtx, 1, name, because)
					}
					return layout.Flex{}.Layout(gtx, layout.Flexed(1, name), layout.Rigid(layout.Spacer{Width: 12}.Layout), layout.Flexed(1, because))
				}),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(300))
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return th.Label(12, c.TextLight, said).Aligned(text.End).Wrapped(2).Layout(gtx)
				}),
			)
		})
	}
	var head layout.Widget
	if len(list) > simChangesShown {
		label := tr.T("native.simpage.allChanges", "count", len(list))
		if p.allChanges {
			label = tr.T("native.simpage.lastChanges")
		}
		head = th.Button(&p.more, kit.Tertiary, label).Smaller().Layout
	}
	return u.simSection(gtx, "history", tr.T("native.simpilot.changes"), head, parts...)
}

// simChange is a line of what changed: its kind, what it is about, and what it says.
func (u *ui) simChange(dev app.SimulatedDevice, m *simulator.ModelInfo, x simulator.Change) (kind string, col color.NRGBA, name layout.Widget, said string) {
	th, tr := u.th, u.tr
	c := th.C
	switch x.Kind {
	case simulator.ChangeNotification:
		said = tr.T("native.simpage.sentNowhere")
		if len(x.Sent) > 0 {
			to := slices.Clone(x.Sent)
			if u.anon.on {
				for i := range to {
					to[i] = maskString(to[i])
				}
			}
			said = tr.T("native.simpage.sentTo", "where", strings.Join(to, ", "))
		} else if !dev.Running {
			said = ""
		}
		name := x.Name
		if x.Others > 0 {
			name = tr.T("native.simpage.others", "name", name, "count", x.Others)
		}
		return tr.T("native.simpage.notification"), c.OID, th.Code(12, c.Text, name).Layout, said
	case simulator.ChangeBreakdown, simulator.ChangeMended:
		what := u.simNamed(m, x.Name, x.Spot)
		kind, col = tr.T("native.simpage.breakdown"), c.Warn
		if x.Kind == simulator.ChangeMended {
			kind, col = tr.T("native.simpage.over"), c.Good
		}
		return kind, col, th.Label(12, c.Text, what).Layout, ""
	}
	if x.Kind == simulator.ChangeStarted {
		return tr.T("native.simpilot.started"), c.Accent, th.Label(12, c.Text, tr.T("native.simpilot.startedSays")).Wrapped(2).Layout, ""
	}
	if x.Kind == simulator.ChangeRefused {
		return tr.T("native.simpage.refused"), c.Bad, th.Label(12, c.Text, x.Name).Wrapped(2).Layout, ""
	}
	object := x.Object
	if object == "" {
		object = x.OID
	}
	if x.Others > 0 {
		object = tr.T("native.simpage.others", "name", object, "count", x.Others)
	}
	switch x.Kind {
	case simulator.ChangeGone:
		return tr.T("native.simpage.gone"), c.Warn, th.Code(12, c.Text, object).Layout, x.From
	case simulator.ChangeBack:
		return tr.T("native.simpage.back"), c.Good, th.Code(12, c.Text, object).Layout, x.To
	}
	said = x.From + " → " + x.To
	if x.Over > 0 {
		said = tr.T("native.simpage.within", "change", said, "time", lastingText(x.Over))
	}
	return tr.T("native.simpage.value"), c.TextLight, th.Code(12, c.Text, object).Layout, said
}
