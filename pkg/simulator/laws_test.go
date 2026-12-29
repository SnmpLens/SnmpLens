package simulator

import (
	"math"
	"slices"
	"testing"
	"time"
)

// What follows something is, while nothing moves, what the file says that it starts at: a
// device nobody touched answers what is written.
func TestWhatFollowsRestsWhereItStarts(t *testing.T) {
	for _, m := range shipped() {
		t.Run(m.ID, func(t *testing.T) {
			p := pilotedModel(t, m.ID, noon, nil)
			for i := range m.live.controls {
				c := &m.live.controls[i]
				if c.follows == nil || c.level == nil || len(c.starts) == 1 && c.starts[0] == c.level.Min {
					continue
				}
				for row := 1; row <= p.l.shape.rows(c.each); row++ {
					if x, want := p.is(c.key(row)), c.start(row); math.Abs(x-want) > 0.01*(c.level.Max-c.level.Min) {
						t.Errorf("%s is at %.4g, and the file says %.4g", c.key(row), x, want)
					}
				}
			}
		})
	}
}

// inTrouble are the devices of which something is to be done in an ordinary week: paper to
// be put back in a printer, and what a person seen from afar would do.
var inTrouble = map[string][]string{
	"hp-laserjet":   {"printerV2Alert", "printerV2Alert-stopped", "printerV2Alert-low"},
	"ricoh-imc3000": {"printerV2Alert", "printerV2Alert-stopped", "printerV2Alert-low"},
}

// A device left to itself has a week in which nothing is wrong: what trembles crosses no
// limit, and nothing it goes through is an alert.
func TestEveryDeviceHasAQuietWeek(t *testing.T) {
	for _, m := range shipped() {
		if !slices.ContainsFunc(m.live.controls, func(c control) bool { return c.auto != nil || c.turns != nil || c.follows != nil }) {
			t.Errorf("%s: nothing of it goes by itself", m.ID)
			continue
		}
		t.Run(m.ID, func(t *testing.T) {
			t.Parallel()
			p := pilotedModel(t, m.ID, noon, func(d *Device) {
				d.Pilot = Pilot{On: true}
				// Four ports, disks or outlets go as forty-eight do, which are most of a week's work.
				d.Params = map[string]int{}
				for _, x := range m.Params {
					d.Params[x.Name] = max(x.Min, min(x.Default, 4))
				}
			})
			// Nobody reads its counters here, and they are half of the work.
			p.l.shape.rates = nil
			p.goes(2 * time.Hour)
			rest := wrongs(p.l.page(p.now))
			p.l.send = func(name string, row Spot) []string {
				if !slices.Contains(inTrouble[m.ID], name) {
					t.Errorf("after %v it sent %s, about row %d", p.l.state.Load().ownAt(p.now).Sub(p.t0).Round(time.Minute), name, row.Row)
				}
				return nil
			}
			if err := p.l.setPilot(Pilot{On: true, Speed: 600}, p.now); err != nil {
				t.Fatal(err)
			}
			moved := map[string][2]float64{}
			said := map[string]bool{}
			for range days(7, 1) * 24 * 3 {
				p.goes(2 * time.Second)
				is := p.l.page(p.now)
				for _, w := range wrongs(is) {
					if !slices.Contains(rest, w) && !said[w] && inTrouble[m.ID] == nil {
						said[w] = true
						t.Errorf("after %v: %s", p.l.state.Load().ownAt(p.now).Sub(p.t0).Round(time.Minute), w)
					}
				}
				for _, c := range is.Controls {
					b, ok := moved[c.Key]
					if !ok {
						b = [2]float64{c.Value, c.Value}
					}
					moved[c.Key] = [2]float64{min(b[0], c.Value), max(b[1], c.Value)}
				}
			}
			for _, c := range p.l.page(p.now).Controls {
				if b := moved[c.Key]; c.Shape != nil && b[0] == b[1] {
					t.Errorf("%s goes by itself, and never moved from %v", c.Key, b[0])
				}
			}
		})
	}
}

// days is how long a device is left to itself, and how long it is under the race detector.
func days(n, watched int) int {
	if raceEnabled {
		return watched
	}
	return n
}

// wrongs are what the page of a device draws as wrong.
func wrongs(p DevicePage) (out []string) {
	tone := func(states []State, v float64) string {
		for _, s := range states {
			if float64(s.Value) == v && (s.Tone == ToneBad || s.Tone == ToneWarn) {
				return s.Name
			}
		}
		return ""
	}
	for _, c := range p.Controls {
		if s := tone(c.States, c.Value); s != "" {
			out = append(out, c.Key+" is "+s)
		}
		if l := c.Level; l != nil && (l.High != nil && c.Value > *l.High || l.Low != nil && c.Value < *l.Low) {
			out = append(out, c.Key+" is past its limit")
		}
	}
	for _, c := range p.Computed {
		if c.State != nil && (c.State.Tone == ToneBad || c.State.Tone == ToneWarn) {
			out = append(out, c.Name+" is "+c.State.Name)
		}
	}
	return out
}
