package native

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
)

// The devices an answer names, under it: one is gone to on the map when the map is on
// screen, and its sheet opened otherwise. They are looked for among what SnmpLens
// knows, and nothing of the answer says where a button leads.

// namesShown is how many an answer has under it.
const namesShown = 8

// namedDevice is one of them.
type namedDevice struct {
	name, address string
	click         widget.Clickable
	tip           kit.Tip
}

// devicesIn are the devices some text names, in its order.
func (u *ui) devicesIn(text string) []*namedDevice {
	at := map[string]int{} // where each is first named, by its address
	names := map[string]string{}
	look := func(address, name string) {
		for _, w := range []string{name, address} {
			if i := wordIn(text, w); i >= 0 && address != "" {
				if was, ok := at[address]; !ok || i < was {
					at[address] = i
				}
				names[address] = cmp.Or(names[address], name, address)
			}
		}
	}
	if b := u.app.Targets(); b != nil {
		for _, t := range b.List {
			look(t.Address, t.Label)
		}
	}
	// On the map a device goes by the name it gives itself as well.
	if p := &u.network.topo; p.all != nil {
		for i := range p.all.Nodes {
			if n := &p.all.Nodes[i]; n.Managed {
				look(n.Address, n.Name)
			}
		}
	}
	out := make([]*namedDevice, 0, len(at))
	for address := range at {
		out = append(out, &namedDevice{name: names[address], address: address})
	}
	slices.SortFunc(out, func(a, b *namedDevice) int {
		return cmp.Or(cmp.Compare(at[a.address], at[b.address]), strings.Compare(a.address, b.address))
	})
	return out
}

// wordIn is where a name is in a text as a word of its own, or -1: "sw-1" is not in
// "sw-10", nor 10.0.0.1 in "10.0.0.1:1161".
func wordIn(text, name string) int {
	if utf8.RuneCountInString(name) < 3 {
		return -1
	}
	part := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' }
	for from := 0; ; {
		i := strings.Index(text[from:], name)
		if i < 0 {
			return -1
		}
		i += from
		before, _ := utf8.DecodeLastRuneInString(text[:i])
		rest := text[i+len(name):]
		after, size := utf8.DecodeRuneInString(rest)
		joined := part(before) || part(after)
		if after == '.' || after == ':' { // "core.example.com", but "core." and "core: "
			next, _ := utf8.DecodeRuneInString(rest[size:])
			joined = joined || part(next)
		}
		if before == '.' {
			next, _ := utf8.DecodeLastRuneInString(text[:i-1])
			joined = joined || part(next)
		}
		if !joined {
			return i
		}
		from = i + len(name)
	}
}

// mapShown says that the map is on screen, in its tab or in a window of its own.
func (u *ui) mapShown() bool {
	return u.aside.open || tabs[u.tab.Selected].id == tabNetwork && u.network.view.Selected == netTopology
}

func (u *ui) namesUpdate(gtx C) {
	for _, e := range u.m.assist.entries {
		for _, d := range e.names {
			if !d.click.Clicked(gtx) {
				continue
			}
			if p := &u.network.topo; u.mapShown() {
				if id := p.namedDevice(d.address); id != "" {
					if p.only != nil && p.drawnAs(id) == "" {
						p.showAll(gtx.Now) // it is hidden by what is shown alone
					}
					p.views.goTo = id
					if u.aside.open {
						u.aside.ask(func(w asideGio) { w.Perform(system.ActionRaise) })
					}
					continue
				}
			}
			u.openSheet(d.address, "")
		}
	}
}

func (u *ui) namesView(gtx C, e *chatEntry) D {
	if len(e.names) == 0 {
		return D{}
	}
	th, tr := u.th, u.tr
	var parts []func(C) D
	tip := tr.T("native.assistant.openSheet")
	if u.mapShown() {
		tip = tr.T("native.assistant.goOnMap")
	}
	for _, d := range e.names[:min(len(e.names), namesShown)] {
		parts = append(parts, func(gtx C) D {
			name := u.anon.shownTarget(map[string]string{d.address: d.name}, d.address)
			return th.Tip(&d.tip, tip).Layout(gtx, th.Button(&d.click, kit.Secondary, name).WithIcon("server").Smaller().Layout)
		})
	}
	if n := len(e.names) - namesShown; n > 0 {
		parts = append(parts, th.Label(12, th.C.Muted, tr.T("native.assistant.moreNamed", "count", n)).Layout)
	}
	return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D { return kit.Flow(gtx, 6, parts...) })
}
