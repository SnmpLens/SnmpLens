package network

import (
	"math"
	"slices"
	"strings"
	"time"

	"SnmpLens/pkg/finding"
)

// What is concluded of a path. Two things a list of steps suggests are not so. A router
// that answers little is not one that loses: it has better to do than to answer, and what
// it forwards does not suffer, which the steps past it show. And a step that answers late
// is not one that delays, for the same reason. So what a step does is only what all those
// past it do as well, the host first.

const (
	// pathEnough is how many rounds it takes to speak of a share.
	pathEnough = 10
	// pathFew is how many losses it takes to say where they begin.
	pathFew = 3
	// pathBurst is more than what a computer says by ICMP before it counts what it says a
	// second: Linux says six.
	pathBurst = 10
)

// judge is what is worth saying of a path, what matters most first.
func (t *PathTally) judge(r PathReport) []finding.Finding {
	var found []finding.Finding
	say := func(g finding.Grade, code string, args ...any) {
		found = append(found, finding.Finding{Grade: g, Code: code, Args: args})
	}
	if r.End == 0 && t.reached == 0 {
		t.judgeUnreached(r, say)
	} else {
		t.judgeReached(r, say)
	}
	if step, address := loop(r.Hops); address != "" {
		say(finding.Bad, "path.loop", "address", address, "step", step)
	}
	if n := len(r.Changes); n > 0 {
		c := r.Changes[n-1]
		say(finding.Warn, "path.changed", "count", n, "step", c.Hop, "at", c.S)
	}
	for hop := range r.Hops {
		if len(t.hops[hop+1].using) > 1 {
			say(finding.Note, "path.shared", "step", hop+1)
			break
		}
	}
	if l := r.Largest; l != nil && l.Trying == 0 {
		found = append(found, l.Finding())
	}
	slices.SortStableFunc(found, func(a, b finding.Finding) int {
		// What says whether the host is reached comes first, whatever else is wrong.
		if first := headline(b) - headline(a); first != 0 {
			return first
		}
		return int(b.Grade) - int(a.Grade)
	})
	return found
}

func headline(f finding.Finding) int {
	if slices.Contains([]string{"path.reached", "path.open", "path.closed", "path.gone", "path.refused", "path.silent", "path.nothing", "path.unsent"}, f.Code) {
		return 1
	}
	return 0
}

func (t *PathTally) judgeUnreached(r PathReport, say func(finding.Grade, string, ...any)) {
	if len(r.Hops) == 0 {
		return // nothing is known yet
	}
	last := r.Hops[len(r.Hops)-1]
	answered := 0
	for _, h := range r.Hops {
		if h.Answered > 0 {
			answered = h.Hop
		}
	}
	switch {
	case last.Refusal != "":
		say(finding.Bad, "path.refused", "address", last.By, "step", last.Hop, "why", last.Refusal)
	case t.unsent != "" && answered == 0:
		say(finding.Bad, "path.unsent", "error", t.unsent)
	case t.rounds == 0:
		return // the first round goes on
	case answered == 0:
		say(finding.Bad, "path.nothing")
	default:
		say(finding.Bad, "path.silent", "step", answered, "address", r.Hops[answered-1].Who())
	}
}

// cut says that the host has not answered for so many rounds that it is gone, and not only
// slow to say again over UDP that nothing listens.
func (t *PathTally) cut() bool {
	return t.missed >= pathCut && (t.q.Over != PathUDP || time.Duration(t.missed)*t.q.Every >= 3*time.Second)
}

func (t *PathTally) judgeReached(r PathReport, say func(finding.Grade, string, ...any)) {
	end := r.Hops[len(r.Hops)-1]
	ms, _ := end.median()
	switch {
	case t.cut() && end.Refusal != "":
		say(finding.Bad, "path.refused", "address", end.By, "step", end.Hop, "why", end.Refusal)
	case t.cut() || r.End == 0 && t.missed > 0:
		say(finding.Bad, "path.gone", "at", t.since)
	case r.End == 0: // the way has just changed, and the host was not found again yet
	case t.port == PathOpen:
		say(finding.Good, "path.open", "port", t.q.Port, "steps", end.Hop, "ms", ms)
	case t.port == PathClosed:
		say(finding.Warn, "path.closed", "port", t.q.Port, "steps", end.Hop, "ms", ms)
	default:
		say(finding.Good, "path.reached", "steps", end.Hop, "ms", ms)
	}
	if t.other != "" {
		say(finding.Note, "path.other", "address", t.other)
	}
	t.judgeLoss(r, say)
	if limits := limiting(r.Hops, t.rounds-t.reached, t.rounds); len(limits) > 0 {
		say(finding.Note, "path.limits", "step", limits[0], "count", len(limits))
	}
	if from, to, more := slow(r.Hops); more > 0 {
		say(finding.Note, "path.slow", "from", from, "to", to, "ms", more, "all", ms)
	}
	if low, high := end.most(); high-low >= 30 || high-low >= 10 && high >= 2*low {
		say(finding.Warn, "path.varies", "low", low, "high", high)
	}
}

// judgeLoss says how much of what is sent to the host is lost, and where it begins.
func (t *PathTally) judgeLoss(r PathReport, say func(finding.Grade, string, ...any)) {
	lost := t.rounds - t.reached
	if lost == 0 {
		return
	}
	share := float64(lost) / float64(t.rounds)
	grade := finding.Warn
	if share >= 0.1 && lost >= pathFew {
		grade = finding.Bad
	}
	args := []any{"lost", lost, "of", t.rounds, "percent", percent(share)}
	from, to := lossBegins(r.Hops, lost, t.rounds)
	switch {
	case t.q.Over == PathUDP && to > 0 && from == len(r.Hops)-1:
		// Saying that nothing listens on a port is an answer a host gives a few times a second.
		say(finding.Warn, "path.lossHost", args...)
	case t.q.Over == PathUDP && t.q.Every < time.Second && float64(t.reached) <= r.Seconds+pathBurst:
		// And routers no more often, so everything on the way seems to lose alike.
		say(finding.Warn, "path.lossOften", args...)
	case to == 0 || from == 0 && to == r.End && to > 1:
		say(grade, "path.lossSomewhere", args...)
	case from == 0:
		say(grade, "path.lossFirst", append(args, "step", to)...)
	default:
		say(grade, "path.loss", append(args, "from", from, "to", to)...)
	}
}

// lossBegins says between which two steps what is lost on the way to the host is lost: the
// last one that loses clearly less than the host, 0 for this computer, and the first past it
// that loses as well. to is 0 when the numbers do not say it yet.
func lossBegins(hops []PathHop, lost, of int) (from, to int) {
	if lost < pathFew || len(hops) == 0 {
		return 0, 0
	}
	share := float64(lost) / float64(of)
	host := len(hops)
	for _, h := range hops[:host-1] {
		// Less than half of it: two steps that lose the same do not show the same numbers.
		if h.Answered > 0 && atMost(h.Sent-h.Answered, h.Sent, share/2) < 0.05 {
			from = h.Hop
		}
	}
	for _, h := range hops[from:] {
		missing := h.Sent - h.Answered
		if h.Hop == host {
			return from, host
		}
		// One that answers much less than the host is reached is limiting its answers: it
		// says nothing of the way.
		if missing >= pathFew && h.Answered > 0 && atLeast(missing, h.Sent, share) >= 0.01 {
			return from, h.Hop
		}
		if missing < pathFew && from == 0 && h.Answered > 0 {
			return 0, 0 // it may be the first that loses nothing
		}
	}
	return 0, 0
}

// limiting are the routers that leave without an answer much more than is lost past them.
func limiting(hops []PathHop, lost, of int) (out []int) {
	if of < pathEnough {
		return nil
	}
	least := float64(lost) / float64(of)
	for i := len(hops) - 2; i >= 0; i-- {
		h := hops[i]
		missing := h.Sent - h.Answered
		if h.Answered == 0 {
			continue // it never answers, which its line says
		}
		if missing >= pathFew && h.Loss() >= 0.05 && atLeast(missing, h.Sent, max(least, 0.01)) < 0.01 {
			out = append(out, h.Hop)
			continue
		}
		least = min(least, h.Loss())
	}
	slices.Reverse(out)
	return out
}

// slow is where most of the time to the host is spent: between which steps, and how much.
// The time of a step is the least of those from it on.
func slow(hops []PathHop) (from, to int, more float64) {
	type known struct {
		hop int
		ms  float64
	}
	var list []known
	least := math.Inf(1)
	for i := len(hops) - 1; i >= 0; i-- {
		if ms, ok := hops[i].median(); ok {
			least = min(least, ms)
			list = append(list, known{hops[i].Hop, least})
		}
	}
	list = append(list, known{0, 0})
	for i := range list[1:] {
		if d := list[i].ms - list[i+1].ms; d > more {
			from, to, more = list[i+1].hop, list[i].hop, d
		}
	}
	if more < 20 || more < list[0].ms/2 {
		return 0, 0, 0
	}
	return from, to, more
}

// loop is a router the way comes back to, and the step where it does.
func loop(hops []PathHop) (int, string) {
	times := map[string]int{}
	before := ""
	for _, h := range hops {
		who := ""
		if len(h.Seen) == 1 {
			who = h.Seen[0].Address
		}
		// A device that answers at two steps in a row is one that does not count itself, not
		// a loop.
		if who != "" && who != before {
			if times[who]++; times[who] >= 3 {
				return h.Hop, who
			}
		}
		before = who
	}
	return 0, ""
}

// Finding is what is concluded of the largest packet.
func (l PathLargest) Finding() finding.Finding {
	f := func(g finding.Grade, code string, args ...any) finding.Finding {
		return finding.Finding{Grade: g, Code: code, Args: args}
	}
	switch {
	case l.Err != "":
		return f(finding.Note, "path.largestUnsent", "error", l.Err)
	case l.Unknown:
		return f(finding.Note, "path.largestUnknown")
	case l.Black && l.Step > 0:
		return f(finding.Bad, "path.largestBlack", "octets", l.Octets, "step", l.Step)
	case l.Black:
		return f(finding.Bad, "path.largestBlackSomewhere", "octets", l.Octets)
	case l.By != "" && l.Step > 0:
		return f(finding.Note, "path.largestStep", "octets", l.Octets, "step", l.Step, "address", l.By)
	case l.By != "":
		return f(finding.Note, "path.largestBy", "octets", l.Octets, "address", l.By)
	case l.Octets < min(l.Link, largestIP): // whoever asks is not told who says so
		return f(finding.Note, "path.largestLess", "octets", l.Octets)
	}
	return f(finding.Good, "path.largestWhole", "octets", l.Octets)
}

// atMost is how likely it is that no more than k of n are lost when each is with a chance
// of p, and atLeast that no fewer are.
func atMost(k, n int, p float64) float64 {
	switch {
	case k >= n || p <= 0:
		return 1
	case p >= 1:
		return 0
	}
	if n > 2000 { // as good, and not thousands of terms at each round
		mean, wide := float64(n)*p, math.Sqrt(2*float64(n)*p*(1-p))
		return math.Erfc((mean-float64(k)-0.5)/wide) / 2
	}
	sum := 0.0
	all, _ := math.Lgamma(float64(n + 1))
	for i := 0; i <= k; i++ {
		some, _ := math.Lgamma(float64(i + 1))
		rest, _ := math.Lgamma(float64(n - i + 1))
		sum += math.Exp(all - some - rest + float64(i)*math.Log(p) + float64(n-i)*math.Log1p(-p))
	}
	return min(sum, 1)
}

func atLeast(k, n int, p float64) float64 {
	if k <= 0 {
		return 1
	}
	return 1 - atMost(k-1, n, p)
}

func percent(share float64) float64 { return math.Round(share*1000) / 10 }

// PathCodes are all there are, for whoever has to word them.
func PathCodes() []string {
	return strings.Fields(`path.reached path.open path.closed path.gone path.refused path.silent path.nothing path.unsent
		path.other path.loss path.lossFirst path.lossHost path.lossOften path.lossSomewhere path.limits path.slow path.varies path.loop
		path.changed path.shared path.largestWhole path.largestStep path.largestBy path.largestLess path.largestBlack
		path.largestBlackSomewhere path.largestUnknown path.largestUnsent`)
}
