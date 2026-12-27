package ntp

import (
	"errors"
	"net/netip"
	"time"
)

// What a load test asks for.
const (
	LoadTime   = "time"   // the time, as any client
	LoadSealed = "sealed" // the time, with NTS
	LoadKeys   = "keys"   // keys of NTS, a connection each
)

// The most a load test sends, which no setting changes (design/ntp.md).
const (
	MaxRate     = 100_000
	MaxKeysRate = 2_000
	MaxSeconds  = 300
)

// ErrNotYours refuses a load for a server that is somebody else's.
var ErrNotYours = errors.New("a load test is for a server of your own: only an address of a private network, or of a network this computer is on, is taken")

// Load is a load to put on a server.
type Load struct {
	Server string `json:"server"`
	Port   int    `json:"port,omitempty"`
	What   string `json:"what"`
	// Rate is how many questions a second, for that many Seconds. With Climb it is where to
	// stop: it begins low and doubles while the server follows.
	Rate    int  `json:"rate"`
	Seconds int  `json:"seconds"`
	Climb   bool `json:"climb,omitempty"`
	Version int  `json:"version,omitempty"` // 4 when it is 0
	Key     *Key `json:"key,omitempty"`
	// CA and Anyway are a test of NTS's.
	CA     string `json:"ca,omitempty"`
	Anyway bool   `json:"anyway,omitempty"`
}

func (l *Load) check() error {
	most := MaxRate
	if l.What == LoadKeys {
		most = MaxKeysRate
	}
	switch {
	case l.What != LoadTime && l.What != LoadSealed && l.What != LoadKeys:
		return errors.New("a load asks for the time, sealed or not, or for keys")
	case l.Rate < 1 || l.Rate > most:
		return errors.New("that rate is out of the bounds of a load test")
	case l.Seconds < 1 || l.Seconds > MaxSeconds:
		return errors.New("a load test lasts five minutes at the most")
	case l.Version < 0 || l.Version > 4:
		return errors.New("NTP has versions 1 to 4")
	}
	if l.Key != nil {
		return l.Key.check()
	}
	return nil
}

// Second is what became of what was sent in one.
type Second struct {
	// At is how far into the test it was, and Rate what was asked for then.
	At       int `json:"at"`
	Rate     int `json:"rate"`
	Sent     int `json:"sent"`
	Answered int `json:"answered"`
	// Denied were answered with a kiss, or that the key is not accepted.
	Denied int `json:"denied,omitempty"`
	// How long the answers took: half of them less than Half, and so on.
	Half    time.Duration `json:"half,omitempty"`
	Most95  time.Duration `json:"most95,omitempty"`
	Most99  time.Duration `json:"most99,omitempty"`
	Longest time.Duration `json:"longest,omitempty"`
}

// Lost is how many had no answer.
func (s *Second) Lost() int { return s.Sent - s.Answered - s.Denied }

// follows says that the server answered all but one in a hundred.
func (s *Second) follows() bool { return s.Answered*100 >= s.Sent*99 }

// LoadReport is what a load test found.
type LoadReport struct {
	Server  string    `json:"server"`
	Address string    `json:"address"`
	Port    int       `json:"port"`
	At      time.Time `json:"at"`
	Seconds []Second  `json:"seconds,omitempty"`
	// Held is the highest rate the server followed, of a load that climbs, and Broke the
	// lowest it did not, 0 when it followed them all.
	Held     int       `json:"held,omitempty"`
	Broke    int       `json:"broke,omitempty"`
	Kiss     string    `json:"kiss,omitempty"`
	Findings []Finding `json:"findings,omitempty"`
	Done     bool      `json:"done,omitempty"`
}

// Total is the whole of it in one.
func (r *LoadReport) Total() Second {
	var t Second
	for _, s := range r.Seconds {
		t.Sent += s.Sent
		t.Answered += s.Answered
		t.Denied += s.Denied
		t.Longest = max(t.Longest, s.Longest)
	}
	return t
}

func (r *LoadReport) judge(climb bool) []Finding {
	var out []Finding
	say := func(g Grade, code string, args ...any) { out = append(out, Finding{Grade: g, Code: code, Args: args}) }
	t := r.Total()
	if t.Sent == 0 {
		return nil
	}
	behind := false
	for i, s := range r.Seconds {
		// The last second of a load that was stopped was cut short, and says nothing.
		if r.Done || i < len(r.Seconds)-1 {
			behind = behind || s.Sent*10 < s.Rate*9
		}
	}
	switch {
	case t.Answered+t.Denied == 0:
		say(Bad, "load.none")
	case r.Kiss != "":
		say(Warn, "load.limited", "code", r.Kiss)
	case !t.follows() && !climb:
		say(Warn, "load.lost", "lost", t.Lost(), "of", t.Sent)
	case !climb:
		say(Good, "load.followed")
	}
	if climb && r.Held > 0 {
		if r.Broke > 0 {
			say(Note, "load.held", "held", r.Held, "broke", r.Broke)
		} else {
			say(Good, "load.heldAll", "held", r.Held)
		}
	}
	if behind {
		say(Note, "load.behind")
	}
	return out
}

// yours says that a load may be sent to an address: one that is nobody else's, or of a
// network this computer is on, as small as one's own is.
func yours(a netip.Addr, own []netip.Prefix) bool {
	if a = a.Unmap(); a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() {
		return true
	}
	for _, p := range own {
		least := 24
		if a.Is6() {
			least = 64
		}
		if p.Bits() >= least && p.Contains(a) {
			return true
		}
	}
	return false
}
