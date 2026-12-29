package simulator

// Cause is why something of a device changed, as its page says it: a value that
// went past a limit, something that is in a state, or who did it.
type Cause struct {
	Kind string
	// Name is what went past Limit, and what is in State, or the breakdown.
	Name string
	Spot
	Value, Limit float64
	Unit, State  string
}

// The kinds of a Cause.
const (
	CauseOver      = "over"
	CauseUnder     = "under"
	CauseState     = "state"
	CauseBreakdown = "breakdown"
	// CauseHand is a person, on the device's page, and CauseWritten a manager, by a SET.
	CauseHand    = "hand"
	CauseWritten = "written"
	// CauseChance is a breakdown that came by itself, CauseTime what was to last so
	// long and did, and CausePilot a value the device has live by itself.
	CauseChance = "chance"
	CauseTime   = "time"
	CausePilot  = "pilot"
)

// asked is what is looked for in a formula: what differs between was and is, or, was
// being nil, what is so in is, or what is not.
type asked struct {
	was, is *liveView
	so      bool
}

func (q asked) came(e expr, row int) bool {
	now := e.eval(q.is, row)
	if q.was != nil {
		return now != e.eval(q.was, row)
	}
	return (now != 0) == q.so
}

// because is the first of what a formula compares that q asks for, nil when it is
// about nothing of that kind.
func (q asked) because(e expr, row int) *Cause {
	is := q.is
	came := func(e expr) bool { return q.came(e, row) }
	first := func(row int, args ...expr) *Cause {
		for _, a := range args {
			if c := q.because(a, row); c != nil {
				return c
			}
		}
		return nil
	}
	switch n := e.(type) {
	case signNode:
		return first(row, n.a, n.b)
	case latchNode:
		if !came(n) {
			return nil
		}
		if n.eval(is, row) == 0 {
			return compared(n.x, n.back, !n.under, is, row)
		}
		return compared(n.x, n.limit, n.under, is, row)
	case callNode:
		switch n.name {
		case "over", "under":
			if !came(n) {
				return nil
			}
			return compared(n.args[0], n.args[1], (n.name == "under") == (n.eval(is, row) != 0), is, row)
		case "is":
			if ref, ok := n.args[0].(refNode); ok && came(n) {
				return q.state(ref, row)
			}
			return nil
		}
		return first(row, n.args...)
	case severalNode:
		for i, a := range n.args {
			from, to := row, row
			if n.loops[i] >= 0 {
				from, to = n.rows(i, is, row)
			}
			for r := from; r <= to; r++ {
				if c := q.because(a, r); c != nil {
					return c
				}
			}
		}
	case refNode:
		return q.state(n, row)
	}
	return nil
}

// state is the one something is in, or why it is when it is worked out.
func (q asked) state(n refNode, row int) *Cause {
	was, is := q.was, q.is
	at := n.row(is, row)
	m := is.st.of.m
	switch n.sym.kind {
	case symComputed:
		return q.because(m.computed[n.sym.index].formula.root, at)
	case symControl:
		c := &m.controls[n.sym.index]
		if c.level != nil || was != nil && was.control(n.sym.index, at) == is.control(n.sym.index, at) {
			return nil
		}
		return &Cause{Kind: CauseState, Name: c.name, Spot: is.st.of.called(c.each, at), State: c.stateName(is.control(n.sym.index, at))}
	}
	return nil
}

// compared is x having gone past a limit, one way or the other.
func compared(x, limit expr, under bool, v *liveView, row int) *Cause {
	c := &Cause{Kind: CauseOver, Limit: limit.eval(v, row), Value: x.eval(v, row)}
	if under {
		c.Kind = CauseUnder
	}
	ref, at, ok := named(x, v, row)
	if !ok {
		return c
	}
	m := v.st.of.m
	var states []State
	if ref.kind == symControl {
		k := &m.controls[ref.index]
		c.Name, c.Spot, states = k.name, v.st.of.called(k.each, at), k.states
		if k.level != nil {
			c.Unit = k.level.Unit
		}
	} else {
		k := &m.computed[ref.index]
		c.Name, c.Spot, c.Unit, states = k.name, v.st.of.called(k.each, at), k.unit, k.states
	}
	// "Fan 2: 4, above 2" says nothing: a state is said by its name.
	if s := stateNamed(states, ref.value(v, at)); s != "" {
		return &Cause{Kind: CauseState, Name: c.Name, Spot: c.Spot, State: s}
	}
	return c
}

// value is what s, or that row of it, is at.
func (s symbol) value(v *liveView, row int) float64 {
	if s.kind == symControl {
		return v.control(s.index, row)
	}
	return v.computed(s.index, row)
}

// named is the first of what e reads that a person knows by a name: what is worked
// out and has none is known by what it is worked out from.
func named(e expr, v *liveView, row int) (symbol, int, bool) {
	several := func(row int, args ...expr) (symbol, int, bool) {
		for _, a := range args {
			if s, at, ok := named(a, v, row); ok {
				return s, at, ok
			}
		}
		return symbol{}, 0, false
	}
	switch n := e.(type) {
	case refNode:
		at := n.row(v, row)
		switch {
		case n.sym.kind == symControl, n.sym.kind == symComputed && v.st.of.m.computed[n.sym.index].name != "":
			return n.sym, at, true
		case n.sym.kind == symComputed:
			return named(v.st.of.m.computed[n.sym.index].formula.root, v, at)
		}
	case signNode:
		return several(row, n.a, n.b)
	case callNode:
		return several(row, n.args...)
	case latchNode:
		return several(row, n.x)
	case severalNode:
		// The one it comes from, for a max or a min.
		whole := n.eval(v, row)
		for i, a := range n.args {
			from, to := row, row
			if n.loops[i] >= 0 {
				from, to = n.rows(i, v, row)
			}
			for r := from; r <= to; r++ {
				if a.eval(v, r) == whole {
					return named(a, v, r)
				}
			}
		}
		return several(max(row, 1), n.args...)
	}
	return symbol{}, 0, false
}

// stateName is what a state is called by its number.
func (c *control) stateName(v float64) string { return stateNamed(c.states, v) }

func stateNamed(states []State, v float64) string {
	for _, s := range states {
		if float64(s.Value) == v {
			return s.Name
		}
	}
	return ""
}
