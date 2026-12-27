// Package clocks reads what time a device says it is, who it has it from, and how
// far that is from the clock of whoever asks (design/clocks.md). It is pure:
// internal/app sends what is asked.
package clocks

import (
	"encoding/binary"
	"slices"
	"strings"
	"time"

	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/portmap"
)

// From is the object a time was read in.
type From int

const (
	SystemDate From = iota // hrSystemDate, HOST-RESOURCES-MIB
	CiscoClock             // cntpSysClock, CISCO-NTP-MIB
	NTPDate                // ntpEntStatusDateTime, NTPv4-MIB
)

func (f From) String() string {
	return [...]string{"hrSystemDate", "cntpSysClock", "ntpEntStatusDateTime"}[f]
}

const (
	ciscoNTP = "1.3.6.1.4.1.9.9.168.1"
	ntpv4    = "1.3.6.1.2.1.197.1"
)

// First is asked in one request: the time, in the order of From, then whether the
// device has either MIB that says how it keeps it.
var First = []string{"1.3.6.1.2.1.25.1.2", ciscoNTP + ".1.10", ntpv4 + ".2.9", ciscoNTP, ntpv4}

// Date is a time as a device gave it.
type Date struct {
	At   time.Time
	From From
	// Zone is false when the device did not say which time zone it is in: At is
	// then what its clock shows, written in UTC because it has to be in something.
	Zone bool
	// Apart is how far it is ahead of the clock of whoever asked, behind when it is
	// negative, and Within how far off that may be: an answer takes time to come,
	// and most devices give whole seconds. Neither says anything without a zone.
	Apart, Within time.Duration
}

// Off says that a device's time differs by more than most, whatever the doubt.
func (d *Date) Off(most time.Duration) bool {
	return d != nil && d.Zone && d.Apart.Abs() > most+d.Within
}

// Clock is what a device says of its clock.
type Clock struct {
	// Date is what time it said it was, nil when it does not say.
	Date *Date
	// Told says that it has a MIB about how it keeps the time. Without one, State is
	// untold, Stratum 0 and Servers empty because nobody said, not because it
	// follows nobody.
	Told    bool
	State   layers.Clock
	Stratum int
	Servers []layers.Ask
}

// Against is the clock compared with a server's instead of the clock of whoever asked:
// ahead is how far that server is ahead of the latter, and within how far off that is.
func (c *Clock) Against(ahead, within time.Duration) *Clock {
	if c == nil || c.Date == nil || !c.Date.Zone {
		return c
	}
	out, date := *c, *c.Date
	date.Apart -= ahead
	date.Within += within
	out.Date = &date
	return &out
}

// Follows is the server it follows, nil when it follows none or does not say.
func (c *Clock) Follows() *layers.Ask {
	if i := slices.IndexFunc(c.Servers, func(s layers.Ask) bool { return s.Used }); i >= 0 {
		return &c.Servers[i]
	}
	return nil
}

// Read is what the device answered to First, asked at asked and received at
// received on the clock it is compared with. roots is what is left to walk, for
// Keep: nothing when it has neither MIB.
func Read(answers []*Answer, asked, received time.Time) (c *Clock, roots []string) {
	c = &Clock{}
	under := func(i int) *Answer {
		if i < len(answers) && answers[i] != nil && strings.HasPrefix(strings.TrimPrefix(answers[i].OID, "."), First[i]+".") {
			return answers[i]
		}
		return nil
	}
	for from, read := range []func([]byte) (time.Time, bool, time.Duration){SystemDate: dateAndTime, CiscoClock: timestamp, NTPDate: longDate} {
		a := under(from)
		if a == nil {
			continue
		}
		at, zone, resolution := read(a.Octets)
		if at.IsZero() || c.Date != nil && (c.Date.Zone || !zone) {
			continue // the first that says when, and where, is as good as another
		}
		// It was that time somewhere between the question and the answer, and until
		// the next one it can say.
		way := received.Sub(asked) / 2
		c.Date = &Date{At: at, From: From(from), Zone: zone,
			Apart: at.Add(resolution / 2).Sub(asked.Add(way)), Within: way + resolution/2}
	}
	if under(3) != nil {
		roots = append(slices.Clone(layers.CiscoTimeRoots), layers.TimeOffsets[0])
	}
	if under(4) != nil {
		roots = append(append(roots, layers.TimeRoots...), layers.TimeOffsets[1])
	}
	c.Told = roots != nil
	return c, roots
}

// Answer is an object and what it holds.
type Answer struct {
	OID    string
	Octets []byte
}

// Keep adds what was walked: how the device keeps the time, and from whom.
func (c *Clock) Keep(w portmap.Walk) {
	s := layers.ReadTime(w)
	c.State, c.Stratum, c.Servers = s.Clock, s.Stratum, s.Asks
}

// dateAndTime reads SNMPv2-TC's DateAndTime, of 8 octets without a zone and 11
// with one.
func dateAndTime(b []byte) (at time.Time, zone bool, resolution time.Duration) {
	if len(b) != 8 && len(b) != 11 {
		return time.Time{}, false, 0
	}
	year := int(b[0])<<8 | int(b[1])
	// 60 is a leap second, and 0000-00-00 is how an agent says it does not know.
	if year < 1970 || b[2] < 1 || b[2] > 12 || b[3] < 1 || b[3] > 31 || b[4] > 23 || b[5] > 59 || b[6] > 60 || b[7] > 9 {
		return time.Time{}, false, 0
	}
	in := time.UTC
	if len(b) == 11 {
		if b[8] != '+' && b[8] != '-' || b[9] > 14 || b[10] > 59 {
			return time.Time{}, false, 0
		}
		offset := (int(b[9])*60 + int(b[10])) * 60
		if b[8] == '-' {
			offset = -offset
		}
		in = time.FixedZone("", offset)
	}
	// Most agents have no tenths to give, and give none.
	if resolution = time.Second; b[7] != 0 {
		resolution = time.Second / 10
	}
	return time.Date(year, time.Month(b[2]), int(b[3]), int(b[4]), int(b[5]), int(b[6]), int(b[7])*int(time.Second/10), in), len(b) == 11, resolution
}

// epoch is when the eras of NTP begin, one every 2^32 seconds.
var epoch = time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC).Unix()

// timestamp reads an NTP timestamp of 64 bits, which is in UTC. Its era is not in
// it: one before 1968 is after 2036 (RFC 4330, 3).
func timestamp(b []byte) (time.Time, bool, time.Duration) {
	if len(b) != 8 || binary.BigEndian.Uint64(b) == 0 {
		return time.Time{}, false, 0
	}
	seconds := int64(binary.BigEndian.Uint32(b))
	if b[0] < 0x80 {
		seconds += 1 << 32
	}
	return time.Unix(epoch+seconds, fraction(b[4:])).UTC(), true, 0
}

// longDate reads an NTP date of 128 bits (RFC 5905, 6), of none while the device
// is not synchronised.
func longDate(b []byte) (time.Time, bool, time.Duration) {
	if len(b) != 16 {
		return time.Time{}, false, 0
	}
	era, seconds := int64(int32(binary.BigEndian.Uint32(b))), int64(binary.BigEndian.Uint32(b[4:]))
	if era < 0 || era > 1 || era == 0 && seconds == 0 {
		return time.Time{}, false, 0
	}
	return time.Unix(epoch+era<<32+seconds, fraction(b[8:])).UTC(), true, 0
}

// fraction is the first 32 bits of a part of a second, in nanoseconds.
func fraction(b []byte) int64 {
	return int64(uint64(binary.BigEndian.Uint32(b)) * uint64(time.Second) >> 32)
}

// ItIsYou says that the clock compared with is the wrong one: at least three
// devices follow a server, and nearly all of them are as far from it as each other.
// by is how far they are ahead of it, and of how many they are.
func ItIsYou(all []*Clock, most time.Duration) (by time.Duration, of int, yes bool) {
	var apart []time.Duration
	for _, c := range all {
		if c != nil && c.State == layers.ClockSet && c.Date != nil && c.Date.Zone {
			apart = append(apart, c.Date.Apart)
		}
	}
	if len(apart) < 3 {
		return 0, 0, false
	}
	slices.Sort(apart)
	by = apart[len(apart)/2]
	for _, d := range apart {
		if (d - by).Abs() <= 2*time.Second {
			of++
		}
	}
	return by, of, by.Abs() > max(most, 2*time.Second) && of >= 3 && of*4 >= len(apart)*3
}
