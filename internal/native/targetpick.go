package native

import (
	"slices"
	"strings"

	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// Choosing devices among the targets: a chip each, ticked when chosen, and one
// button for all or none. Past pickMany targets a chip each is a wall of them:
// their groups are chosen whole, and a search brings up the few that are chosen
// one by one.

const (
	pickMany = 40
	// pickShown is how many chips are drawn then.
	pickShown = 30
)

// enabledTargets are the targets getTargetsAsArray gives, with their labels.
func enabledTargets(book *app.TargetBook) ([]string, map[string]string) {
	var list []string
	labels := map[string]string{}
	for _, t := range book.List {
		if t.Enabled {
			list = append(list, t.Address)
			if t.Label != "" {
				labels[t.Address] = t.Label
			}
		}
	}
	return list, labels
}

// targetChooser is what choosing among many targets keeps: their groups' chips,
// the search, and the chips of the targets drawn.
type targetChooser struct {
	find   widget.Editor
	groups map[string]*widget.Clickable
	chips  map[string]*widget.Clickable
	all    widget.Clickable
}

// update reads the chips: set is told of each target switched. of are the
// targets there are to choose among.
func (p *targetChooser) update(gtx C, book *app.TargetBook, of []string, chosen func(string) bool, set func(target string, on bool)) {
	for t, c := range p.chips {
		if c.Clicked(gtx) && slices.Contains(of, t) {
			set(t, !chosen(t))
		}
	}
	for id, c := range p.groups {
		if c.Clicked(gtx) {
			var in []string
			for _, t := range of {
				if book.GroupOf(t) == id {
					in = append(in, t)
				}
			}
			on := slices.ContainsFunc(in, func(t string) bool { return !chosen(t) })
			for _, t := range in {
				set(t, on)
			}
		}
	}
	if p.all.Clicked(gtx) {
		on := slices.ContainsFunc(of, func(t string) bool { return !chosen(t) })
		for _, t := range of {
			set(t, on)
		}
	}
	p.find.SingleLine = true
}

func clickAt(m *map[string]*widget.Clickable, id string) *widget.Clickable {
	if *m == nil {
		*m = map[string]*widget.Clickable{}
	}
	c := (*m)[id]
	if c == nil {
		c = new(widget.Clickable)
		(*m)[id] = c
	}
	return c
}

// targetChooserView draws the chips of the targets of, each under label.
func (u *ui) targetChooserView(gtx C, p *targetChooser, book *app.TargetBook, of []string, label func(string) string, chosen func(string) bool) D {
	th, tr := u.th, u.tr
	check := func(on bool) func(C) D {
		if !on {
			return nil
		}
		return func(gtx C) D { return icon.Layout(gtx, "check", 12, th.C.Accent) }
	}
	var chips []func(C) D
	shown, missing := of, 0
	many := len(of) > pickMany
	if many {
		in, on := map[string]int{}, map[string]int{}
		for _, t := range of {
			g := book.GroupOf(t)
			in[g]++
			if chosen(t) {
				on[g]++
			}
		}
		for _, g := range book.Groups {
			if in[g.ID] == 0 {
				continue
			}
			count := tr.T("native.pick.of", "count", on[g.ID], "total", in[g.ID])
			chips = append(chips, func(gtx C) D {
				return u.chip(gtx, clickAt(&p.groups, g.ID), g.Name+" · "+count, on[g.ID] > 0, th.C.Accent, false, check(on[g.ID] == in[g.ID]))
			})
		}
		// Those found by the search; without one, those chosen one by one.
		what := strings.ToLower(strings.TrimSpace(p.find.Text()))
		shown = nil
		for _, t := range of {
			switch g := book.GroupOf(t); {
			case what != "" && !strings.Contains(strings.ToLower(label(t)+"\n"+t), what),
				what == "" && (!chosen(t) || on[g] == in[g]):
			case len(shown) == pickShown:
				missing++
			default:
				shown = append(shown, t)
			}
		}
	}
	some := false
	for _, t := range of {
		some = some || !chosen(t)
	}
	all := tr.T("monitor.targetsNone")
	if some {
		all = tr.T("monitor.targetsAll")
	}
	allOrNone := th.Button(&p.all, kit.Ghost, all).Smaller().Layout
	if many {
		chips = append(chips, allOrNone, th.Field(&p.find, tr.T("native.pick.find")).Wide(220).Layout)
	}
	for _, t := range shown {
		on, click := chosen(t), clickAt(&p.chips, t)
		chips = append(chips, func(gtx C) D { return u.chip(gtx, click, label(t), on, th.C.Accent, false, check(on)) })
	}
	switch {
	case !many:
		chips = append(chips, allOrNone)
	case missing > 0:
		chips = append(chips, th.Label(12, th.C.Muted, tr.T("native.pick.more", "count", missing)).Layout)
	}
	return kit.Flow(gtx, 6, chips...)
}

// targetPick is TargetChips.svelte. Until it is touched every target is chosen
// or none is (every); after, the targets chosen are a list, which a target added
// later is not on.
type targetPick struct {
	every    bool
	explicit bool
	on       map[string]bool
	targetChooser
}

func (p *targetPick) chosen(t string) bool {
	if !p.explicit {
		return p.every
	}
	return p.on[t]
}

// list is the targets chosen, in the order given.
func (p *targetPick) list(targets []string) []string {
	var out []string
	for _, t := range targets {
		if p.chosen(t) {
			out = append(out, t)
		}
	}
	return out
}

// only chooses the targets given, none being as before anybody chose.
func (p *targetPick) only(targets []string) {
	p.explicit, p.on = len(targets) > 0, map[string]bool{}
	for _, t := range targets {
		p.on[t] = true
	}
}

func (p *targetPick) pin(targets []string) {
	if p.explicit {
		return
	}
	p.on = map[string]bool{}
	for _, t := range targets {
		p.on[t] = p.every
	}
	p.explicit = true
}

func (p *targetPick) read(gtx C, book *app.TargetBook, targets []string, disabled bool) {
	p.update(gtx, book, targets, p.chosen, func(t string, on bool) {
		if !disabled {
			p.pin(targets)
			p.on[t] = on
		}
	})
}

func (u *ui) targetPickView(gtx C, p *targetPick, book *app.TargetBook, targets []string, labels map[string]string) D {
	return u.targetChooserView(gtx, &p.targetChooser, book, targets, func(t string) string { return u.anon.shownTarget(labels, t) }, p.chosen)
}
