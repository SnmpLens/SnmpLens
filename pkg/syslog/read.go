package syslog

import (
	"bytes"
	"math"
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"SnmpLens/pkg/finding"
)

// The two ways a line is written.
const (
	RFC5424 = "5424"
	// RFC3164 is what came before it, which that RFC describes more than it decides: the date
	// has no year and no zone, and each make has a way of its own.
	RFC3164 = "3164"
)

// Line is what a collector received, read as far as it can be.
type Line struct {
	// Format is one of the two, "" for a line that is neither.
	Format string `json:"format,omitempty"`
	// Priority is what it begins with, -1 when it begins with none.
	Priority int `json:"priority"`
	// At is its own date, zero for none, and Zoned whether it says of which zone.
	At    time.Time `json:"at,omitzero"`
	Zoned bool      `json:"zoned,omitempty"`
	Host  string    `json:"host,omitempty"`
	App   string    `json:"app,omitempty"`
	Proc  string    `json:"proc,omitempty"`
	ID    string    `json:"id,omitempty"`
	// Data is what RFC 5424 has for programs, as it was written.
	Data string `json:"data,omitempty"`
	Text string `json:"text,omitempty"`

	// unset and lost are what a Cisco says of its own clock, and elsewhere is a zone it names
	// that nothing says where is.
	unset, lost, elsewhere bool
}

// Facility and Severity are its priority's, -1 for one that is none.
func (l *Line) Facility() int {
	if l.Priority < 0 || l.Priority > maxPriority {
		return -1
	}
	return l.Priority / 8
}

func (l *Line) Severity() int {
	if l.Priority < 0 || l.Priority > maxPriority {
		return -1
	}
	return l.Priority % 8
}

// maxPriority is the last facility at the last severity.
const maxPriority = 23*8 + 7

// Read reads a line received at a moment, which is what gives a year to a date without one,
// and the zone of this computer to one that says none.
func Read(raw []byte, at time.Time) Line {
	s := string(bytes.TrimRight(raw, "\r\n\x00"))
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	l := Line{Priority: -1}
	rest := s
	if n, after, ok := priority(s); ok {
		l.Priority, rest = n, after
	}
	if after, ok := strings.CutPrefix(rest, "1 "); ok && l.Priority >= 0 && l.new(after) {
		return l
	}
	if l.old(rest, at) {
		return l
	}
	l.Text = Escape(rest)
	return l
}

func priority(s string) (int, string, bool) {
	inside, after, ok := strings.Cut(strings.TrimPrefix(s, "<"), ">")
	if !ok || s[0] != '<' || inside == "" || len(inside) > 3 {
		return 0, "", false
	}
	n, err := strconv.ParseUint(inside, 10, 16)
	return int(n), after, err == nil
}

// new reads what RFC 5424 puts after the version, and says whether it is that.
func (l *Line) new(s string) bool {
	var head [5]string
	for i := range head {
		var ok bool
		if head[i], s, ok = strings.Cut(s, " "); !ok || head[i] == "" {
			return false
		}
	}
	var at time.Time
	if head[0] != nothing {
		var err error
		if at, err = time.Parse(time.RFC3339Nano, head[0]); err != nil {
			return false
		}
	}
	data, text, ok := structured(s)
	if !ok {
		return false
	}
	said := func(s string) string {
		if s == nothing {
			return ""
		}
		return Escape(s)
	}
	l.Format, l.At, l.Zoned = RFC5424, at, !at.IsZero()
	l.Host, l.App, l.Proc, l.ID, l.Data = said(head[1]), said(head[2]), said(head[3]), said(head[4]), said(data)
	// rsyslog begins the text with the space RFC 3164 has before it.
	l.Text = Escape(strings.TrimPrefix(strings.TrimPrefix(text, bom), " "))
	return true
}

// structured is the data a line has for programs, and what is after it.
func structured(s string) (data, after string, ok bool) {
	if s == nothing || strings.HasPrefix(s, nothing+" ") {
		return nothing, strings.TrimPrefix(s[1:], " "), true
	}
	end := 0
	for end < len(s) && s[end] == '[' {
		quoted, closed := false, false
		for end++; end < len(s) && !closed; end++ {
			switch c := s[end]; {
			case c == '\\' && quoted:
				end++
			case c == '"':
				quoted = !quoted
			case c == ']' && !quoted:
				closed = true
			}
		}
		if !closed {
			return "", "", false
		}
	}
	if end == 0 || end > len(s) || end < len(s) && s[end] != ' ' {
		return "", "", false
	}
	return s[:end], strings.TrimPrefix(s[end:], " "), true
}

// old reads what comes before RFC 5424, as the makes write it:
//
//	Dec 27 01:02:03 sw1 snmpd[412]: text
//	Dec 27 2026 01:02:03 sw1 : %ASA-6-302013: text
//	2026-12-27T01:02:03+01:00 sw1 snmpd[412]: text
//	45: sw1: *Mar  1 00:00:12.345 UTC: %SYS-5-CONFIG_I: text
//
// and says whether there is a date, without which it is nothing that can be told.
func (l *Line) old(s string, at time.Time) bool {
	rest := s
	numbered := false
	// A Cisco numbers its lines, then may name itself.
	if n, after, ok := strings.Cut(rest, ": "); ok && digits(n) {
		rest, numbered = after, true
	}
	date, after, ok := l.date(rest, at)
	if !ok && (numbered || l.Priority >= 0) {
		host, more, named := strings.Cut(rest, ": ")
		if named && isHost(host) {
			if date, after, ok = l.date(more, at); ok {
				l.Host = host
			}
		}
	}
	if !ok {
		return false
	}
	l.Format, l.At = RFC3164, date
	if text, cisco := strings.CutPrefix(after, ": "); cisco {
		l.body(text)
		return true
	}
	after = strings.TrimPrefix(after, " ")
	if host, more, ok := strings.Cut(after, " "); ok && isHost(host) && l.Host == "" {
		l.Host, after = host, strings.TrimPrefix(more, ": ")
	}
	l.body(after)
	return true
}

func digits(s string) bool {
	return s != "" && len(s) <= 12 && strings.Trim(s, "0123456789") == ""
}

// isHost tells a name or an address from a tag, which ends with a colon or has a number in
// brackets.
func isHost(s string) bool {
	if _, err := netip.ParseAddr(s); err == nil {
		return true
	}
	return s != "" && len(s) <= 255 && !strings.ContainsFunc(s, func(r rune) bool {
		return r != '.' && r != '-' && r != '_' && (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z')
	})
}

// body is the tag and the text.
func (l *Line) body(s string) {
	tag, text, ok := strings.Cut(s, ":")
	if name, more, named := strings.Cut(tag, "["); named && strings.HasSuffix(more, "]") {
		tag, l.Proc = name, Escape(strings.TrimSuffix(more, "]"))
	}
	if !ok || tag == "" || len(tag) > 48 || strings.ContainsAny(tag, " \t=\"") {
		l.Proc, l.Text = "", Escape(s)
		return
	}
	l.App, l.Text = Escape(tag), Escape(strings.TrimPrefix(text, " "))
}

// date reads the one a line begins with.
func (l *Line) date(s string, now time.Time) (at time.Time, after string, ok bool) {
	word, after, _ := strings.Cut(s, " ")
	if at, err := time.Parse(time.RFC3339Nano, word); err == nil {
		l.Zoned = true
		return at, " " + after, true
	}
	// What a Cisco puts before the date of a clock it does not trust.
	unset, lost := strings.HasPrefix(s, "*"), strings.HasPrefix(s, ".")
	if unset || lost {
		s = s[1:]
	}
	f := strings.Fields(s[:min(len(s), 40)])
	if len(f) < 3 {
		return at, "", false
	}
	month, err := time.Parse("Jan", f[0])
	day, bad := strconv.Atoi(f[1])
	if err != nil || bad != nil || day < 1 || day > 31 {
		return at, "", false
	}
	year, clock := 0, 2
	if n, err := strconv.Atoi(f[2]); err == nil && len(f[2]) == 4 && len(f) > 3 {
		year, clock = n, 3
	}
	written := strings.TrimSuffix(f[clock], ":")
	hour, err := time.Parse("15:04:05", written) // which takes a fraction too
	if err != nil {
		return at, "", false
	}
	// What follows is found in the line itself: its spaces count.
	after = s[strings.Index(s, written)+len(written):]
	zone := now.Location()
	if name, more, ok := strings.Cut(strings.TrimPrefix(after, " "), ": "); ok && isZone(name) {
		l.Zoned, after = true, ": "+more
		own, _ := now.Zone()
		switch name {
		case "UTC", "GMT", "Z":
			zone = time.UTC
		case own:
		default:
			l.elsewhere = true
		}
	}
	date := func(year int) time.Time {
		return time.Date(year, month.Month(), day, hour.Hour(), hour.Minute(), hour.Second(), hour.Nanosecond(), zone)
	}
	at = date(year)
	if year == 0 {
		// The year that puts it nearest to now: in the first days of January, December's lines
		// are of the year before.
		at = date(now.Year())
		for _, y := range []int{now.Year() - 1, now.Year() + 1} {
			if other := date(y); other.Sub(now).Abs() < at.Sub(now).Abs() {
				at = other
			}
		}
	}
	if at.Day() != day {
		return time.Time{}, "", false // the 31st of a month that has 30
	}
	l.unset, l.lost = unset, lost
	return at, after, true
}

// isZone tells the short name of a zone, as CEST is.
func isZone(s string) bool {
	return s != "" && len(s) <= 5 && strings.Trim(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") == ""
}

// What is said of a line, and how much it may be out.
const (
	// late is how far from now a date may be: the seconds a device takes to send one, and the
	// little its clock is out.
	late = time.Minute
	// oldLong and newLong are the longest a collector has to take, RFC 3164's and what RFC
	// 5424 asks of it.
	oldLong, newLong = 1024, 2048
)

// Judge says what is wrong with a line that came from an address at a moment. What it finds
// are the reasons a line is lost, is filed under another machine, or is not found by its
// date.
func Judge(raw []byte, l *Line, from netip.Addr, at time.Time) []finding.Finding {
	var out []finding.Finding
	add := func(grade finding.Grade, code string, args ...any) {
		out = append(out, finding.Finding{Grade: grade, Code: code, Args: args})
	}
	switch {
	case l.Priority < 0:
		add(finding.Bad, "noPriority")
	case l.Priority > maxPriority:
		add(finding.Bad, "priority", "priority", l.Priority)
	}
	if l.Format == "" {
		add(finding.Warn, "noHeader")
	} else {
		l.judgeDate(at, add)
		l.judgeHost(from, add)
	}
	if !utf8.Valid(raw) {
		add(finding.Warn, "notText")
	}
	if n := bytes.IndexFunc(bytes.TrimRight(raw, "\r\n\x00"), breaks); n >= 0 {
		add(finding.Warn, "control", "place", n+1)
	}
	most := oldLong
	if l.Format == RFC5424 {
		most = newLong
	}
	if len(raw) > most {
		add(finding.Warn, "long", "octets", len(raw), "most", most)
	}
	return out
}

func (l *Line) judgeDate(at time.Time, add func(finding.Grade, string, ...any)) {
	switch {
	case l.At.IsZero():
		add(finding.Warn, "noDate")
		return
	case l.unset:
		add(finding.Warn, "clockUnset")
	case l.lost:
		add(finding.Warn, "clockLost")
	}
	if !l.Zoned {
		add(finding.Note, "noZone")
	}
	if l.unset {
		return // how far it is out says nothing more
	}
	out := l.At.Sub(at)
	const step = 15 * time.Minute // what zones are apart by
	zones := out.Round(step)
	switch {
	case out.Abs() <= late:
	case l.elsewhere && (out-zones).Abs() <= late && zones.Abs() <= 26*time.Hour:
	case (out-zones).Abs() <= late && zones.Abs() <= 14*time.Hour:
		add(finding.Warn, "zone", "seconds", int(zones.Abs().Seconds()), "ahead", ahead(out))
	default:
		add(finding.Warn, "clock", "seconds", int(math.Round(out.Abs().Seconds())), "ahead", ahead(out))
	}
}

// ahead is said as a word: a sentence is written for each way.
func ahead(d time.Duration) string {
	if d > 0 {
		return "yes"
	}
	return "no"
}

func (l *Line) judgeHost(from netip.Addr, add func(finding.Grade, string, ...any)) {
	name, _, _ := strings.Cut(strings.ToLower(l.Host), ".")
	switch said, err := netip.ParseAddr(l.Host); {
	case l.Host == "":
		add(finding.Warn, "noHost")
	case err == nil && said.Unmap() != from.Unmap():
		add(finding.Note, "otherAddress", "said", l.Host, "from", from.Unmap().String())
	case name == "localhost" || err == nil && said.IsLoopback() && !from.IsLoopback():
		add(finding.Warn, "localhost", "said", l.Host)
	}
}
