//go:build !js

package network

import (
	"cmp"
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"SnmpLens/pkg/netaddr"
)

const (
	// pathWait is how long a probe waits for its answer: a little more than the three
	// seconds after which a router says that a host next to it does not answer.
	pathWait = 3500 * time.Millisecond
	// pathWaitTCP is shorter than the second after which the system sends a connection's
	// first segment again, whose answer would be taken for the first one's.
	pathWaitTCP = 950 * time.Millisecond
	// pathAhead is how far past the last step that answered the first round asks, and
	// pathMore the others while the host was not found.
	pathAhead = 8
	pathMore  = 5
	// pathStall is how long the first round waits for one of those before it goes further.
	pathStall = 500 * time.Millisecond
	// pathGap is between two probes of a round, or they would all be in one queue.
	pathGap = 10 * time.Millisecond
	// pathTell is how often what is known is given out.
	pathTell = 200 * time.Millisecond
	// pathSize is a packet's, but for the search of the largest.
	pathSize = 64
)

// pathFlying is how many probes are on their way at most: a step that never answers holds
// one for pathWait at each round.
const pathFlying = 96

// FollowPath follows the path to a host as asked, and gives each what has become known, one
// call at a time. Ending the context stops it, which is no failure: what was on its way is
// not counted.
func FollowPath(ctx context.Context, q PathRequest, each func(PathNews)) error {
	if err := q.Check(); err != nil {
		return err
	}
	to, err := pathTo(ctx, q.Target)
	if err != nil || ctx.Err() != nil {
		return err
	}
	link, err := openPath(to, q.Over, q.Port)
	if err != nil {
		return err
	}
	defer link.close()
	r := newPathRun(link, to, q, each)
	if q.Largest {
		// Always by echoes: a host soon tires of saying that nothing listens on a port, which
		// would read as packets that do not arrive, and a connection has no size to choose.
		if r.echoes, err = openPath(to, PathICMP, 0); err != nil {
			return err
		}
		defer r.echoes.close()
	}
	r.run(ctx)
	return nil
}

// FindLargest looks for the largest packet that goes through to a host. each is given the
// sizes as they are tried.
func FindLargest(ctx context.Context, target string, each func(PathLargest)) (PathLargest, error) {
	to, err := pathTo(ctx, target)
	if err != nil || ctx.Err() != nil {
		return PathLargest{}, err
	}
	link, err := openPath(to, PathICMP, 0)
	if err != nil {
		return PathLargest{}, err
	}
	defer link.close()
	return findLargest(ctx, link, to, linkMTU(to), PathSteps, each), nil
}

// pathTo is the address of a target.
func pathTo(ctx context.Context, target string) (netip.Addr, error) {
	target, _ = netaddr.SplitTarget(target, 0)
	if err := netaddr.ValidTarget(target); err != nil {
		return netip.Addr{}, err
	}
	to, err := addressOf(ctx, target)
	if err != nil && ctx.Err() == nil {
		return to, fmt.Errorf("resolve target: %w", err)
	}
	return to, nil
}

// pathRun is a path being followed.
type pathRun struct {
	q    PathRequest
	to   netip.Addr
	link pathLink
	// echoes is what the largest packet is looked for with.
	echoes pathLink
	each   func(PathNews)
	start  time.Time
	// name asks the DNS whose an address is.
	name func(context.Context, string) string

	flying chan struct{}
	probes sync.WaitGroup
	// toName are the addresses heard, each once.
	toName chan string
	naming sync.WaitGroup
	// moved is told of what the first round learns.
	moved chan struct{}

	mu      sync.Mutex
	news    PathNews
	way     pathWay
	missed  int // rounds in a row without the host
	longest time.Duration
	named   map[string]bool
	// routers are those that let go of a probe, and the step of each: one of them that then
	// refuses the next is a firewall, whatever it says, and not the host by another of its addresses. The host's own
	// address may let go of one as well, when a port of it is given to a machine behind.
	routers map[netip.Addr]int
}

func newPathRun(link pathLink, to netip.Addr, q PathRequest, each func(PathNews)) *pathRun {
	return &pathRun{
		q: q, to: to, link: link, each: each, start: time.Now(), name: nameOf,
		flying: make(chan struct{}, pathFlying), toName: make(chan string, 256), moved: make(chan struct{}, 1),
		named: map[string]bool{}, routers: map[netip.Addr]int{},
	}
}

func (r *pathRun) run(ctx context.Context) {
	r.each(PathNews{Start: &PathStart{Address: r.to.String(), At: r.start}})
	over, told := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(told)
		t := time.NewTicker(pathTell)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				r.tell()
			case <-over:
				r.tell()
				return
			}
		}
	}()
	names, enough := context.WithCancel(ctx)
	for range pathNaming {
		go r.askNames(names)
	}
	r.rounds(ctx)
	// Names still being asked are worth a moment, once.
	within(ctx, 2*pathNamed, r.naming.Wait)
	enough()
	r.unname()
	close(over)
	<-told
}

// within waits for something that ends, no longer than d nor than the context.
func within(ctx context.Context, d time.Duration, wait func()) {
	done := make(chan struct{})
	go func() { wait(); close(done) }()
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-done:
	case <-ctx.Done():
	case <-t.C:
	}
}

// pause lets d go by, or less when the context ends. It leaves nothing behind: a path is
// followed for a night, and there is a pause for every probe.
func pause(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// tell gives out what is known since the last time.
func (r *pathRun) tell() {
	r.mu.Lock()
	news := r.news
	r.news = PathNews{}
	r.mu.Unlock()
	if len(news.Probes)+len(news.Rounds)+len(news.Names) > 0 || news.Largest != nil {
		r.each(news)
	}
}

func (r *pathRun) rounds(ctx context.Context) {
	// What is still on its way when the last round has left is given up a moment later.
	flight, land := context.WithCancel(ctx)
	defer land()
	known := make(chan struct{})
	var search sync.WaitGroup
	if r.echoes != nil {
		search.Go(func() {
			select {
			case <-known:
				r.largest(ctx)
			case <-ctx.Done():
			}
		})
	}
	next := time.Now()
	for n := 1; ctx.Err() == nil; n++ {
		if n == 1 {
			r.discover(ctx, flight, func() { close(known) })
		} else {
			r.round(ctx, flight, n, r.last(n), nil, nil)
		}
		if n == r.q.Rounds {
			break
		}
		// A round that took longer than its period does not make the next ones hurry.
		if next = next.Add(r.q.Every); time.Until(next) < 0 {
			next = time.Now()
		}
		pause(ctx, time.Until(next))
	}
	// When the host was not heard, a router may still say why: it is given all its time.
	r.mu.Lock()
	patience := pathWait
	if r.way.end(1) > 0 {
		patience = min(max(10*r.longest, time.Second), pathWait)
	}
	r.mu.Unlock()
	within(ctx, patience, r.probes.Wait)
	land()
	r.probes.Wait()
	search.Wait()
}

// last is how far a round goes: to the host, and a little past what answers while nothing is
// heard of it.
func (r *pathRun) last(round int) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	end := r.way.end(round)
	if end > 0 && r.missed < pathLately {
		return end
	}
	if refused := r.way.refused(round); refused > 0 {
		return refused
	}
	return min(max(end, r.way.far(round))+pathMore, PathSteps)
}

// discover is the first round, which does not know how long the way is: it asks a little
// further than what has answered, and further still when that says nothing.
func (r *pathRun) discover(ctx, flight context.Context, done func()) {
	hops := make(chan int)
	go func() {
		defer close(hops)
		for sent, reach := 0, pathAhead; sent < PathSteps && ctx.Err() == nil; {
			r.mu.Lock()
			over, far := r.way.end(1)+r.way.refused(1) > 0, r.way.far(1)
			r.mu.Unlock()
			if over {
				return
			}
			if sent < max(reach, far+pathAhead) {
				sent++
				hops <- sent
				continue
			}
			stall := time.NewTimer(pathStall)
			select {
			case <-r.moved:
			case <-stall.C:
				reach += pathAhead
			case <-ctx.Done():
			}
			stall.Stop()
		}
	}()
	r.round(ctx, flight, 1, PathSteps, hops, done)
}

// round has a probe leave for each step up to last, or for those hops gives, and calls done
// when nothing more is waited for from them. While routers go on answering at the last one,
// the next is asked too: the way has become longer.
func (r *pathRun) round(ctx, flight context.Context, n, last int, hops <-chan int, done func()) {
	at := time.Since(r.start).Seconds()
	var out sync.WaitGroup
	// reached is by the host, short when a probe of the round was not sent.
	var reached, short atomic.Bool
	var send func(hop int)
	send = func(hop int) {
		select {
		case r.flying <- struct{}{}:
		default:
			short.Store(true)
			return
		}
		out.Add(1)
		r.probes.Go(func() {
			defer out.Done()
			defer func() { <-r.flying }()
			what := r.settle(ctx, flight, n, hop)
			if pathReached(what) {
				reached.Store(true)
			}
			if what == PathStep && hop >= last && hop < PathSteps {
				send(hop + 1)
			}
		})
	}
	if hops != nil {
		for hop := range hops {
			send(hop)
			pause(ctx, pathGap)
		}
	} else {
		for hop := 1; hop <= last && ctx.Err() == nil; hop++ {
			send(hop)
			pause(ctx, min(pathGap, r.q.Every/time.Duration(2*last)))
		}
	}
	r.probes.Go(func() {
		out.Wait()
		if ctx.Err() != nil {
			return
		}
		if !short.Load() {
			r.mu.Lock()
			if r.missed++; reached.Load() {
				r.missed = 0
			}
			r.news.Rounds = append(r.news.Rounds, PathRound{S: at, Reached: reached.Load()})
			r.mu.Unlock()
		}
		if done != nil {
			done()
		}
	})
}

// settle has a probe leave, and counts what became of it.
func (r *pathRun) settle(ctx, flight context.Context, n, hop int) string {
	p := pathPacket{hops: hop, size: pathSize, wait: pathWait}
	if r.q.Over == PathTCP {
		p.wait = pathWaitTCP
	}
	at := time.Since(r.start)
	a := r.link.probe(flight, p)
	r.mu.Lock()
	router := r.routers[a.from]
	switch {
	case a.what == PathStep && router == 0 && len(r.routers) < cap(r.toName):
		r.routers[a.from] = hop
	case a.what == PathEnd && router > 0 && a.from != r.to.WithZone(""):
		a.what = PathFiltered
	}
	r.mu.Unlock()
	news := PathProbe{Round: n, Hop: hop, S: at.Seconds(), What: a.what}
	if a.from.IsValid() {
		news.From = a.from.String()
	}
	switch a.what {
	case PathLost:
		// One given up because the person stopped it was not lost.
		if ctx.Err() != nil {
			return PathLost
		}
	case PathUnsent:
		if a.err != nil {
			news.Err = sendError(a.err)
		}
	default:
		news.Ms = float64(a.took.Nanoseconds()) / 1e6
	}
	r.mu.Lock()
	r.news.Probes = append(r.news.Probes, news)
	r.way.heard(n, hop, a.what)
	if pathRefuses(a.what) && router > 0 {
		r.way.heard(n, min(hop, router+1), a.what)
	}
	if a.what == PathStep || pathReached(a.what) {
		r.longest = max(r.longest, a.took)
	}
	ask := r.q.Names && news.From != "" && !r.named[news.From] && len(r.named) < cap(r.toName)
	if ask {
		r.named[news.From] = true
		r.naming.Add(1)
	}
	r.mu.Unlock()
	if ask {
		r.toName <- news.From // never full: no more are given than it holds
	}
	select {
	case r.moved <- struct{}{}:
	default:
	}
	return a.what
}

const (
	// pathNaming is how many addresses the DNS is asked for at once, pathNamed how long one
	// may take.
	pathNaming = 6
	pathNamed  = 1500 * time.Millisecond
)

func (r *pathRun) askNames(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case address := <-r.toName:
			asked, cancel := context.WithTimeout(ctx, pathNamed)
			name := r.name(asked, address)
			cancel()
			if name != "" {
				r.mu.Lock()
				if r.news.Names == nil {
					r.news.Names = map[string]string{}
				}
				r.news.Names[address] = name
				r.mu.Unlock()
			}
			r.naming.Done()
		}
	}
}

// unname gives up the addresses nobody will ask the name of any more, or what waits for the
// last of them would wait for ever. No probe is left that would add one.
func (r *pathRun) unname() {
	for {
		select {
		case <-r.toName:
			r.naming.Done()
		default:
			return
		}
	}
}

// nameOf is an address's by the DNS, "" when it has none. Whoever holds the address chose
// it: only what a name may be made of is kept.
func nameOf(ctx context.Context, address string) string {
	names, err := net.DefaultResolver.LookupAddr(ctx, address)
	if err != nil || len(names) == 0 {
		return ""
	}
	return cleanName(names[0])
}

func cleanName(name string) string {
	name = strings.TrimSuffix(name, ".")
	if len(name) > 253 || strings.ContainsFunc(name, func(c rune) bool { return c <= ' ' || !unicode.IsPrint(c) }) {
		return ""
	}
	return name
}

// largest looks for the largest packet once the way is known.
func (r *pathRun) largest(ctx context.Context) {
	r.mu.Lock()
	end := r.way.end(1)
	r.mu.Unlock()
	tell := func(l PathLargest) {
		r.mu.Lock()
		r.news.Largest = &l
		r.mu.Unlock()
	}
	if found := findLargest(ctx, r.echoes, r.to, linkMTU(r.to), cmp.Or(end, PathSteps), tell); ctx.Err() == nil {
		tell(found)
	}
}
