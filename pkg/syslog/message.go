// Package syslog sends lines to a collector: RFC 5424, over UDP, TCP (RFC 6587) and TLS
// (RFC 5425).
//
// log/syslog is unavailable on Windows (//go:build !windows && !plan9), and the popular
// wrappers either fail to build there or, worse, compile cleanly and then return "Platform
// unsupported" at runtime, so CI stays green and delivery silently never happens. This is a
// small, explicit encoder over a plain net.Conn instead: no build tags, no dependency, the same
// on every system.
package syslog

import (
	"fmt"
	"strings"
	"time"
)

const (
	// nothing is the NILVALUE of any header field that cannot be filled.
	nothing = "-"
	// bom tells a collector that the text is UTF-8.
	bom = "\xEF\xBB\xBF"
)

// The facilities SnmpLens has a use for (RFC 5424, 6.2.1).
const (
	Daemon   = 3
	AuthPriv = 10
	Local0   = 16
)

// Facilities and Severities are their names, in their order, as a collector's file has them.
var (
	Facilities = [24]string{"kern", "user", "mail", "daemon", "auth", "syslog", "lpr", "news", "uucp", "cron", "authpriv", "ftp",
		"ntp", "audit", "alert", "clock", "local0", "local1", "local2", "local3", "local4", "local5", "local6", "local7"}
	Severities = [8]string{"emerg", "alert", "crit", "err", "warning", "notice", "info", "debug"}
)

// Message is one line.
type Message struct {
	Facility, Severity int
	At                 time.Time
	// Host, App, Proc and ID are the header's, "" for what is not said.
	Host, App, Proc, ID string
	// Data is what a program reads of it, none for a line without.
	Data []Param
	Text string
}

// Param is one of what is said for a program.
type Param struct{ Name, Value string }

var escaped = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `]`, `\]`)

// String is
//
//	<PRI>1 TIMESTAMP HOSTNAME APP-NAME PROCID MSGID STRUCTURED-DATA MSG
func (m Message) String() string {
	data := nothing
	if len(m.Data) > 0 {
		var b strings.Builder
		b.WriteString("[snmplens@0")
		for _, p := range m.Data {
			// The three characters of RFC 5424, 6.3.3, are what a parser needs, and the control
			// characters (Escape) what a reader does.
			b.WriteString(" " + p.Name + `="` + escaped.Replace(Escape(p.Value)) + `"`)
		}
		data = b.String() + "]"
	}
	return fmt.Sprintf("<%d>1 %s %s %s %s %s %s %s%s", m.Facility*8+m.Severity, m.At.UTC().Format("2006-01-02T15:04:05.000000Z"),
		word(m.Host, 255), word(m.App, 48), word(m.Proc, 128), word(m.ID, 32), data, bom, Escape(m.Text))
}

// Framed is a line as a stream carries it. RFC 6587's octet counting, which RFC 5425 mandates
// for TLS: without a framing rule a collector cannot tell where one message ends. The count is
// in OCTETS, so len() of the string: a rune count would desynchronise the collector on any
// summary that is not ASCII, and every one of our five locales can make one.
func Framed(line string) string { return fmt.Sprintf("%d %s", len(line), line) }

// word enforces the header's grammar: printable US-ASCII with no spaces. A host name with a
// space in it would silently shift every later field.
func word(s string, most int) string {
	var b strings.Builder
	for _, r := range s {
		if r < 33 || r > 126 {
			continue
		}
		b.WriteRune(r)
		if b.Len() >= most {
			break
		}
	}
	if b.Len() == 0 {
		return nothing
	}
	return b.String()
}

// Escape writes the control characters that give a syslog record its shape as they are typed,
// and leaves every other rune alone.
//
// The text and the values of the data are where UNTRUSTED TEXT reaches a line. A trap arrives
// from the network unauthenticated, its varbinds become the summary and the OID, and
// `isPrintableOctet` in pkg/snmp/client.go deliberately admits \n, \r and \t, so a device that
// sends a newline used to put one straight into the record. Measured against the real
// formatter: one event produced two lines, the second a well-formed RFC 5424 record claiming
// another host had accepted an admin login.
//
// The transport was never the weak part: a stream is counted (Framed) and UDP is one datagram a
// message, so a collector cannot desynchronise. The forgery lands where syslog usually ends up:
// written to a file, or read by anything line-oriented.
//
// ESCAPED, not stripped. An operator should be able to see that a device sent a newline;
// deleting it hides the attempt. TAB is kept because it has no framing meaning and does appear
// in legitimate sysDescr.
func Escape(s string) string {
	if !strings.ContainsFunc(s, breaks) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == 0:
			b.WriteString(`\0`)
		case breaks(r):
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// breaks reports the C0 controls and DEL, minus TAB.
func breaks(r rune) bool { return (r < 0x20 && r != '\t') || r == 0x7f }
