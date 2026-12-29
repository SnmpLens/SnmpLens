package simulator

import (
	"slices"
	"strings"
	"testing"
	"time"
)

const lantime = "1.3.6.1.4.1.5597.30.0."

// A time server that was just switched on is good for nothing until its oven is hot,
// finds its satellites, and gives a better time every hour after that.
func TestATimeServerWarmsUpAndIsDisciplined(t *testing.T) {
	p := pilotedModel(t, "meinberg-lantime", noon, func(d *Device) { d.Pilot = Pilot{On: true} })
	sent := []string{}
	p.l.send = func(name string, row Spot) []string {
		sent = append(sent, strings.TrimPrefix(name, "mbgLtNgTrap"))
		return nil
	}
	if got := p.reads(lantime + "2.1.0"); got != int(1) {
		t.Errorf("switched on a moment ago, NTP says %v", got)
	}
	if got := p.reads(lantime + "1.2.1.5.1"); got != int(4) {
		t.Errorf("switched on a moment ago, the receiver says %v", got)
	}
	if x := p.is("oven"); x > 30 {
		t.Errorf("the oven is at %.1f as it is switched on", x)
	}
	p.goes(4 * time.Minute)
	p.near("receiver", 2, 0)
	p.goes(16 * time.Minute)
	p.near("receiver", 1, 0)
	p.near("oven", 78, 1)
	if got := p.reads(lantime + "2.1.0"); got != int(2) {
		t.Errorf("twenty minutes later NTP says %v", got)
	}
	if got := p.reads(lantime + "3.2.1.6.1"); got != uint32(6) {
		t.Errorf("twenty minutes later the class of the PTP clock is %v", got)
	}
	warm := p.said(ChangeValue, "mbgLtNgRefclockState.1")
	if warm == nil || warm.Why == nil {
		t.Errorf("why it is synchronised is %+v", warm)
	}
	if want := []string{"ReceiverNotSync", "OscillatorWarmedUp", "ReceiverSync", "NTPSync"}; !slices.Equal(sent, want) {
		t.Errorf("starting, it sent %v and not %v", sent, want)
	}
	// Its frequency is learnt over a day, to one in 10 to the 12th.
	_ = p.l.setPilot(Pilot{On: true, Speed: 600}, p.now)
	hours := []float64{}
	for _, d := range []time.Duration{40 * time.Minute, 3 * time.Hour, 8 * time.Hour, 13 * time.Hour} {
		p.goes(d / 600)
		hours = append(hours, p.is("drift"))
	}
	for i, most := range []float64{4000, 1000, 30, 1.2} {
		if hours[i] > most {
			t.Errorf("its frequency is off by %.1f ps/s, more than %v", hours[i], most)
		}
	}
	if got := p.reads(lantime + "3.2.1.5.1"); got != int(32) {
		t.Errorf("a day later its PTP accuracy is %v", got)
	}
}

// Its antenna cut off, it goes on by its oscillator: ten microseconds after a day, as
// its maker says of this one, half a millisecond after a week, and no longer trusted
// after four days.
func TestATimeServerGoesOnWithoutItsAntenna(t *testing.T) {
	p := pilotedModel(t, "meinberg-lantime", noon, nil)
	if got := p.reads(lantime + "3.2.1.5.1"); got != int(32) {
		t.Errorf("its PTP accuracy is %v to begin with", got)
	}
	if err := p.l.start("antenna-cut", 1, p.now); err != nil {
		t.Fatal(err)
	}
	p.goes(10 * time.Second)
	for oid, want := range map[string]any{"1.2.1.4.1": int(2), "1.2.1.5.1": int(3), "2.1.0": int(2), "2.2.0": int(1), "3.2.1.6.1": uint32(7), "3.2.1.7.1": int(160)} {
		if got := p.reads(lantime + oid); got != want {
			t.Errorf("ten seconds after the antenna is cut, %s is %v and not %v", oid, got, want)
		}
	}
	_ = p.l.setPilot(Pilot{Speed: 600}, p.now)
	p.goes(24 * time.Hour / 600)
	p.near("drifted", 10_000, 700)
	if got := p.reads(lantime + "3.2.1.5.1"); got != int(37) && got != int(38) {
		t.Errorf("a day later its PTP accuracy is %v", got)
	}
	p.goes(73 * time.Hour / 600)
	for oid, want := range map[string]any{"2.1.0": int(1), "2.2.0": int(16), "2.4.0": "n/a", "3.2.1.6.1": uint32(52)} {
		if got := p.reads(lantime + oid); got != want {
			t.Errorf("after four days, %s is %v and not %v", oid, got, want)
		}
	}
	p.goes(71 * time.Hour / 600)
	p.near("drifted", 490_000, 30_000)
	if err := p.l.stop("antenna-cut", 1, p.now); err != nil {
		t.Fatal(err)
	}
	p.goes(15 * time.Minute / 600)
	p.near("receiver", 1, 0)
	p.near("drifted", 0, 0)
	if got := p.reads(lantime + "2.1.0"); got != int(2) {
		t.Errorf("its antenna is back and NTP says %v", got)
	}
}

// A week alone has it say nothing.
func TestATimeServerHasAQuietWeek(t *testing.T) {
	p := pilotedModel(t, "meinberg-lantime", noon, func(d *Device) { d.Pilot = Pilot{On: true} })
	sent := 0
	p.goes(2 * time.Hour)
	p.l.send = func(name string, row Spot) []string {
		sent++
		t.Logf("after %v: %s", p.now.Sub(p.t0), name)
		return nil
	}
	_ = p.l.setPilot(Pilot{On: true, Speed: 600}, p.now)
	p.goes(7 * 24 * 6 * time.Second)
	if sent > 0 {
		t.Errorf("it sent %d notifications in a week where nothing happened", sent)
	}
}
