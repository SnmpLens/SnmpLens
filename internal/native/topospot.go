package native

import (
	"strings"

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
	if p.shown().layer(s.layer) {
		switch s.layer {
		case layers.Vlans:
			on = p.spotVLAN(s.id)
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
	case layers.Vlans:
		return u.vlanSpotWords()
	}
	return ""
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
