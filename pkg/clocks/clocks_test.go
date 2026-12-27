package clocks

import (
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/portmap"
)

var asked = time.Date(2026, 12, 26, 20, 14, 3, 0, time.UTC)

// read is what is read of a device that answers after 40 ms.
func read(answers ...*Answer) (*Clock, []string) {
	return Read(answers, asked, asked.Add(40*time.Millisecond))
}

func date(b ...byte) *Answer { return &Answer{OID: "." + First[0] + ".0", Octets: b} }

// What time a device says it is, in each way there is to say it.
func TestWhatTimeADeviceSays(t *testing.T) {
	cisco := func(b ...byte) *Answer { return &Answer{OID: First[1] + ".0", Octets: b} }
	long := func(b ...byte) *Answer { return &Answer{OID: First[2] + ".0", Octets: b} }
	// 2026-12-26 20:14:03.5 UTC, in seconds since 1900.
	ntp := []byte{0xEE, 0xDA, 0x9E, 0x8B, 0x80, 0, 0, 0}
	paris := []byte{0x07, 0xEA, 12, 26, 21, 14, 3, 5, '+', 1, 0}
	for what, c := range map[string]struct {
		answers []*Answer
		at      string // "" for none
		zone    bool
		from    From
	}{
		"with a zone":                {[]*Answer{date(paris...)}, "2026-12-26T21:14:03.5+01:00", true, SystemDate},
		"west of Greenwich":          {[]*Answer{date(0x07, 0xEA, 12, 26, 16, 44, 3, 0, '-', 3, 30)}, "2026-12-26T16:44:03-03:30", true, SystemDate},
		"without one":                {[]*Answer{date(paris[:8]...)}, "2026-12-26T21:14:03.5Z", false, SystemDate},
		"a Cisco's":                  {[]*Answer{nil, cisco(ntp...)}, "2026-12-26T20:14:03.5Z", true, CiscoClock},
		"a Cisco's after 2036":       {[]*Answer{nil, cisco(0, 0, 0, 1, 0, 0, 0, 0)}, "2036-02-07T06:28:17Z", true, CiscoClock},
		"NTPv4-MIB's":                {[]*Answer{nil, nil, long(append([]byte{0, 0, 0, 0}, append(ntp, 0, 0, 0, 0)...)...)}, "2026-12-26T20:14:03.5Z", true, NTPDate},
		"two, one of them somewhere": {[]*Answer{date(paris[:8]...), cisco(ntp...)}, "2026-12-26T20:14:03.5Z", true, CiscoClock},
		"two that say where":         {[]*Answer{date(paris...), cisco(ntp...)}, "2026-12-26T21:14:03.5+01:00", true, SystemDate},
		"two, neither set":           {[]*Answer{date(paris[:8]...), cisco(make([]byte, 8)...)}, "2026-12-26T21:14:03.5Z", false, SystemDate},
		"a leap second":              {[]*Answer{date(0x07, 0xE0, 12, 31, 23, 59, 60, 0, '+', 0, 0)}, "2017-01-01T00:00:00Z", true, SystemDate},
		"an agent that has none":     {[]*Answer{date(0, 0, 1, 1, 0, 0, 0, 0)}, "", false, 0},
		"of no such month":           {[]*Answer{date(0x07, 0xEA, 13, 26, 21, 14, 3, 5)}, "", false, 0},
		"of no such zone":            {[]*Answer{date(0x07, 0xEA, 12, 26, 21, 14, 3, 5, 'x', 1, 0)}, "", false, 0},
		"of another length":          {[]*Answer{date(paris[:7]...), nil, long()}, "", false, 0},
		"the next object":            {[]*Answer{{OID: "1.3.6.1.2.1.25.1.3.0", Octets: paris}}, "", false, 0},
		"nothing at all":             {nil, "", false, 0},
	} {
		got, roots := read(c.answers...)
		if got.Date == nil {
			if c.at != "" {
				t.Errorf("%s: nothing", what)
			}
			continue
		}
		if at := got.Date.At.Format(time.RFC3339Nano); at != c.at || got.Date.Zone != c.zone || got.Date.From != c.from || roots != nil || got.Told {
			t.Errorf("%s: %s from %v, zone %v, then %v", what, at, got.Date.From, got.Date.Zone, roots)
		}
	}
}

// How far it is from who asks, within what the answer took and what the device can
// say: a clock that gives whole seconds and is right is not off.
func TestHowFarAClockIs(t *testing.T) {
	whole := func(second byte) *Date {
		c, _ := read(date(0x07, 0xEA, 12, 26, 20, 14, second, 0, '+', 0, 0))
		return c.Date
	}
	if d := whole(3); d.Off(0) || d.Within != 520*time.Millisecond || d.Apart != 480*time.Millisecond {
		t.Errorf("on time: %v within %v", d.Apart, d.Within)
	}
	if d := whole(4); !d.Off(0) || d.Off(time.Second) {
		t.Errorf("a second ahead: %v within %v", d.Apart, d.Within)
	}
	if d := whole(0); !d.Off(time.Second) || d.Off(5*time.Second) || d.Apart > 0 {
		t.Errorf("three seconds behind: %v within %v", d.Apart, d.Within)
	}
	// Nobody can tell without the zone, and nothing is nothing.
	if c, _ := read(date(0x07, 0xEA, 12, 26, 3, 0, 0, 0)); c.Date.Off(0) || (*Date)(nil).Off(0) {
		t.Error("off, from a time that is nowhere")
	}
}

// Which tables are walked, and what the device measures of its servers.
func TestHowAClockIsKept(t *testing.T) {
	cisco, ntp := &Answer{OID: First[3] + ".1.1.0"}, &Answer{OID: First[4] + ".1.1.0"}
	if c, roots := read(nil, nil, nil, cisco); !c.Told || len(roots) != len(layers.CiscoTimeRoots)+1 {
		t.Errorf("a Cisco: %v, %v", c.Told, roots)
	}
	if c, roots := read(nil, nil, nil, cisco, ntp); !c.Told || len(roots) != len(layers.CiscoTimeRoots)+len(layers.TimeRoots)+2 {
		t.Errorf("both: %v, %v", c.Told, roots)
	}
	pdu := func(oid string, v any) gosnmp.SnmpPDU { return gosnmp.SnmpPDU{Name: "." + oid, Value: v} }
	peer := func(c, i string) string { return "1.3.6.1.4.1.9.9.168.1.2.1.1." + c + "." + i }
	c := &Clock{}
	c.Keep(portmap.Walk{
		pdu("1.3.6.1.4.1.9.9.168.1.1.1.0", 0), pdu("1.3.6.1.4.1.9.9.168.1.1.2.0", 3), pdu("1.3.6.1.4.1.9.9.168.1.1.9.0", 7),
		pdu(peer("3", "7"), "10.0.0.5"), pdu(peer("3", "8"), "10.0.0.6"), pdu(peer("3", "9"), "10.0.0.7"),
		pdu(peer("21", "7"), 255), pdu(peer("21", "8"), 0), pdu(peer("21", "9"), 0),
		pdu(peer("23", "7"), []byte{0xFF, 0xFF, 0x80, 0}), pdu(peer("23", "8"), []byte{0, 0, 0, 0}), pdu(peer("23", "9"), []byte{0, 2, 0, 0}),
	})
	if c.State != layers.ClockSet || c.Stratum != 3 || len(c.Servers) != 3 || c.Follows() == nil || c.Follows().Server.String() != "10.0.0.5" {
		t.Fatalf("%+v", c)
	}
	if a, b, d := c.Servers[0].Offset, c.Servers[1].Offset, c.Servers[2].Offset; a == nil || *a != -500*time.Millisecond || b != nil || d == nil || *d != 2*time.Second {
		t.Errorf("the servers are %v, %v and %v ahead", a, b, d)
	}
	assoc := func(c string) string { return "1.3.6.1.2.1.197.1.3.1.1." + c + ".1" }
	for said, want := range map[string]time.Duration{"0.032 ms": 32 * time.Microsecond, "-1.5 s": -1500 * time.Millisecond, "12us\x00": 12 * time.Microsecond, "3": 0, "soon": 0, "1 day": 0, "": 0} {
		c := &Clock{}
		c.Keep(portmap.Walk{pdu("1.3.6.1.2.1.197.1.2.1.0", 5), pdu(assoc("5"), []byte{10, 0, 0, 5}), pdu(assoc("6"), []byte(said))})
		if len(c.Servers) != 1 || (want == 0) != (c.Servers[0].Offset == nil) || want != 0 && *c.Servers[0].Offset != want {
			t.Errorf("%q: %+v", said, c.Servers)
		}
	}
	if (&Clock{}).Follows() != nil {
		t.Error("follows somebody")
	}
}

// When the devices that follow a server agree with each other and not with this
// computer, it is this computer that is wrong.
func TestWhoseClockIsWrong(t *testing.T) {
	device := func(state layers.Clock, zone bool, apart time.Duration) *Clock {
		return &Clock{State: state, Date: &Date{Zone: zone, Apart: apart}}
	}
	set := func(apart ...time.Duration) (out []*Clock) {
		for _, d := range apart {
			out = append(out, device(layers.ClockSet, true, d))
		}
		return out
	}
	const minute = time.Minute
	for what, c := range map[string]struct {
		all []*Clock
		of  int // 0 when it is not
	}{
		"three that agree":            {set(minute, minute+time.Second, minute), 3},
		"with one of its own":         {set(-3*minute, minute, minute, minute), 3},
		"two are not enough":          {set(minute, minute), 0},
		"nobody follows a server":     {[]*Clock{device(layers.ClockAdrift, true, minute), device(layers.ClockUntold, true, minute), device(layers.ClockAdrift, true, minute)}, 0},
		"nobody says where":           {[]*Clock{device(layers.ClockSet, false, minute), device(layers.ClockSet, false, minute), device(layers.ClockSet, false, minute), nil, {}}, 0},
		"they do not agree":           {set(minute, 2*minute, 3*minute, 4*minute), 0},
		"they agree with this one":    {set(0, time.Second, -time.Second), 0},
		"by less than what is looked": {set(4*time.Second, 4*time.Second, 4*time.Second), 0},
	} {
		if by, of, yes := ItIsYou(c.all, 5*time.Second); yes != (c.of > 0) || yes && (of != c.of || by < minute) {
			t.Errorf("%s: %v by %v, says %d", what, yes, by, of)
		}
	}
}

// Compared with a server, a device is as far from it as it is from this computer, less
// what this computer is.
func TestAgainstAServer(t *testing.T) {
	c := &Clock{State: layers.ClockSet, Date: &Date{Zone: true, Apart: 3 * time.Minute, Within: time.Second}}
	got := c.Against(3*time.Minute-time.Second, 20*time.Millisecond)
	if got.Date.Apart != time.Second || got.Date.Within != 1020*time.Millisecond || got.State != c.State {
		t.Errorf("%+v", got.Date)
	}
	if c.Date.Apart != 3*time.Minute {
		t.Error("what was read is changed")
	}
	nowhere := &Clock{Date: &Date{Apart: time.Hour}}
	if nowhere.Against(time.Hour, 0) != nowhere || (*Clock)(nil).Against(1, 1) != nil {
		t.Error("a time with no zone is compared")
	}
}
