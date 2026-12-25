package native

import (
	"cmp"
	"image"
	"slices"
	"strconv"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// The problems of a map are its devices that do not answer, then those with
// alerts nobody has acknowledged, listed, and gone through one after the other.
// What a device would take with it, and what is about to be full, are other
// questions, with lists of their own.

// mapTour is what the page keeps of them.
type mapTour struct {
	// problem is the device last gone to, and problemAt where it was in the list:
	// once it is well again, the next is the one that has its place.
	problem   string
	problemAt int

	tour, earlier, later, foldWell widget.Clickable
	tourTip                        kit.Tip
	problemRows                    map[string]*widget.Clickable
}

// mapProblem is a device something is wrong with.
type mapProblem struct {
	id    string
	state mapState
}

// mapProblems are those of what is seen of the map, what does not answer first,
// a switch before what hangs from it.
func (u *ui) mapProblems() []mapProblem {
	p := &u.network.topo
	var out []mapProblem
	names := map[string]string{}
	for i := range p.all.Nodes {
		n := &p.all.Nodes[i]
		if state := p.stateOf(n); state >= mapAlerted && p.drawnAs(n.ID) != "" {
			out = append(out, mapProblem{n.ID, state})
			names[n.ID] = p.nameOf(n, &u.anon)
		}
	}
	first := func(m mapProblem) int {
		if p.core[m.id] {
			return 0
		}
		return 1
	}
	slices.SortFunc(out, func(a, b mapProblem) int {
		return cmp.Or(int(b.state)-int(a.state), first(a)-first(b), naturalCompare(names[a.id], names[b.id]), cmp.Compare(a.id, b.id))
	})
	return out
}

// problemNow is where the device shown is among the problems, -1 when it is none.
func (p *topoPage) problemNow(list []mapProblem) int {
	at := func(id string) int {
		return slices.IndexFunc(list, func(m mapProblem) bool { return id != "" && m.id == id })
	}
	if i := at(p.selected); i >= 0 {
		return i
	}
	return at(p.problem)
}

// stepProblem goes to the next problem, or to the one before.
func (u *ui) stepProblem(now time.Time, step int) {
	p := &u.network.topo
	list := u.mapProblems()
	if len(list) == 0 {
		p.openBoard(boardProblems) // which says so
		return
	}
	i := p.problemNow(list)
	switch {
	case i >= 0:
		i += step
	case step > 0:
		i = p.problemAt
	default:
		i = p.problemAt - 1
	}
	u.showProblem(now, list, (i+len(list))%len(list))
}

// showProblem goes to one of them: described beside the map, or lit in the list
// when it is the list that is there.
func (u *ui) showProblem(now time.Time, list []mapProblem, i int) {
	p := &u.network.topo
	id := list[i].id
	p.problem, p.problemAt = id, i
	if p.board == boardProblems && !p.named() {
		// The title, what counts them and the buttons are before the rows.
		p.details.ScrollTo(max(problemsAbove+2*(i-2), 0))
	} else {
		p.choose(chosen{node: id})
	}
	p.flyToDevice(now, p.drawnAs(id))
}

// named says that something of the map is described, over the list there may be.
func (p *topoPage) named() bool {
	return p.byID[p.selected] != nil || p.net != "" || p.threadNow() != nil || p.linkNamed()
}

// problemsAbove is how many rows of the list there are above the first device.
const problemsAbove = 6

// boardProblemsRows is the list of the problems.
func (u *ui) boardProblemsRows() []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	list := u.mapProblems()
	rows := []layout.Widget{u.boardTitle("triangle-alert", tr.T("native.map.problems")), layout.Spacer{Height: 8}.Layout}
	if len(list) == 0 {
		rows = append(rows, func(gtx C) D { return th.Stated(gtx, kit.StateGood, tr.T("native.map.problemsNone"), 13) })
		states := p.countOf(p.everyID())
		if n := states[mapUnasked]; n > 0 {
			rows = append(rows, layout.Spacer{Height: 6}.Layout, th.Label(12, c.Muted, tr.T("native.map.unasked", "count", n)).Layout)
		}
		if n := states[mapHeard]; n > 0 {
			rows = append(rows, layout.Spacer{Height: 6}.Layout, th.Label(12, c.Muted, tr.T("native.map.heard", "count", n)).Layout)
		}
		return rows
	}
	at := p.problemNow(list)
	rows = append(rows, u.problemSteps(list, at), layout.Spacer{Height: 8}.Layout,
		func(gtx C) D {
			if !p.shown().gathered() || len(p.groups) == 0 {
				return D{}
			}
			return th.Button(&p.foldWell, kit.Tertiary, tr.T("native.map.foldSound")).WithIcon("chevrons-down-up").Smaller().
				Off(len(p.foldWhich(true, true)) == 0).Layout(gtx)
		},
		layout.Spacer{Height: 8}.Layout)
	for i, m := range list {
		click := clickOf(p.problemRows, m.id)
		n := p.byID[m.id]
		col, _ := ringColours(m.state, c)
		said := tr.T("native.map.silentNow")
		if m.state == mapAlerted {
			said = tr.T("native.map.alerts", "count", p.alerts[m.id].Total)
		}
		if o := p.groupAt[p.groupOf[m.id]]; o != nil && p.shown().gathered() {
			said += " · " + u.groupTitle(o.key)
		}
		rows = append(rows, func(gtx C) D {
			return click.Layout(gtx, func(gtx C) D {
				return u.mapRow(gtx, click, chosen{node: m.id}, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return th.Mark(gtx, col, 9) }),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(func(gtx C) D { return icon.Layout(gtx, topoKindIcon(n.Kind), 14, c.Muted) }),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Flexed(1, func(gtx C) D {
							name := th.Label(13, c.Text, p.nameOf(n, &u.anon))
							if i == at {
								name = name.Bold()
							}
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(name.Layout),
								layout.Rigid(th.Label(12, c.Muted, said).Wrapped(2).Layout))
						}))
				})
			})
		}, layout.Spacer{Height: 2}.Layout)
	}
	return rows
}

// everyID are the devices of the map.
func (p *topoPage) everyID() []string {
	out := make([]string, len(p.all.Nodes))
	for i := range p.all.Nodes {
		out[i] = p.all.Nodes[i].ID
	}
	return out
}

// problemSteps are the buttons that go through them, and where one is.
func (u *ui) problemSteps(list []mapProblem, at int) layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	where := tr.T("native.map.problemsCount", "count", len(list))
	if at >= 0 {
		where = tr.T("native.map.problemAt", "at", strconv.Itoa(at+1), "count", strconv.Itoa(len(list)))
	}
	return func(gtx C) D {
		gtx.Constraints.Min = image.Point{}
		return th.Tip(&p.tourTip, tr.T("native.map.problemKeys")).Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Button(&p.earlier, kit.Tertiary, "").WithIcon("chevron-left").Smaller().Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Label(12, th.C.TextLight, where).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(&p.later, kit.Tertiary, "").WithIcon("chevron-right").Smaller().Layout))
		})
	}
}

// problemsButton opens the list, beside what counts the devices in each state.
func (u *ui) problemsButton(count int) layout.Widget {
	p := &u.network.topo
	return u.th.Button(&p.tour, kit.Tertiary, u.tr.T("native.map.problemsCount", "count", count)).
		WithIcon("triangle-alert").On(p.board == boardProblems && !p.named()).Smaller().Layout
}

// tourUpdate reads the list and what goes through it.
func (u *ui) tourUpdate(gtx C) {
	p := &u.network.topo
	if p.problemRows == nil {
		p.problemRows = map[string]*widget.Clickable{}
	}
	if p.tour.Clicked(gtx) {
		p.showBoard(boardProblems)
	}
	if p.earlier.Clicked(gtx) {
		u.stepProblem(gtx.Now, -1)
	}
	if p.later.Clicked(gtx) {
		u.stepProblem(gtx.Now, 1)
	}
	if p.foldWell.Clicked(gtx) {
		p.fold(true, p.foldWhich(true, true)...)
	}
	if p.board != boardProblems {
		return
	}
	list := u.mapProblems()
	for i, m := range list {
		if clickOf(p.problemRows, m.id).Clicked(gtx) {
			u.showProblem(gtx.Now, list, i)
			break
		}
	}
}
