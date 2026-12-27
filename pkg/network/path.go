package network

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

// The path to a host, followed as mtr does: a probe to each step of the way at each round,
// until it is stopped. What leaves differs from one system to the next (path_linux.go,
// path_windows.go, path_darwin.go); the rounds, what is counted and what is concluded do not.

// What a probe is.
const (
	PathICMP = "icmp"
	PathUDP  = "udp"
	PathTCP  = "tcp"
)

// PathOffer is what the system the probes leave from allows without rights.
type PathOffer struct {
	// Over are the kinds of probes, the usual one first.
	Over []string `json:"over"`
	// Largest says that the largest packet can be looked for.
	Largest bool `json:"largest,omitempty"`
}

// PathRequest is what is asked of a path.
type PathRequest struct {
	Target string `json:"target"`
	Over   string `json:"over"`
	// Port is TCP's.
	Port int `json:"port,omitempty"`
	// Rounds is how many are made; 0 goes on until the context ends.
	Rounds int           `json:"rounds,omitempty"`
	Every  time.Duration `json:"every"`
	// Names has the DNS asked who the steps are.
	Names bool `json:"names,omitempty"`
	// Largest has the largest packet that goes through looked for, once.
	Largest bool `json:"largest,omitempty"`
}

const (
	MaxPathRounds = 10000
	MinPathEvery  = 200 * time.Millisecond
	MaxPathEvery  = time.Minute
	// PathSteps is how far a path is followed.
	PathSteps = 30
	// PathLargestSends is how many more probes the search of the largest packet sends at
	// most: three of each size, then of the one that vanishes to each step.
	PathLargestSends = 3 * (25 + PathSteps)
	// largestIP is the longest packet there is.
	largestIP = 65535
)

// Check refuses what is out of bounds, whatever the system.
func (q PathRequest) Check() error {
	switch {
	case !slices.Contains([]string{PathICMP, PathUDP, PathTCP}, q.Over):
		return fmt.Errorf("a path is followed over icmp, udp or tcp, and not over %q", q.Over)
	case q.Over == PathTCP && (q.Port < 1 || q.Port > 65535):
		return errors.New("the port is between 1 and 65535")
	case q.Rounds < 0 || q.Rounds > MaxPathRounds:
		return fmt.Errorf("a path is followed for 1 to %d rounds, or until it is stopped", MaxPathRounds)
	case q.Every < MinPathEvery || q.Every > MaxPathEvery:
		return fmt.Errorf("a round leaves every %v to %v", MinPathEvery, MaxPathEvery)
	}
	return nil
}

// What became of a probe.
const (
	// PathLost is one nothing was heard of.
	PathLost = ""
	// PathStep is one a router on the way let go of, its time to live being over: that
	// router is the step.
	PathStep = "step"
	// PathEnd is one the host answered: an echo, or a datagram to a port nothing listens on.
	PathEnd = "end"
	// PathOpen and PathClosed are TCP's: the host took the connection, or refused it.
	PathOpen   = "open"
	PathClosed = "closed"
	// The rest is somebody on the way saying that it goes no further, and why.
	PathNoNet    = "net"
	PathNoHost   = "host"
	PathFiltered = "filtered"
	PathBarred   = "barred" // unreachable, for a reason that says little
	PathTooBig   = "big"
	// PathUnsent is one this computer could not send.
	PathUnsent = "unsent"
)

// pathReached says that the host itself answered.
func pathReached(what string) bool {
	return what == PathEnd || what == PathOpen || what == PathClosed
}

// pathWay is how long the way is, by who answered at each step and at which round. The host
// answers at the step it is at and at any past it, and may leave some without an answer: it
// is at the first one where it was heard, unless a router was lately heard there or beyond.
type pathWay struct {
	host, router, refusal [PathSteps + 1]int
}

// pathLately is how many rounds that is: ways used in turn are not all as long.
const pathLately = 5

func (w *pathWay) heard(round, hop int, what string) {
	at := &w.refusal
	switch {
	case what == PathLost || what == PathUnsent:
		return
	case what == PathStep:
		at = &w.router
	case pathReached(what):
		at = &w.host
	}
	at[hop] = max(at[hop], round)
}

// end is the step the host is at, 0 when it was never heard.
func (w *pathWay) end(round int) int {
	end := 0
	for hop := PathSteps; hop > 0; hop-- {
		if w.router[hop] > 0 && w.router[hop] > round-pathLately {
			break
		}
		if w.host[hop] > 0 {
			end = hop
		}
	}
	return end
}

// refused is the first step where somebody lately said that the way goes no further.
func (w *pathWay) refused(round int) int {
	for hop := 1; hop <= PathSteps; hop++ {
		if w.refusal[hop] > 0 && w.refusal[hop] > round-pathLately {
			return hop
		}
	}
	return 0
}

// PathNews is what has become known of a path since the last.
type PathNews struct {
	Start  *PathStart  `json:"start,omitempty"`
	Probes []PathProbe `json:"probes,omitempty"`
	Rounds []PathRound `json:"rounds,omitempty"`
	// Names are the addresses', by the DNS.
	Names   map[string]string `json:"names,omitempty"`
	Largest *PathLargest      `json:"largest,omitempty"`
}

// PathStart is known before anything is sent.
type PathStart struct {
	Address string    `json:"address"`
	At      time.Time `json:"at"`
}

// PathProbe is what became of one probe.
type PathProbe struct {
	Round int `json:"round"`
	Hop   int `json:"hop"`
	// S is when it left, in seconds since the start.
	S    float64 `json:"s"`
	What string  `json:"what,omitempty"`
	From string  `json:"from,omitempty"`
	Ms   float64 `json:"ms,omitempty"`
	Err  string  `json:"err,omitempty"`
}

// PathRound is a round nothing more is waited for from, and whether the host answered.
type PathRound struct {
	S       float64 `json:"s"`
	Reached bool    `json:"reached,omitempty"`
}

// PathLargest is the largest packet that goes through, its IP header counted.
type PathLargest struct {
	// Trying is the size being tried, while it is looked for.
	Trying int `json:"trying,omitempty"`
	Octets int `json:"octets,omitempty"`
	// Link is what this computer's own network takes: the search begins there.
	Link int `json:"link,omitempty"`
	// By is who said that something larger is too big, and Step where that is on the way.
	By   string `json:"by,omitempty"`
	Step int    `json:"step,omitempty"`
	// Black says that larger ones disappear and nobody says so; Step is then the last step
	// they still get to.
	Black bool `json:"black,omitempty"`
	// Unknown says that the host does not answer what the search sends, whatever its size.
	Unknown bool `json:"unknown,omitempty"`
	// Err is why this computer could not send them.
	Err string `json:"err,omitempty"`
}

// Data is what an echo carries in a packet of that size.
func (l PathLargest) Data(v6 bool) int { return max(l.Octets-headers(v6), 0) }

// headers is the size of an IP header and an ICMP or UDP one.
func headers(v6 bool) int {
	if v6 {
		return 48
	}
	return 28
}
