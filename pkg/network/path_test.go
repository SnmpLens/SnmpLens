//go:build !js

package network

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"SnmpLens/pkg/finding"
)

var pathHost = netip.MustParseAddr("192.0.2.99")

func pathRouter(step, way int) netip.Addr {
	return netip.AddrFrom4([4]byte{10, 0, byte(step), byte(way)})
}

// fakePath is a network that is wrong as a test wants it. answer says what becomes of a
// probe, by default what a network of so many steps where all is well says.
type fakePath struct {
	steps  int
	answer func(f *fakePath, p pathPacket, at time.Duration) pathAnswer
	start  time.Time
	mu     sync.Mutex
	chance *rand.Rand
	flying atomic.Int32
	most   atomic.Int32
	sent   atomic.Int32
}

func (f *fakePath) close() {}

func (f *fakePath) well(p pathPacket) pathAnswer {
	if p.hops >= f.steps {
		return pathAnswer{what: PathEnd, from: pathHost, took: time.Duration(f.steps) * time.Millisecond}
	}
	return pathAnswer{what: PathStep, from: pathRouter(p.hops, 1), took: time.Duration(p.hops) * time.Millisecond}
}

// one says yes with a chance of p.
func (f *fakePath) one(p float64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.chance.Float64() < p
}

func (f *fakePath) probe(ctx context.Context, p pathPacket) pathAnswer {
	f.sent.Add(1)
	if n := f.flying.Add(1); n > f.most.Load() {
		f.most.Store(n)
	}
	defer f.flying.Add(-1)
	a := f.well(p)
	if f.answer != nil {
		a = f.answer(f, p, time.Since(f.start))
	}
	wait := a.took
	if a.what == PathLost {
		wait = p.wait
	}
	pause(ctx, wait)
	if ctx.Err() != nil {
		return pathAnswer{}
	}
	return a
}

// followed follows a fake path under a clock of its own, stopping it after so long when
// that is not 0.
func followed(t *testing.T, f *fakePath, q PathRequest, stop time.Duration) (PathReport, []PathNews) {
	t.Helper()
	var r PathReport
	var all []PathNews
	synctest.Test(t, func(t *testing.T) {
		f.start, f.chance = time.Now(), rand.New(rand.NewPCG(1, 2))
		if q.Over == "" {
			q.Over = PathICMP
		}
		if q.Every == 0 {
			q.Every = time.Second
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		if stop > 0 {
			time.AfterFunc(stop, cancel)
		}
		tally := NewPathTally(q)
		run := newPathRun(f, pathHost, q, func(n PathNews) {
			all = append(all, n)
			tally.Take(n)
		})
		run.name = func(_ context.Context, address string) string { return "name-of-" + address }
		if q.Largest {
			run.echoes = f
		}
		run.run(ctx)
		r = tally.Report()
	})
	return r, all
}

func codes(r PathReport) (out []string) {
	for _, f := range r.Found {
		out = append(out, f.Code)
	}
	return out
}

func arg(f finding.Finding, name string) any {
	for i := 0; i+1 < len(f.Args); i += 2 {
		if f.Args[i] == name {
			return f.Args[i+1]
		}
	}
	return nil
}

func found(t *testing.T, r PathReport, code string) finding.Finding {
	t.Helper()
	for _, f := range r.Found {
		if f.Code == code {
			return f
		}
	}
	t.Fatalf("%s is not said, but %v", code, r.Found)
	return finding.Finding{}
}

func TestAPathIsFollowedOnce(t *testing.T) {
	f := &fakePath{steps: 12}
	r, _ := followed(t, f, PathRequest{Rounds: 1, Names: true}, 0)
	if r.End != 12 || len(r.Hops) != 12 || r.Rounds != 1 || r.Reached != 1 {
		t.Fatalf("%+v", r)
	}
	for i, h := range r.Hops {
		want := pathRouter(i+1, 1).String()
		if i == 11 {
			want = pathHost.String()
		}
		if h.Hop != i+1 || h.Sent != 1 || h.Answered != 1 || h.Last != float64(i+1) || h.Who() != want || h.Seen[0].Name != "name-of-"+want {
			t.Errorf("step %d: %+v", i+1, h)
		}
	}
	if !reflect.DeepEqual(codes(r), []string{"path.reached"}) || arg(r.Found[0], "steps") != 12 {
		t.Errorf("%v", r.Found)
	}
	// The way was not known: no more than a few steps past the host were asked.
	if n := f.sent.Load(); n > 12+pathAhead {
		t.Errorf("%d probes left for 12 steps", n)
	}
}

func TestAPathGoesOnUntilItIsStopped(t *testing.T) {
	f := &fakePath{steps: 5}
	r, _ := followed(t, f, PathRequest{}, 20*time.Second)
	// Rounds leave at 0, 1, ... 19 s; what was on its way when it was stopped is not lost.
	for _, h := range r.Hops {
		if h.Sent < 19 || h.Sent > 21 || h.Loss() != 0 {
			t.Errorf("step %d: %d sent, %.2f lost", h.Hop, h.Sent, h.Loss())
		}
	}
	if len(r.Hops) != 5 || r.Hops[4].Varies != 0 || r.Hops[4].Best != 5 || r.Hops[4].Worst != 5 {
		t.Errorf("%+v", r.Hops)
	}
}

// Steps that never answer hold a probe for as long as it waits, at each round.
func TestSilentStepsAreWaitedForTogether(t *testing.T) {
	f := &fakePath{steps: 25, answer: func(f *fakePath, p pathPacket, _ time.Duration) pathAnswer {
		if p.hops > 3 && p.hops < 25 {
			return pathAnswer{}
		}
		return f.well(p)
	}}
	r, _ := followed(t, f, PathRequest{Every: MinPathEvery}, 30*time.Second)
	if r.End != 25 || len(r.Hops) != 25 {
		t.Fatalf("the host is at %d of %d", r.End, len(r.Hops))
	}
	if n := f.most.Load(); n > pathFlying {
		t.Errorf("%d probes were on their way at once", n)
	}
	// A round some of which could not leave is not one the host was missed at.
	if got := codes(r); slices.ContainsFunc(got, func(c string) bool { return strings.HasPrefix(c, "path.loss") || c == "path.gone" }) {
		t.Errorf("%v", r.Found)
	}
}

func TestWhereALossBegins(t *testing.T) {
	const enough = 200 * time.Second
	lossy := func(from int, p float64, limited map[int]float64) *fakePath {
		return &fakePath{steps: 7, answer: func(f *fakePath, pk pathPacket, _ time.Duration) pathAnswer {
			if q := limited[pk.hops]; q > 0 && f.one(q) || pk.hops >= from && f.one(p) {
				return pathAnswer{}
			}
			return f.well(pk)
		}}
	}
	for name, c := range map[string]struct {
		f        *fakePath
		code     string
		from, to any
		grade    finding.Grade
	}{
		"in the middle":                {lossy(4, 0.2, nil), "path.loss", 3, 4, finding.Bad},
		"little of it":                 {lossy(4, 0.06, nil), "path.loss", 3, 4, finding.Warn},
		"past a router that limits":    {lossy(4, 0.2, map[int]float64{2: 0.7}), "path.loss", 3, 4, finding.Bad},
		"right after one that limits":  {lossy(5, 0.2, map[int]float64{4: 0.9}), "path.loss", 3, 5, finding.Bad},
		"right after a silent one":     {lossy(5, 0.2, map[int]float64{4: 1}), "path.loss", 3, 5, finding.Bad},
		"from the first step":          {lossy(1, 0.2, nil), "path.lossFirst", nil, nil, finding.Bad},
		"every router limits":          {lossy(7, 0.2, map[int]float64{1: 0.7, 2: 0.8, 3: 0.7, 4: 0.8, 5: 0.7, 6: 0.8}), "path.lossSomewhere", nil, nil, finding.Bad},
		"before the host, and no more": {lossy(7, 0.2, nil), "path.loss", 6, 7, finding.Bad},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := followed(t, c.f, PathRequest{}, enough)
			got := found(t, r, c.code)
			if arg(got, "from") != c.from || c.to != nil && arg(got, "to") != c.to || got.Grade != c.grade {
				t.Errorf("%v", got)
			}
			if r.Found[0].Code != "path.reached" {
				t.Errorf("what comes first is %v", r.Found[0])
			}
			limits := slices.ContainsFunc(r.Found, func(f finding.Finding) bool { return f.Code == "path.limits" })
			if limits != (name == "past a router that limits" || name == "right after one that limits" || name == "every router limits") {
				t.Errorf("limits said: %v; %v", limits, r.Found)
			}
		})
	}
}

// A router that answers little while all past it answers loses nothing.
func TestARouterThatLimitsItsAnswersIsNotALoss(t *testing.T) {
	r, _ := followed(t, &fakePath{steps: 6, answer: func(f *fakePath, p pathPacket, _ time.Duration) pathAnswer {
		if p.hops == 3 && f.one(0.6) {
			return pathAnswer{}
		}
		return f.well(p)
	}}, PathRequest{}, 60*time.Second)
	if got := codes(r); !reflect.DeepEqual(got, []string{"path.reached", "path.limits"}) {
		t.Fatalf("%v", r.Found)
	}
	if f := found(t, r, "path.limits"); f.Grade != finding.Note || arg(f, "step") != 3 || arg(f, "count") != 1 {
		t.Errorf("%v", f)
	}
}

// Over UDP a host answers a few times a second at most: what it leaves is not lost.
func TestAHostThatLimitsItsAnswers(t *testing.T) {
	f := &fakePath{steps: 5, answer: func(f *fakePath, p pathPacket, _ time.Duration) pathAnswer {
		if p.hops >= 5 && f.one(0.6) {
			return pathAnswer{}
		}
		return f.well(p)
	}}
	r, _ := followed(t, f, PathRequest{Over: PathUDP}, 60*time.Second)
	if r.End != 5 || len(r.Hops) != 5 {
		t.Fatalf("the host is at %d of %d", r.End, len(r.Hops))
	}
	if f := found(t, r, "path.lossHost"); f.Grade != finding.Warn {
		t.Errorf("%v", f)
	}
}

// Linux tells one computer once a second, and a few times more at first, that a packet ran
// out of time or that nothing listens: asked more often, the whole way seems to lose.
func TestAWayAskedMoreOftenThanItAnswers(t *testing.T) {
	limited := func(loss float64) *fakePath {
		var mu sync.Mutex
		said := map[int]int{}
		return &fakePath{steps: 5, answer: func(f *fakePath, p pathPacket, at time.Duration) pathAnswer {
			mu.Lock()
			defer mu.Unlock()
			if step := min(p.hops, 5); loss > 0 {
				if step > 2 && f.one(loss) {
					return pathAnswer{}
				}
			} else if said[step]++; said[step] > 6+int(at.Seconds()) {
				said[step]--
				return pathAnswer{}
			}
			return f.well(p)
		}}
	}
	r, _ := followed(t, limited(0), PathRequest{Over: PathUDP, Every: 300 * time.Millisecond, Rounds: 40}, 0)
	if f := found(t, r, "path.lossOften"); f.Grade != finding.Warn {
		t.Errorf("%v", f)
	}
	// One that loses for good answers more often than that.
	r, _ = followed(t, limited(0.3), PathRequest{Over: PathUDP, Every: 300 * time.Millisecond, Rounds: 60}, 0)
	if f := found(t, r, "path.loss"); arg(f, "from") != 2 || arg(f, "to") != 3 {
		t.Errorf("%v", f)
	}
}

func TestAWayThatChanges(t *testing.T) {
	after := func(change func(f *fakePath, p pathPacket) pathAnswer) *fakePath {
		return &fakePath{steps: 6, answer: func(f *fakePath, p pathPacket, at time.Duration) pathAnswer {
			if at >= 30*time.Second {
				return change(f, p)
			}
			return f.well(p)
		}}
	}
	other := func(f *fakePath, p pathPacket) pathAnswer { // by others from step 3 to 5
		a := f.well(p)
		if p.hops >= 3 && p.hops < 6 {
			a.from = pathRouter(p.hops, 2)
		}
		return a
	}
	longer := func(f *fakePath, p pathPacket) pathAnswer { // two steps more after step 2
		if p.hops >= 8 {
			return pathAnswer{what: PathEnd, from: pathHost, took: 8 * time.Millisecond}
		}
		a := pathAnswer{what: PathStep, from: pathRouter(p.hops, 1), took: time.Millisecond}
		if p.hops > 2 {
			a.from = pathRouter(p.hops, 3)
		}
		return a
	}
	shorter := func(f *fakePath, p pathPacket) pathAnswer {
		if p.hops >= 4 {
			return pathAnswer{what: PathEnd, from: pathHost, took: time.Millisecond}
		}
		a := f.well(p)
		if p.hops == 3 {
			a.from = pathRouter(3, 4)
		}
		return a
	}
	for name, c := range map[string]struct {
		change func(f *fakePath, p pathPacket) pathAnswer
		end    int
		to     string
	}{
		"by other routers": {other, 6, pathRouter(3, 2).String()},
		"longer":           {longer, 8, pathRouter(3, 3).String()},
		"shorter":          {shorter, 4, pathRouter(3, 4).String()},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := followed(t, after(c.change), PathRequest{}, 60*time.Second)
			if len(r.Changes) != 1 {
				t.Fatalf("%+v", r.Changes)
			}
			ch := r.Changes[0]
			if ch.S < 29.9 || ch.S > 30.2 || ch.Hop != 3 || !slices.Equal(ch.From, []string{pathRouter(3, 1).String()}) || !slices.Equal(ch.To, []string{c.to}) {
				t.Errorf("%+v", ch)
			}
			if r.End != c.end || len(r.Hops) != c.end {
				t.Errorf("the host is at %d of %d, and is at %d", r.End, len(r.Hops), c.end)
			}
			// Who the way goes by now is what the step is.
			if h := r.Hops[2]; h.Who() != c.to || len(h.Seen) != 2 || h.Seen[0].Past || !h.Seen[1].Past {
				t.Errorf("step 3 is %+v", h.Seen)
			}
			// The round that met the change did not miss the host.
			if r.Reached != r.Rounds {
				t.Errorf("%d of %d rounds got there", r.Reached, r.Rounds)
			}
			if got := codes(r); !reflect.DeepEqual(got, []string{"path.reached", "path.changed"}) {
				t.Errorf("%v", got)
			}
		})
	}
}

// Ways used in turn are one network, not a way that changes.
func TestWaysThatAreShared(t *testing.T) {
	r, _ := followed(t, &fakePath{steps: 6, answer: func(f *fakePath, p pathPacket, _ time.Duration) pathAnswer {
		a := f.well(p)
		if p.hops == 3 && f.one(0.5) || p.hops == 4 && f.one(0.1) {
			a.from = pathRouter(p.hops, 2)
		}
		return a
	}}, PathRequest{}, 300*time.Second)
	if len(r.Changes) != 0 || !reflect.DeepEqual(codes(r), []string{"path.reached", "path.shared"}) {
		t.Fatalf("%v %+v", r.Found, r.Changes)
	}
	if len(r.Hops[2].Seen) != 2 || r.Hops[2].Seen[0].Count+r.Hops[2].Seen[1].Count != r.Hops[2].Answered {
		t.Errorf("%+v", r.Hops[2].Seen)
	}
}

func TestAHostThatIsNotReached(t *testing.T) {
	never := func(answer func(f *fakePath, p pathPacket) pathAnswer) *fakePath {
		return &fakePath{steps: 5, answer: func(f *fakePath, p pathPacket, _ time.Duration) pathAnswer { return answer(f, p) }}
	}
	for name, c := range map[string]struct {
		f     *fakePath
		code  string
		steps int
	}{
		"nothing past a step": {never(func(f *fakePath, p pathPacket) pathAnswer {
			if p.hops > 3 {
				return pathAnswer{}
			}
			return f.well(p)
		}), "path.silent", 4},
		"a router that says so": {never(func(f *fakePath, p pathPacket) pathAnswer {
			if p.hops > 3 {
				return pathAnswer{what: PathNoHost, from: pathRouter(3, 1), took: 3 * time.Second}
			}
			return f.well(p)
		}), "path.refused", 4},
		"a router that says so of the last alone": {never(func(f *fakePath, p pathPacket) pathAnswer {
			switch {
			case p.hops == 20:
				return pathAnswer{what: PathNoHost, from: pathRouter(3, 1), took: 10 * time.Millisecond}
			case p.hops > 3:
				return pathAnswer{}
			}
			return f.well(p)
		}), "path.refused", 4},
		"a router that says that no port is open": {never(func(f *fakePath, p pathPacket) pathAnswer {
			if p.hops > 3 {
				return pathAnswer{what: PathEnd, from: pathRouter(3, 1), took: 3 * time.Millisecond}
			}
			return f.well(p)
		}), "path.refused", 4},
		"nobody at all": {never(func(*fakePath, pathPacket) pathAnswer { return pathAnswer{} }), "path.nothing", 1},
		"no network": {never(func(*fakePath, pathPacket) pathAnswer {
			return pathAnswer{what: PathUnsent, err: errors.New("network is unreachable")}
		}), "path.unsent", 1},
		"round and round": {never(func(_ *fakePath, p pathPacket) pathAnswer {
			return pathAnswer{what: PathStep, from: pathRouter(1+p.hops%2, 1), took: time.Millisecond}
		}), "path.silent", 30},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := followed(t, c.f, PathRequest{Rounds: 3}, 0)
			if len(r.Found) == 0 || r.Found[0].Code != c.code || r.Found[0].Grade != finding.Bad || r.End != 0 || len(r.Hops) != c.steps {
				t.Fatalf("%d steps, %+v", len(r.Hops), r.Found)
			}
			if name == "round and round" {
				found(t, r, "path.loop")
			}
			if name == "a router that says so" && (r.Hops[3].Refusal != PathNoHost || r.Hops[3].By != pathRouter(3, 1).String() || r.Hops[3].Avg != 0) {
				t.Errorf("%+v", r.Hops[3])
			}
		})
	}
}

// A port of the host is given to a machine behind it, so its own address lets go of a probe
// before it answers the next.
func TestAHostWithAnotherBehindIt(t *testing.T) {
	r, _ := followed(t, &fakePath{steps: 5, answer: func(f *fakePath, p pathPacket, _ time.Duration) pathAnswer {
		a := f.well(p)
		if p.hops == 4 {
			a.from = pathHost
		}
		return a
	}}, PathRequest{Over: PathUDP, Rounds: 3}, 0)
	if r.End != 5 || r.Reached != 3 || !slices.Equal(codes(r), []string{"path.reached"}) {
		t.Errorf("reached %d times at step %d, %v", r.Reached, r.End, codes(r))
	}
}

// One that answered and no longer does: since when, and where it stops.
func TestAHostThatIsLost(t *testing.T) {
	r, _ := followed(t, &fakePath{steps: 6, answer: func(f *fakePath, p pathPacket, at time.Duration) pathAnswer {
		if at >= 40*time.Second && p.hops > 3 {
			return pathAnswer{}
		}
		return f.well(p)
	}}, PathRequest{}, 80*time.Second)
	if f := r.Found[0]; f.Code != "path.gone" || f.Grade != finding.Bad || arg(f, "at").(float64) < 39.9 || arg(f, "at").(float64) > 40.2 {
		t.Fatalf("%v", r.Found)
	}
	if f := found(t, r, "path.loss"); arg(f, "from") != 3 || arg(f, "to") != 4 {
		t.Errorf("%v", f)
	}
	if len(r.Hops) != 6 {
		t.Errorf("%d steps are shown", len(r.Hops))
	}
}

func TestWhatTakesTime(t *testing.T) {
	slowFrom := func(step int, late map[int]time.Duration, wild bool) *fakePath {
		return &fakePath{steps: 6, answer: func(f *fakePath, p pathPacket, _ time.Duration) pathAnswer {
			a := f.well(p)
			if p.hops >= step {
				a.took += 80 * time.Millisecond
				if wild {
					f.mu.Lock()
					a.took += time.Duration(f.chance.IntN(200)) * time.Millisecond
					f.mu.Unlock()
				}
			}
			a.took += late[p.hops]
			return a
		}}
	}
	r, _ := followed(t, slowFrom(4, nil, false), PathRequest{Rounds: 20}, 0)
	if f := found(t, r, "path.slow"); arg(f, "from") != 3 || arg(f, "to") != 4 || arg(f, "ms").(float64) < 80 || arg(f, "ms").(float64) > 82 {
		t.Errorf("%v", f)
	}
	// A router that answers late delays nothing that goes through it.
	r, _ = followed(t, slowFrom(4, map[int]time.Duration{2: 500 * time.Millisecond}, false), PathRequest{Rounds: 20}, 0)
	if f := found(t, r, "path.slow"); arg(f, "from") != 3 || arg(f, "to") != 4 {
		t.Errorf("%v", f)
	}
	r, _ = followed(t, slowFrom(4, nil, true), PathRequest{Rounds: 40}, 0)
	if f := found(t, r, "path.varies"); f.Grade != finding.Warn {
		t.Errorf("%v", f)
	}
	r, _ = followed(t, slowFrom(9, map[int]time.Duration{2: 500 * time.Millisecond}, false), PathRequest{Rounds: 20}, 0)
	if got := codes(r); !reflect.DeepEqual(got, []string{"path.reached"}) {
		t.Errorf("%v", r.Found)
	}
}

func TestTheLargestPacketIsFound(t *testing.T) {
	const link = 1500
	narrow := func(step, most int, says func(size int) int) *fakePath {
		return &fakePath{steps: 6, answer: func(f *fakePath, p pathPacket, _ time.Duration) pathAnswer {
			if p.size > most && p.hops > step {
				if mtu := says(p.size); mtu >= 0 {
					return pathAnswer{what: PathTooBig, from: pathRouter(step, 1), mtu: mtu, took: 2 * time.Millisecond}
				}
				return pathAnswer{}
			}
			return f.well(p)
		}}
	}
	search := func(t *testing.T, f *fakePath) (l PathLargest, tried int, took time.Duration) {
		synctest.Test(t, func(t *testing.T) {
			f.start = time.Now()
			l = findLargest(t.Context(), f, pathHost, link, PathSteps, func(PathLargest) { tried++ })
			took = time.Since(f.start)
		})
		return l, tried, took
	}
	for name, c := range map[string]struct {
		f    *fakePath
		want PathLargest
		most int
	}{
		"all of it":            {narrow(3, 1500, nil), PathLargest{Octets: 1500}, 1},
		"a router says it":     {narrow(3, 1400, func(int) int { return 1400 }), PathLargest{Octets: 1400, By: "10.0.3.1"}, 2},
		"without how much":     {narrow(3, 1400, func(int) int { return 0 }), PathLargest{Octets: 1400, By: "10.0.3.1"}, 14},
		"or lies":              {narrow(3, 1400, func(size int) int { return size - 1 }), PathLargest{Octets: 1400, By: "10.0.3.1"}, 20},
		"nobody says it":       {narrow(3, 1400, func(int) int { return -1 }), PathLargest{Octets: 1400, Step: 3, Black: true}, 14},
		"less than a tunnel's": {narrow(3, 500, func(int) int { return -1 }), PathLargest{Octets: 500, Step: 3, Black: true}, 14},
	} {
		t.Run(name, func(t *testing.T) {
			l, tried, took := search(t, c.f)
			c.want.Link = link
			if l != c.want || tried > c.most {
				t.Errorf("%+v in %d sizes and %v", l, tried, took)
			}
			if took > 30*time.Second {
				t.Errorf("it takes %v", took)
			}
		})
	}
	l, _, _ := search(t, &fakePath{steps: 6, answer: func(*fakePath, pathPacket, time.Duration) pathAnswer { return pathAnswer{} }})
	if !l.Unknown || l.Octets != 0 {
		t.Errorf("a silent host: %+v", l)
	}
	l, _, _ = search(t, &fakePath{steps: 6, answer: func(*fakePath, pathPacket, time.Duration) pathAnswer {
		return pathAnswer{what: PathUnsent, err: errors.New("no")}
	}})
	if l.Err != "no" {
		t.Errorf("one that cannot be sent: %+v", l)
	}
	if got := (PathLargest{Octets: 1500}).Data(false); got != 1472 {
		t.Errorf("1500 octets carry %d", got)
	}

	// With the path: the step of whoever says it is known.
	r, news := followed(t, narrow(3, 1400, func(int) int { return 1400 }), PathRequest{Rounds: 5, Largest: true}, 0)
	if f := found(t, r, "path.largestStep"); arg(f, "step") != 3 || arg(f, "octets") != 1400 {
		t.Errorf("%v of %d news", f, len(news))
	}
	if r.Loss() != 0 {
		t.Errorf("the search counts as a loss: %+v", r)
	}
}

// What was given out is read by the window while the next is made.
func TestAReportThatWasGivenOutDoesNotChange(t *testing.T) {
	q := PathRequest{Every: time.Second}
	tally := NewPathTally(q)
	tally.Take(PathNews{Start: &PathStart{Address: pathHost.String()}})
	var given []PathReport
	var were []string
	for n := range 60 {
		who := 1 + n/20
		tally.Take(PathNews{
			Probes: []PathProbe{
				{Round: n + 1, Hop: 1, S: float64(n), What: PathStep, From: pathRouter(1, who).String(), Ms: 1},
				{Round: n + 1, Hop: 2, S: float64(n), What: PathEnd, From: pathHost.String(), Ms: 2},
			},
			Rounds:  []PathRound{{S: float64(n), Reached: n%7 != 0}},
			Names:   map[string]string{pathRouter(1, who).String(): fmt.Sprint(n)},
			Largest: &PathLargest{Trying: n},
		})
		r := tally.Report()
		given, were = append(given, r), append(were, fmt.Sprintf("%+v %+v", r, *r.Largest))
	}
	for i, r := range given {
		if got := fmt.Sprintf("%+v %+v", r, *r.Largest); got != were[i] {
			t.Fatalf("report %d was\n%s\nand is\n%s", i, were[i], got)
		}
	}
	if len(given[59].Changes) != 2 {
		t.Errorf("%+v", given[59].Changes)
	}
}

func TestATallyIsBounded(t *testing.T) {
	tally := NewPathTally(PathRequest{Every: time.Second})
	for n := range 3 * pathTimes {
		a := netip.AddrFrom4([4]byte{10, byte(n >> 16), byte(n >> 8), byte(n)}).String()
		tally.Take(PathNews{
			Probes: []PathProbe{{Round: n + 1, Hop: 1, S: float64(n), What: PathStep, From: a, Ms: 1}, {Hop: 99}, {Hop: -1}},
			Names:  map[string]string{a: "x"},
		})
	}
	h := tally.Report().Hops[0]
	if len(h.Times) != pathTimes || len(h.Seen) != pathSeen || len(tally.names) > PathSteps*pathSeen || len(tally.changes) > pathChanges {
		t.Errorf("%d times, %d addresses, %d names, %d changes", len(h.Times), len(h.Seen), len(tally.names), len(tally.changes))
	}
}

func TestWhatIsAskedIsBounded(t *testing.T) {
	ok := PathRequest{Target: "192.0.2.1", Over: PathICMP, Every: time.Second}
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*PathRequest){
		"what it is made of": func(q *PathRequest) { q.Over = "sctp" },
		"a port":             func(q *PathRequest) { q.Over = PathTCP },
		"too often":          func(q *PathRequest) { q.Every = time.Millisecond },
		"never":              func(q *PathRequest) { q.Every = time.Hour },
		"rounds":             func(q *PathRequest) { q.Rounds = -1 },
	} {
		q := ok
		change(&q)
		if q.Check() == nil {
			t.Errorf("%s: %+v is taken", name, q)
		}
	}
	q := ok
	q.Target = "-x"
	if err := FollowPath(t.Context(), q, func(PathNews) {}); err == nil {
		t.Error("a target that is an option is taken")
	}
}

func TestChancesAreCounted(t *testing.T) {
	near := func(got, want float64) bool { return got > want-0.01 && got < want+0.01 }
	// By hand for the small ones, and against each other where one takes over from the other.
	if !near(atMost(0, 30, 0.1), 0.0424) || !near(atMost(1, 2, 0.5), 0.75) || !near(atLeast(2, 2, 0.5), 0.25) || atMost(5, 5, 0.9) != 1 || atLeast(0, 5, 0) != 1 {
		t.Error("the chances of a few are wrong")
	}
	if a, b := atMost(210, 2000, 0.1), atMost(210, 2001, 0.1); !near(a, b) {
		t.Errorf("%v, then %v", a, b)
	}
}

func TestEveryCodeIsListed(t *testing.T) {
	all := PathCodes()
	for _, c := range []string{"path.reached", "path.lossSomewhere", "path.largestUnsent"} {
		if !slices.Contains(all, c) {
			t.Errorf("%s is not listed", c)
		}
	}
}
