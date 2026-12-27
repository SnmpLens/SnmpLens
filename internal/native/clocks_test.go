package native

import (
	"context"
	"encoding/csv"
	"errors"
	"image"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/clocks"
	"SnmpLens/pkg/layers"
)

var (
	inParis  = time.FixedZone("", 3600)
	readTime = time.Date(2026, 12, 26, 21, 14, 3, 0, inParis)
)

// onTime follows a server and is right; leftBehind was given one that does not
// answer, and has lost four minutes.
func onTime() *clocks.Clock {
	ahead := 1200 * time.Microsecond
	return &clocks.Clock{Told: true, State: layers.ClockSet, Stratum: 3,
		Date:    &clocks.Date{At: readTime, Zone: true, Within: 520 * time.Millisecond},
		Servers: []layers.Ask{{Kind: layers.Time, Server: netip.MustParseAddr("10.10.0.5"), Name: "=ntp.example", Used: true, Is: layers.AnswerYes, Stratum: 2, Offset: &ahead}}}
}

func leftBehind() *clocks.Clock {
	return &clocks.Clock{Told: true, State: layers.ClockAdrift,
		Date:    &clocks.Date{At: readTime.UTC().Add(-252 * time.Second), From: clocks.CiscoClock, Zone: true, Apart: -252 * time.Second, Within: 20 * time.Millisecond},
		Servers: []layers.Ask{{Kind: layers.Time, Server: netip.MustParseAddr("10.10.0.9"), Is: layers.AnswerNo, Stratum: 16}}}
}

func readClocks(t *testing.T, of map[string]*clocks.Clock) (*shell, *clocksPage) {
	t.Helper()
	s := openNetwork(t, netClocks)
	p := &s.u.network.clocks
	s.app.told = func(_ context.Context, device string) (*clocks.Clock, error) {
		if c := of[device]; c != nil {
			return c, nil
		}
		return nil, errors.New(device + ": request timeout")
	}
	s.wants("What time each device says it is, how far that is from this computer, and which server it has it from.")
	s.push(&p.run)
	s.settle("the clocks", func() bool { return p.left == 0 && p.found.counts[clocksAll] == 2 })
	s.frame()
	s.frame()
	return s, p
}

func clocksShown(p *clocksPage) []string {
	var out []string
	for _, i := range p.table.Rows() {
		out = append(out, p.found.rows[i].device)
	}
	return out
}

// Each device has a row, with the time in the zone it gave, and the one that is
// off is told from the one that is only slow to answer.
func TestTheClocksOfTheDevicesChosen(t *testing.T) {
	s, p := readClocks(t, map[string]*clocks.Clock{"10.0.0.1": onTime(), "10.0.0.5": leftBehind()})
	s.wants("2026-12-26 21:14:03 +01:00", "2026-12-26 20:09:51 +00:00", "< 1s", "-4m 12s", "Synchronised", "Not synchronised", "=ntp.example",
		"All (2)", "Off (1)", "Not synchronised (1)", "No time (0)")
	for kind, want := range map[int][]string{clocksOff: {"10.0.0.5"}, clocksAdrift: {"10.0.0.5"}, clocksSilent: nil} {
		p.kinds.Selected = kind
		s.frame()
		s.frame()
		if got := clocksShown(p); !slices.Equal(got, want) {
			t.Errorf("choice %d: %v", kind, got)
		}
	}
	p.kinds.Selected = clocksAll
	// Five minutes are not reached.
	p.most.Selected = len(clockLimits) - 1
	s.frame()
	s.frame()
	s.wants("Off (0)")

	// The furthest first, whichever way it is off.
	p.table.Sort = kit.TableSort{Col: clockApart, On: true, Desc: true}
	s.frame()
	s.frame()
	if got := clocksShown(p); !slices.Equal(got, []string{"10.0.0.5", "10.0.0.1"}) {
		t.Errorf("by the difference: %v", got)
	}
}

// All a device says of its clock, and of the servers it was given.
func TestTheDetailsOfAClock(t *testing.T) {
	s, p := readClocks(t, map[string]*clocks.Clock{"10.0.0.1": onTime(), "10.0.0.5": leftBehind()})
	s.size = image.Pt(1700, 1200)
	open := func(device string) {
		p.open = device
		s.frame()
		s.frame()
	}
	open("10.0.0.1")
	s.wants("As core says it", "hrSystemDate", "± 0.52 s", "10.10.0.5", "the one it follows · stratum 2 · +1.2 ms from this device", "+ is a server ahead of it")
	// Each server leads to its own analysis.
	s.push(&p.asks[0])
	s.settle("the analysis", func() bool { return s.u.network.tools.time.ask.report != nil })
	if got := s.app.netCalls(); len(got) == 0 || got[len(got)-1] != "time 10.10.0.5 4" {
		t.Errorf("asked %q", got)
	}
	s.wants("Verdict", "at stratum 2")
	s.u.network.view = netClocks
	open("10.0.0.5")
	s.wants("cntpSysClock", "does not answer", "It was given servers for the time and follows none of them")
	if strings.Contains(s.drawn(), "stratum 16") {
		t.Error("a stratum of none is shown as one")
	}
	s.push(&p.close)
	s.frame()
	if p.open != "" {
		t.Errorf("%q is still open", p.open)
	}
}

// A device that gives no time, one that does not say where, one that does not
// answer and one that stopped answering are four things.
func TestWhatAClockDoesNotSay(t *testing.T) {
	nowhere := &clocks.Clock{Date: &clocks.Date{At: time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC), Apart: -17 * time.Hour}}
	s, p := readClocks(t, map[string]*clocks.Clock{"10.0.0.1": {}, "10.0.0.5": nowhere})
	s.wants("Gives no time: core.", "Does not say which time zone its time is in: 10.0.0.5.", "(no time zone)", "2026-12-26 03:00:00", "Not said", "No time (1)", "Off (0)")
	if strings.Contains(s.drawn(), "17h") {
		t.Error("a time that is nowhere is compared")
	}
	p.open = "10.0.0.5"
	s.frame()
	s.frame()
	s.wants("It has neither of the MIBs that say how a clock is kept")

	s.app.told = func(context.Context, string) (*clocks.Clock, error) { return nil, errors.New("request timeout") }
	s.push(&p.again)
	s.settle("the second reading", func() bool { return p.left == 0 })
	s.frame()
	s.frame()
	s.wants("2026-12-26 03:00:00", "What it said before it stopped answering:")

	s, _ = readClocks(t, nil)
	s.wants("Did not answer", "No time (2)")
}

// Devices that follow a server and agree with each other are right, and this
// computer is not.
func TestThisComputersClockIsWrong(t *testing.T) {
	s, p := readClocks(t, map[string]*clocks.Clock{"10.0.0.1": onTime(), "10.0.0.5": onTime()})
	said := func(apart time.Duration) string {
		for range 3 - len(p.devices) {
			p.devices = append(p.devices, &readOf[clocks.Clock]{device: "10.0.0.7"})
		}
		for _, d := range p.devices {
			d.table = onTime()
			d.table.Date.Apart = apart
		}
		p.changed++
		s.frame()
		s.frame()
		return s.drawn()
	}
	if got := said(3 * time.Minute); !strings.Contains(got, "This computer’s clock looks wrong: 3 devices that follow a time server agree with each other, and are 3m 0s ahead of it.") {
		t.Error(got)
	}
	if got := said(-3 * time.Minute); !strings.Contains(got, "3m 0s behind it.") {
		t.Error(got)
	}
	if got := said(time.Second); strings.Contains(got, "looks wrong") {
		t.Error(got)
	}
}

// The file has what is shown and nothing that runs, and Anonymous Mode hides whose
// clock it is on screen.
func TestTheClocksWritten(t *testing.T) {
	nowhere := &clocks.Clock{Date: &clocks.Date{At: time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)}}
	s, p := readClocks(t, map[string]*clocks.Clock{"10.0.0.1": onTime(), "10.0.0.5": nowhere})
	name := filepath.Join(t.TempDir(), "clocks.csv")
	s.u.files = &fakeDialogs{path: name}
	s.push(&p.csv)
	s.settle("the file", func() bool { b, _ := os.ReadFile(name); return strings.Count(string(b), "\n") == 2 })
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(strings.NewReader(string(b))).ReadAll()
	if err != nil || len(rows) != 3 || len(rows[1]) != len(rows[0]) {
		t.Fatalf("%v: %q", err, b)
	}
	if got := strings.Join(rows[1][:11], "|"); got != "10.0.0.1|core|2026-12-26T21:14:03+01:00|given|hrSystemDate|0.000|0.520|set|10.10.0.5|3|10.10.0.5" {
		t.Error(got)
	}
	if got := strings.Join(rows[2][:11], "|"); got != "10.0.0.5||2026-12-26T03:00:00|unknown|hrSystemDate||||||" {
		t.Error(got)
	}
	s.u.anon.on = true
	p.changed++
	p.open = "10.0.0.1"
	s.frame()
	s.frame()
	if got := s.drawn(); strings.Contains(got, "10.10.0.5") || strings.Contains(got, "ntp.example") || strings.Contains(got, "core") {
		t.Error(got)
	}
}

// Compared with a time server the settings refer to, it is this computer that is said to be
// wrong when it is, and the devices are as far as they are from that server.
func TestTheClocksAgainstAReference(t *testing.T) {
	s, p := readClocks(t, map[string]*clocks.Clock{"10.0.0.1": onTime(), "10.0.0.5": leftBehind()})
	if strings.Contains(s.drawn(), "Compared with:") {
		t.Error("nothing to compare with is offered")
	}
	refer := func() { s.u.m.head.refs = app.References{Time: "behind.example, lost.example, 10.0.0.123"} }
	refer()
	s.frame()
	s.wants("Compared with:", "the clock that asks")
	p.against.Selected = 1
	s.frame()
	s.settle("the reference", func() bool { return p.reference.best != nil })
	refer()
	s.frame()
	s.frame()
	s.wants("Compared with behind.example, at stratum 2. The computer that asks is 4m 12s ahead of it.", "+4m 12s", "Off (1)")
	// By the computer that read the devices, whose clock they were compared with.
	if got := s.app.netCalls(); !slices.Contains(got, "server: time behind.example 4") {
		t.Errorf("asked %q", got)
	}
	p.kinds.Selected = clocksOff
	s.frame()
	s.frame()
	if got := clocksShown(p); !slices.Equal(got, []string{"10.0.0.1"}) {
		t.Errorf("off: %q", got)
	}
	p.kinds.Selected = clocksAll

	// One that has no time is no reference.
	p.against.Selected = 2
	s.frame()
	s.settle("the second", func() bool { return p.reference.failed != "" })
	refer()
	s.frame()
	s.frame()
	s.wants("The devices are not compared with lost.example", "it gave no time that can be relied on", "-4m 12s")

	p.against.Selected = 0
	s.frame()
	s.frame()
	if strings.Contains(s.drawn(), "lost.example, but") || p.reference.server != "" {
		t.Error("it is still said")
	}
}
