package native

import (
	"math"
	"slices"
	"time"

	"gioui.org/op"
)

// What is held and moved on a map moves the rest: a network makes room for the
// one that comes, and is drawn along by those it is linked to. It comes back to
// where it was once there is room, as if each hung from its place by a spring. What
// somebody placed by hand is back there whether there is room or not: it is what was
// dropped over it that is put beside.

// mapSway is what moves while something is held, and until all is still.
type mapSway struct {
	bodies []swayBody
	ties   []swayTie
	// close are the pairs that were already nearer than there is room for: they
	// are not pushed apart by what they are not concerned by.
	close map[[2]int]float64
	hand  int // the one held
	net   string
	held  bool
	// yields says that what was let go of makes room for what somebody placed by
	// hand; soft, that even that makes room.
	yields, soft bool
	w, h         float64
	last         time.Time
	since        time.Time // when it was let go of
}

// swayBody is a network, or a device.
type swayBody struct {
	ids  []string
	at   []topoPoint // its devices, from its middle
	hull []topoPoint // the outline of them
	far  float64     // the farthest
	room float64     // what it keeps around it
	pull float64     // how much the links pull it: less when it has many
	// fixed says that somebody chose its place: what is held may push it while it
	// goes by, and it is back there once that is let go of.
	fixed bool
	home  topoPoint
	topoPoint
	vx, vy float64
}

type swayTie struct {
	a, b int
	rest float64
}

const (
	// How stiff the springs are, in what they give a second to a second: to its
	// place, and along a link; and how soon a movement dies out.
	swayHome, swayLink, swayDamp = 14.0, 42.0, 8.0
	// swayFar is the farthest a link pulls from: past it, it pulls no more.
	swayFar = 260.0
	// swayApart is how much of what two are over each other is taken away at
	// once, swayRounds how many times a step.
	swayApart, swayRounds = 0.35, 3
	// swayStep is how long a step is, swayMost how long it goes on once let go.
	swayStep = 1.0 / 120
	swayMost = 4 * time.Second
)

// grab begins a movement: of a network, or of a device among those of its
// network, or among the networks when it is in none.
func (p *topoPage) grab(node, net string, held bool) {
	p.rest()
	of := p.groupOf
	if !p.shown().gathered() {
		of = nil
	}
	s := &mapSway{close: map[[2]int]float64{}, net: net, held: held, yields: held, w: p.w, h: p.h, hand: -1}
	inside := ""
	if node != "" {
		inside = of[node]
	}
	in := map[string]int{}
	byNet := map[string]int{}
	for _, n := range p.graph.Nodes {
		q := p.pos[n.ID]
		if q == nil || inside != "" && of[n.ID] != inside {
			continue
		}
		i, ok := byNet[of[n.ID]]
		if !ok || inside != "" || of[n.ID] == "" {
			i = len(s.bodies)
			s.bodies = append(s.bodies, swayBody{room: spotRoom * 0.47})
			if of[n.ID] != "" && inside == "" {
				byNet[of[n.ID]] = i
				if s.bodies[i].room = areaPad + 14; isFold(n.ID) {
					s.bodies[i].room = foldRadius(n.Many) + foldAround
				}
			}
		}
		b := &s.bodies[i]
		b.ids, b.at = append(b.ids, n.ID), append(b.at, *q)
		in[n.ID] = i
	}
	if node != "" {
		if i, ok := in[node]; ok {
			s.hand = i
		}
	} else if i, ok := byNet[net]; ok {
		s.hand = i
	}
	if s.hand < 0 {
		return
	}
	spots := p.shown().Spots
	for i := range s.bodies {
		b := &s.bodies[i]
		b.fixed = i != s.hand && slices.ContainsFunc(b.ids, func(id string) bool { return spots[id].Hand })
		low, high := b.at[0], b.at[0]
		for _, q := range b.at {
			low, high = topoPoint{min(low.X, q.X), min(low.Y, q.Y)}, topoPoint{max(high.X, q.X), max(high.Y, q.Y)}
		}
		b.topoPoint = topoPoint{(low.X + high.X) / 2, (low.Y + high.Y) / 2}
		b.home = b.topoPoint
		for j, q := range b.at {
			b.at[j] = topoPoint{q.X - b.X, q.Y - b.Y}
			b.far = max(b.far, math.Hypot(b.at[j].X, b.at[j].Y))
		}
		b.hull = outline(b.at)
	}
	tied := map[[2]int]bool{}
	many := make([]int, len(s.bodies))
	for _, l := range p.laid().Links {
		a, okA := in[l.A]
		b, okB := in[l.B]
		if a > b {
			a, b = b, a
		}
		if !okA || !okB || a == b || l.Over || tied[[2]int{a, b}] {
			continue
		}
		tied[[2]int{a, b}] = true
		many[a], many[b] = many[a]+1, many[b]+1
		s.ties = append(s.ties, swayTie{a, b, math.Hypot(s.bodies[a].X-s.bodies[b].X, s.bodies[a].Y-s.bodies[b].Y)})
	}
	for i := range s.bodies {
		s.bodies[i].pull = swayLink / float64(max(many[i], 1))
	}
	s.pairs(func(a, b int, over, _, _ float64) {
		if a != s.hand && b != s.hand {
			s.close[[2]int{a, b}] = over
		}
	})
	p.sway = s
}

// pairs calls do for the bodies that are nearer than there is room for, with by
// how much and which way the first is to go.
func (s *mapSway) pairs(do func(a, b int, over, dx, dy float64)) {
	for i := range s.bodies {
		a := &s.bodies[i]
		for j := i + 1; j < len(s.bodies); j++ {
			b := &s.bodies[j]
			room := a.room + b.room
			dx, dy := a.X-b.X, a.Y-b.Y
			reach := room + a.far + b.far
			if dx > reach || dx < -reach || dy > reach || dy < -reach || dx*dx+dy*dy >= reach*reach {
				continue
			}
			d := math.Hypot(dx, dy)
			if d < 0.01 {
				dx, dy, d = float64(i-j), 1, math.Hypot(float64(i-j), 1)
			}
			// The way they are the farthest from each other: from middle to
			// middle, or across a side of one of them.
			ux, uy, apart := dx/d, dy/d, math.Inf(-1)
			try := func(x, y float64) {
				if x*dx+y*dy < 0 {
					x, y = -x, -y
				}
				if v := x*dx + y*dy - reachTo(a.hull, -x, -y) - reachTo(b.hull, x, y); v > apart {
					ux, uy, apart = x, y, v
				}
			}
			try(ux, uy)
			if len(a.hull)+len(b.hull) > 2 {
				for _, hull := range [][]topoPoint{a.hull, b.hull} {
					for k, q := range hull {
						o := hull[(k+1)%len(hull)]
						if side := math.Hypot(o.X-q.X, o.Y-q.Y); side > 0 {
							try((o.Y-q.Y)/side, (q.X-o.X)/side)
						}
					}
				}
			}
			if apart < room {
				do(i, j, room-apart, ux, uy)
			}
		}
	}
}

// firm says that a body stays where it is when another is over it: the one held, and
// once it is let go of, those placed by hand, for which it makes room itself.
func (s *mapSway) firm(i, other int) bool {
	if i == s.hand {
		return !s.yields || s.held || !s.bodies[other].fixed
	}
	return s.bodies[i].fixed && !s.held && !s.soft
}

// part puts what is over something else a part of the way out of it, whatever
// pulls it there, and no longer going that way. It says by how much the worst
// was.
func (s *mapSway) part() (worst float64) {
	s.pairs(func(i, j int, over, dx, dy float64) {
		if over -= s.close[[2]int{i, j}]; over <= 0 {
			return
		}
		mine, other := 0.5, 0.5
		switch a, b := s.firm(i, j), s.firm(j, i); {
		case a && b:
			return // as somebody put them
		case a:
			mine, other = 0, 1
		case b:
			mine, other = 1, 0
		}
		worst = max(worst, over)
		a, b := &s.bodies[i], &s.bodies[j]
		over *= swayApart
		a.X, a.Y = a.X+dx*over*mine, a.Y+dy*over*mine
		b.X, b.Y = b.X-dx*over*other, b.Y-dy*over*other
		if to := (a.vx-b.vx)*dx + (a.vy-b.vy)*dy; to < 0 {
			a.vx, a.vy = a.vx-dx*to*mine, a.vy-dy*to*mine
			b.vx, b.vy = b.vx+dx*to*other, b.vy+dy*to*other
		}
	})
	return worst
}

// reachTo is how far an outline goes from its middle in a direction.
func reachTo(hull []topoPoint, x, y float64) float64 {
	far := math.Inf(-1)
	for _, q := range hull {
		far = max(far, q.X*x+q.Y*y)
	}
	return far
}

// move is where the hand has what it holds.
func (s *mapSway) move(x, y float64) {
	b := &s.bodies[s.hand]
	b.X, b.Y = x, y
}

// step moves all of it on by a moment, and says how fast the fastest goes.
func (s *mapSway) step(dt float64) (fastest float64) {
	for _, t := range s.ties {
		a, b := &s.bodies[t.a], &s.bodies[t.b]
		dx, dy := b.X-a.X, b.Y-a.Y
		d := math.Hypot(dx, dy)
		if d < 0.01 {
			continue
		}
		f := min(max(d-t.rest, -swayFar), swayFar) / d * dt
		if s.held || !a.fixed {
			a.vx, a.vy = a.vx+dx*f*a.pull, a.vy+dy*f*a.pull
		}
		if s.held || !b.fixed {
			b.vx, b.vy = b.vx-dx*f*b.pull, b.vy-dy*f*b.pull
		}
	}
	slow := math.Exp(-swayDamp * dt)
	for i := range s.bodies {
		b := &s.bodies[i]
		if i == s.hand {
			b.vx, b.vy = 0, 0
			continue
		}
		b.vx = (b.vx + (b.home.X-b.X)*swayHome*dt) * slow
		b.vy = (b.vy + (b.home.Y-b.Y)*swayHome*dt) * slow
		b.X, b.Y = b.X+b.vx*dt, b.Y+b.vy*dt
	}
	for range swayRounds {
		s.part()
	}
	for i := range s.bodies {
		if b := &s.bodies[i]; i != s.hand {
			s.keepIn(b)
			fastest = max(fastest, math.Hypot(b.vx, b.vy))
		}
	}
	return fastest
}

// keepIn has a body stay on the drawing, where it can be found again.
func (s *mapSway) keepIn(b *swayBody) {
	hold := func(at, v *float64, low, high float64) {
		if low > high {
			low, high = (low+high)/2, (low+high)/2
		}
		if *at < low || *at > high {
			*at, *v = min(max(*at, low), high), 0
		}
	}
	edge := b.room - 14
	hold(&b.X, &b.vx, reachTo(b.hull, -1, 0)+edge, s.w-reachTo(b.hull, 1, 0)-edge)
	hold(&b.Y, &b.vy, reachTo(b.hull, 0, -1)+edge, s.h-reachTo(b.hull, 0, 1)-edge)
}

// put has the map drawn as it is now.
func (s *mapSway) put(p *topoPage) {
	for i := range s.bodies {
		b := &s.bodies[i]
		for j, id := range b.ids {
			if q := p.pos[id]; q != nil {
				*q = topoPoint{b.X + b.at[j].X, b.Y + b.at[j].Y}
			}
		}
	}
}

// swayOn has the frames go on while something moves, and keeps the places once
// nothing does.
func (p *topoPage) swayOn(gtx C) {
	s := p.sway
	if s == nil {
		return
	}
	if s.w != p.w || s.h != p.h {
		p.sway = nil // laid out on another drawing meanwhile
		return
	}
	now := gtx.Now
	if s.last.IsZero() {
		s.last = now
	}
	fastest := math.Inf(1)
	if !p.doc.Still {
		for n := min(int(now.Sub(s.last).Seconds()/swayStep), 6); n > 0; n-- {
			fastest = s.step(swayStep)
			s.last = s.last.Add(time.Second / 120)
		}
		if now.Sub(s.last) > 50*time.Millisecond {
			s.last = now // a frame that was late is not caught up with
		}
	}
	s.put(p)
	if !s.held {
		if s.since.IsZero() {
			s.since = now
			s.keepIn(&s.bodies[s.hand])
		}
		if p.doc.Still || fastest < 4 || now.Sub(s.since) > swayMost {
			p.rest()
			if p.doc.Still && p.sway != nil {
				p.rest() // the networks, after a device
			}
			if p.sway == nil {
				return
			}
		}
	}
	gtx.Execute(op.InvalidateCmd{})
}

// rest ends a movement: what is left of it is done at once, and what moved has
// its place where it is.
func (p *topoPage) rest() {
	s := p.sway
	if s == nil {
		return
	}
	p.sway = nil
	s.held = false
	s.keepIn(&s.bodies[s.hand])
	for i := range s.bodies {
		if b := &s.bodies[i]; b.fixed && !s.soft {
			b.topoPoint, b.vx, b.vy = b.home, 0, 0
		}
	}
	for n := 0; n < 480 && s.step(swayStep) >= 4; n++ {
	}
	// Nothing pulls any more, and nothing is left over something else.
	for n := 0; n < 400 && s.part() > 1; n++ {
		for i := range s.bodies {
			if i != s.hand || s.yields {
				s.keepIn(&s.bodies[i])
			}
		}
	}
	s.put(p)
	spots := p.shown().Spots
	for i := range s.bodies {
		b := &s.bodies[i]
		if i != s.hand && math.Hypot(b.X-b.home.X, b.Y-b.home.Y) < 0.5 {
			continue
		}
		for _, id := range b.ids {
			if q := p.pos[id]; q != nil {
				was := spots[id]
				spots[id] = mapSpot{X: q.X, Y: q.Y, Hand: was.Hand || i == s.hand}
			}
		}
	}
	p.followFolds()
	p.before = nil
	p.touch(0)
	// A device put out of its network makes it larger, over another perhaps.
	if s.net == "" {
		if net := p.groupOf[s.bodies[s.hand].ids[0]]; net != "" && p.shown().gathered() {
			p.grab("", net, false)
		}
	}
}
