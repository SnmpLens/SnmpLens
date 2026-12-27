package syslog

import (
	"bufio"
	"bytes"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"SnmpLens/pkg/finding"
)

var paris = time.FixedZone("CET", 3600)

// received is when the lines of these tests come: a Sunday at one in the morning.
var received = time.Date(2026, 12, 27, 1, 2, 5, 0, paris)

func codes(list []finding.Finding) string {
	var out []string
	for _, f := range list {
		out = append(out, f.Code)
	}
	return strings.Join(out, " ")
}

// The lines are as the makes write them.
func TestALineIsReadWhoeverWroteIt(t *testing.T) {
	at := func(h, m, s int) time.Time { return time.Date(2026, 12, 27, h, m, s, 0, paris) }
	for name, c := range map[string]struct {
		line  string
		want  Line
		wrong string
	}{
		"RFC 5424": {`<165>1 2026-12-27T00:02:03.5Z sw1.example evntslog 412 ID47 [ex@1 a="b\"]c"][o@2] ` + bom + `It – works`,
			Line{Format: "5424", Priority: 165, At: at(1, 2, 3).Add(500 * time.Millisecond), Zoned: true, Host: "sw1.example", App: "evntslog", Proc: "412", ID: "ID47", Data: `[ex@1 a="b\"]c"][o@2]`, Text: "It – works"}, ""},
		"RFC 5424, nothing said": {"<13>1 - - - - - -", Line{Format: "5424", Priority: 13}, "noDate noHost"},
		"Linux":                  {"<30>Dec 27 01:02:03 srv1 systemd[1]: Started x.", Line{Format: "3164", Priority: 30, At: at(1, 2, 3), Host: "srv1", App: "systemd", Proc: "1", Text: "Started x."}, "noZone"},
		"rsyslog, dated":         {"<13>2026-12-27T01:02:03.25+01:00 srv1 su: hello", Line{Format: "3164", Priority: 13, At: at(1, 2, 3).Add(250 * time.Millisecond), Zoned: true, Host: "srv1", App: "su", Text: "hello"}, ""},
		"Cisco IOS": {"<189>45: Dec 27 01:02:03.123: %SYS-5-CONFIG_I: Configured from console",
			Line{Format: "3164", Priority: 189, At: at(1, 2, 3).Add(123 * time.Millisecond), App: "%SYS-5-CONFIG_I", Text: "Configured from console"}, "noZone noHost"},
		"Cisco IOS, named, never set": {"<189>46: sw1: *Mar  1 00:00:12.000: %SYS-5-RESTART: up", Line{Format: "3164", Priority: 189, At: time.Date(2027, 3, 1, 0, 0, 12, 0, paris), Host: "sw1", App: "%SYS-5-RESTART", Text: "up"}, "clockUnset noZone"},
		"Cisco IOS, NTP lost, in UTC": {"<189>47: .Dec 27 00:02:03 UTC: %SYS-6-X: y", Line{Format: "3164", Priority: 189, At: at(1, 2, 3), Zoned: true, App: "%SYS-6-X", Text: "y"}, "clockLost noHost"},
		"Cisco IOS, elsewhere":        {"<189>48: Dec 26 16:02:03 PST: %SYS-6-X: y", Line{Format: "3164", Priority: 189, At: time.Date(2026, 12, 26, 16, 2, 3, 0, paris), Zoned: true, App: "%SYS-6-X", Text: "y"}, "noHost"},
		"Cisco ASA":                   {"<166>Dec 27 2026 01:02:03 fw1 : %ASA-6-302013: Built", Line{Format: "3164", Priority: 166, At: at(1, 2, 3), Host: "fw1", App: "%ASA-6-302013", Text: "Built"}, "noZone"},
		"FortiGate":                   {`<189>date=2026-12-27 time=01:02:03 devname="fw2" type="event"`, Line{Priority: 189, Text: `date=2026-12-27 time=01:02:03 devname="fw2" type="event"`}, "noHeader"},
		"MikroTik":                    {"<30>system,info,account user admin logged in", Line{Priority: 30, Text: "system,info,account user admin logged in"}, "noHeader"},
		"in UTC, and not said":        {"<13>Dec 27 00:02:03 srv1 su: x", Line{Format: "3164", Priority: 13, At: at(0, 2, 3), Host: "srv1", App: "su", Text: "x"}, "noZone zone"},
		"ten minutes late":            {"<13>1 2026-12-27T00:52:05+01:00 a b - - - x", Line{Format: "5424", Priority: 13, At: at(0, 52, 5), Zoned: true, Host: "a", App: "b", Text: "x"}, "clock"},
		"of the year before":          {"<13>Jan  1 01:02:03 srv1 su: x", Line{Format: "3164", Priority: 13, At: time.Date(2027, 1, 1, 1, 2, 3, 0, paris), Host: "srv1", App: "su", Text: "x"}, "noZone clock"},
		"no priority":                 {"hello", Line{Priority: -1, Text: "hello"}, "noPriority noHeader"},
		"a priority too high":         {"<999>hello", Line{Priority: 999, Text: "hello"}, "priority noHeader"},
		"no tag":                      {"<13>Dec 27 01:02:03 srv1 just words: and more", Line{Format: "3164", Priority: 13, At: at(1, 2, 3), Host: "srv1", Text: "just words: and more"}, "noZone"},
		"from this very computer":     {"<13>Dec 27 01:02:03 localhost su: x", Line{Format: "3164", Priority: 13, At: at(1, 2, 3), Host: "localhost", App: "su", Text: "x"}, "noZone localhost"},
		"relayed":                     {"<13>Dec 27 01:02:03 10.9.9.9 su: x", Line{Format: "3164", Priority: 13, At: at(1, 2, 3), Host: "10.9.9.9", App: "su", Text: "x"}, "noZone otherAddress"},
		"Latin-1":                     {"<13>Dec 27 01:02:03 srv1 su: caf\xe9", Line{Format: "3164", Priority: 13, At: at(1, 2, 3), Host: "srv1", App: "su", Text: "caf\uFFFD"}, "noZone notText"},
		"two lines in one":            {"<13>Dec 27 01:02:03 srv1 su: a\n<13>b\n", Line{Format: "3164", Priority: 13, At: at(1, 2, 3), Host: "srv1", App: "su", Text: `a\n<13>b`}, "noZone control"},
		"too long":                    {"<13>Dec 27 01:02:03 srv1 su: " + strings.Repeat("x", 1000), Line{Format: "3164", Priority: 13, At: at(1, 2, 3), Host: "srv1", App: "su", Text: strings.Repeat("x", 1000)}, "noZone long"},
	} {
		got := Read([]byte(c.line), received)
		if wrong := codes(Judge([]byte(c.line), &got, netip.MustParseAddr("10.0.0.1"), received)); wrong != c.wrong {
			t.Errorf("%s: %q, not %q", name, wrong, c.wrong)
		}
		if !got.At.Equal(c.want.At) {
			t.Errorf("%s: at %v, not %v", name, got.At, c.want.At)
		}
		got.At, c.want.At, got.unset, got.lost, got.elsewhere = time.Time{}, time.Time{}, false, false, false
		if got != c.want {
			t.Errorf("%s:\n%+v\n%+v", name, got, c.want)
		}
	}
}

// What SnmpLens writes is read back as it was meant.
func TestWhatIsSentIsReadBack(t *testing.T) {
	m := Message{Facility: Local0, Severity: 4, At: received, Host: "a", App: "b", Proc: "1", ID: "c", Data: []Param{{"x", `q"]\`}}, Text: "one\ntwo"}
	l := Read([]byte(m.String()), received)
	if l.Facility() != Local0 || l.Severity() != 4 || !l.At.Equal(received) || l.Text != `one\ntwo` || l.Data != `[snmplens@0 x="q\"\]\\"]` {
		t.Errorf("%+v", l)
	}
	for _, old := range []bool{false, true} {
		for _, octets := range []int{0, 1500} {
			line := Try{Old: old, Lines: 1, Octets: octets}.line(&TryReport{Mark: "AB12"}, Counted, 1)
			l := Read([]byte(line), time.Now())
			if l.App != "SnmpLens" || l.Severity() != 0 || !strings.HasPrefix(l.Text, "TEST AB12: line 1 of 1, framed by its length") || time.Since(l.At).Abs() > 2*time.Second {
				t.Errorf("%+v", l)
			}
			if octets > 0 && (len(line) != octets || !strings.HasSuffix(line, " END")) {
				t.Errorf("%d octets: %q", len(line), line[len(line)-10:])
			}
		}
	}
}

func TestLinesAreToldApart(t *testing.T) {
	r := bufio.NewReader(strings.NewReader("5 <13>a<13>b\n\r\n12 <13>c\nd e f7 x\n3 <1"))
	var got []string
	for {
		raw, framing, err := next(r)
		if len(raw) > 0 {
			got = append(got, fmt.Sprintf("%s %q", framing, raw))
		}
		if err != nil {
			got = append(got, err.Error())
			break
		}
	}
	want := []string{`count "<13>a"`, `newline "<13>b\n"`, `count "<13>c\nd e f7"`, `newline " x\n"`, `count "<1"`, "unexpected EOF"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

func FuzzRead(f *testing.F) {
	for _, s := range []string{"<13>1 - - - - [a b=\"c\"] x", "<189>45: sw1: *Mar  1 00:00:12.345 UTC: %SYS-5-X: y", "<13>Feb 29 01:02:03 a b[1]: c", "7 <13>a b", "<13>1 2026-12-27T00:02:03Z a b c d ["} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		l := Read(raw, received)
		Judge(raw, &l, netip.MustParseAddr("::1"), received)
		for _, s := range []string{l.Host, l.App, l.Proc, l.ID, l.Data, l.Text} {
			if !utf8.ValidString(s) || strings.ContainsFunc(s, breaks) {
				t.Fatalf("%q of %q", s, raw)
			}
		}
		r := bufio.NewReaderSize(bytes.NewReader(raw), 4096)
		for {
			if _, _, err := next(r); err != nil {
				break
			}
		}
	})
}
