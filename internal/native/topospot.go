package native

import (
	"strconv"
	"strings"

	"gioui.org/layout"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/topology"
)

// A layer can be asked for one thing of it: a VLAN, a service. What has to do
// with it is lit, and the rest of the map stands back.

// spotlight is what was asked for, nothing when its layer is "".
type spotlight struct{ layer, id string }

// spotted is what of the map has to do with it.
type spotted struct{ nodes, links map[string]bool }

// spotBack is how much is left of what has nothing to do with it.
const spotBack = 0.2

// spot shows one thing of a layer, or the whole map again when it is shown
// already.
func (p *topoPage) spot(layer, id string) {
	now := spotlight{layer, id}
	if p.layers.spot == now {
		now = spotlight{}
	}
	p.layers.spot = now
	p.findSpot()
}

// findSpot works out what is lit on the map as it is drawn now. What is asked of a
// layer that is off, or that nothing of the map has any more, is let go of.
func (p *topoPage) findSpot() {
	p.lit = nil
	s := p.layers.spot
	if s.layer == "" || p.all == nil {
		return
	}
	var on *spotted
	if p.shown().layer(s.layer) && (s.layer != layerNets || p.netsDrawn()) {
		switch s.layer {
		case layerNets:
			on = p.spotNet(s.id)
		case layers.Vlans:
			on = p.spotVLAN(s.id)
		case layers.Tree:
			on = p.spotTree(s.id)
		case layers.Routes:
			on = p.spotRouting(s.id)
		case layers.Served:
			on = p.spotService(s.id)
		case layers.Plugged:
			on = p.spotMachines(s.id)
		}
	}
	if on == nil {
		p.layers.spot = spotlight{}
		return
	}
	// A device folded into a switch lights it.
	for id := range on.nodes {
		if d := p.drawnAs(id); d != "" {
			on.nodes[d] = true
		}
	}
	p.lit = on
}

// linkThere is how much a link is there while something is asked for.
func (p *topoPage) linkThere(l topology.Link) float64 {
	if p.lit == nil || p.lit.links[linkKey(l)] {
		return 1
	}
	return spotBack
}

// spotWords is what is lit, and how much of the map it is, "" when nothing is.
func (u *ui) spotWords() string {
	p := &u.network.topo
	switch p.layers.spot.layer {
	case layerNets:
		return u.netSpotWords()
	case layers.Vlans:
		return u.vlanSpotWords()
	case layers.Tree:
		return u.treeSpotWords()
	case layers.Routes:
		return u.routingSpotWords()
	case layers.Served:
		return u.serviceSpotWords()
	case layers.Plugged:
		return u.machineSpotWords()
	}
	return ""
}

// spotLine is one thing of a layer in the list, to be pressed: its mark, its name,
// how it is and how many devices it is on.
func (u *ui) spotLine(gtx C, layer, id string, mark func(gtx C) D, name, word string, state kit.State, count int) D {
	p := &u.network.topo
	th := u.th
	c := th.C
	click, on := clickOf(p.layers.rows, layer+" "+id), p.layers.spot == spotlight{layer, id}
	return th.Among(gtx, &p.layers.rows, click, "", on, func(gtx C) D {
		return u.mapRow(gtx, click, chosen{}, func(gtx C) D {
			title := th.Label(13, c.Text, name).Wrapped(2)
			if on {
				title = title.Bold()
			}
			lines := []layout.FlexChild{layout.Rigid(title.Layout)}
			switch {
			case word == "":
			case state == kit.StateUnknown:
				lines = append(lines, layout.Rigid(th.Label(12, c.Muted, word).Wrapped(2).Layout))
			default:
				lines = append(lines, layout.Rigid(func(gtx C) D { return th.Stated(gtx, state, word, 12) }))
			}
			var parts []layout.FlexChild
			if mark != nil {
				parts = append(parts, layout.Rigid(mark), layout.Rigid(layout.Spacer{Width: 8}.Layout))
			}
			parts = append(parts, layout.Flexed(1, func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...) }),
				layout.Rigid(th.Label(12, c.TextLight, strconv.Itoa(count)).Bold().Layout),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(u.eyeMark(on)))
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, parts...)
		})
	})
}

// spotRow reads a press on a thing of a layer in the lists: "vlans 10".
func (p *topoPage) spotRow(key string) bool {
	layer, id, _ := strings.Cut(key, " ")
	if !isLayer(layer) {
		return false
	}
	p.spot(layer, id)
	return true
}
