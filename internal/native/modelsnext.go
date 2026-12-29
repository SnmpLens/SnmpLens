package native

import (
	"slices"

	"gioui.org/layout"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/preset"
)

// Which models are given by themselves to the devices that are added from now on
// (internal/app/nextmodels.go): said in the list, chosen beside the model, or ticked as
// devices are chosen to be watched.

// nextChoice is one of the answers: none, those it recognises, those of a group.
type nextChoice struct {
	word string
	to   *app.NextModel
}

// nextChoices are what a model can be given to. One that recognises nothing is for a group,
// but for the one that is there for those no other is given to.
func (u *ui) nextChoices(file string, m preset.Match) []nextChoice {
	out := []nextChoice{{word: u.tr.T("native.models.nextNone")}}
	if file == app.AvailabilityModel {
		return append(out, nextChoice{u.tr.T("native.models.nextAllRest"), &app.NextModel{}})
	}
	if !m.Nobody() {
		out = append(out, nextChoice{u.tr.T("native.models.nextAll"), &app.NextModel{}})
	}
	for _, g := range u.targetGroups() {
		name := u.anon.shownText(g.Name)
		word := u.tr.T("native.models.nextGroup", "group", name)
		if m.Nobody() {
			word = u.tr.T("native.models.nextGroupAll", "group", name)
		}
		out = append(out, nextChoice{word, &app.NextModel{Group: g.ID}})
	}
	return out
}

// targetGroups are the groups of the targets a person made.
func (u *ui) targetGroups() []app.TargetGroup {
	if u.known.book == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(u.known.book.Groups), func(g app.TargetGroup) bool { return g.ID == "default" })
}

// nextSays is to whom a model is given, in the list.
func (u *ui) nextSays(file string) string {
	to, on := u.watching.library.next[file]
	if !on {
		return "—"
	}
	if file == app.AvailabilityModel {
		return u.tr.T("native.models.nextRest")
	}
	if to.Group == "" {
		return u.tr.T("native.models.nextThose")
	}
	for _, g := range u.targetGroups() {
		if g.ID == to.Group {
			return u.anon.shownText(g.Name)
		}
	}
	return "—"
}

// nextUpdate reads what was chosen for the model open.
func (u *ui) nextUpdate(gtx C, m *modelPane) {
	p := u.watching.library
	choices := u.nextChoices(m.file, m.is.Preset.Match)
	if m.gives.Update(gtx, len(choices)) && u.may(accounts.Admin) && m.gives.Selected < len(choices) {
		u.giveNext(choices[m.gives.Selected].to, m.file)
	}
	if m.gives.Open() {
		return
	}
	m.gives.Selected = 0
	if to, on := p.next[m.file]; on {
		m.gives.Selected = max(0, slices.IndexFunc(choices, func(c nextChoice) bool { return c.to != nil && *c.to == to }))
	}
}

// giveNext has models given to the devices added next, or no more when to is nil.
func (u *ui) giveNext(to *app.NextModel, files ...string) {
	if p := u.watching.library; p != nil {
		is := map[string]app.NextModel{}
		for file, x := range p.next {
			is[file] = x
		}
		for _, file := range files {
			if delete(is, file); to != nil {
				is[file] = *to
			}
		}
		p.next = is
		p.version++
	}
	src := u.app
	go func() {
		err := src.GiveNext(to, files...)
		u.m.post(func() {
			if err != nil {
				u.failed(err)
			}
			u.readModels()
		})
	}()
}

// nextCard is whom the model open is for, and whether those added next are given it.
func (u *ui) nextCard(m *modelPane) layout.Widget {
	th, tr := u.th, u.tr
	c := th.C
	match := m.is.Preset.Match
	return func(gtx C) D {
		return u.boxed(gtx, c.Card, c.Border, 12, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			var words []string
			for _, x := range u.nextChoices(m.file, match) {
				words = append(words, x.word)
			}
			rows := []layout.Widget{th.Label(13, c.Text, tr.T("native.models.nextTitle")).Bold().Layout}
			if to := u.madeFor(match); len(to) > 0 {
				rows = append(rows, func(gtx C) D {
					parts := []func(C) D{th.Label(12, c.Muted, tr.T("native.models.recognised")).Layout}
					for _, name := range to {
						parts = append(parts, th.Badge(name).Layout)
					}
					return kit.Flow(gtx, 6, parts...)
				})
			} else if match.Nobody() && m.file != app.AvailabilityModel {
				rows = append(rows, u.sub(tr.T("native.models.nextNobody")))
			}
			if len(words) > 1 {
				s := th.Select(&m.gives, words...)
				rows = append(rows, u.held(&m.gives, accounts.Admin, s.Layout, s.Off(true).Layout),
					u.sub(tr.T("native.models.nextHint")))
			}
			return u.rows(gtx, 8, rows...)
		})
	}
}

// --- As devices are chosen ---

// nextOf is what a tick would do in the dialog: the models ticked that can be given by
// themselves and are not yet, and to whom. A group chosen whole stands for itself.
func (u *ui) nextOf(a *watchAdd, rows []*modelRow) (files []string, to app.NextModel, group string) {
	if a.into != nil || a.object || !u.may(accounts.Admin) {
		return nil, to, ""
	}
	if of := a.of.chosen; len(of) == 1 {
		for _, g := range u.targetGroups() {
			if of[0].key == groupSet+g.Name {
				to.Group, group = g.ID, u.anon.shownText(g.Name)
			}
		}
	}
	for _, r := range rows {
		if !a.tick(r).Value || len(r.devices) == 0 || r.Match.Nobody() && (to.Group == "") != (r.File == app.AvailabilityModel) {
			continue
		}
		if is, on := a.next[r.File]; !on || is.Group != "" && is != to {
			files = append(files, r.File)
		}
	}
	return files, to, group
}

// nextTick is the tick, nothing when there is nothing it would do.
func (u *ui) nextTick(a *watchAdd, rows []*modelRow) layout.Widget {
	files, _, group := u.nextOf(a, rows)
	if len(files) == 0 {
		return nil
	}
	word := u.tr.T("native.watch.new.next")
	if group != "" {
		word = u.tr.T("native.watch.new.nextOf", "group", group)
	}
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(u.th.Checkbox(&a.also, word).Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Flexed(1, u.th.Label(12, u.th.C.Muted, u.tr.T("native.watch.new.nextHint")).Layout))
	}
}
