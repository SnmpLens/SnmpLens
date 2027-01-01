package native

import (
	"cmp"
	"fmt"
	"image"
	"image/color"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/unit"

	"SnmpLens/internal/app"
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
	// strands are what it is made of, side by side: a trunk's VLANs.
	strands []color.NRGBA
}

// lookOf is how a link that is a cable is drawn. Several layers may have a colour
// for it, and it has one: what is the matter with it, the VLANs, what it is made
// of, the spanning tree, then the network it goes to. One the tree closes is
// dashed whatever they say.
func (p *topoPage) lookOf(i int, c kit.Colours) lineLook {
	l, m := &p.graph.Links[i], p.shown()
	if m.Plan != nil {
		cable := m.Plan.cable(l.Key)
		if b := p.beside(); b != nil && cable != nil {
			return besideLook(cable, b.cableOf(cable.ID), c)
		}
		return planLook(cable, c)
	}
	var k lineLook
	k.first, k.last = p.widthsOf(i)
	k.col, k.dash, k.gap = linkStyle(*l, c)
	cabling, vlans, tree := m.layer(layers.Links), m.layer(layers.Vlans), m.layer(layers.Tree)
	switch {
	case !p.dressed():
		k.col = p.tinted(k.col, p.farNet(i), c)
	case l.Lost:
	case vlans && p.vlanLook(&k, l, c):
	case cabling && l.Cable != nil:
		if k.col = mediumColour(l.Cable.Medium, c); l.Cable.Faults.Bad() {
			k.col = c.Warn
		} else if l.Cable.Medium == layers.Fibre {
			k.core = kit.Mix(k.col, kit.RGB(0xffffff), 0.3)
		}
	case tree && treeLook(&k, l, c):
	}
	if tree && !l.Lost && l.Branch.Closed() {
		k.shut(c)
	}
	return k
}

// dressed says that the colours of the links are a layer's.
func (p *topoPage) dressed() bool {
	m := p.shown()
	return m.layer(layers.Links) || m.layer(layers.Vlans) || m.layer(layers.Tree)
}

func mediumColour(m layers.Medium, c kit.Colours) color.NRGBA {
	switch m {
	case layers.Copper, layers.Coax, layers.Backplane:
		return c.Own(0xc69c72, 0x9c6b3f)
	case layers.Fibre:
		return c.Own(0x2fc4d6, 0x008ba3)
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
	if k.putStrands(lines, a, b, first, k.dash*unit, k.gap*unit, there) {
		return
	}
	lines.taper(a, b, first, last, faded(k.col, there), k.dash*unit, k.gap*unit)
	if k.core.A > 0 && first >= 3*thick && first > 3 {
		cores.taper(a, b, first*0.36, last*0.36, faded(k.core, there), k.dash*unit, k.gap*unit)
	}
}

// spread leaves room between the links that join the same two devices, when they
// are wider than what is between them.
func (p *topoPage) spread() {
	if p.bySpeed = p.shown().layer(layers.Links); !p.dressed() {
		return
	}
	widest := map[[2]string]float64{}
	of := func(l *topology.Link) [2]string { return [2]string{min(l.A, l.B), max(l.A, l.B)} }
	for i := range p.graph.Links {
		l := &p.graph.Links[i]
		w := p.lookOf(i, kit.Colours{}).first
		widest[of(l)] = max(widest[of(l)], w)
	}
	for i := range p.lanes {
		if !p.graph.Links[i].Wired() {
			continue
		}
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

// linkFault is what is not as it should be on a link, in a few words and in full.
type linkFault struct {
	word, why string
	harm      harm
}

// harm is how much one matters.
type harm int

const (
	// harmless is worth knowing.
	harmless harm = iota
	// harmSome is less than there could be, harmMuch what is missing, and harmMost
	// what loses or mixes what goes through while all seems well.
	harmSome
	harmMuch
	harmMost
)

// cableFaults are those of a cable, the worst first.
func (u *ui) cableFaults(b *topology.Cable) []linkFault {
	if b == nil {
		return nil
	}
	tr := u.tr
	var out []linkFault
	for _, f := range []struct {
		is        topology.Faults
		harm      harm
		word, why string
	}{
		{topology.DuplexDiffers, harmMost, tr.T("native.map.duplexDiffers"), tr.T("native.map.duplexDiffersWhy")},
		{topology.BundleOneSided, harmMost, tr.T("native.map.bundleOneSided"), tr.T("native.map.bundleOneSidedWhy")},
		{topology.BundleShort, harmMuch, tr.T("native.map.bundleShort"), ""},
		{topology.Slow, harmMuch, tr.T("native.map.linkSlow"), tr.T("native.map.linkSlowWhy", "speed", speedText(b.Mbps))},
		{topology.HalfDuplex, harmSome, tr.T("native.map.halfDuplex"), tr.T("native.map.halfDuplexWhy")},
		{topology.SpeedsDiffer, harmless, tr.T("native.map.speedsDiffer"), tr.T("native.map.speedsDifferWhy")},
	} {
		if b.Faults&f.is == 0 {
			continue
		}
		if f.is == topology.BundleShort {
			f.why = tr.T("native.map.bundleShortWhy", "up", b.Bundle.Up, "count", b.Bundle.Ports)
		}
		out = append(out, linkFault{f.word, f.why, f.harm})
	}
	return out
}

// faultsOf is all that is not as it should be on a link, whatever layer says it.
func (u *ui) faultsOf(l *topology.Link) []linkFault {
	return append(append(u.cableFaults(l.Cable), u.vlanFaults(l.VLANs)...), u.treeFaults(l.Branch)...)
}

// harmOf is the most that is wrong with a link.
func harmOf(faults []linkFault) harm {
	h := harmless
	for _, f := range faults {
		h = max(h, f.harm)
	}
	return h
}

// faultRows are the links something is wrong with, what harms first, and what is
// said when there is none, unless that is nothing.
func (u *ui) faultRows(of func(*topology.Link) []linkFault, fine string) []layout.Widget {
	p := &u.network.topo
	th := u.th
	type wrong struct {
		l      *topology.Link
		faults []linkFault
	}
	var all []wrong
	for i := range p.all.Links {
		if faults := of(&p.all.Links[i]); len(faults) > 0 {
			all = append(all, wrong{&p.all.Links[i], faults})
		}
	}
	slices.SortStableFunc(all, func(a, b wrong) int { return int(harmOf(b.faults) - harmOf(a.faults)) })
	var rows []layout.Widget
	if fine != "" && (len(all) == 0 || harmOf(all[0].faults) == harmless) {
		rows = append(rows, layout.Spacer{Height: 8}.Layout, func(gtx C) D { return th.Stated(gtx, kit.StateGood, fine, 13) })
	}
	for _, w := range all[:min(len(all), rowsListed)] {
		rows = append(rows, layout.Spacer{Height: 2}.Layout, u.faultRow(w.l, w.faults))
	}
	if more := len(all) - rowsListed; more > 0 {
		rows = append(rows, layout.Spacer{Height: 6}.Layout, th.Label(12, th.C.Muted, u.tr.T("native.map.more", "count", more)).Layout)
	}
	return rows
}

// faultWords is what is wrong with a link, in full, for its details.
func (u *ui) faultWords(faults []linkFault) []layout.Widget {
	th := u.th
	var rows []layout.Widget
	for _, f := range faults {
		state := kit.StateWarn
		if f.harm == harmless {
			state = kit.StateUnknown
		}
		rows = append(rows, layout.Spacer{Height: 6}.Layout, func(gtx C) D { return th.Stated(gtx, state, f.word, 13) },
			layout.Spacer{Height: 2}.Layout, th.Label(12, th.C.TextLight, f.why).Wrapped(6).Layout)
	}
	return rows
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
	lines, thick := p.lines(gtx), p.thick(unit)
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
			w := p.lookOf(i, c).first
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

// drawNotes writes on the links what the layers have to say of them: what is wrong
// first, however far the map is, then how fast those between switches and routers
// are and which VLANs go through them.
func (u *ui) drawNotes(gtx C, at func(topoPoint) f32.Point, unit float32, close bool, shown func(string) float64, taken []image.Rectangle) []image.Rectangle {
	p := &u.network.topo
	c := u.th.C
	if !p.dressed() && !p.planned() {
		return taken
	}
	of := map[int][]int{}
	for _, links := range p.rings {
		for _, i := range links {
			of[i] = links
		}
	}
	said := map[int]bool{}
	written := p.notesDrawn()
	var devices []image.Rectangle // what is written of a cable is not over one
	if close && len(written) > 0 {
		for i := range p.graph.Nodes {
			if id := p.graph.Nodes[i].ID; p.pos[id] != nil {
				o, r := at(p.motion.at(id, gtx.Now)).Round(), int(19*unit)
				devices = append(devices, image.Rect(o.X-r, o.Y-r, o.X+r, o.Y+r))
			}
		}
	}
	write := func(i int, wrong bool) {
		l := &p.graph.Links[i]
		if l.Lost || !l.Wired() || said[i] || p.threaded[i] || p.pos[l.A] == nil || p.pos[l.B] == nil || min(shown(l.A), shown(l.B), p.linkThere(*l)) < 0.5 {
			return
		}
		faults := u.faultsOf(l)
		if faults = slices.DeleteFunc(faults, func(f linkFault) bool { return f.harm == harmless }); (len(faults) > 0) != wrong {
			return
		}
		note, noted := written[i]
		if !wrong && (!close || !noted && (p.planned() || !p.core[l.A] || !p.core[l.B])) {
			return
		}
		var notes []string
		if b := l.Cable; b != nil && b.Mbps > 0 {
			speed := speedShort(b.Mbps)
			if n := b.Bundle; n != nil && n.Ports > 1 {
				speed = strconv.Itoa(n.Ports) + "×" + speed
				for _, j := range of[i] {
					said[j] = true
				}
			}
			notes = append(notes, speed)
		}
		edge := c.Border
		if wrong {
			notes, edge = append(notes, faults[0].word), c.Warn
			if !close {
				notes = nil
			}
			notes = append([]string{strings.Join(notes, " · ")}, "!")
		} else if note := u.vlanNote(l.VLANs); note != "" {
			notes = append(notes, note)
			if len(notes) == 2 {
				notes = []string{notes[0] + " · " + notes[1], notes[0]}
			}
		}
		around := taken
		if noted && !wrong {
			// Its ID is what is looked for on it, and is the last to go.
			text, first := u.noteWords(note), ""
			if len(notes) > 0 {
				first = notes[0]
			}
			notes = append([]string{joinWords([]string{first, text}), text, u.noteWords(app.CableNote{ID: note.ID})}, notes...)
			around = append(slices.Clone(taken), devices...)
		}
		a, z := beside(p.motion.at(l.A, gtx.Now), p.motion.at(l.B, gtx.Now), p.lanes[i])
		line := []f32.Point{at(a), at(z)}
		// What there is no room for whole is said shorter.
		for _, text := range notes {
			if text == "" {
				continue
			}
			var box image.Rectangle
			if box, _ = u.linePill(gtx, line, text, edge, unit, around); !box.Empty() {
				taken = append(taken, box)
				break
			}
		}
	}
	for i := range p.graph.Links {
		write(i, true)
	}
	// Those that say something of a cable first, the shortest line before the others: a long
	// one has room elsewhere.
	first := slices.Sorted(maps.Keys(written))
	length := func(i int) float64 {
		a, b := p.pos[p.graph.Links[i].A], p.pos[p.graph.Links[i].B]
		if a == nil || b == nil {
			return 0
		}
		return math.Hypot(b.X-a.X, b.Y-a.Y)
	}
	slices.SortStableFunc(first, func(a, b int) int { return cmp.Compare(length(a), length(b)) })
	for _, i := range first {
		write(i, false)
	}
	for i := range p.graph.Links {
		if _, done := written[i]; !done {
			write(i, false)
		}
	}
	return taken
}

// cableMark is a piece of a link of a medium and a speed, for the legend.
func (u *ui) cableMark(medium layers.Medium, mbps int, faults topology.Faults) func(gtx C) D {
	return func(gtx C) D {
		c := u.th.C
		look := lineLook{first: speedWidth(mbps), last: speedWidth(mbps), col: mediumColour(medium, c)}
		if faults != 0 {
			look.col = c.Warn
		} else if medium == layers.Fibre {
			look.core = kit.Mix(look.col, kit.RGB(0xffffff), 0.3)
		}
		return lineMark(gtx, look)
	}
}

// cableKind is what the links are counted by.
type cableKind struct {
	mbps   int
	medium layers.Medium
}

func cableKinds(g *topology.Graph) (kinds []cableKind, count map[cableKind]int) {
	count = map[cableKind]int{}
	for i := range g.Links {
		l := &g.Links[i]
		if l.Cable == nil || l.Lost {
			continue
		}
		k := cableKind{l.Cable.Mbps, l.Cable.Medium}
		if count[k]++; count[k] == 1 {
			kinds = append(kinds, k)
		}
	}
	slices.SortFunc(kinds, func(a, b cableKind) int {
		return cmp.Or(b.mbps-a.mbps, strings.Compare(string(b.medium), string(a.medium)))
	})
	return kinds, count
}

// cableLegend is what the colours and the widths of the links mean, of those
// there are.
func (u *ui) cableLegend(legend func(mark func(gtx C) D, text string) func(C) D) []func(C) D {
	p := &u.network.topo
	if !p.shown().layer(layers.Links) {
		return nil
	}
	kinds, _ := cableKinds(p.all)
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
	return out
}

// faultLegend is how many links something is wrong with.
func (u *ui) faultLegend(legend func(mark func(gtx C) D, text string) func(C) D) []func(C) D {
	p := &u.network.topo
	wrong := 0
	for i := range p.all.Links {
		if harmOf(u.faultsOf(&p.all.Links[i])) > harmless {
			wrong++
		}
	}
	if wrong == 0 {
		return nil
	}
	return []func(C) D{legend(u.cableMark("", 1000, topology.HalfDuplex), u.tr.T("native.map.linksWrong", "count", wrong))}
}

// cableLayerRows is what the layer found: the links something is wrong with, then
// how many there are of each kind.
func (u *ui) cableLayerRows() []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	fine := tr.T("native.map.linksFine")
	if p.cablesWrong() {
		fine = "" // the list of the cables says what is
	}
	rows := u.faultRows(func(l *topology.Link) []linkFault { return u.cableFaults(l.Cable) }, fine)
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	kinds, count := cableKinds(p.all)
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
	return append(rows, u.cablesListed()...)
}

// rowsListed is how many links, devices or the like a layer lists.
const rowsListed = 40

// faultRow is a link something is wrong with, in the list.
func (u *ui) faultRow(l *topology.Link, faults []linkFault) layout.Widget {
	var words []string
	for _, f := range faults {
		words = append(words, f.word)
	}
	state := kit.StateWarn
	if harmOf(faults) == harmless {
		state = kit.StateUnknown
	}
	return u.linkRow(l, strings.Join(words, " · "), state)
}

// linkRow is a link in the list of a layer, to be gone to, and what is said of it.
func (u *ui) linkRow(l *topology.Link, words string, state kit.State) layout.Widget {
	p := &u.network.topo
	th := u.th
	key := linkKey(*l)
	click := clickOf(p.layers.rows, "link "+key)
	end := func(id, port string) string { return strings.TrimSpace(p.label(id, &u.anon) + " " + port) }
	return func(gtx C) D {
		return click.Layout(gtx, func(gtx C) D {
			return u.mapRow(gtx, click, chosen{link: key}, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(th.Label(13, th.C.Text, end(l.A, l.APort)+" — "+end(l.B, l.BPort)).Wrapped(2).Layout),
					layout.Rigid(func(gtx C) D { return u.statedLines(gtx, state, words) }))
			})
		})
	}
}

// statedLines is a mark and the words that say the same, on as many lines as they take.
func (u *ui) statedLines(gtx C, state kit.State, words string) D {
	return layout.Flex{}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 4, Right: 6}.Layout(gtx, func(gtx C) D { return u.th.Mark(gtx, u.th.C.Kind(state), 7) })
		}),
		layout.Flexed(1, u.th.Label(12, u.th.C.Muted, words).Wrapped(3).Layout))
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
	rows = append(rows, u.faultWords(u.cableFaults(b))...)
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
	if n := float64(len(k.strands)); n > 1 {
		// The title is that of a line that is not seen, as wide as them all.
		each, d := k.first/n, math.Hypot(z.X-a.X, z.Y-a.Y)
		fmt.Fprintf(b, `<line x1="%s" y1="%s" x2="%s" y2="%s" stroke="#000" stroke-opacity="0" stroke-width="%s"><title>%s</title></line>`+"\n",
			num(a.X), num(a.Y), num(z.X), num(z.Y), num(k.first), title)
		x, y := -(z.Y-a.Y)/max(d, 1)*each, (z.X-a.X)/max(d, 1)*each
		from, to := a, z
		for i, col := range k.strands {
			off := float64(i) - (n-1)/2
			a, z = topoPoint{from.X + x*off, from.Y + y*off}, topoPoint{to.X + x*off, to.Y + y*off}
			line(col, each*0.82, "")
		}
		return
	}
	line(k.col, (k.first+k.last)/2, "<title>"+title+"</title>")
	if k.core.A > 0 && k.first >= 3 {
		line(k.core, k.first*0.36, "")
	}
}
