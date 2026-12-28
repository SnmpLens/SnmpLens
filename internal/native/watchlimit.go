package native

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/watch"
)

// limitForm changes what some values are held to: one, or all those that are compared.
// What is set here is a device's own, and stays when its model is changed.
type limitForm struct {
	of     []*watchedValue
	name   string
	unit   string
	dlg    kit.Dialog
	max    widget.Editor
	min    widget.Editor
	mins   widget.Editor
	alerts widget.Bool
	// states are those of a state, any of which may be wrong; nil for a figure.
	states []limitState

	save, model, cancel widget.Clickable
	wrong               bool
	// shared is how many other devices the same session reads: theirs changes too.
	shared int
	// keep is what is done of it, in the place of holding the values to it.
	keep func(*storage.Thresholds)
}

type limitState struct {
	value, word string
	wrong       *widget.Bool
}

// setLimitsOf opens it on a value of a part.
func (u *ui) setLimitsOf(part *watchedPart, v *watchedValue) {
	name := u.deviceName(v.target) + " · " + u.anon.shownText(part.name)
	if own := u.shownOwn(part, v); own != "" {
		name += ", " + own
	}
	u.setLimits(name, []*watchedValue{v})
}

func (u *ui) setLimits(name string, of []*watchedValue) {
	f := &limitForm{of: of, name: name, unit: of[0].unit}
	for _, e := range []*widget.Editor{&f.max, &f.min, &f.mins} {
		e.SingleLine, e.Submit = true, true
	}
	f.mins.Filter = "0123456789"
	write := func(e *widget.Editor, v *float64) {
		if v != nil {
			e.SetText(writeFigure(*v))
		}
	}
	f.alerts.Value = true
	f.mins.SetText("5")
	if b := of[0].band; b != nil {
		write(&f.max, b.Max)
		write(&f.min, b.Min)
		f.mins.SetText(trim(float64(b.ForSeconds) / 60))
		f.alerts.Value = b.AlertEnabled
	}
	if w := of[0].states; w != nil {
		wrong := wrongStates(of[0].band, w)
		for _, value := range slices.SortedFunc(maps.Keys(w.Labels), kit.NaturalCompare) {
			f.states = append(f.states, limitState{value, w.Labels[value], &widget.Bool{Value: slices.Contains(wrong, value)}})
		}
	}
	for _, v := range of {
		f.shared = max(f.shared, len(v.session.Targets)-1)
	}
	u.watching.limits = f
}

// band is what the form says, nil and true for no limit at all.
func (f *limitForm) band() (*storage.Thresholds, bool) {
	read := func(e *widget.Editor) (*float64, bool) { return readFigure(e.Text()) }
	b := &storage.Thresholds{AlertEnabled: f.alerts.Value, Own: true}
	var okMax, okMin bool
	b.Max, okMax = read(&f.max)
	b.Min, okMin = read(&f.min)
	mins, okFor := read(&f.mins)
	if !okMax || !okMin || !okFor || b.Max != nil && b.Min != nil && *b.Min >= *b.Max {
		return nil, false
	}
	if mins != nil {
		b.ForSeconds = int(min(*mins, 24*60) * 60)
	}
	if f.states != nil {
		b.Min, b.Max = nil, nil // which said it before states could be named
		for _, s := range f.states {
			if s.wrong.Value {
				if b.Is == nil {
					b.Is = map[string]string{}
				}
				b.Is[s.value] = s.word
			}
		}
	}
	return b, true
}

// keepLimits gives each of the form's values a band, or its model's again for nil.
func (u *ui) keepLimits(f *limitForm, band *storage.Thresholds) {
	by := map[string]map[string]*storage.Thresholds{}
	for _, v := range f.of {
		id := v.session.ID
		if by[id] == nil {
			by[id] = map[string]*storage.Thresholds{}
		}
		if by[id][v.reading] = nil; band != nil {
			b := *band
			b.Own = !v.hand
			by[id][v.reading] = &b
		}
	}
	src := u.app
	go func() {
		for id, limits := range by {
			s, err := src.SetLimits(id, limits)
			if err != nil {
				u.failed(err)
				return
			}
			u.m.putSession(s)
		}
	}()
}

// limitView is the dialog.
func (u *ui) limitView(gtx C, f *limitForm) {
	th, tr := u.th, u.tr
	c := th.C
	if f.dlg.Dismissed(gtx) || f.cancel.Clicked(gtx) {
		u.watching.limits = nil
		return
	}
	done := submitted(gtx, &f.max)
	done = submitted(gtx, &f.min) || done
	done = submitted(gtx, &f.mins) || done
	if f.save.Clicked(gtx) || done {
		band, ok := f.band()
		if f.wrong = !ok; ok {
			if f.keep != nil {
				f.keep(band)
			} else {
				u.keepLimits(f, band)
			}
			u.watching.limits = nil
			return
		}
	}
	if f.model.Clicked(gtx) {
		u.keepLimits(f, nil)
		u.watching.limits = nil
		return
	}
	own := slices.ContainsFunc(f.of, func(v *watchedValue) bool { return v.band != nil && v.band.Own && !v.hand })
	named := func(name string, e *widget.Editor, unitText string) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(th.Label(12, c.Muted, name).Layout),
				layout.Rigid(layout.Spacer{Height: 4}.Layout),
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							gtx.Constraints.Max.X = gtx.Dp(96)
							gtx.Constraints.Min.X = gtx.Constraints.Max.X
							return th.Field(e, "").Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(th.Label(13, c.TextLight, unitText).Layout))
				}))
		}
	}
	th.Dialog(&f.dlg, tr.T("native.watch.limit.title")).WithIcon("sliders-horizontal").Wide(520).Fitted().Layout(gtx,
		func(gtx C) D {
			said := []string{}
			if len(f.of) > 1 {
				said = append(said, tr.T("native.watch.limit.several", "count", len(f.of)))
			}
			if f.shared > 0 {
				said = append(said, tr.T("native.watch.stopShared", "count", f.shared))
			}
			parts := []layout.FlexChild{
				layout.Rigid(th.Label(13, c.Text, f.name).Medium().Wrapped(2).Layout),
				layout.Rigid(layout.Spacer{Height: 12}.Layout),
				layout.Rigid(func(gtx C) D {
					during := named(tr.T("native.watch.limit.during"), &f.mins, "min")
					if f.states == nil {
						return kit.Flow(gtx, 18, named(tr.T("native.watch.limit.max"), &f.max, f.unit), named(tr.T("native.watch.limit.min"), &f.min, f.unit), during)
					}
					return u.rows(gtx, 10, u.fld(tr.T("native.watch.limit.whenTitle"), func(gtx C) D {
						ticks := make([]func(C) D, len(f.states))
						for i, s := range f.states {
							ticks[i] = th.Checkbox(s.wrong, u.word(s.word)).Layout
						}
						return kit.Flow(gtx, 14, ticks...)
					}, ""), during)
				}),
				layout.Rigid(layout.Spacer{Height: 12}.Layout),
				layout.Rigid(th.Checkbox(&f.alerts, tr.T("native.watch.limit.alerts")).Layout),
			}
			for _, s := range said {
				parts = append(parts, layout.Rigid(layout.Spacer{Height: 8}.Layout), layout.Rigid(th.Label(12, c.Muted, s).Wrapped(3).Layout))
			}
			if f.wrong {
				parts = append(parts, layout.Rigid(layout.Spacer{Height: 8}.Layout), layout.Rigid(th.Label(12, c.Bad, tr.T("native.watch.limit.wrong")).Wrapped(2).Layout))
			}
			return layout.UniformInset(20).Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
			})
		},
		func(gtx C) D {
			parts := []layout.FlexChild{layout.Flexed(1, func(gtx C) D {
				if !own {
					return D{Size: gtx.Constraints.Min}
				}
				return th.Button(&f.model, kit.Tertiary, tr.T("native.watch.limit.asModel")).Layout(gtx)
			}),
				layout.Rigid(th.Button(&f.cancel, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(th.Button(&f.save, kit.Primary, tr.T("common.save")).Layout)}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, parts...)
		})
}

// readFigure reads a figure as a person writes one: 50, 1,5, 50M or 50 Mbit/s. An empty text
// is none, and true.
func readFigure(s string) (*float64, bool) {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", ".")
	if s == "" {
		return nil, true
	}
	digits := strings.TrimLeft(s, "+-.0123456789")
	times := 1.0
	switch rest := strings.TrimSpace(digits); {
	case rest == "":
	case strings.HasPrefix(rest, "k"), strings.HasPrefix(rest, "K"):
		times = 1e3
	case strings.HasPrefix(rest, "M"):
		times = 1e6
	case strings.HasPrefix(rest, "G"):
		times = 1e9
	case strings.HasPrefix(rest, "T"):
		times = 1e12
	case rest != "%":
		return nil, false
	}
	v, err := strconv.ParseFloat(s[:len(s)-len(digits)], 64)
	v *= times
	return &v, err == nil && v-v == 0
}

// writeFigure writes one so that it is read back as it was: 50M for fifty million.
func writeFigure(v float64) string {
	whole := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	for _, by := range []struct {
		n    float64
		word string
	}{{1e12, "T"}, {1e9, "G"}, {1e6, "M"}, {1e3, "k"}} {
		if short := whole(v/by.n) + by.word; max(v, -v) >= by.n*10 {
			if back, ok := readFigure(short); ok && *back == v && len(short) < len(whole(v)) {
				return short
			}
		}
	}
	return whole(v)
}

// alike says whether two values can share a chart and a limit: the same figure.
func alike(a, b *watchedValue) bool {
	return a.unit == b.unit && (a.place.Quantity == b.place.Quantity || a.place.Quantity.Fills() && b.place.Quantity.Fills()) && a.place.Quantity != watch.State
}
