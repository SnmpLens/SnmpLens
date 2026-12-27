// Package ntp speaks the Network Time Protocol to one server, to say what it is
// worth: versions 1 to 4, signed with a key or by NTS, and the load it takes
// (design/ntp.md). It keeps what a client throws away, a wrong answer saying more
// than none.
package ntp

import (
	"encoding/binary"
	"errors"
	"time"
)

// Port is where NTP is served, and KEPort where the keys of NTS are exchanged.
const (
	Port   = 123
	KEPort = 4460
)

// Mode is what a packet is for.
type Mode uint8

const (
	ModeNone Mode = iota // version 1 has no mode, and leaves the field at zero
	ModeActive
	ModePassive
	ModeClient
	ModeServer
	ModeBroadcast
	ModeControl
	ModePrivate
)

// NotSynchronised is the leap indicator of a clock that is not set.
const NotSynchronised = 3

// header is the length of a packet with nothing after it, in every version.
const header = 48

// Timestamp counts from 1900 in units of 2^-32 seconds, and starts again every 136
// years.
type Timestamp uint64

var epoch = time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC).Unix()

const era = int64(1) << 32

// Stamp is a time as a timestamp.
func Stamp(t time.Time) Timestamp {
	// Rounded up, so that what is read back is the nanosecond that was written.
	return Timestamp(uint64(t.Unix()-epoch)<<32 | (uint64(t.Nanosecond())<<32+uint64(time.Second)-1)/uint64(time.Second))
}

// Time is the time a timestamp stands for, in the era that puts it nearest to near.
// The zero timestamp is no time.
func (t Timestamp) Time(near time.Time) time.Time {
	if t == 0 {
		return time.Time{}
	}
	s := int64(t >> 32)
	n := near.Unix() - epoch - s
	if n >= 0 {
		n = (n + era/2) / era
	} else {
		n = (n - era/2) / era
	}
	return time.Unix(epoch+s+n*era, int64(uint64(uint32(t))*uint64(time.Second)>>32)).UTC()
}

// span reads the short format, seconds and their fraction on 16 bits each.
func span(v uint32) time.Duration {
	return time.Duration(uint64(v) * uint64(time.Second) >> 16)
}

func short(d time.Duration) uint32 {
	return uint32(uint64(d) << 16 / uint64(time.Second))
}

// Extension is a field after the header, as RFC 7822 has them.
type Extension struct {
	Type uint16
	Body []byte
	// at is where it begins in the packet it was read from.
	at int
}

// Packet is one as it goes on the wire.
type Packet struct {
	Leap      uint8
	Version   uint8
	Mode      Mode
	Stratum   uint8
	Poll      int8
	Precision int8
	// RootDelay may be negative before version 4.
	RootDelay      time.Duration
	RootDispersion time.Duration
	Reference      [4]byte
	Updated        Timestamp // when the server's clock was last set
	Origin         Timestamp
	Receive        Timestamp
	Transmit       Timestamp
	Extensions     []Extension
	// MAC is the key's number and the digest, 4 octets of zeros when the server says
	// that it does not accept ours, nil when there is none.
	MAC []byte
}

// Append writes a packet after b.
func (p *Packet) Append(b []byte) []byte {
	b = append(b, p.Leap<<6|p.Version&7<<3|byte(p.Mode)&7, p.Stratum, byte(p.Poll), byte(p.Precision))
	delay := short(p.RootDelay.Abs())
	if p.RootDelay < 0 {
		delay = -delay
	}
	b = binary.BigEndian.AppendUint32(b, delay)
	b = binary.BigEndian.AppendUint32(b, short(p.RootDispersion))
	b = append(b, p.Reference[:]...)
	for _, t := range []Timestamp{p.Updated, p.Origin, p.Receive, p.Transmit} {
		b = binary.BigEndian.AppendUint64(b, uint64(t))
	}
	for _, e := range p.Extensions {
		b = appendExtension(b, e.Type, e.Body)
	}
	return append(b, p.MAC...)
}

func appendExtension(b []byte, kind uint16, body []byte) []byte {
	n := (4 + len(body) + 3) &^ 3
	b = binary.BigEndian.AppendUint16(b, kind)
	b = binary.BigEndian.AppendUint16(b, uint16(n))
	b = append(b, body...)
	return append(b, make([]byte, n-4-len(body))...)
}

var (
	errShort     = errors.New("the packet is shorter than an NTP header")
	errExtension = errors.New("what follows the header cannot be read")
)

// The longest MAC of version 4, a key's number and 20 octets: anything longer is an
// extension field (RFC 7822, 3).
const maxMAC4 = 24

// The longest there is: what a domain controller of Windows signs with in version 3
// (MS-SNTP, 2.2.3), over the 68 octets of a SHA-512 digest. What a server sends is kept in
// the report for every question, and a datagram holds a thousand times that.
const maxMAC = 72

// Read reads a packet. One whose header is whole and what follows it not comes back
// with the error.
func Read(b []byte) (Packet, error) {
	if len(b) < header {
		return Packet{}, errShort
	}
	p := Packet{Leap: b[0] >> 6, Version: b[0] >> 3 & 7, Mode: Mode(b[0] & 7), Stratum: b[1], Poll: int8(b[2]), Precision: int8(b[3])}
	delay := binary.BigEndian.Uint32(b[4:])
	p.RootDelay = span(delay)
	if p.Version < 4 && int32(delay) < 0 {
		p.RootDelay = -span(-delay)
	}
	p.RootDispersion = span(binary.BigEndian.Uint32(b[8:]))
	copy(p.Reference[:], b[12:])
	for i, t := range []*Timestamp{&p.Updated, &p.Origin, &p.Receive, &p.Transmit} {
		*t = Timestamp(binary.BigEndian.Uint64(b[16+8*i:]))
	}
	at := header
	for p.Version >= 4 && len(b)-at > maxMAC4 {
		n := int(binary.BigEndian.Uint16(b[at+2:]))
		if n < 16 || n%4 != 0 || n > len(b)-at {
			return p, errExtension
		}
		p.Extensions = append(p.Extensions, Extension{Type: binary.BigEndian.Uint16(b[at:]), Body: b[at+4 : at+n], at: at})
		at += n
	}
	if rest := len(b) - at; rest > 0 {
		if rest < 4 || rest > maxMAC {
			return p, errExtension
		}
		p.MAC = b[at:]
	}
	return p, nil
}

// extension is the first of a type, nil when there is none.
func (p *Packet) extension(kind uint16) *Extension {
	for i := range p.Extensions {
		if p.Extensions[i].Type == kind {
			return &p.Extensions[i]
		}
	}
	return nil
}

// Nak says that the server answered that it does not accept the key.
func (p *Packet) Nak() bool {
	return len(p.MAC) == 4 && binary.BigEndian.Uint32(p.MAC) == 0
}

// Kiss is what a server that answers no time says instead, four letters: RATE for one
// that is asked too often, DENY, RSTR, NTSN. "" when it is no such answer: INIT and STEP
// are those of a server whose clock is not set yet, which gives the time it has.
func (p *Packet) Kiss() string {
	if p.Stratum != 0 || p.Mode == ModeControl || p.Mode == ModePrivate {
		return ""
	}
	if code := letters(p.Reference); code != "INIT" && code != "STEP" {
		return code
	}
	return ""
}

// letters is a reference written in letters, "" when it is not.
func letters(r [4]byte) string {
	n := 0
	for n < 4 && r[n] != 0 {
		if r[n] < 0x20 || r[n] > 0x7e {
			return ""
		}
		n++
	}
	for _, c := range r[n:] {
		if c != 0 {
			return ""
		}
	}
	return string(r[:n])
}
