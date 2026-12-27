package network

import (
	"cmp"
	"math"
	"slices"
	"time"

	"SnmpLens/pkg/finding"
)

// PathReport is a path as it is known: what the window shows and what is saved. One that was
// given out is never written again.
type PathReport struct {
	Request PathRequest `json:"request"`
	Address string      `json:"address"`
	At      time.Time   `json:"at"`
	// Seconds is how long it has been followed.
	Seconds float64           `json:"seconds"`
	Found   []finding.Finding `json:"found"`
	// Rounds are those nothing more is waited for from, and Reached those the host answered.
	Rounds  int `json:"rounds"`
	Reached int `json:"reached"`
	// End is the step the host is at, 0 when it never answered.
	End     int          `json:"end,omitempty"`
	Hops    []PathHop    `json:"hops"`
	Changes []PathChange `json:"changes,omitempty"`
	Largest *PathLargest `json:"largest,omitempty"`
}

// PathHop is a step of the way.
type PathHop struct {
	Hop int `json:"hop"`
	// Seen is everybody heard at that step, those the way goes by now first: several when the
	// network has several ways, or when the way has changed.
	Seen     []PathSeen `json:"seen,omitempty"`
	Sent     int        `json:"sent"`
	Answered int        `json:"answered"`
	Last     float64    `json:"last,omitempty"`
	Avg      float64    `json:"avg,omitempty"`
	Best     float64    `json:"best,omitempty"`
	Worst    float64    `json:"worst,omitempty"`
	// Varies is the standard deviation, as mtr has it.
	Varies float64 `json:"varies,omitempty"`
	// Refusal is what somebody there says of the way beyond, and By who.
	Refusal string `json:"refusal,omitempty"`
	By      string `json:"by,omitempty"`
	// Times are the last ones, for a chart.
	Times []PathTime `json:"times,omitempty"`
}

// Loss is the share of what was sent that nothing came back of, from 0 to 1.
func (h PathHop) Loss() float64 {
	if h.Sent == 0 {
		return 0
	}
	return float64(h.Sent-h.Answered) / float64(h.Sent)
}

// PathSeen is somebody heard at a step, between two moments in seconds since the start.
type PathSeen struct {
	Address string  `json:"address"`
	Name    string  `json:"name,omitempty"`
	Count   int     `json:"count"`
	First   float64 `json:"first"`
	Last    float64 `json:"last"`
	// Past says that the way went by there before it changed.
	Past bool `json:"past,omitempty"`
}

// PathTime is a round trip, by when it left; -1 is one that did not come back.
type PathTime struct {
	S  float64 `json:"s"`
	Ms float64 `json:"ms"`
}

// PathChange is the way having become another: from the first step where somebody else
// answers, since when, and who was and is there.
type PathChange struct {
	S    float64  `json:"s"`
	Hop  int      `json:"hop"`
	From []string `json:"from"`
	To   []string `json:"to"`
}

const (
	pathTimes   = 3600 // round trips kept for each step
	pathSeen    = 16   // addresses kept for each step
	pathChanges = 200
	// pathSure is how many answers in a row say that a way was left rather than shared: two
	// ways used in turn, by chance, give as many of one kind once in a thousand times.
	pathSure = 11
	// pathCut is how many rounds in a row without the host say that it is no longer reached.
	pathCut = 5
)

// PathTally makes a report of the news of a path, on whichever side they are heard.
type PathTally struct {
	q       PathRequest
	start   PathStart
	seconds float64
	hops    [PathSteps + 1]pathStep
	names   map[string]string
	rounds  int
	reached int
	way     pathWay
	round   int // the last one heard of
	// missed is how many rounds have passed without the host since it last answered, and
	// since the first of them.
	missed          int
	since, answered float64
	other           string // somebody else who answers for the host
	port            string // what TCP's is
	unsent          string
	changes         []PathChange
	largest         *PathLargest
}

// pathStep is a step being counted.
type pathStep struct {
	PathHop
	squares float64 // of the differences to the average, as Welford adds them
	timed   int
	// using are the addresses the way goes by now, and used how many answers they gave;
	// others are answers in a row from somewhere else.
	using  []string
	used   int
	others []PathProbe
}

func NewPathTally(q PathRequest) *PathTally {
	return &PathTally{q: q, names: map[string]string{}}
}

// Take counts what has become known.
func (t *PathTally) Take(n PathNews) {
	if n.Start != nil {
		t.start = *n.Start
	}
	for _, p := range n.Probes {
		if p.Hop >= 1 && p.Hop <= PathSteps {
			t.probe(p)
		}
	}
	for _, r := range n.Rounds {
		t.counted(r)
	}
	for a, name := range n.Names {
		if len(t.names) < PathSteps*pathSeen {
			t.names[a] = name
		}
	}
	if n.Largest != nil {
		l := *n.Largest
		t.largest = &l
	}
}

func (t *PathTally) counted(r PathRound) {
	t.rounds++
	switch {
	case r.Reached:
		t.reached++
		t.answered, t.missed = max(t.answered, r.S), 0
	case t.reached == 0 || r.S > t.answered: // one that is known late says nothing of now
		if t.missed == 0 {
			t.since = r.S
		}
		t.missed++
	}
}

func (t *PathTally) probe(p PathProbe) {
	t.seconds = max(t.seconds, p.S+max(p.Ms, 0)/1000)
	h := &t.hops[p.Hop]
	t.round = max(t.round, p.Round)
	t.way.heard(p.Round, p.Hop, p.What)
	if p.What == PathUnsent {
		// Counted as sent, or a computer with no network would show nothing at all.
		t.unsent = cmp.Or(p.Err, "?")
	}
	h.Sent++
	took := PathTime{S: p.S, Ms: -1}
	switch {
	case p.What == PathLost || p.What == PathUnsent:
	case p.What == PathStep || pathReached(p.What):
		took.Ms = p.Ms
		h.Answered++
		h.took(p.Ms)
		h.seen(p)
		t.goes(h, p)
		if pathReached(p.What) {
			t.unsent = ""
			t.port, t.other = p.What, ""
			if p.From != t.start.Address {
				t.other = p.From
			}
		}
	default:
		h.Answered++
		if at := t.stepOf(p.From) + 1; at > 1 && at < p.Hop {
			t.way.heard(p.Round, at, p.What)
			t.hops[at].Refusal, t.hops[at].By = p.What, p.From
		}
		h.Refusal, h.By = p.What, p.From
	}
	if h.Times = append(h.Times, took); len(h.Times) > pathTimes {
		h.Times = h.Times[1:] // what was given out keeps the ones it has
	}
}

func (h *pathStep) took(ms float64) {
	h.timed++
	h.Last = ms
	if h.timed == 1 {
		h.Best, h.Worst = ms, ms
	}
	h.Best, h.Worst = min(h.Best, ms), max(h.Worst, ms)
	d := ms - h.Avg
	h.Avg += d / float64(h.timed)
	h.squares += d * (ms - h.Avg)
	if h.timed > 1 {
		h.Varies = math.Sqrt(h.squares / float64(h.timed-1))
	}
}

func (h *pathStep) seen(p PathProbe) {
	i := slices.IndexFunc(h.Seen, func(s PathSeen) bool { return s.Address == p.From })
	if i < 0 {
		if len(h.Seen) >= pathSeen {
			return
		}
		h.Seen = append(h.Seen, PathSeen{Address: p.From, First: p.S})
		i = len(h.Seen) - 1
	}
	h.Seen[i].Count++
	h.Seen[i].Last = max(h.Seen[i].Last, p.S)
}

// goes says who the way goes by at a step. A network with several ways uses them in turn,
// so somebody new is another way for as long as those before go on answering; the way has
// changed when they no longer do.
func (t *PathTally) goes(h *pathStep, p PathProbe) {
	switch {
	case h.using == nil:
		h.using, h.used = []string{p.From}, 1
		return
	case slices.Contains(h.using, p.From):
		for _, o := range h.others {
			if !slices.Contains(h.using, o.From) && len(h.using) < pathSeen {
				h.using = append(h.using, o.From)
			}
		}
		h.used += len(h.others) + 1
		h.others = nil
		return
	}
	h.others = append(h.others, p)
	if len(h.others) < max(4, pathSure-h.used) {
		return
	}
	c := PathChange{S: h.others[0].S, Hop: p.Hop, From: h.using}
	for _, o := range h.others {
		c.S = min(c.S, o.S)
		if !slices.Contains(c.To, o.From) {
			c.To = append(c.To, o.From)
		}
	}
	h.using, h.used, h.others = c.To, len(h.others), nil
	t.change(c)
}

// change keeps one, with those of other steps at the same time: the first step tells.
func (t *PathTally) change(c PathChange) {
	near := 2*t.q.Every.Seconds() + 1
	for i := range t.changes {
		if math.Abs(t.changes[i].S-c.S) <= near {
			if c.Hop < t.changes[i].Hop {
				t.changes[i] = c
			}
			return
		}
	}
	if len(t.changes) < pathChanges {
		t.changes = append(t.changes, c)
	}
}

// Report is the path as it is known now, with what is concluded of it.
func (t *PathTally) Report() PathReport {
	r := PathReport{
		Request: t.q, Address: t.start.Address, At: t.start.At, Seconds: t.seconds,
		Rounds: t.rounds, Reached: t.reached, End: t.way.end(t.round), Changes: slices.Clone(t.changes), Hops: []PathHop{},
	}
	for hop := 1; hop <= t.shown(); hop++ {
		h := t.hops[hop].PathHop
		h.Hop = hop
		h.Seen = slices.Clone(h.Seen)
		for i := range h.Seen {
			s := &h.Seen[i]
			s.Name = t.names[s.Address]
			s.Past = !slices.Contains(t.hops[hop].using, s.Address) &&
				!slices.ContainsFunc(t.hops[hop].others, func(p PathProbe) bool { return p.From == s.Address })
		}
		slices.SortStableFunc(h.Seen, func(a, b PathSeen) int {
			switch {
			case a.Past == b.Past:
				return 0
			case b.Past:
				return -1
			}
			return 1
		})
		r.Hops = append(r.Hops, h)
	}
	if t.largest != nil {
		l := *t.largest
		if l.By != "" {
			l.Step = t.stepOf(l.By)
		}
		r.Largest = &l
	}
	r.Found = t.judge(r)
	return r
}

// shown is how many steps there are to show: up to the host; while it was not heard, up to
// whoever says that the way ends there, or one past the last that answers, for what follows
// it says nothing.
func (t *PathTally) shown() int {
	if end := t.way.end(t.round); end > 0 {
		return end
	}
	if refused := t.way.refused(t.round); refused > 0 {
		return refused
	}
	far, asked := 0, 0
	for hop := 1; hop <= PathSteps; hop++ {
		if t.hops[hop].Sent > 0 {
			asked = hop
		}
		if t.hops[hop].timed > 0 {
			far = hop
		}
	}
	return min(far+1, asked)
}

func (t *PathTally) stepOf(address string) int {
	for hop := 1; hop <= PathSteps; hop++ {
		if slices.ContainsFunc(t.hops[hop].Seen, func(s PathSeen) bool { return s.Address == address }) {
			return hop
		}
	}
	return 0
}

// lately are the last round trips of a step, the shortest first.
func (h *PathHop) lately() (list []float64) {
	for _, t := range h.Times[max(len(h.Times)-101, 0):] {
		if t.Ms >= 0 {
			list = append(list, t.Ms)
		}
	}
	slices.Sort(list)
	return list
}

// median is the middle of them, false when there is none.
func (h *PathHop) median() (float64, bool) {
	list := h.lately()
	if len(list) == 0 {
		return 0, false
	}
	return list[len(list)/2], true
}

// most is between what eight in ten of them are: one that took a second says nothing of the
// others.
func (h *PathHop) most() (low, high float64) {
	list := h.lately()
	if len(list) < pathEnough {
		return 0, 0
	}
	return list[len(list)/10], list[len(list)-1-len(list)/10]
}

// Who is what a step is written as: its address, "" when nothing answers there.
func (h PathHop) Who() string {
	if len(h.Seen) == 0 {
		return h.By
	}
	return h.Seen[0].Address
}

// Loss is the share of the rounds the host did not answer, from 0 to 1.
func (r PathReport) Loss() float64 {
	if r.Rounds == 0 {
		return 0
	}
	return float64(r.Rounds-r.Reached) / float64(r.Rounds)
}
