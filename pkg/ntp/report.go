package ntp

import (
	"math"
	"net/netip"
	"strconv"
	"time"

	"SnmpLens/pkg/finding"
)

// Why nothing came back, or what came back is no answer.
const (
	Silent      = "silent"      // nothing came in time
	Refused     = "refused"     // the address says that nothing listens there
	Unreachable = "unreachable" // it could not be sent
	WrongOrigin = "origin"      // an answer to another question
	WrongMode   = "mode"        // not a server's answer
	WrongOrder  = "order"       // it says it answered before it was asked
	WrongRead   = "unreadable"
)

// Exchange is a question, and what came back.
type Exchange struct {
	Version int       `json:"version"`
	Sent    time.Time `json:"sent"`
	// Asked is how many octets were sent, and Octets how many came back.
	Asked  int     `json:"asked"`
	Octets int     `json:"octets,omitempty"`
	Answer *Packet `json:"answer,omitempty"`
	// Why says that nothing came, or what is wrong with what did.
	Why string `json:"why,omitempty"`
	// Offset is how far the server is ahead of this computer, and Delay how long the way
	// there and back took: half of it is the doubt of the offset.
	Offset time.Duration `json:"offset"`
	Delay  time.Duration `json:"delay"`
}

// Good says that a time came back that answers the question.
func (e *Exchange) Good() bool { return e.Answer != nil && e.Why == "" && e.Answer.Kiss() == "" }

// Keyed is what became of a key: a request signed with it, and one signed with
// another under the same number.
type Keyed struct {
	ID   uint32   `json:"id"`
	Kind string   `json:"kind"`
	With Exchange `json:"with"`
	// Signed says that the answer was signed with the key, Nak that the server does not
	// accept it.
	Signed bool `json:"signed,omitempty"`
	Nak    bool `json:"nak,omitempty"`
	// Tried says that the wrong key was tried, and Fooled that the server answered it as
	// it does the right one.
	Tried  bool `json:"tried,omitempty"`
	Fooled bool `json:"fooled,omitempty"`
}

// Var is one of the variables a server gives.
type Var struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Peer is one of the servers it has, as it says it.
type Peer struct {
	ID uint16 `json:"id"`
	// Selected is what it makes of it, 6 being the one it follows (RFC 9327, 3.2).
	Selected  int   `json:"selected"`
	Reachable bool  `json:"reachable"`
	Vars      []Var `json:"vars"`
}

// Told is what a server tells whoever asks, by control messages (RFC 9327).
type Told struct {
	Vars  []Var  `json:"vars,omitempty"`
	Peers []Peer `json:"peers,omitempty"`
	// Asked and Octets are the first question and its answer: what one datagram brings
	// is what an attack uses.
	Asked  int `json:"asked"`
	Octets int `json:"octets"`
	// Listed is the same of the list of its clients, which none should give.
	ListAsked int `json:"listAsked"`
	Listed    int `json:"listed"`
}

// Hop is a server on the way to the source of the time.
type Hop struct {
	Address string   `json:"address"`
	Reading Exchange `json:"reading"`
}

// Finding is something to know about a server.
type (
	Finding = finding.Finding
	Grade   = finding.Grade
)

const (
	Good = finding.Good
	Note = finding.Note
	Warn = finding.Warn
	Bad  = finding.Bad
)

// Report is what an analysis found. Whoever is given one while it goes on may keep it:
// nothing in it is written again.
type Report struct {
	Server    string    `json:"server"`
	Address   string    `json:"address"`
	Addresses []string  `json:"addresses,omitempty"` // all that the name has
	Port      int       `json:"port"`
	At        time.Time `json:"at"`
	// Readings are the same question several times, in the newest version it answers.
	Readings []Exchange `json:"readings,omitempty"`
	// Versions is a question in each, from 4 to 1.
	Versions    []Exchange `json:"versions,omitempty"`
	Interleaved bool       `json:"interleaved,omitempty"`
	// Hurried says that it left questions without an answer until they came less often.
	Hurried  bool      `json:"hurried,omitempty"`
	Key      *Keyed    `json:"key,omitempty"`
	Told     *Told     `json:"told,omitempty"`
	Chain    []Hop     `json:"chain,omitempty"`
	Findings []Finding `json:"findings,omitempty"`
	Done     bool      `json:"done,omitempty"`
}

// Best is the reading to believe: the one that took the least time, whose offset has
// the least doubt. nil when none is good.
func (r *Report) Best() *Exchange {
	var best *Exchange
	for i := range r.Readings {
		if e := &r.Readings[i]; e.Good() && (best == nil || e.Delay < best.Delay) {
			best = e
		}
	}
	return best
}

// Jitter is how much the offsets move around the best one (RFC 5905, 10).
func (r *Report) Jitter() time.Duration {
	best, n, sum := r.Best(), 0, 0.0
	for i := range r.Readings {
		if e := &r.Readings[i]; e.Good() && e != best {
			d := float64(e.Offset - best.Offset)
			sum += d * d
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return time.Duration(math.Sqrt(sum / float64(n)))
}

// Distance is how far off the time may be at the most, by what the server says of its
// own and by how long the way took (RFC 5905, 11.2).
func (e *Exchange) Distance() time.Duration {
	if e.Answer == nil {
		return 0
	}
	return (e.Answer.RootDelay+e.Delay)/2 + e.Answer.RootDispersion
}

// Tick is the precision of a clock, a power of two of a second.
func Tick(p int8) time.Duration {
	return time.Duration(math.Ldexp(float64(time.Second), int(p)))
}

// Source is where a server has its time from: at stratum 1 the name of a clock, below it
// an address. For a server of IPv6 the address is four octets of a digest, and nothing
// says which it is.
func (p *Packet) Source() (clock string, address netip.Addr) {
	if p.Stratum <= 1 || p.Stratum >= 16 {
		return letters(p.Reference), netip.Addr{}
	}
	// Windows and some appliances write letters at any stratum.
	if l := letters(p.Reference); len(l) >= 3 {
		return l, netip.Addr{}
	}
	return "", netip.AddrFrom4(p.Reference)
}

// Set says that whoever answered has the time.
func (p *Packet) Set() bool { return p.Leap != NotSynchronised && p.Stratum > 0 && p.Stratum < 16 }

// Itself says that a server follows no other, but the clock it has inside.
func (p *Packet) Itself() bool {
	clock, from := p.Source()
	b := from.As4
	return clock == "LOCL" || clock == "LCL" || from.IsValid() && b()[0] == 127 && b()[1] == 127
}

const (
	// aged is when a clock was set too long ago to be believed (RFC 1305, NTP.MAXAGE).
	aged = 24 * time.Hour
	// farRoot is the distance past which ntpd takes no time from a server.
	farRoot = 1500 * time.Millisecond
	// step is the difference ntpd sets a clock at once for, rather than little by little.
	step = 128 * time.Millisecond
	// coarse is a clock that cannot tell a hundredth of a second.
	coarse = 10 * time.Millisecond
)

// judge says what there is to know, what is wrong first.
func (r *Report) judge(own []netip.Addr) []Finding {
	var out []Finding
	say := func(g Grade, code string, args ...any) { out = append(out, Finding{Grade: g, Code: code, Args: args}) }
	all := append(append([]Exchange(nil), r.Readings...), r.Versions...)
	answered, kiss := 0, ""
	wrong := map[string]bool{}
	for i := range all {
		e := &all[i]
		if e.Answer != nil {
			answered++
			if k := e.Answer.Kiss(); k != "" {
				kiss = k
			}
			if e.Why != "" {
				wrong[e.Why] = true
			}
		}
	}
	if answered == 0 && len(all) > 0 {
		say(Bad, all[len(all)-1].Why)
	}
	if kiss != "" {
		say(Bad, "kiss", "code", kiss)
	}
	for _, w := range []string{WrongOrigin, WrongMode, WrongOrder, WrongRead} {
		if wrong[w] {
			say(Bad, "wrong."+w)
		}
	}
	if best := r.Best(); best != nil {
		r.judgeTime(best, own, say)
	}
	good := 0
	for i := range r.Readings {
		if r.Readings[i].Why != Silent {
			good++
		}
	}
	if lost := len(r.Readings) - good; lost > 0 && r.Best() != nil {
		say(Warn, "lost", "lost", lost, "of", len(r.Readings))
	}
	r.judgeVersions(say)
	if k := r.Key; k != nil {
		switch {
		case k.Fooled:
			say(Bad, "key.fooled")
		case k.Signed:
			say(Good, "key.good", "id", k.ID)
		case k.Nak:
			say(Bad, "key.refused", "id", k.ID)
		case k.With.Answer == nil:
			say(Bad, "key.silent", "id", k.ID)
		default:
			say(Bad, "key.unsigned", "id", k.ID)
		}
		if k.Kind == "MD5" || k.Kind == "SHA1" {
			say(Note, "key.weak", "kind", k.Kind)
		}
	}
	if t := r.Told; t != nil {
		if t.Listed > 0 {
			say(Bad, "list", "octets", t.Listed, "asked", t.ListAsked)
		}
		if t.Octets > 0 {
			say(Warn, "control", "octets", t.Octets, "asked", t.Asked)
		}
	}
	if r.Hurried {
		say(Note, "hurried")
	}
	if r.Interleaved {
		say(Good, "interleaved")
	}
	// The worst first, and each as it was found among its like.
	sorted := make([]Finding, 0, len(out))
	for g := Bad; g >= Good; g-- {
		for _, f := range out {
			if f.Grade == g {
				sorted = append(sorted, f)
			}
		}
	}
	return sorted
}

func (r *Report) judgeTime(best *Exchange, own []netip.Addr, say func(Grade, string, ...any)) {
	a := best.Answer
	if !a.Set() {
		say(Bad, "notSet")
	} else {
		say(Good, "set", "stratum", int(a.Stratum))
	}
	_, from := a.Source()
	for _, o := range own {
		if from == o && !o.IsLoopback() {
			say(Bad, "loop")
		}
	}
	if a.Itself() {
		say(Warn, "itself")
	}
	if a.Updated != 0 {
		if age := a.Transmit.Time(best.Sent).Sub(a.Updated.Time(best.Sent)); age > aged {
			say(Warn, "aged", "seconds", int64(age/time.Second))
		}
	}
	if d := best.Distance(); d > farRoot {
		say(Warn, "far", "ms", int64(d/time.Millisecond))
	}
	if best.Offset.Abs() > step+best.Delay/2 {
		say(Warn, "apart", "ms", int64(best.Offset/time.Millisecond))
	}
	if Tick(a.Precision) > coarse {
		say(Note, "coarse", "ms", int64(Tick(a.Precision)/time.Millisecond))
	}
	if a.Leap == 1 || a.Leap == 2 {
		say(Note, "leap", "second", strconv.Itoa(map[uint8]int{1: 61, 2: 59}[a.Leap]))
	}
}

// judgeVersions says which versions are missing: 4 is a fault, 1 and 2 are history.
func (r *Report) judgeVersions(say func(Grade, string, ...any)) {
	any, four, other := false, true, false
	for i := range r.Versions {
		e := &r.Versions[i]
		any = any || e.Good()
		if e.Version == 4 {
			four = e.Good()
		}
		other = other || e.Good() && int(e.Answer.Version) != e.Version
	}
	if any && !four {
		say(Warn, "noFour")
	}
	if other {
		say(Note, "otherVersion")
	}
}
