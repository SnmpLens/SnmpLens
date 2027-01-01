package native

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/theme"
)

// How the window looks (design/themes.md): a theme, light or dark, how much room there is
// around things and how large the text is. It is chosen in Settings › General and drawn as
// it is chosen, before it is saved: a look is judged by looking at it.

// themeSource is what the window asks of the application about the themes.
type themeSource interface {
	Themes() []*theme.Theme
	ThemeOf(id string) *theme.Theme
	ImportThemes(paths []string) []app.ThemeImport
	RemoveTheme(id string) error
}

// wear takes the look the settings say.
func (u *ui) wear(g app.GeneralSettings) {
	u.m.setTheme(g.Theme)
	u.m.setLook(g.Look, u.app.ThemeOf(g.Look.Theme))
}

// dress takes the colours of the theme the window is to be drawn in, at the
// start of every frame: the desktop may switch while the window is open.
func (u *ui) dress() {
	mode, look, worn := u.m.looks()
	if g := &u.settings.general; u.settings.open && g.look.shown {
		mode, look, worn = app.Themes[g.theme.Selected], g.look.read(), g.look.worn()
	}
	dark := u.m.darkIn(mode)
	if worn != nil && !worn.Has(dark) {
		dark = !dark // it has one side, which is the one it is worn on
	}
	u.th.Wear(worn)
	u.th.Compact(look.Density == app.Compact)
	u.th.SetDark(dark)
	u.zoom = float32(look.TextSize) / 100
}

// zoomed is a frame at the size chosen for the text. Everything grows with it, the room
// around it and what is drawn beside it as well: a row that kept its height would cut its
// text.
func (u *ui) zoomed(gtx C) C {
	if u.zoom > 0 {
		gtx.Metric.PxPerDp *= u.zoom
		gtx.Metric.PxPerSp *= u.zoom
	}
	return gtx
}

// lookForm is the look as it is being chosen.
type lookForm struct {
	// shown says that the form holds one: the settings were opened.
	shown         bool
	themes        []*theme.Theme
	cards         map[string]*themeCard
	id            string
	density, size kit.Choice
	add, export   widget.Clickable
	remove        widget.Clickable
	// removing is a theme of the person's about to go, once they said so.
	removing            bool
	removeDlg           kit.Dialog
	removeYes, removeNo widget.Clickable
	exportTip           kit.Tip
	asking              bool
	// says is why a file was not taken.
	says []string
}

// themeCard is a theme among those offered.
type themeCard struct {
	click widget.Clickable
	tip   kit.Tip
	// sides are its colours, dark then light.
	sides [2]kit.Colours
}

func (l *lookForm) load(v app.Look, themes []*theme.Theme) {
	*l = lookForm{shown: true, id: v.Theme, cards: map[string]*themeCard{}}
	l.density.Selected = max(0, indexIn(app.Densities, v.Density))
	l.size.Selected = 1
	for i, n := range app.TextSizes {
		if n == v.TextSize {
			l.size.Selected = i
		}
	}
	l.offer(themes)
}

// offer has these to choose from.
func (l *lookForm) offer(themes []*theme.Theme) {
	l.themes = themes
	for _, t := range themes {
		card := l.cards[t.ID]
		if card == nil {
			card = &themeCard{}
			l.cards[t.ID] = card
		}
		for i, dark := range []bool{true, false} {
			if t.Has(dark) {
				card.sides[i] = kit.ColoursOf(t, dark)
			}
		}
	}
}

// worn is the theme chosen, nil for one that is not there, which is drawn as the default.
func (l *lookForm) worn() *theme.Theme {
	for _, t := range l.themes {
		if t.ID == l.id {
			return t
		}
	}
	return nil
}

func (l *lookForm) read() app.Look {
	return app.Look{Theme: l.id, Density: app.Densities[l.density.Selected], TextSize: app.TextSizes[l.size.Selected]}
}

// lookUpdate reads what was done to it.
func (u *ui) lookUpdate(gtx C) {
	g := &u.settings.general
	l := &g.look
	again := g.theme.Update(gtx)
	again = l.density.Update(gtx) || again
	again = l.size.Update(gtx) || again
	for _, t := range l.themes {
		if l.cards[t.ID].click.Clicked(gtx) {
			l.id, again = t.ID, true
			l.says = nil
		}
	}
	if again {
		// The window is dressed at the start of a frame, and this one has begun.
		gtx.Execute(op.InvalidateCmd{})
	}
	if l.add.Clicked(gtx) && !l.asking {
		u.importThemes()
	}
	worn := l.worn()
	if worn == nil {
		return
	}
	if l.export.Clicked(gtx) {
		u.saveExport(export{name: worn.Slug() + "-copy.json", filter: jsonFilter, data: worn.Copy()})
	}
	if l.remove.Clicked(gtx) && worn.IsCustom() {
		l.removing = true
	}
	if !l.removing {
		return
	}
	if l.removeNo.Clicked(gtx) || l.removeDlg.Dismissed(gtx) {
		l.removing = false
	}
	if l.removeYes.Clicked(gtx) {
		l.removing = false
		if err := u.app.RemoveTheme(worn.ID); err != nil {
			u.failed(err)
			return
		}
		l.id = theme.Default
		l.offer(u.app.Themes())
		u.wear(u.app.GeneralSettings()) // it may be the one that is kept
		gtx.Execute(op.InvalidateCmd{})
	}
}

// removeThemeDialog asks before a file of the person's goes.
func (u *ui) removeThemeDialog(gtx C) {
	l := &u.settings.general.look
	worn := l.worn()
	if worn == nil {
		return
	}
	th, tr := u.th, u.tr
	th.Dialog(&l.removeDlg, tr.T("native.themes.remove", "name", worn.Name)).WithIcon("trash-2").Wide(460).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, th.Label(14, th.C.Text, tr.T("native.themes.removeAsk", "name", worn.Name)).Wrapped(6).Layout)
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
				layout.Rigid(th.Button(&l.removeNo, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&l.removeYes, kit.Danger, tr.T("common.delete")).Layout),
			)
		})
}

// importThemes asks for files, adds the themes that are in them and has the last one chosen.
func (u *ui) importThemes() {
	l := &u.settings.general.look
	l.asking, l.says = true, nil
	files, src := u.files, u.app
	ask := app.FileDialog{Title: u.tr.T("native.themes.import"), Filters: []app.FileFilter{jsonFilter}}
	go func() {
		paths, err := files.OpenFiles(ask)
		var got []app.ThemeImport
		if len(paths) > 0 {
			got = src.ImportThemes(paths)
		}
		u.m.post(func() {
			l.asking = false
			if err != nil {
				u.failed(err)
			}
			if len(got) == 0 || !l.shown {
				return
			}
			l.offer(src.Themes())
			u.wear(src.GeneralSettings()) // the one that is kept may have been replaced
			for _, r := range got {
				if r.Err != nil {
					l.says = append(l.says, u.tr.T("native.themes.refused", "file", r.File, "why", u.themeProblem(r.Err)))
					continue
				}
				l.id = r.Theme.ID
			}
		})
	}()
}

// themeProblem is why a file is no theme, in the window's words, with where it says so.
func (u *ui) themeProblem(err error) string {
	problems := theme.Problems(err)
	if len(problems) == 0 {
		return u.reason(err)
	}
	const most = 3
	var out []string
	for _, p := range problems[:min(len(problems), most)] {
		s := u.themeWords(p)
		if p.Field != "" {
			s = p.Field + ": " + s
		}
		out = append(out, s)
	}
	if n := len(problems) - most; n > 0 {
		out = append(out, u.tr.T("native.themes.more", "count", n))
	}
	return strings.Join(out, " · ")
}

func (u *ui) themeWords(p theme.Problem) string {
	tr := u.tr
	switch p.Code {
	case theme.NewFormat:
		return tr.T("native.themes.err.newFormat")
	case theme.TooLarge:
		return tr.T("native.themes.err.tooLarge")
	case theme.Unknown:
		return tr.T("native.themes.err.unknown")
	case theme.Missing:
		return tr.T("native.themes.err.missing")
	case theme.NotColour:
		return tr.T("native.themes.err.colour", "value", p.Value)
	case theme.NotText:
		return tr.T("native.themes.err.text")
	case theme.BadID:
		return tr.T("native.themes.err.id")
	case theme.NoSide:
		return tr.T("native.themes.err.side")
	case theme.WrongType:
		return tr.T("native.themes.err.type")
	}
	return tr.T("native.themes.err.notATheme")
}

// hardToRead are the pairs of a person's own theme that have too little contrast, on the
// side it is shown on: accepted all the same, since it is their window.
func (u *ui) hardToRead(t *theme.Theme) string {
	if t == nil || !t.IsCustom() {
		return ""
	}
	weak := t.Weak(u.th.C.Dark)
	if len(weak) == 0 {
		return ""
	}
	const most = 3
	var pairs []string
	for _, w := range weak[:min(len(weak), most)] {
		pairs = append(pairs, fmt.Sprintf("%s / %s (%.1f:1)", w.Of, w.On, w.Ratio))
	}
	if n := len(weak) - most; n > 0 {
		pairs = append(pairs, u.tr.T("native.themes.more", "count", n))
	}
	return u.tr.T("native.themes.weak", "pairs", strings.Join(pairs, ", "))
}

// lookSection is the fieldset.
func (u *ui) lookSection(gtx C) D {
	g := &u.settings.general
	l := &g.look
	th, tr := u.th, u.tr
	return th.Section(gtx, tr.T("native.themes.title"), "palette", func(gtx C) D {
		worn := l.worn()
		if worn == nil {
			worn = theme.Get(theme.Default)
		}
		rows := []layout.Widget{
			func(gtx C) D { return u.lookMode(gtx, worn) },
			func(gtx C) D {
				var cards []func(C) D
				for _, t := range l.themes {
					cards = append(cards, func(gtx C) D { return u.themeCard(gtx, t, t == worn) })
				}
				return kit.Flow(gtx, 10, cards...)
			},
		}
		for _, s := range l.says {
			rows = append(rows, th.Label(12, th.C.Bad, s).Wrapped(4).Layout)
		}
		if s := u.hardToRead(worn); s != "" {
			rows = append(rows, th.Label(12, th.C.Warn, s).Wrapped(4).Layout)
		}
		rows = append(rows, func(gtx C) D {
			buttons := []func(C) D{
				th.Button(&l.add, kit.Secondary, tr.T("native.themes.import")).WithIcon("upload").Smaller().Off(l.asking).Layout,
				th.Tip(&l.exportTip, tr.T("native.themes.exportHint")).Of(
					th.Button(&l.export, kit.Secondary, tr.T("native.themes.export")).WithIcon("download").Smaller().Layout),
			}
			if worn.IsCustom() {
				buttons = append(buttons, th.Button(&l.remove, kit.Danger, tr.T("native.themes.remove", "name", worn.Name)).WithIcon("trash-2").Smaller().Layout)
			}
			return kit.Flow(gtx, 8, buttons...)
		}, func(gtx C) D {
			sizes := make([]string, len(app.TextSizes))
			for i, n := range app.TextSizes {
				sizes[i] = fmt.Sprintf("%d %%", n)
			}
			return layout.Inset{Top: 4}.Layout(gtx, func(gtx C) D {
				return u.formGrid(gtx,
					func(gtx C) D {
						return u.labelled(gtx, tr.T("native.themes.textSize"), th.Segmented(&l.size, sizes...).Layout)
					},
					func(gtx C) D {
						return u.labelled(gtx, tr.T("native.themes.density"),
							th.Segmented(&l.density, tr.T("native.themes.comfortable"), tr.T("native.themes.compact")).Layout)
					})
			})
		})
		return u.rows(gtx, 12, rows...)
	})
}

// lookMode is light, dark or the system's, which a theme with one side has no use for.
func (u *ui) lookMode(gtx C, worn *theme.Theme) D {
	th, tr := u.th, u.tr
	both, only := worn.Has(true) && worn.Has(false), ""
	switch {
	case !worn.Has(false):
		only = tr.T("native.themes.darkOnly")
	case !worn.Has(true):
		only = tr.T("native.themes.lightOnly")
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(400))
			return th.Segmented(&u.settings.general.theme,
				tr.T("settings.general.themeSystem"), tr.T("settings.general.themeDark"), tr.T("settings.general.themeLight"),
			).WithIcons("monitor", "moon", "sun").Off(!both).Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Flexed(1, th.Label(12, th.C.Muted, only).Wrapped(2).Layout))
}

// A card is a small window: what is in it is placed as on one of 132 by 78.
const (
	cardWide, cardHigh = unit.Dp(112), unit.Dp(66)
	drawnWide          = 132
	drawnHigh          = 78
)

// themeCard is a theme as a small window drawn in it, on the side it would be worn on, with
// its name under it.
func (u *ui) themeCard(gtx C, t *theme.Theme, on bool) D {
	card := u.settings.general.look.cards[t.ID]
	th, c := u.th, u.th.C
	dark := u.m.darkIn(app.Themes[u.settings.general.theme.Selected])
	if !t.Has(dark) {
		dark = !dark
	}
	in := card.sides[1]
	if dark {
		in = card.sides[0]
	}
	by := t.Author
	if t.Licence != "" {
		by += " · " + t.Licence
	}
	return th.Tip(&card.tip, strings.TrimPrefix(by, " · ")).Layout(gtx, func(gtx C) D {
		return th.Among(gtx, &u.settings.general.look, &card.click, "", on, func(gtx C) D {
			size := image.Pt(gtx.Dp(cardWide), gtx.Dp(cardHigh))
			gtx.Constraints = layout.Constraints{Max: image.Pt(size.X, gtx.Constraints.Max.Y)}
			edge, width := c.Border, gtx.Dp(1)
			switch {
			case on:
				edge, width = c.Accent, gtx.Dp(2)
			case card.click.Hovered():
				edge = c.BorderHover
			}
			miniature(gtx, in, size)
			kit.Outline(gtx, edge, image.Rectangle{Max: size}, gtx.Dp(6), width)
			if gtx.Focused(&card.click) {
				kit.FocusRing(gtx, th, size, gtx.Dp(6))
			}
			defer op.Offset(image.Pt(0, size.Y+gtx.Dp(5))).Push(gtx.Ops).Pop()
			fg := c.TextLight
			if on {
				fg = c.Text
			}
			name := layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if !on {
						return D{}
					}
					return layout.Inset{Right: 4}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "check", 13, c.Accent) })
				}),
				layout.Rigid(func(gtx C) D {
					l := th.Label(12, fg, t.Name)
					if on {
						l = l.Medium()
					}
					return l.Layout(gtx)
				}))
			pointer.CursorPointer.Add(gtx.Ops)
			return D{Size: image.Pt(size.X, size.Y+gtx.Dp(5)+name.Size.Y)}
		})
	})
}

// miniature is a window in a theme's colours: its header, a panel with the tree's hues, a
// page with a button, a curve and the three states.
func miniature(gtx C, c kit.Colours, size image.Point) {
	defer clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(6)).Push(gtx.Ops).Pop()
	px := float32(size.X) / drawnWide
	dp := func(x, y, w, h float32) image.Rectangle {
		at := func(v float32) int { return int(v*px + 0.5) }
		return image.Rect(at(x), at(y), at(x+w), at(y+h))
	}
	bar := func(col color.NRGBA, x, y, w, h float32) { kit.Fill(gtx, col, dp(x, y, w, h), dp(0, 0, h/2, h/2).Dy()) }
	kit.Fill(gtx, c.Bg, image.Rectangle{Max: size}, 0)
	kit.Fill(gtx, c.Card, dp(0, 13, 42, drawnHigh), 0)
	kit.Fill(gtx, c.Border, dp(42, 13, 1, drawnHigh), 0)
	kit.Fill(gtx, c.Cell, dp(0, 0, drawnWide, 13), 0)
	kit.Fill(gtx, c.Border, dp(0, 13, drawnWide, 1), 0)
	bar(c.Accent, 7, 5, 4, 4)
	bar(c.Text, 14, 5.5, 18, 3)
	bar(c.Muted, 50, 5.5, 14, 3)
	bar(c.Muted, 70, 5.5, 14, 3)
	for i, h := range []kit.Hue{kit.HueYellow, kit.HueBlue, kit.HueGreen, kit.HueViolet, kit.HueRed} {
		y := 21 + float32(i)*11
		bar(c.Hue(h), 7, y, 5, 5)
		bar(c.TextLight, 15, y+1, []float32{20, 16, 21, 13, 18}[i], 3)
	}
	bar(c.Text, 50, 21, 34, 4)
	bar(c.Muted, 50, 29, 48, 3)
	kit.Fill(gtx, c.Fill, dp(100, 19, 25, 11), gtx.Dp(3))
	bar(c.OnFill, 106, 23, 13, 3)
	kit.Fill(gtx, c.Card, dp(50, 38, 75, 24), gtx.Dp(3))
	kit.Outline(gtx, c.Border, dp(50, 38, 75, 24), gtx.Dp(3), max(1, int(px)))
	for i, line := range [][]float32{{57, 52, 54, 46, 48, 42, 45}, {50, 53, 49, 55, 51, 56, 53}} {
		var p clip.Path
		p.Begin(gtx.Ops)
		for j, y := range line {
			at := f32.Pt((54+float32(j)*11)*px, y*px)
			if j == 0 {
				p.MoveTo(at)
			} else {
				p.LineTo(at)
			}
		}
		paint.FillShape(gtx.Ops, c.Series(i), clip.Stroke{Path: p.End(), Width: 1.4 * px}.Op())
	}
	for i, col := range []color.NRGBA{c.Good, c.Warn, c.Bad} {
		bar(col, 50+float32(i)*15, 67, 10, 5)
	}
}
