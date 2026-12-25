package native

import (
	"math"
	"slices"

	"SnmpLens/pkg/topology"
)

// Where the devices of a map stand. One that has a place keeps it: a map is
// learnt by where things are on it, and one that moved each time a device came
// or went would have to be read again every time.

// mapSpot is a device's place on a map, in the map's units.
type mapSpot struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	// Alone is a place given to a device none of whose links were known, and
	// which nobody chose: it is placed again once one is.
	Alone bool `json:"alone,omitempty"`
	// Hand is a place somebody chose.
	Hand bool `json:"hand,omitempty"`
}

const (
	// spotRoom is how far apart two devices are to be told from each other,
	// their names under them.
	spotRoom = 110.0
	// spotMargin is the edge no device is placed on, its name included.
	spotMargin = 60.0
	// rowStep and rowHeight are the room of a device in a row of them.
	rowStep, rowHeight = 130.0, 90.0
)

// linkedTo is what each device is linked to.
func linkedTo(g topology.Graph) map[string][]string {
	linked := map[string][]string{}
	for _, l := range g.Links {
		if l.Over {
			continue // the cables say who is beside whom
		}
		linked[l.A], linked[l.B] = append(linked[l.A], l.B), append(linked[l.B], l.A)
	}
	return linked
}

// unsettled says whether a map is to be laid out whole: nothing on it has a
// place that means anything, or most of it is new and nobody has put a device
// where it is.
func unsettled(g topology.Graph, kept map[string]mapSpot) bool {
	linked := linkedTo(g)
	waiting, settled, hand := 0, false, false
	for _, n := range g.Nodes {
		s, ok := kept[n.ID]
		if !ok || s.Alone && len(linked[n.ID]) > 0 {
			waiting++
			continue
		}
		settled, hand = settled || !s.Alone, hand || s.Hand
	}
	return waiting > 0 && (!settled || !hand && 2*waiting > len(g.Nodes))
}

// placeDevices gives each device of a map that has none its place, near the
// devices it is linked to and, when of says which network each is in, among
// those of its own and out of the others.
func placeDevices(g topology.Graph, kept map[string]mapSpot, of map[string]string, w, h float64) map[string]mapSpot {
	linked := linkedTo(g)
	out := make(map[string]mapSpot, len(g.Nodes))
	var waiting []string
	for _, n := range g.Nodes {
		if s, ok := kept[n.ID]; ok && !(s.Alone && len(linked[n.ID]) > 0) {
			out[n.ID] = s
		} else {
			waiting = append(waiting, n.ID)
		}
	}
	place := spots{w: w, h: h, taken: map[[2]int][]mapSpot{}}
	members := map[string][]topoPoint{}
	for id, s := range out {
		place.take(s)
		if net := of[id]; net != "" {
			members[net] = append(members[net], topoPoint{s.X, s.Y})
		}
	}
	lines := make(map[string][]topoPoint, len(members))
	for net, at := range members {
		lines[net] = outline(at)
	}
	// The device most of whose neighbours have a place goes first, so that a
	// branch grows from where it is attached.
	for len(waiting) > 0 {
		best, most := 0, -1
		for i, id := range waiting {
			count := 0
			for _, o := range linked[id] {
				if _, ok := out[o]; ok {
					count++
				}
			}
			if count > most {
				best, most = i, count
			}
		}
		id := waiting[best]
		waiting = slices.Delete(waiting, best, best+1)
		var near, same []mapSpot
		net := of[id]
		for _, o := range linked[id] {
			if s, ok := out[o]; ok {
				near = append(near, s)
				if net != "" && of[o] == net {
					same = append(same, s)
				}
			}
		}
		// Beside those of its network it is linked to, or else beside any.
		if len(same) > 0 {
			near = same
		} else if at := members[net]; net != "" && len(at) > 0 {
			near = near[:0]
			for _, q := range at {
				near = append(near, mapSpot{X: q.X, Y: q.Y})
			}
		}
		s := place.free(near, func(s mapSpot) bool {
			for o, line := range lines {
				if o != net && within(topoPoint{s.X, s.Y}, line, areaPad) {
					return false
				}
			}
			return true
		})
		place.take(s)
		if net != "" {
			members[net] = append(members[net], topoPoint{s.X, s.Y})
			lines[net] = outline(append(slices.Clone(lines[net]), topoPoint{s.X, s.Y}))
		}
		s.Alone = len(linked[id]) == 0
		out[id] = s
	}
	return out
}

// layOut places a whole map: the devices that are linked by the forces between
// them, those that are not in rows under them.
func layOut(g topology.Graph, linked map[string][]string, w, h float64) map[string]mapSpot {
	out := make(map[string]mapSpot, len(g.Nodes))
	net := topology.Graph{Links: slices.DeleteFunc(slices.Clone(g.Links), func(l topology.Link) bool { return l.Over })}
	var alone []string
	for _, n := range g.Nodes {
		if len(linked[n.ID]) > 0 {
			net.Nodes = append(net.Nodes, n)
		} else {
			alone = append(alone, n.ID)
		}
	}
	row := max(1, int((w-2*spotMargin)/rowStep)+1)
	rows := (len(alone) + row - 1) / row
	height := float64(rows) * rowHeight
	top := h - height
	if len(net.Nodes) == 0 {
		top = (h - height) / 2
	}
	for i, id := range alone {
		in := min(row, len(alone)-i/row*row)
		out[id] = mapSpot{X: w/2 + (float64(i%row)-float64(in-1)/2)*rowStep, Y: max(top, 0) + (float64(i/row)+0.5)*rowHeight, Alone: true}
	}
	for id, q := range topoLayout(net, w, max(h-height, h/3)) {
		out[id] = mapSpot{X: q.X, Y: q.Y}
	}
	return out
}

// spots finds free places on a drawing some devices already have theirs on.
type spots struct {
	w, h float64
	// taken has the devices by the square of spotRoom they are in: only those
	// of the squares around a place can be too close to it.
	taken map[[2]int][]mapSpot
	// next is where the search of the whole drawing goes on from: a place that
	// was too close to a device is so still.
	next int
}

func (f *spots) square(s mapSpot) [2]int {
	return [2]int{int(math.Floor(s.X / spotRoom)), int(math.Floor(s.Y / spotRoom))}
}

func (f *spots) take(s mapSpot) {
	at := f.square(s)
	f.taken[at] = append(f.taken[at], s)
}

// clear is how far from every device a place is, as far as spotRoom.
func (f *spots) clear(s mapSpot) float64 {
	d, at := math.Inf(1), f.square(s)
	for x := at[0] - 1; x <= at[0]+1; x++ {
		for y := at[1] - 1; y <= at[1]+1; y++ {
			for _, o := range f.taken[[2]int{x, y}] {
				d = min(d, math.Hypot(s.X-o.X, s.Y-o.Y))
			}
		}
	}
	return d
}

// free is a place away from every device that ok takes, as close as there is
// one to those of near; the least crowded there is when there is none.
func (f *spots) free(near []mapSpot, ok func(mapSpot) bool) mapSpot {
	in := func(v, side float64) float64 { return min(max(v, spotMargin), max(side-spotMargin, spotMargin)) }
	best, room := mapSpot{X: f.w / 2, Y: f.h / 2}, -1.0
	try := func(x, y float64) (s mapSpot, crowded, good bool) {
		s = mapSpot{X: in(x, f.w), Y: in(y, f.h)}
		d := f.clear(s)
		crowded = d < spotRoom*0.99
		good = !crowded && ok(s)
		if d > room && (crowded || good) {
			best, room = s, d
		}
		return s, crowded, good
	}
	if len(near) > 0 {
		var x, y float64
		for _, s := range near {
			x, y = x+s.X/float64(len(near)), y+s.Y/float64(len(near))
		}
		for ring := range 8 {
			for i := range 16 {
				a := 2 * math.Pi * float64(i) / 16
				r := spotRoom * float64(ring+2) / 2
				if s, _, good := try(x+r*math.Cos(a), y+r*math.Sin(a)); good {
					return s
				}
			}
		}
	}
	const step = spotRoom / 2
	across, down := int(max(f.w-2*spotMargin, 0)/step)+1, int(max(f.h-2*spotMargin, 0)/step)+1
	passed := true
	for i := f.next; i < across*down; i++ {
		s, crowded, good := try(spotMargin+float64(i%across)*step, spotMargin+float64(i/across)*step)
		if good {
			return s
		}
		// One that is another network's may do for the next device.
		if passed = passed && crowded; passed {
			f.next = i + 1
		}
	}
	if room < 0 {
		// The whole drawing is taken: where it is the least so.
		for i := range across * down {
			try(spotMargin+float64(i%across)*step, spotMargin+float64(i/across)*step)
		}
	}
	return best
}

// mapRoom is the area some devices take, their names and the links included.
func mapRoom(devices int) float64 { return float64(devices) * spotRoom * spotRoom * 1.5 }

// mapSize is the drawing a map is laid out on: the canvas, one unit a dp, or
// one of its shape with room for every device.
func mapSize(devices int, w, h float64) (float64, float64) {
	if need := mapRoom(devices); need > w*h && w*h > 0 {
		k := math.Sqrt(need / (w * h))
		return w * k, h * k
	}
	return w, h
}
