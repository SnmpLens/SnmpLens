package native

import (
	"image"
	"image/color"
	"slices"
	"strconv"
	"strings"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/unit"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/topology"
)

// The VLAN layer: a link has the colour of the VLAN that goes through it, a trunk
// a thread for each of its own, and a VLAN that is chosen is lit wherever it goes.

// The colours of the VLANs, none of them one a state is said in. A number is
// always beside them.
var (
	darkVLANs  = []color.NRGBA{rgb(0x5aa2f0), rgb(0xe88ac0), rgb(0x2dc5c5), rgb(0xd8c65a), rgb(0xa78bfa), rgb(0x9fb0c4), rgb(0xb7d3ff), rgb(0xd59ae8)}
	lightVLANs = []color.NRGBA{rgb(0x2a6fc4), rgb(0xb8408a), rgb(0x0b8a8a), rgb(0x8a7a12), rgb(0x6d4fd0), rgb(0x5b6a7d), rgb(0x1d3f8f), rgb(0x8c3fa8)}
)

// vlanColour is a VLAN's on this map, by its place among them: two that follow
// each other are never alike.
func (p *topoPage) vlanColour(id int, c kit.Colours) color.NRGBA {
	list := lightVLANs
	if c.Dark {
		list = darkVLANs
	}
	i, _ := slices.BinarySearchFunc(p.vlans, id, func(u topology.VLANUse, id int) int { return u.ID - id })
	return list[i%len(list)]
}

// vlanAt is what is known of a VLAN of the map, nil when it has none of that
// number.
func (p *topoPage) vlanAt(id int) *topology.VLANUse {
	if i, ok := slices.BinarySearchFunc(p.vlans, id, func(u topology.VLANUse, id int) int { return u.ID - id }); ok {
		return &p.vlans[i]
	}
	return nil
}

func (p *topoPage) spotVLAN(name string) *spotted {
	id, _ := strconv.Atoi(name)
	v := p.vlanAt(id)
	if v == nil {
		return nil
	}
	on := &spotted{nodes: map[string]bool{}, links: map[string]bool{}}
	for n := range v.Nodes {
		on.nodes[n] = true
	}
	for i := range p.all.Links {
		if l := &p.all.Links[i]; l.VLANs != nil && (l.VLANs.Has(id) || slices.Contains(l.VLANs.Cut, id)) {
			on.links[linkKey(*l)] = true
		}
	}
	return on
}

// maxStrands is how many threads a trunk is drawn with: past that the last stands
// for the others.
const maxStrands = 5

// vlanLook dresses a link in its VLANs, false for one nobody says anything of.
func (p *topoPage) vlanLook(k *lineLook, l *topology.Link, c kit.Colours) bool {
	v := l.VLANs
	if v == nil {
		return false
	}
	if spot := p.layers.spot; spot.layer == layers.Vlans && p.lit != nil {
		id, _ := strconv.Atoi(spot.id)
		switch {
		case v.Has(id):
			k.col, k.dash, k.gap = p.vlanColour(id, c), 0, 0
			k.first, k.last = max(k.first, 2.4), max(k.last, 2.4)
		case slices.Contains(v.Cut, id):
			k.col, k.dash, k.gap = c.Warn, 5, 4
			k.first, k.last = max(k.first, 2.4), max(k.last, 2.4)
		}
		return true
	}
	switch n := len(v.IDs); n {
	case 0:
	case 1:
		k.col = p.vlanColour(v.IDs[0], c)
	default:
		for i, id := range v.IDs {
			if i == maxStrands-1 && n > maxStrands {
				k.strands = append(k.strands, c.Muted)
				break
			}
			k.strands = append(k.strands, p.vlanColour(id, c))
		}
		k.col = c.TextLight // of a map seen from too far to tell them apart
		wide := max(k.first, k.last, 2.1*float64(len(k.strands)))
		k.first, k.last = wide, wide
	}
	return true
}

// putStrands draws a link as its strands side by side, false when they would be
// too thin to be told apart.
func (k *lineLook) putStrands(lines *topoLines, a, b f32.Point, width, dash, gap float32, there float64) bool {
	n := float32(len(k.strands))
	d := b.Sub(a)
	whole := length(d)
	if n < 2 || width/n < 0.9 || whole == 0 {
		return false
	}
	each := width / n
	side := f32.Pt(-d.Y, d.X).Mul(each / whole)
	for i, col := range k.strands {
		off := side.Mul(float32(i) - (n-1)/2)
		lines.taper(a.Add(off), b.Add(off), each*0.82, each*0.82, faded(col, there), dash, gap)
	}
	return true
}

// vlanName is a VLAN's number, and what the switches call it.
func (u *ui) vlanName(id int) string {
	name := strconv.Itoa(id)
	v := u.network.topo.vlanAt(id)
	if v == nil || u.anon.on {
		return name
	}
	var names []string
	for _, n := range v.Names {
		if !namedByMaker(id, n) && !slices.ContainsFunc(names, func(o string) bool { return strings.EqualFold(o, n) }) {
			names = append(names, n)
		}
	}
	if len(names) > 2 {
		names = append(names[:2], "…")
	}
	return strings.TrimSpace(name + " " + strings.Join(names, " / "))
}

// namedByMaker is a VLAN nobody gave a name: "VLAN0010", "DEFAULT_VLAN".
func namedByMaker(id int, name string) bool {
	name = strings.ToUpper(name)
	if n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(name, "VLAN"))); err == nil && n == id {
		return true
	}
	return id == 1 && strings.HasPrefix(name, "DEFAULT")
}

func idsOf(ids []int) string {
	s := slices.Sorted(slices.Values(ids))
	return strings.ReplaceAll(layers.IDSet(s).String(), ",", ", ")
}

// vlanFaults is what is not as it should be with the VLANs of a link.
func (u *ui) vlanFaults(v *topology.VLANs) []linkFault {
	if v == nil {
		return nil
	}
	tr := u.tr
	var out []linkFault
	if len(v.Cut) > 0 {
		out = append(out, linkFault{tr.T("native.map.vlanCut", "count", len(v.Cut), "ids", idsOf(v.Cut)), tr.T("native.map.vlanCutWhy"), harmMuch})
	}
	if v.NativeDiffers {
		out = append(out, linkFault{tr.T("native.map.vlanNative", "a", v.AtA.Untagged, "b", v.AtB.Untagged), tr.T("native.map.vlanNativeWhy"), harmMost})
	}
	if v.Renamed {
		out = append(out, linkFault{tr.T("native.map.vlanRenamed", "a", v.AtA.Untagged, "b", v.AtB.Untagged), tr.T("native.map.vlanRenamedWhy"), harmless})
	}
	return out
}

// vlanDot is a VLAN's colour, for the lists and the legend.
func (u *ui) vlanDot(id int) func(gtx C) D {
	return func(gtx C) D { return u.th.Mark(gtx, u.network.topo.vlanColour(id, u.th.C), 9) }
}

func (u *ui) vlanLayerRows() []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	rows := u.faultRows(func(l *topology.Link) []linkFault { return u.vlanFaults(l.VLANs) }, tr.T("native.map.vlansFine"))
	rows = append(rows, layout.Spacer{Height: 8}.Layout, th.Label(12, c.Muted, tr.T("native.map.vlansPick")).Wrapped(3).Layout, layout.Spacer{Height: 2}.Layout)
	for i := range p.vlans {
		v := &p.vlans[i]
		key := layers.Vlans + " " + strconv.Itoa(v.ID)
		click, on := clickOf(p.layers.rows, key), p.layers.spot == spotlight{layers.Vlans, strconv.Itoa(v.ID)}
		rows = append(rows, func(gtx C) D {
			return click.Layout(gtx, func(gtx C) D {
				return u.mapRow(gtx, click, chosen{}, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(u.vlanDot(v.ID)),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Flexed(1, func(gtx C) D {
							name := th.Label(13, c.Text, u.vlanName(v.ID))
							if on {
								name = name.Bold()
							}
							lines := []layout.FlexChild{layout.Rigid(name.Layout)}
							if v.Cut > 0 {
								lines = append(lines, layout.Rigid(func(gtx C) D {
									return th.Stated(gtx, kit.StateWarn, tr.T("native.map.vlanStopped", "count", v.Cut), 12)
								}))
							} else if v.Parts > 1 {
								lines = append(lines, layout.Rigid(th.Label(12, c.Muted, tr.T("native.map.vlanParts", "count", v.Parts)).Layout))
							}
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
						}),
						layout.Rigid(th.Label(12, c.TextLight, strconv.Itoa(len(v.Nodes))).Bold().Layout),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(u.eyeMark(on)))
				})
			})
		})
	}
	return rows
}

func (u *ui) vlanSpotWords() string {
	p := &u.network.topo
	id, _ := strconv.Atoi(p.layers.spot.id)
	v := p.vlanAt(id)
	if v == nil {
		return ""
	}
	text := u.tr.T("native.map.vlanShown", "vlan", u.vlanName(id), "count", len(v.Nodes))
	if v.Cut > 0 {
		text += " · " + u.tr.T("native.map.vlanStopped", "count", v.Cut)
	} else if v.Parts > 1 {
		text += " · " + u.tr.T("native.map.vlanParts", "count", v.Parts)
	}
	return text
}

// vlanChips are VLANs to press, each to be lit.
func (u *ui) vlanChips(ids []int) layout.Widget {
	p := &u.network.topo
	th := u.th
	const most = 24
	return func(gtx C) D {
		var parts []func(C) D
		for _, id := range ids[:min(len(ids), most)] {
			key := layers.Vlans + " " + strconv.Itoa(id)
			parts = append(parts, func(gtx C) D {
				on := p.layers.spot == spotlight{layers.Vlans, strconv.Itoa(id)}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(u.vlanDot(id)),
					layout.Rigid(layout.Spacer{Width: 4}.Layout),
					layout.Rigid(th.Button(clickOf(p.layers.rows, key), kit.Tertiary, u.vlanName(id)).On(on).Smaller().Layout))
			})
		}
		if more := len(ids) - most; more > 0 {
			parts = append(parts, th.Label(12, th.C.Muted, u.tr.T("native.map.more", "count", more)).Layout)
		}
		return kit.Flow(gtx, 8, parts...)
	}
}

// vlanDetails is what goes through a link, and what each of its ends says of it.
func (u *ui) vlanDetails(l topology.Link) []layout.Widget {
	v := l.VLANs
	if v == nil {
		return nil
	}
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	rows := []layout.Widget{layout.Spacer{Height: 10}.Layout, func(gtx C) D { return th.Rule(gtx) }}
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	head := tr.T("native.map.vlanTrunk", "count", len(v.IDs))
	if !v.Trunk {
		head = tr.T("native.map.vlanAccess")
	}
	add(8, th.Label(13, c.Text, head).Bold().Wrapped(2).Layout)
	if len(v.IDs) > 0 {
		add(4, u.vlanChips(v.IDs))
	}
	rows = append(rows, u.faultWords(u.vlanFaults(v))...)
	for i, port := range []*layers.VLANPort{v.AtA, v.AtB} {
		if port == nil {
			continue // a computer has no VLANs to say
		}
		add(8, th.Label(12, c.Muted, tr.T("native.vpn.saidBy", "device", p.label([]string{l.A, l.B}[i], &u.anon))).Wrapped(2).Layout)
		add(2, func(gtx C) D {
			parts := []func(C) D{th.Code(12, c.Text, port.Name).Layout}
			say := func(s string) { parts = append(parts, th.Label(12, c.TextLight, s).Layout) }
			if port.Untagged != 0 {
				say(tr.T("native.map.vlanUntagged", "id", port.Untagged))
			}
			if len(port.Tagged) > 0 {
				say(tr.T("native.map.vlanTagged", "ids", idsOf(port.Tagged)))
			}
			if port.Voice != 0 {
				say(tr.T("native.map.vlanVoice", "id", port.Voice))
			}
			return kit.Flow(gtx, 10, parts...)
		})
	}
	return rows
}

// vlansOfDevice are the VLANs a device has, or is plugged into.
func (u *ui) vlansOfDevice(id string) []layout.Widget {
	p := &u.network.topo
	var ids []int
	for i := range p.vlans {
		if p.vlans[i].Nodes[id] {
			ids = append(ids, p.vlans[i].ID)
		}
	}
	if len(ids) == 0 || !p.shown().layer(layers.Vlans) {
		return nil
	}
	return []layout.Widget{layout.Spacer{Height: 10}.Layout, func(gtx C) D { return u.th.Rule(gtx) }, layout.Spacer{Height: 6}.Layout,
		u.th.Label(12, u.th.C.Muted, u.tr.T("native.map.vlans")).Layout, layout.Spacer{Height: 4}.Layout, u.vlanChips(ids)}
}

// vlanNote is what goes through a trunk, short enough to be written on it.
func (u *ui) vlanNote(v *topology.VLANs) string {
	if v == nil || !v.Trunk || len(v.IDs) < 2 {
		return ""
	}
	if s := idsOf(v.IDs); len(s) <= 16 {
		return s
	}
	return u.tr.T("native.map.vlanCount", "count", len(v.IDs))
}

// vlanLegend is what the colours of the links are, when they are few enough to be
// said over the map.
func (u *ui) vlanLegend(legend func(mark func(gtx C) D, text string) func(C) D) []func(C) D {
	p := &u.network.topo
	if !p.shown().layer(layers.Vlans) || len(p.vlans) == 0 {
		return nil
	}
	var out []func(C) D
	c := u.th.C
	for i := range p.vlans[:min(len(p.vlans), 6)] {
		id := p.vlans[i].ID
		out = append(out, legend(func(gtx C) D {
			return lineMark(gtx, lineLook{first: 3, last: 3, col: p.vlanColour(id, c)})
		}, "VLAN "+u.vlanName(id)))
	}
	if more := len(p.vlans) - 6; more > 0 {
		out = append(out, u.th.Label(13, c.Muted, u.tr.T("native.map.more", "count", more)).Layout)
	}
	return out
}

// lineMark is a piece of a link as it looks, for a legend.
func lineMark(gtx C, look lineLook) D {
	w, h, k := gtx.Dp(24), gtx.Dp(16), float32(gtx.Dp(1))
	lines, cores := topoLines{seen: f32.Pt(float32(w), float32(h))}, topoLines{seen: f32.Pt(float32(w), float32(h))}
	look.put(&lines, &cores, f32.Pt(k, float32(h)/2), f32.Pt(float32(w)-k, float32(h)/2), k, k, 1)
	lines.draw(gtx)
	cores.draw(gtx)
	return D{Size: image.Pt(w, h)}
}
