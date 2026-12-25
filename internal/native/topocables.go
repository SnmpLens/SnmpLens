package native

import (
	"cmp"
	"fmt"
	"image"
	"image/color"
	"math"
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

// The cabling layer: a link is as wide as it is fast, of the colour of what it is
// made of, and those that work as one have a ring round them.

// lineLook is how a cable is drawn.
type lineLook struct {
	// first and last are how wide it is at its two ends, in units.
	first, last float64
	col         color.NRGBA
	dash, gap   float32
	// core is a lighter line along the middle of it, transparent for none.
	core color.NRGBA
}

// lookOf is how a link that is a cable is drawn.
func (p *topoPage) lookOf(i int, c kit.Colours) lineLook {
	l := &p.graph.Links[i]
	var k lineLook
	k.first, k.last = p.widthsOf(i)
	k.col, k.dash, k.gap = linkStyle(*l, c)
	if !p.shown().layer(layers.Links) {
		k.col = p.tinted(k.col, p.farNet(i), c)
		return k
	}
	if l.Lost || l.Cable == nil {
		return k
	}
	if k.col = mediumColour(l.Cable.Medium, c); l.Cable.Faults.Bad() {
		k.col = c.Warn
	} else if l.Cable.Medium == layers.Fibre {
		k.core = kit.Mix(k.col, kit.RGB(0xffffff), 0.3)
	}
	return k
}

func mediumColour(m layers.Medium, c kit.Colours) color.NRGBA {
	switch m {
	case layers.Copper, layers.Coax, layers.Backplane:
		if c.Dark {
			return kit.RGB(0xc69c72)
		}
		return kit.RGB(0x9c6b3f)
	case layers.Fibre:
		if c.Dark {
			return kit.RGB(0x2fc4d6)
		}
		return kit.RGB(0x008ba3)
	}
	return c.Muted
}

// speedWidth is how wide a link of so many Mbit/s is drawn, in units.
func speedWidth(mbps int) float64 {
	switch {
	case mbps <= 0:
		return 1.3
	case mbps <= 100:
		return 1.6
	case mbps <= 1000:
		return 2.6
	case mbps <= 5000:
		return 3.2
	case mbps <= 10_000:
		return 4.2
	case mbps <= 25_000:
		return 5
	case mbps <= 50_000:
		return 5.8
	}
	return 7
}

// put draws a link as it looks, there being how much of it is.
func (k *lineLook) put(lines, cores *topoLines, a, b f32.Point, unit, thick float32, there float64) {
	there = math.Round(there*16) / 16 // or each link that appears would be a shape of its own
	first, last := float32(k.first)*thick, float32(k.last)*thick
	lines.taper(a, b, first, last, faded(k.col, there), k.dash*unit, k.gap*unit)
	if k.core.A > 0 && first >= 3*thick && first > 3 {
		cores.taper(a, b, first*0.36, last*0.36, faded(k.core, there), k.dash*unit, k.gap*unit)
	}
}

// spread leaves room between the links that join the same two devices, when they
// are wider than what is between them.
func (p *topoPage) spread() {
	if p.bySpeed = p.shown().layer(layers.Links); !p.bySpeed {
		return
	}
	widest := map[[2]string]float64{}
	of := func(l *topology.Link) [2]string { return [2]string{min(l.A, l.B), max(l.A, l.B)} }
	for i := range p.graph.Links {
		l := &p.graph.Links[i]
		w, _ := p.widthsOf(i)
		widest[of(l)] = max(widest[of(l)], w)
	}
	for i := range p.lanes {
		p.lanes[i] *= max((widest[of(&p.graph.Links[i])]+2.5)/laneApart, 1)
	}
}

// speedShort is a speed as it is written on a link, and speedText in a sentence.
func speedShort(mbps int) string {
	if mbps >= 1000 {
		return strconv.FormatFloat(float64(mbps)/1000, 'f', -1, 64) + "G"
	}
	return strconv.Itoa(mbps) + "M"
}

func speedText(mbps int) string {
	if mbps >= 1000 {
		return strconv.FormatFloat(float64(mbps)/1000, 'f', -1, 64) + " Gbit/s"
	}
	return strconv.Itoa(mbps) + " Mbit/s"
}

func (u *ui) mediumWord(m layers.Medium) string {
	tr := u.tr
	switch m {
	case layers.Copper:
		return tr.T("native.map.copper")
	case layers.Fibre:
		return tr.T("native.map.fibre")
	case layers.Coax:
		return tr.T("native.map.coax")
	case layers.Backplane:
		return tr.T("native.map.backplane")
	}
	return tr.T("native.map.mediumUntold")
}

// cableFault is what is not as it should be on a cable, in a few words and in
// full, the worst first.
type cableFault struct{ word, why string }

func (u *ui) cableFaults(b *topology.Cable) []cableFault {
	tr := u.tr
	var out []cableFault
	for _, f := range []struct {
		is        topology.Faults
		word, why string
	}{
		{topology.DuplexDiffers, tr.T("native.map.duplexDiffers"), tr.T("native.map.duplexDiffersWhy")},
		{topology.BundleOneSided, tr.T("native.map.bundleOneSided"), tr.T("native.map.bundleOneSidedWhy")},
		{topology.BundleShort, tr.T("native.map.bundleShort"), ""},
		{topology.Slow, tr.T("native.map.linkSlow"), tr.T("native.map.linkSlowWhy", "speed", speedText(b.Mbps))},
		{topology.HalfDuplex, tr.T("native.map.halfDuplex"), tr.T("native.map.halfDuplexWhy")},
		{topology.SpeedsDiffer, tr.T("native.map.speedsDiffer"), tr.T("native.map.speedsDifferWhy")},
	} {
		if b.Faults&f.is == 0 {
			continue
		}
		if f.is == topology.BundleShort {
			f.why = tr.T("native.map.bundleShortWhy", "up", b.Bundle.Up, "count", b.Bundle.Ports)
		}
		out = append(out, cableFault{f.word, f.why})
	}
	return out
}

// cablesOf are the places of the links something is wrong with, the worst first.
func cablesOf(g *topology.Graph) []int {
	var out []int
	for i := range g.Links {
		if b := g.Links[i].Cable; b != nil && b.Faults != 0 {
			out = append(out, i)
		}
	}
	rank := func(f topology.Faults) int {
		for i, worst := range []topology.Faults{topology.DuplexDiffers | topology.BundleOneSided, topology.BundleShort | topology.Slow, topology.HalfDuplex} {
			if f&worst != 0 {
				return i
			}
		}
		return 3
	}
	slices.SortStableFunc(out, func(i, j int) int { return rank(g.Links[i].Cable.Faults) - rank(g.Links[j].Cable.Faults) })
	return out
}

// bundled are the links drawn that work as one, together: an aggregate whose
// other ports have no neighbour is one link on its own.
func (p *topoPage) bundled() [][]int {
	if !p.shown().layer(layers.Links) {
		return nil
	}
	type of struct{ a, b, name string }
	at := map[of]int{}
	var out [][]int
	for i := range p.graph.Links {
		l := &p.graph.Links[i]
		if l.Cable == nil || l.Cable.Bundle == nil || l.Lost {
			continue
		}
		n := l.Cable.Bundle
		k := of{l.A, l.B, n.AtA + "|" + n.AtB}
		if l.A > l.B {
			k = of{l.B, l.A, n.AtB + "|" + n.AtA}
		}
		j, ok := at[k]
		if !ok {
			j = len(out)
			at[k], out = j, append(out, nil)
		}
		out[j] = append(out[j], i)
	}
	return out
}

// drawBundles puts a ring round the links that work as one, near each end: what
// a network drawing has for an aggregate.
func (u *ui) drawBundles(gtx C, at func(topoPoint) f32.Point, unit float32, shown func(string) float64) {
	p := &u.network.topo
	c := u.th.C
	lines, thick := topoLines{seen: layout.FPt(gtx.Constraints.Max)}, p.thick(unit)
	for _, links := range p.rings {
		first := &p.graph.Links[links[0]]
		if p.pos[first.A] == nil || p.pos[first.B] == nil || p.threaded[links[0]] {
			continue
		}
		a, b := at(p.motion.at(first.A, gtx.Now)), at(p.motion.at(first.B, gtx.Now))
		d := b.Sub(a)
		whole := length(d)
		if whole < 90*unit {
			continue
		}
		along := d.Mul(1 / whole)
		aside := f32.Pt(-along.Y, along.X)
		// As far to each side as the links go.
		low, high := float32(math.Inf(1)), float32(math.Inf(-1))
		for _, i := range links {
			la, lb := beside(p.motion.at(p.graph.Links[i].A, gtx.Now), p.motion.at(p.graph.Links[i].B, gtx.Now), p.lanes[i])
			q := at(la).Add(at(lb)).Sub(a).Sub(b).Mul(0.5)
			w, _ := p.widthsOf(i)
			off, half := q.X*aside.X+q.Y*aside.Y, float32(w)/2*thick
			low, high = min(low, off-half), max(high, off+half)
		}
		col := c.TextLight
		if first.Cable.Faults&(topology.BundleShort|topology.BundleOneSided) != 0 {
			col = c.Warn
		}
		wide, long := (high-low)/2+3*thick, 3.4*thick
		k := min(shown(first.A), shown(first.B)) * p.motion.there(linkKey(*first), gtx.Now)
		for _, far := range []float32{0.3, 0.7} {
			mid := a.Add(d.Mul(far)).Add(aside.Mul((low + high) / 2))
			ring := make([]f32.Point, 18)
			for i := range ring {
				sin, cos := math.Sincos(2 * math.Pi * float64(i) / float64(len(ring)))
				ring[i] = mid.Add(along.Mul(long * float32(cos))).Add(aside.Mul(wide * float32(sin)))
			}
			lines.loop(ring, max(1.3*thick, 1), faded(col, math.Round(k*16)/16), 0, 0)
		}
	}
	lines.draw(gtx)
}

// drawSpeeds writes how fast the links between switches and routers are, those
// something is wrong with first and however far the map is.
func (u *ui) drawSpeeds(gtx C, at func(topoPoint) f32.Point, unit float32, close bool, shown func(string) float64, taken []image.Rectangle) []image.Rectangle {
	p := &u.network.topo
	c := u.th.C
	if !p.shown().layer(layers.Links) {
		return taken
	}
	of := map[int][]int{}
	for _, links := range p.rings {
		for _, i := range links {
			of[i] = links
		}
	}
	said := map[int]bool{}
	write := func(i int, wrong bool) {
		l := &p.graph.Links[i]
		b := l.Cable
		if b == nil || l.Lost || said[i] || p.threaded[i] || p.pos[l.A] == nil || p.pos[l.B] == nil || b.Faults.Bad() != wrong ||
			min(shown(l.A), shown(l.B)) < 0.5 {
			return
		}
		if !wrong && (!close || !p.core[l.A] || !p.core[l.B] || b.Mbps == 0) {
			return
		}
		text, edge := speedShort(b.Mbps), c.Border
		if b.Mbps == 0 {
			text = "?"
		}
		if n := b.Bundle; n != nil && n.Ports > 1 {
			text = strconv.Itoa(n.Ports) + "×" + text
			for _, j := range of[i] {
				said[j] = true
			}
		}
		if wrong {
			text, edge = text+" · "+u.cableFaults(b)[0].word, c.Warn
			if !close {
				text = "!"
			}
		}
		a, z := beside(p.motion.at(l.A, gtx.Now), p.motion.at(l.B, gtx.Now), p.lanes[i])
		line := []f32.Point{at(a), at(z)}
		box, all := u.linePill(gtx, line, text, edge, unit, taken)
		if box.Empty() && wrong && text != "!" {
			_, all = u.linePill(gtx, line, "!", edge, unit, taken)
		}
		taken = all
	}
	for i := range p.graph.Links {
		write(i, true)
	}
	for i := range p.graph.Links {
		write(i, false)
	}
	return taken
}

// cableMark is a piece of a link of a medium and a speed, for the legend.
func (u *ui) cableMark(medium layers.Medium, mbps int, faults topology.Faults) func(gtx C) D {
	return func(gtx C) D {
		w, h, k := gtx.Dp(24), gtx.Dp(16), float32(gtx.Dp(1))
		c := u.th.C
		look := lineLook{first: speedWidth(mbps), last: speedWidth(mbps), col: mediumColour(medium, c)}
		if faults != 0 {
			look.col = c.Warn
		} else if medium == layers.Fibre {
			look.core = kit.Mix(look.col, kit.RGB(0xffffff), 0.3)
		}
		lines, cores := topoLines{seen: f32.Pt(float32(w), float32(h))}, topoLines{seen: f32.Pt(float32(w), float32(h))}
		look.put(&lines, &cores, f32.Pt(k, float32(h)/2), f32.Pt(float32(w)-k, float32(h)/2), k, k, 1)
		lines.draw(gtx)
		cores.draw(gtx)
		return D{Size: image.Pt(w, h)}
	}
}

// cableKind is what the links are counted by.
type cableKind struct {
	mbps   int
	medium layers.Medium
}

func cableKinds(g *topology.Graph) (kinds []cableKind, count map[cableKind]int, wrong int) {
	count = map[cableKind]int{}
	for i := range g.Links {
		l := &g.Links[i]
		if l.Cable == nil || l.Lost {
			continue
		}
		if l.Cable.Faults.Bad() {
			wrong++
		}
		k := cableKind{l.Cable.Mbps, l.Cable.Medium}
		if count[k]++; count[k] == 1 {
			kinds = append(kinds, k)
		}
	}
	slices.SortFunc(kinds, func(a, b cableKind) int {
		return cmp.Or(b.mbps-a.mbps, strings.Compare(string(b.medium), string(a.medium)))
	})
	return kinds, count, wrong
}

// cableLegend is what the colours and the widths of the links mean, of those
// there are.
func (u *ui) cableLegend(legend func(mark func(gtx C) D, text string) func(C) D) []func(C) D {
	p := &u.network.topo
	if !p.shown().layer(layers.Links) {
		return nil
	}
	kinds, _, wrong := cableKinds(p.all)
	var out []func(C) D
	var speeds []int
	seen := map[layers.Medium]bool{}
	for _, k := range kinds {
		if k.mbps > 0 && !slices.Contains(speeds, k.mbps) {
			speeds = append(speeds, k.mbps)
		}
		if !seen[k.medium] {
			seen[k.medium] = true
			out = append(out, legend(u.cableMark(k.medium, 10_000, 0), u.mediumWord(k.medium)))
		}
	}
	for _, s := range speeds[:min(len(speeds), 5)] {
		out = append(out, legend(u.cableMark("", s, 0), speedShort(s)))
	}
	if wrong > 0 {
		out = append(out, legend(u.cableMark("", 1000, topology.HalfDuplex), u.tr.T("native.map.linksWrong", "count", wrong)))
	}
	return out
}

// cableLayerRows is what the layer found: the links something is wrong with, then
// how many there are of each kind.
func (u *ui) cableLayerRows() []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	var rows []layout.Widget
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	wrong := cablesOf(p.all)
	if len(wrong) == 0 {
		add(8, func(gtx C) D { return th.Stated(gtx, kit.StateGood, tr.T("native.map.linksFine"), 13) })
	}
	for _, i := range wrong[:min(len(wrong), rowsListed)] {
		add(2, u.cableRow(&p.all.Links[i]))
	}
	if more := len(wrong) - rowsListed; more > 0 {
		add(6, th.Label(12, c.Muted, tr.T("native.map.more", "count", more)).Layout)
	}
	kinds, count, _ := cableKinds(p.all)
	add(4, layout.Spacer{}.Layout)
	for _, k := range kinds {
		speed := tr.T("native.map.speedUntold")
		if k.mbps > 0 {
			speed = speedText(k.mbps)
		}
		add(3, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(u.cableMark(k.medium, k.mbps, 0)),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Flexed(1, th.Label(12, c.TextLight, speed+" · "+u.mediumWord(k.medium)).Layout),
				layout.Rigid(th.Label(12, c.Text, strconv.Itoa(count[k])).Bold().Layout))
		})
	}
	return rows
}

// rowsListed is how many links, devices or the like a layer lists.
const rowsListed = 40

// cableRow is a link something is wrong with, in the list.
func (u *ui) cableRow(l *topology.Link) layout.Widget {
	p := &u.network.topo
	th := u.th
	key := linkKey(*l)
	click := clickOf(p.layers.rows, "link "+key)
	var words []string
	for _, f := range u.cableFaults(l.Cable) {
		words = append(words, f.word)
	}
	state := kit.StateWarn
	if !l.Cable.Faults.Bad() {
		state = kit.StateUnknown
	}
	end := func(id, port string) string { return strings.TrimSpace(p.label(id, &u.anon) + " " + port) }
	return func(gtx C) D {
		return click.Layout(gtx, func(gtx C) D {
			return u.mapRow(gtx, click, chosen{link: key}, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(th.Label(13, th.C.Text, end(l.A, l.APort)+" — "+end(l.B, l.BPort)).Wrapped(2).Layout),
					layout.Rigid(func(gtx C) D { return th.Stated(gtx, state, strings.Join(words, " · "), 12) }))
			})
		})
	}
}

// cableDetails is what the ports at the ends of a link say of it.
func (u *ui) cableDetails(l topology.Link) []layout.Widget {
	b := l.Cable
	if b == nil {
		return nil
	}
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	rows := []layout.Widget{layout.Spacer{Height: 10}.Layout, func(gtx C) D { return th.Rule(gtx) }}
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	head := tr.T("native.map.speedUntold")
	if b.Mbps > 0 {
		head = speedText(b.Mbps)
	}
	if n := b.Bundle; n != nil && n.Ports > 1 {
		head = tr.T("native.map.bundle", "count", n.Ports, "speed", speedText(n.Mbps))
	}
	add(8, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(u.cableMark(b.Medium, b.Mbps, b.Faults&^topology.SpeedsDiffer)),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, th.Label(13, c.Text, head+" · "+u.mediumWord(b.Medium)).Bold().Wrapped(2).Layout))
	})
	for _, f := range u.cableFaults(b) {
		state := kit.StateWarn
		if !b.Faults.Bad() {
			state = kit.StateUnknown
		}
		add(6, func(gtx C) D { return th.Stated(gtx, state, f.word, 13) })
		add(2, th.Label(12, c.TextLight, f.why).Wrapped(5).Layout)
	}
	for i, port := range []*layers.Port{b.AtA, b.AtB} {
		id := []string{l.A, l.B}[i]
		add(8, th.Label(12, c.Muted, tr.T("native.vpn.saidBy", "device", p.label(id, &u.anon))).Wrapped(2).Layout)
		if port == nil {
			add(2, th.Label(12, c.TextLight, tr.T("native.map.portSilent")).Wrapped(3).Layout)
			continue
		}
		add(2, func(gtx C) D { return kit.Flow(gtx, 10, u.portParts(port)...) })
	}
	return rows
}

// portParts is a port in a few words.
func (u *ui) portParts(port *layers.Port) []func(C) D {
	th, tr := u.th, u.tr
	c := th.C
	parts := []func(C) D{th.Code(12, c.Text, port.Name).Layout}
	say := func(s string, col color.NRGBA) { parts = append(parts, th.Label(12, col, s).Layout) }
	if port.Down {
		say(tr.T("native.map.portDown"), c.Bad)
	}
	if port.Mbps > 0 {
		say(speedText(port.Mbps), c.TextLight)
	}
	for _, s := range []string{port.Module, port.Type} {
		if s != "" {
			parts = append(parts, th.Code(12, c.TextLight, s).Layout)
		}
	}
	if port.Medium != "" {
		say(u.mediumWord(port.Medium), c.TextLight)
	}
	switch port.Duplex {
	case layers.Half:
		say(tr.T("native.map.halfDuplex"), c.Warn)
	case layers.Full:
		say(tr.T("native.map.fullDuplex"), c.Muted)
	}
	if port.IntoAs != "" {
		say(tr.T("native.map.inBundle", "name", port.IntoAs), c.TextLight)
	}
	return parts
}

// svgCable is a cable in an SVG file.
func svgCable(b *strings.Builder, k lineLook, a, z topoPoint, faint, title string) {
	num := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
	dash := ""
	if k.dash > 0 {
		dash = fmt.Sprintf(` stroke-dasharray="%g %g"`, k.dash, k.gap)
	}
	line := func(col color.NRGBA, width float64, inside string) {
		fmt.Fprintf(b, `<line x1="%s" y1="%s" x2="%s" y2="%s" stroke="#%02x%02x%02x" stroke-width="%s"%s%s>%s</line>`+"\n",
			num(a.X), num(a.Y), num(z.X), num(z.Y), col.R, col.G, col.B, num(width), dash, faint, inside)
	}
	line(k.col, (k.first+k.last)/2, "<title>"+title+"</title>")
	if k.core.A > 0 && k.first >= 3 {
		line(k.core, k.first*0.36, "")
	}
}
