package native

import (
	"slices"
	"strings"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// The devices a walk was asked of, in a list that is searched: pressed, one is the one
// looked at; ticked, two or more are laid side by side (opcompared.go).

// answerList is that list.
type answerList struct {
	open            widget.Clickable
	find            widget.Editor
	list            widget.List
	lines           map[string]*answerLine
	everyone, alone widget.Clickable
	focusing        bool
}

type answerLine struct {
	show widget.Clickable
	tick widget.Bool
}

func (d *answerList) line(target string) *answerLine {
	if d.lines == nil {
		d.lines = map[string]*answerLine{}
	}
	l := d.lines[target]
	if l == nil {
		l = new(answerLine)
		d.lines[target] = l
	}
	return l
}

// comparable says that there is something to lay beside another's.
func (c *resultCard) comparable() bool { return c.walk && c.res.Error == "" }

// pickedAt are the places of the devices ticked that answered, in the order of the results.
func (s *opShown) pickedAt() []int {
	if len(s.picked) == 0 {
		return nil
	}
	ticked := make(map[string]bool, len(s.picked)) // hundreds of devices, at every frame
	for _, t := range s.picked {
		ticked[t] = true
	}
	var out []int
	for i, c := range s.cards {
		if c.comparable() && ticked[c.res.Target] {
			out = append(out, i)
		}
	}
	return out
}

// pick has these devices, and no other, be compared; fewer than two are looked at alone.
func (u *ui) pick(targets []string) {
	o := &u.ops
	s := o.shown
	o.picked, s.picked = targets, targets
	if at := s.pickedAt(); len(at) > 1 {
		o.across = acrossPicked
	} else {
		o.across = acrossOne
		if len(at) == 1 {
			s.at = at[0]
		}
	}
	s.lookAcross(o.across)
}

// answersFound are the places of the devices the search keeps.
func (u *ui) answersFound(s *opShown) []int {
	words := strings.Fields(strings.ToLower(u.ops.bar.devices.find.Text()))
	var out []int
	for i, c := range s.cards {
		text := strings.ToLower(u.anon.shownAs(c.res.Target, c.label))
		if !u.anon.on {
			text += " " + strings.ToLower(c.res.Target)
		}
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) }) {
			out = append(out, i)
		}
	}
	return out
}

// answersUpdate reads the list.
func (u *ui) answersUpdate(gtx C, s *opShown) {
	b := &u.ops.bar
	d := &b.devices
	if d.open.Clicked(gtx) {
		b.toggle(panelDevices)
		if b.shows(panelDevices) {
			d.focusing = true
			d.find.SetText("")
			d.list.Position = layout.Position{First: max(0, s.at-2), BeforeEnd: true}
		}
	}
	if !b.shows(panelDevices) {
		return
	}
	look := func(i int) {
		b.pop.Close()
		u.pick(nil)
		s.at = i
	}
	for {
		ev, ok := d.find.Update(gtx)
		if !ok {
			break
		}
		switch ev.(type) {
		case widget.ChangeEvent:
			d.list.Position = layout.Position{}
		case widget.SubmitEvent:
			if at := u.answersFound(s); len(at) > 0 {
				look(at[0])
				return
			}
		}
	}
	picked := slices.Clone(s.picked)
	for i, c := range s.cards {
		l := d.lines[c.res.Target]
		if l == nil {
			continue
		}
		if l.show.Clicked(gtx) {
			look(i)
			return
		}
		if l.tick.Update(gtx) {
			picked = slices.DeleteFunc(picked, func(t string) bool { return t == c.res.Target })
			if l.tick.Value {
				picked = append(picked, c.res.Target)
			}
		}
	}
	if d.everyone.Clicked(gtx) {
		ticked := map[string]bool{}
		for _, t := range picked {
			ticked[t] = true
		}
		for _, i := range u.answersFound(s) {
			if c := s.cards[i]; c.comparable() && !ticked[c.res.Target] {
				picked = append(picked, c.res.Target)
			}
		}
	}
	if d.alone.Clicked(gtx) {
		picked = nil
	}
	if !slices.Equal(picked, s.picked) {
		u.pick(picked)
	}
}

// deviceField is what opens the list: whose answer is on screen, or how many are.
func (u *ui) deviceField(s *opShown) layout.Widget {
	b := &u.ops.bar
	said := ""
	switch at := s.pickedAt(); {
	case s.across == acrossOne:
		c := s.card()
		said = u.anon.shownAs(c.res.Target, c.label) + "  ·  " + u.answeredSaid(c)
	case len(at) == 2:
		said = u.deviceNamed(s.cards[at[0]]) + "  +  " + u.deviceNamed(s.cards[at[1]])
	default:
		said = u.tr.T("native.compare.devices", "count", len(at))
	}
	return u.th.Opener(&b.devices.open, b.shows(panelDevices), said).Tall().Wide(210).Called(u.tr.T("native.routes.device")).Layout
}

func (u *ui) deviceNamed(c *resultCard) string { return u.anon.shownAs(c.res.Target, c.label) }

// answeredSaid is how much a device answered.
func (u *ui) answeredSaid(c *resultCard) string {
	if c.res.Error != "" {
		return u.tr.T("native.results.silent")
	}
	return count(len(c.walked))
}

// answerRows is what the panel holds: the search, the devices it finds, and what is done
// of several.
func (u *ui) answerRows(s *opShown) []layout.Widget {
	d := &u.ops.bar.devices
	th, tr := u.th, u.tr
	found := u.answersFound(s)
	d.find.Submit = true
	some := len(s.pickedAt())
	hint := tr.T("native.compare.hint")
	if some > 1 {
		hint = tr.T("native.compare.devices", "count", some)
	}
	return []layout.Widget{
		kit.PanelPart(func(gtx C) D {
			if d.focusing {
				d.focusing = false
				gtx.Execute(key.FocusCmd{Tag: &d.find})
			}
			return layout.Inset{Top: 2, Bottom: 6}.Layout(gtx, th.Field(&d.find, tr.T("native.compare.find")).WithIcon("search").Layout)
		}),
		func(gtx C) D {
			if len(found) == 0 {
				return kit.PanelPart(func(gtx C) D {
					return layout.Inset{Top: 6, Bottom: 6}.Layout(gtx, th.Label(13, th.C.Muted, tr.T("common.noResults")).Layout)
				})(gtx)
			}
			d.list.Axis = layout.Vertical
			gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = 0, min(gtx.Constraints.Max.Y, gtx.Dp(330))
			list := material.List(th.Material(), &d.list)
			list.AnchorStrategy = material.Overlay
			return list.Layout(gtx, len(found), func(gtx C, i int) D { return u.answerRow(gtx, s, found[i]) })
		},
		th.PanelRule,
		kit.PanelPart(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Label(12, th.C.Muted, hint).Wrapped(2).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(func(gtx C) D {
					if some == 0 {
						return D{}
					}
					return th.Button(&d.alone, kit.Ghost, tr.T("native.compare.none")).Smaller().Layout(gtx)
				}),
				layout.Rigid(th.Button(&d.everyone, kit.Ghost, tr.T("native.compare.all")).Smaller().Off(some == len(s.cards)).Layout))
		}),
	}
}

// answerRow is one of them: its box, then its name, which has it looked at alone.
func (u *ui) answerRow(gtx C, s *opShown, i int) D {
	c := s.cards[i]
	l := u.ops.bar.devices.line(c.res.Target)
	l.tick.Value = slices.Contains(s.picked, c.res.Target)
	th := u.th
	ink, note := th.C.Text, th.C.Muted
	if s.across == acrossOne && s.at == i {
		ink = th.C.Accent
	}
	if c.res.Error != "" {
		ink, note = th.C.Muted, th.C.Bad
	}
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Dp(36)
			if !c.comparable() {
				return D{Size: gtx.Constraints.Min}
			}
			return layout.Inset{Left: 10}.Layout(gtx, th.Checkbox(&l.tick, "").Called(u.deviceNamed(c)).Layout)
		}),
		layout.Flexed(1, func(gtx C) D {
			return l.show.Layout(gtx, func(gtx C) D {
				return th.Lit(gtx, l.show.Hovered(), func(gtx C) D {
					pointer.CursorPointer.Add(gtx.Ops)
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Inset{Left: 6, Right: 14, Top: th.Pad(6), Bottom: th.Pad(6)}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, th.Label(unit.Sp(th.TextSize-1), ink, u.deviceNamed(c)).Layout),
							layout.Rigid(layout.Spacer{Width: 8}.Layout),
							layout.Rigid(th.Label(12, note, u.answeredSaid(c)).Layout),
							layout.Rigid(func(gtx C) D {
								if s.across != acrossOne || s.at != i {
									return D{}
								}
								return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "check", 13, th.C.Accent) })
							}))
					})
				})
			})
		}))
}
