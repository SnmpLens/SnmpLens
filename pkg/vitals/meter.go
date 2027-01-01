package vitals

import (
	"cmp"
	"slices"
	"time"
)

// Every is how often the meter is to be given a reading, and Kept for how long it keeps one.
const (
	Every = 2 * time.Second
	Kept  = 15 * time.Minute
)

// Point is a moment of a process. Share is nil when it is not known.
type Point struct {
	At    time.Time
	Share *float64
}

// Gauge is what one process costs, since the meter began.
type Gauge struct {
	Process
	// Share is how much of the whole computer's processors it has, in percent: every core is
	// 100. It is of the time since the reading before, and nil at the first.
	Share *float64
	// Average is the same since the process was started.
	Average *float64
	// Peak and PeakMemory are the most there was since the meter began.
	Peak       *float64
	PeakMemory *uint64
	// Points are those of the last Kept, the oldest first.
	Points []Point

	cpu time.Duration
	at  time.Time
}

// Cores is a share said as so many cores: half of one of twelve is 0.5.
func Cores(share float64, cores int) float64 { return share * float64(cores) / 100 }

// Meter makes shares of readings, one after the other. Its zero value is ready.
type Meter struct {
	Since   time.Time // the first reading
	Machine Machine
	// Busy is how much of the computer is at work, whoever it is for.
	Busy *float64

	at     time.Time
	gauges []*Gauge
	before Machine
	// peaks are the most the agents, and then all of them, cost together: the sum of the
	// most of each would be of moments apart.
	peaks map[string]peak
}

type peak struct {
	share  *float64
	memory *uint64
}

// kept is the most points one process has.
const kept = int(Kept / Every)

// Add takes a reading. A process that is gone is forgotten.
func (m *Meter) Add(r Reading) {
	if m.Since.IsZero() {
		m.Since = r.At
	}
	m.at = r.At
	m.before, m.Machine = m.Machine, r.Machine
	m.Busy = nil
	if a, b := m.before, m.Machine; a.Busy != nil && a.Total != nil && b.Busy != nil && b.Total != nil && *b.Total > *a.Total {
		m.Busy = known(percent(*b.Busy-*a.Busy, *b.Total-*a.Total))
	}
	cores := time.Duration(max(r.Machine.Cores, 1))
	is := make([]*Gauge, 0, len(r.Processes))
	for _, p := range r.Processes {
		// The system gives a number again once its process is gone.
		i := slices.IndexFunc(m.gauges, func(g *Gauge) bool { return g.PID == p.PID && same(g.Started, p.Started) })
		g := &Gauge{}
		if i >= 0 {
			g = m.gauges[i]
		}
		g.Process, g.Share, g.Average = p, nil, nil
		if p.CPU != nil {
			if took := r.At.Sub(g.at); !g.at.IsZero() && took > 0 {
				g.Share = known(percent(*p.CPU-g.cpu, took*cores))
			}
			if p.Started != nil {
				if since := r.At.Sub(time.UnixMilli(*p.Started)); since > 0 {
					g.Average = known(percent(*p.CPU, since*cores))
				}
			}
			g.cpu, g.at = *p.CPU, r.At
		} else {
			g.at = time.Time{}
		}
		if g.Share != nil && (g.Peak == nil || *g.Share > *g.Peak) {
			g.Peak = g.Share
		}
		if p.Memory != nil && (g.PeakMemory == nil || *p.Memory > *g.PeakMemory) {
			g.PeakMemory = p.Memory
		}
		g.Points = append(g.Points, Point{At: r.At, Share: g.Share})
		from := r.At.Add(-Kept)
		drop := max(len(g.Points)-kept, 0)
		for drop < len(g.Points) && !g.Points[drop].At.After(from) {
			drop++
		}
		g.Points = slices.Delete(g.Points, 0, drop)
		is = append(is, g)
	}
	m.gauges = is
	if m.peaks == nil {
		m.peaks = map[string]peak{}
	}
	m.top(Agent, m.of(Agent))
	m.top("", is)
}

func (m *Meter) top(key string, of []*Gauge) {
	var share *float64
	var memory *uint64
	for i, g := range of {
		if i == 0 {
			share, memory = g.Share, g.Memory
		} else {
			share, memory = sum(share, g.Share), sum(memory, g.Memory)
		}
	}
	was := m.peaks[key]
	if share != nil && (was.share == nil || *share > *was.share) {
		was.share = share
	}
	if memory != nil && (was.memory == nil || *memory > *was.memory) {
		was.memory = memory
	}
	m.peaks[key] = was
}

// of are the processes of a mode, the oldest first.
func (m *Meter) of(mode string) []*Gauge {
	var out []*Gauge
	for _, g := range m.gauges {
		if g.Mode == mode {
			out = append(out, g)
		}
	}
	slices.SortStableFunc(out, func(a, b *Gauge) int { return cmp.Compare(value(a.Started), value(b.Started)) })
	return out
}

// same reports whether two times are of one start. Linux works it out from when the computer
// was started, which moves with its clock.
func same(a, b *int64) bool { return a == nil || b == nil || max(*a-*b, *b-*a) < 5000 }

// percent is never under nothing, nor over all there is: a clock that is set between two
// readings makes either.
func percent(part, whole time.Duration) float64 {
	return min(max(100*float64(part)/float64(whole), 0), 100)
}

// Costs is what the meter comes to now.
type Costs struct {
	// Since is the first reading, and At the last.
	Since, At time.Time
	Rows      []Row
	// Total is nil when there is one process.
	Total   *Row
	Machine Machine
	Busy    *float64
}

// Costs is all of it, to be read while the meter goes on.
func (m *Meter) Costs() Costs {
	return Costs{Since: m.Since, At: m.at, Rows: m.Rows(), Total: m.Total(), Machine: m.Machine, Busy: m.Busy}
}

// Row is what is shown on one line: a process, or the agents' together.
type Row struct {
	Mode string
	// PIDs are in the order the processes were started.
	PIDs []int
	// Started is when the oldest was.
	Started              *int64
	Share, Average, Peak *float64
	Memory, PeakMemory   *uint64
	// Soon is true when Share is nil for want of a second reading.
	Soon   bool
	Points []Point
}

// order is that of the rows.
var order = []string{Window, Headless, Service, Server, Agent, Command}

// Rows are the processes, the window first. Those of a kind that there may be many of, the
// agents', are one row: what matters is what they cost together.
func (m *Meter) Rows() []Row {
	var out []Row
	for _, mode := range order {
		of := m.of(mode)
		if mode == Agent && len(of) > 1 {
			out = append(out, m.together(mode, of))
			continue
		}
		for _, g := range of {
			out = append(out, m.together(mode, []*Gauge{g}))
		}
	}
	return out
}

// Total is every process together, nil when there is no more than one.
func (m *Meter) Total() *Row {
	if len(m.gauges) < 2 {
		return nil
	}
	r := m.together("", m.gauges)
	return &r
}

func value[T int64](v *T) T {
	if v == nil {
		return 0
	}
	return *v
}

// together adds some up. What one of them does not say, the sum does not either: a total that
// leaves something out is not one.
func (m *Meter) together(mode string, of []*Gauge) Row {
	r := Row{Mode: mode}
	for i, g := range of {
		r.PIDs = append(r.PIDs, g.PID)
		if g.Started != nil && (r.Started == nil || *g.Started < *r.Started) {
			r.Started = g.Started
		}
		if i == 0 {
			r.Share, r.Average, r.Peak, r.Memory, r.PeakMemory, r.Points = g.Share, g.Average, g.Peak, g.Memory, g.PeakMemory, g.Points
			continue
		}
		r.Share, r.Average, r.Memory = sum(r.Share, g.Share), sum(r.Average, g.Average), sum(r.Memory, g.Memory)
		r.Points = addPoints(r.Points, g.Points)
	}
	r.Points = slices.Clone(r.Points)
	r.Soon = r.Share == nil && !slices.ContainsFunc(of, func(g *Gauge) bool { return g.CPU == nil })
	if len(of) > 1 {
		r.Peak, r.PeakMemory = m.peaks[mode].share, m.peaks[mode].memory
	}
	return r
}

func sum[T uint64 | float64](a, b *T) *T {
	if a == nil || b == nil {
		return nil
	}
	return known(*a + *b)
}

// addPoints adds two lines up. They end with the same reading, and one may have begun later:
// before it did, it cost nothing.
func addPoints(a, b []Point) []Point {
	if len(a) < len(b) {
		a, b = b, a
	}
	out := slices.Clone(a)
	for i, p := range b {
		at := &out[len(a)-len(b)+i]
		switch {
		case at.Share == nil:
			at.Share = p.Share
		case p.Share != nil:
			at.Share = sum(at.Share, p.Share)
		}
	}
	return out
}
