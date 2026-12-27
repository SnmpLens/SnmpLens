package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/clocks"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
)

// The clocks of a network, over the wire: the switches follow its server and are a
// millisecond behind it, but for the one nobody told that it was replaced, which
// has lost four minutes since.
func TestTheClocksOfASimulatedNetwork(t *testing.T) {
	c := newCampus(t, SimulatedNetworkSpec{Devices: 60, Sites: 1, Outages: true}, "cisco-catalyst-9300", "cisco-catalyst-24", "linux-server")
	from, late := map[clocks.From]int{}, 0
	var all []*clocks.Clock
	for _, device := range c.devices {
		got, err := c.life.ReadClock(context.Background(), device)
		if err != nil {
			t.Fatal(err)
		}
		if all = append(all, got); got.Date == nil || !got.Date.Zone {
			t.Fatalf("%s says %+v", device, got.Date)
		}
		if from[got.Date.From]++; got.Date.From == clocks.SystemDate {
			if got.Told || got.Date.Off(0) {
				t.Errorf("a server: %+v, %+v", got, got.Date)
			}
			continue
		}
		if !got.Told || len(got.Servers) != 1 {
			t.Fatalf("a switch: %+v", got)
		}
		s := got.Servers[0]
		if got.State == layers.ClockAdrift {
			if late++; !got.Date.Off(4*time.Minute) || got.Date.Off(5*time.Minute) || got.Date.Apart > 0 || s.Is != layers.AnswerNo || s.Offset != nil || got.Follows() != nil {
				t.Errorf("the one left behind: %+v, %+v", got, got.Date)
			}
			continue
		}
		if got.Date.Off(time.Second) || got.State != layers.ClockSet || got.Stratum != 3 || got.Follows() == nil || s.Offset == nil || s.Offset.Round(time.Millisecond) != time.Millisecond {
			t.Errorf("one that follows: %+v, %+v", got, got.Date)
		}
	}
	if late != 1 || from[clocks.SystemDate] == 0 || from[clocks.CiscoClock] < 3 {
		t.Errorf("%d left behind, read from %v", late, from)
	}
	if by, of, yes := clocks.ItIsYou(all, time.Second); yes {
		t.Errorf("this computer is %v behind %d of them", by, of)
	}
}

// In each version, a device that has no clock to give, and one that does not
// answer: three things.
func TestTheClockOfADevice(t *testing.T) {
	l := newLiveApp(t)
	life := &Lifecycle{a: l.App}
	versions := []string{"v1", "v2c"}
	server := simtest.Start(t, simulator.Device{Model: "linux-server", Name: "web", Versions: versions}).Target()
	router := simtest.Start(t, simulator.Device{Model: "cisco-isr-4331", Name: "edge", Versions: versions}).Target()
	for _, version := range versions {
		saveSettings(t, l.App, map[string]any{"targets": server + "\n" + router, "snmpVersion": version, "timeout": 1, "retries": 0})
		if got, err := life.ReadClock(context.Background(), server); err != nil || got.Date == nil || !got.Date.Zone || got.Date.Off(time.Second) || got.Told {
			t.Errorf("%s: %+v, %v", version, got, err)
		}
		if got, err := life.ReadClock(context.Background(), router); err != nil || got.Date != nil || got.Told {
			t.Errorf("%s: one with none gives %+v, %v", version, got, err)
		}
	}
	const nobody = "127.0.0.1:9"
	if got, err := life.ReadClock(context.Background(), nobody); err == nil || got != nil || !strings.HasPrefix(err.Error(), nobody+": ") {
		t.Errorf("nobody answers %+v, %v", got, err)
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if _, err := life.ReadClock(ctx, server); err == nil {
		t.Error("given up, it goes on")
	}
}
