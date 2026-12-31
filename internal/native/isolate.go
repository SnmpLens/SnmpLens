package native

import (
	"image"
	"slices"
	"strconv"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// Isolating targets has what is asked by hand go to them alone, and changes nothing of
// them: the others stay switched on, and what watches them, their alerts and their traps go
// on. There is one place that says it, the header, whose button of the targets turns orange
// and has the × that ends it; and it is written nowhere, so that no start of the window
// asks a few devices for a reason nobody remembers.

// targetIsolation is the targets isolated, none being all those switched on.
type targetIsolation struct {
	list []string
	// gen changes whenever they do: a tool of the Network tab opens on them once, and the
	// person goes elsewhere from there.
	gen int
}

func (i *targetIsolation) on() bool { return len(i.list) > 0 }

func (i *targetIsolation) has(address string) bool { return slices.Contains(i.list, address) }

// isolate has the targets given be the only ones asked, and says so.
func (u *ui) isolate(addresses ...string) {
	if len(addresses) == 0 {
		return
	}
	if u.targets.book == nil {
		u.targets.book = u.app.Targets() // for their names
	}
	u.isolated.list = slices.Clone(addresses)
	u.isolated.gen++
	said := message{key: "native.isolate.one", args: []any{"target", u.isolatedNames()}}
	if len(addresses) > 1 {
		said = message{key: "native.isolate.several", args: []any{"count", len(addresses)}}
	}
	u.m.tell(said, kit.StateValue)
}

// endIsolation asks all those switched on again.
func (u *ui) endIsolation() {
	if u.isolated.on() {
		u.isolated.list = nil
		u.isolated.gen++
	}
}

// isolatedNames is how they are said: the one there is by its name.
func (u *ui) isolatedNames() string {
	if len(u.isolated.list) == 1 {
		return u.shownName(u.isolated.list[0])
	}
	return strconv.Itoa(len(u.isolated.list))
}

// isolationKept lets go of the targets that are no longer in the list: with none left it is
// over, and said to be, and what is asked next is not sent to the others unawares.
func (u *ui) isolationKept(book *app.TargetBook) {
	if !u.isolated.on() || book == nil {
		return
	}
	names := u.isolatedNames()
	left := slices.DeleteFunc(slices.Clone(u.isolated.list), func(a string) bool {
		return !slices.ContainsFunc(book.List, func(t app.Target) bool { return t.Address == a })
	})
	if len(left) == 0 {
		u.isolationGone(names)
		return
	}
	u.isolated.list = left
}

// isolationGone says that what was isolated is no longer there to be asked.
func (u *ui) isolationGone(names string) {
	u.endIsolation()
	u.m.tell(message{key: "native.isolate.gone", args: []any{"target", names}}, kit.StateWarn)
}

// askable is the targets a tool may choose among: those switched on, and those isolated.
func (u *ui) askable(book *app.TargetBook) ([]string, map[string]string) {
	list, labels := enabledTargets(book)
	if !u.isolated.on() {
		return list, labels
	}
	list = nil
	for _, t := range book.List {
		if t.Enabled || u.isolated.has(t.Address) {
			list = append(list, t.Address)
			if t.Label != "" {
				labels[t.Address] = t.Label
			}
		}
	}
	return list, labels
}

// isolatedOff counts those that are disabled, and asked all the same: h.targets is the
// others alone.
func (u *ui) isolatedOff() int {
	if u.targets.book == nil {
		return 0
	}
	n := 0
	for _, t := range u.targets.book.List {
		if !t.Enabled && u.isolated.has(t.Address) {
			n++
		}
	}
	return n
}

// opensOn is the targets a tool that has seen that isolation opens on, among those it may
// choose: changed says that there is something to do, and none that it was ended.
func (u *ui) opensOn(among []string, seen *int) (open []string, changed bool) {
	if *seen == u.isolated.gen {
		return nil, false
	}
	*seen = u.isolated.gen
	for _, t := range among {
		if u.isolated.has(t) {
			open = append(open, t)
		}
	}
	return open, true
}

// isolatedButton is the header's button of the targets while some are isolated: which, or
// how many of how many, and the × that ends it. It stays wherever the person goes.
func (u *ui) isolatedButton(gtx C, h head, compact bool) D {
	th, tr := u.th, u.tr
	c := th.C
	said := u.isolatedNames()
	if n := len(u.isolated.list); n > 1 {
		said = tr.T("native.pick.of", "count", n, "total", max(h.targets+u.isolatedOff(), n))
	}
	gap := func(w int) layout.FlexChild {
		return layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8)*w/8, 0)} })
	}
	m := op.Record(gtx.Ops)
	dims := layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return u.hdr.targets.Layout(gtx, func(gtx C) D {
				dims := layout.Inset{Left: 12, Right: 4, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
					row := []layout.FlexChild{layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "target", 15, c.Warn) }), gap(8)}
					if !compact {
						row = append(row, layout.Rigid(th.Label(13, c.TextLight, tr.T("native.isolate.on")).Layout), gap(6))
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx, append(row, layout.Rigid(func(gtx C) D {
						gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(200))
						return th.Label(13, c.Text, said).Bold().Layout(gtx)
					}))...)
				})
				if gtx.Focused(&u.hdr.targets) {
					kit.FocusRing(gtx, th, dims.Size, gtx.Dp(6))
				}
				pointer.CursorPointer.Add(gtx.Ops)
				return dims
			})
		}),
		layout.Rigid(func(gtx C) D {
			return th.Tip(&u.hdr.releaseTip, tr.T("native.isolate.end")).Layout(gtx, func(gtx C) D {
				return u.smallIcon(gtx, &u.hdr.release, "x", c.Text)
			})
		}),
		gap(4),
	)
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, kit.Mix(c.Warn, c.Cell, 0.16), r, gtx.Dp(6))
	kit.Outline(gtx, c.Warn, r, gtx.Dp(6), gtx.Dp(1))
	call.Add(gtx.Ops)
	return dims
}
