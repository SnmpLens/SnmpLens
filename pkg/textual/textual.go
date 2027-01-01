// Package textual reads and writes what SNMPv2-TC says octets may be: a text, and a date.
package textual

import (
	"encoding/binary"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Printable says that b is a text as it is: UTF-8 whose every character is
// seen, or one of the blanks that end a line.
func Printable(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	for _, r := range string(b) {
		if r == utf8.RuneError || !unicode.IsPrint(r) && r != '\t' && r != '\n' && r != '\r' {
			return false
		}
	}
	return true
}

// Text is b read as the text its definition says it is, and false when it is
// none. Agents written in C send the NUL that ends their strings, and those set
// up by hand hold letters of Latin-1, which SNMPv2-TC has no room for: one such
// letter between others is read, and several in a row are not, since a text in
// any other writing looks the same.
func Text(b []byte) (string, bool) {
	for len(b) > 0 && b[len(b)-1] == 0 {
		b = b[:len(b)-1]
	}
	if Printable(b) {
		return string(b), true
	}
	out := make([]rune, len(b))
	for i, c := range b {
		switch {
		case c < 0x80:
			if !Printable(b[i : i+1]) {
				return "", false
			}
		case !unicode.IsPrint(rune(c)) || i > 0 && b[i-1] >= 0x80:
			return "", false
		}
		out[i] = rune(c)
	}
	return string(out), true
}

// Hex is b in hexadecimal, as octets that are no text are shown.
func Hex(b []byte) string { return strings.ReplaceAll(fmt.Sprintf("% X", b), " ", ":") }

// Date is a DateAndTime: eight octets, or eleven with the time zone. What it
// does not hold is refused: agents say that they do not know by zeros.
type Date struct {
	Year, Month, Day, Hour, Minute, Second, Tenths int
	// Zoned says that the zone was given, East of UTC by so many minutes.
	Zoned bool
	East  int
}

// ReadDate reads one, and says whether it is one.
func ReadDate(b []byte) (Date, bool) {
	if len(b) != 8 && len(b) != 11 {
		return Date{}, false
	}
	d := Date{Year: int(b[0])<<8 | int(b[1]), Month: int(b[2]), Day: int(b[3]), Hour: int(b[4]), Minute: int(b[5]), Second: int(b[6]), Tenths: int(b[7])}
	// 60 is a leap second.
	if d.Year < 1 || d.Month < 1 || d.Month > 12 || d.Day < 1 || d.Hour > 23 || d.Minute > 59 || d.Second > 60 || d.Tenths > 9 {
		return Date{}, false
	}
	if last := time.Date(d.Year, time.Month(d.Month)+1, 0, 0, 0, 0, 0, time.UTC).Day(); d.Day > last {
		return Date{}, false
	}
	if len(b) == 11 {
		if b[8] != '+' && b[8] != '-' || b[9] > 14 || b[10] > 59 {
			return Date{}, false
		}
		if d.Zoned, d.East = true, int(b[9])*60+int(b[10]); b[8] == '-' {
			d.East = -d.East
		}
	}
	return d, true
}

// In is the moment it is, in the zone it gives, or in the one given when it
// gives none.
func (d Date) In(zone *time.Location) time.Time {
	if d.Zoned {
		if zone = time.UTC; d.East != 0 {
			zone = time.FixedZone("", d.East*60)
		}
	}
	return time.Date(d.Year, time.Month(d.Month), d.Day, d.Hour, d.Minute, d.Second, d.Tenths*int(time.Second/10), zone)
}

// String writes it with the largest first, so that two are compared at a
// glance, and says its zone only when the device did.
func (d Date) String() string {
	s := fmt.Sprintf("%04d-%02d-%02d %02d:%02d:%02d", d.Year, d.Month, d.Day, d.Hour, d.Minute, d.Second)
	if d.Tenths != 0 {
		s += fmt.Sprintf(".%d", d.Tenths)
	}
	switch east := d.East; {
	case !d.Zoned:
	case east == 0:
		s += " UTC"
	case east < 0:
		s += fmt.Sprintf(" -%02d:%02d", -east/60, -east%60)
	default:
		s += fmt.Sprintf(" +%02d:%02d", east/60, east%60)
	}
	return s
}

// dateRE is a date as String writes it, and as SNMPv2-TC does: 1992-5-26,13:30:15.0,-4:0.
var dateRE = regexp.MustCompile(`^(\d{1,4})-(\d{1,2})-(\d{1,2})[ T,] *(\d{1,2}):(\d{1,2}):(\d{1,2})(?:\.(\d))?(?:[ ,]? *(UTC|Z|[+-]\d{1,2}:\d{1,2}))?$`)

// ParseDate is the octets of a date a person wrote, and false when it is none.
func ParseDate(s string) ([]byte, bool) {
	m := dateRE.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return nil, false
	}
	n := func(s string) byte {
		v, _ := strconv.ParseUint(s, 10, 8) // two digits at most, or none
		return byte(v)
	}
	year, _ := strconv.ParseUint(m[1], 10, 16)
	b := append(binary.BigEndian.AppendUint16(nil, uint16(year)), n(m[2]), n(m[3]), n(m[4]), n(m[5]), n(m[6]), n(m[7]))
	switch zone := m[8]; zone {
	case "":
	case "UTC", "Z":
		b = append(b, '+', 0, 0)
	default:
		h, min, _ := strings.Cut(zone[1:], ":")
		b = append(b, zone[0], n(h), n(min))
	}
	_, ok := ReadDate(b)
	return b, ok
}

// Spans are lengths of time as SNMP counts them, in hundredths of a second (TimeTicks).
var (
	clockRE = regexp.MustCompile(`^(?:(\d{1,4})\s*d(?:ays?)?[ ,]*)?(\d{1,6}):([0-5]?\d):([0-5]?\d)(?:[.,](\d{1,2}))?$`)
	partsRE = regexp.MustCompile(`^(?:(\d{1,4})\s*d)?\s*(?:(\d{1,6})\s*h)?\s*(?:(\d{1,8})\s*m(?:in)?)?\s*(?:(\d{1,9})(?:[.,](\d{1,2}))?\s*s)?$`)
)

// ParseSpan reads one a person wrote, 1d 02:30:00 or as SpanText and the results write it,
// 1d 2h 30m 0s. A number alone is none: it is ticks already.
func ParseSpan(s string) (ticks uint32, ok bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	m := clockRE.FindStringSubmatch(s)
	if m == nil {
		m = partsRE.FindStringSubmatch(s)
	}
	if m == nil || s == "" {
		return 0, false
	}
	total := uint64(0)
	for i, each := range []uint64{86400, 3600, 60, 1} {
		n, _ := strconv.ParseUint(m[i+1], 10, 32) // none is none of them
		total += n * each * 100
	}
	hundredths, _ := strconv.ParseUint((m[5] + "00")[:2], 10, 8)
	if total += hundredths; total > math.MaxUint32 {
		return 0, false
	}
	return uint32(total), true
}

// SpanText writes one: 00:05:30, with its days before it and its hundredths after it when it has
// some.
func SpanText(ticks uint32) string {
	s := ticks / 100
	out := fmt.Sprintf("%02d:%02d:%02d", s/3600%24, s/60%60, s%60)
	if d := s / 86400; d > 0 {
		out = fmt.Sprintf("%dd %s", d, out)
	}
	if h := ticks % 100; h > 0 {
		out += fmt.Sprintf(".%02d", h)
	}
	return out
}
