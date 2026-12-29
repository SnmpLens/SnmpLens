package simulator

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// A server that warms up as it works, its fans following it, a battery that runs down,
// a clock that goes by steps and breakdowns that bring others.
const pilotModel = `{
  "kind": "snmplens-simulator-model", "formatVersion": 2, "id": "pilot", "name": "Pilot", "category": "server",
  "system": { "descr": "pilot", "objectId": "1.3.6.1.4.1.32473.1.3" },
  "parameters": [{ "id": "psus", "name": "Power supplies", "min": 2, "max": 2, "default": 2 }],
  "controls": [
    { "id": "activity", "name": "Activity", "level": { "min": 0, "max": 100, "start": 30, "unit": "%", "high": 90 },
      "auto": { "day": { "night": 8, "day": 70, "start": "08:30", "stop": "18:00", "days": "every-day" }, "noise": 0 } },
    { "id": "inlet", "name": "Air intake", "level": { "min": 10, "max": 60, "start": 21, "unit": "°C", "high": 38 } },
    { "id": "cpu", "name": "Processor", "level": { "min": 10, "max": 100, "unit": "°C", "high": 70 },
      "follows": { "value": "inlet + (8 + activity / 2) * 1.5 / (0.6 + 0.016 * fan)", "rise": "4m", "fall": "7m", "boot": "inlet + 2" } },
    { "id": "fan", "name": "Fans", "level": { "min": 0, "max": 100, "unit": "%" },
      "follows": { "value": "max(25, 25 + (cpu - 45) * 2.2)", "rise": "20s" } },
    { "id": "mains", "name": "Mains", "states": { "ok": 1, "lost": 2 }, "bad": ["lost"] },
    { "id": "battery", "name": "Battery", "level": { "min": 0, "max": 100, "start": 100, "unit": "%" },
      "follows": { "rate": "if(is(mains, lost), -(20 + activity), 60)", "per": "1h" } },
    { "id": "psu", "name": "Power supply {#}", "each": "psus", "states": { "ok": 1, "failed": 2 }, "bad": ["failed"], "notify": { "failed": "psuFailed" } },
    { "id": "antenna", "name": "Antenna", "states": { "ok": 1, "cut": 2 }, "bad": ["cut"] },
    { "id": "clock", "name": "Clock", "states": { "warm": 1, "search": 2, "locked": 3, "hold": 4 }, "start": "locked",
      "follows": { "boot": "warm", "steps": [
        { "state": "warm", "until": "cpu > 40" },
        { "state": "search", "for": "10m-12m" },
        { "state": "locked", "until": "is(antenna, cut)" },
        { "state": "hold", "until": "is(antenna, ok)", "then": "locked" } ] } },
    { "id": "printer", "name": "Printer", "states": { "idle": 1, "printing": 2 },
      "auto": { "steps": [{ "state": "idle", "for": "5m-20m" }, { "state": "printing", "for": "1m-3m" }] } }
  ],
  "computed": [
    { "id": "heat", "name": "Temperature", "formula": "2 + over(cpu, 70, 67)", "states": { "ok": 2, "warm": 3 }, "warn": ["warm"], "notify": { "warm": "tooWarm" } }
  ],
  "objects": [
    { "oid": "1.3.6.1.4.1.32473.9.1.0", "name": "cpu.0", "type": "Integer32", "formula": "cpu" },
    { "oid": "1.3.6.1.4.1.32473.9.2.0", "name": "heat.0", "type": "Integer32", "formula": "heat" },
    { "oid": "1.3.6.1.4.1.32473.9.3.0", "name": "clock.0", "type": "Integer32", "formula": "clock" },
    { "oid": "1.3.6.1.4.1.32473.9.4.0", "name": "work.0", "type": "Counter64", "counter": { "formula": "activity * 1000" } },
    { "oid": "1.3.6.1.4.1.32473.9.5.{#}", "name": "psu.{#}", "each": "psus", "type": "Integer32", "formula": "psu" }
  ],
  "breakdowns": [
    { "id": "cooling", "name": "The cooling fails", "chance": "30d", "steps": [{ "set": { "inlet": 41 }, "over": "10m" }], "for": "2h", "end": { "over": "10m" } },
    { "id": "too-hot", "name": "A power supply stops", "when": "inlet > 38", "lasting": "20m", "steps": [{ "set": { "psu.2": "failed" } }] },
    { "id": "never", "name": "Never by itself", "chance": "never", "steps": [{ "set": { "mains": "lost" } }] }
  ],
  "notifications": [
    { "name": "psuFailed", "oid": "1.3.6.1.4.1.32473.0.1", "each": "psus", "objects": ["1.3.6.1.4.1.32473.9.5.{#}"] },
    { "name": "tooWarm", "oid": "1.3.6.1.4.1.32473.0.2", "objects": ["1.3.6.1.4.1.32473.9.1.0"] }
  ]
}`

// piloted is a device of pilotModel that started at t0, with what the test sets of it,
// and nothing moving it but the test.
type piloted struct {
	t    *testing.T
	l    *live
	tr   *tree
	objs []Object
	t0   time.Time
	now  time.Time
}

// noon is a day when people work.
var noon = time.Date(2026, 12, 14, 11, 0, 0, 0, time.Local)

func pilotedAt(t *testing.T, t0 time.Time, change func(*Device)) *piloted {
	t.Helper()
	return pilotedOn(t, pilotModel, t0, change)
}

func pilotedOn(t *testing.T, model string, t0 time.Time, change func(*Device)) *piloted {
	t.Helper()
	m, err := ParseCustomModel([]byte(model))
	if err != nil {
		t.Fatal(err)
	}
	useCustomModels(t, m)
	d := Device{ID: "pilot-1", Name: "pilot", Model: m.ID(), Address: "127.0.0.1", Versions: []string{"v2c"}, Community: "public"}
	if change != nil {
		change(&d)
	}
	objs, _, l, err := d.made()
	if err != nil {
		t.Fatal(err)
	}
	tr, err := newTree(objs)
	if err != nil {
		t.Fatal(err)
	}
	l.rand = rand.New(rand.NewPCG(1, 1)) // the same draws each time
	l.beginAt(t0, 1)
	return &piloted{t, l, tr, objs, t0, t0}
}

// goes has the device live for so long, looked at when it says it is due.
func (p *piloted) goes(d time.Duration) {
	p.t.Helper()
	end := p.now.Add(d)
	for looks := 0; ; looks++ {
		next, ok := p.l.due(p.now)
		if !ok || next.After(end) {
			break
		}
		if looks > 2_000_000 {
			p.t.Fatalf("it is looked at without end, at %v", next.Sub(p.t0))
		}
		if next.After(p.now) {
			p.now = next
		}
		p.l.advance(p.now)
	}
	p.now = end
}

func (p *piloted) is(key string) float64 {
	p.t.Helper()
	i, row, err := p.l.shape.find(key)
	if err != nil {
		p.t.Fatal(err)
	}
	return p.l.state.Load().steady(p.now).control(i, row)
}

func (p *piloted) near(key string, want, by float64) {
	p.t.Helper()
	if got := p.is(key); math.Abs(got-want) > by {
		p.t.Errorf("after %v, %s is at %.2f, not %.2f", p.now.Sub(p.t0), key, got, want)
	}
}

func (p *piloted) set(key string, v float64) {
	p.t.Helper()
	if err := p.l.set(key, v, p.now); err != nil {
		p.t.Fatal(err)
	}
}

func (p *piloted) said(kind, name string) *Change {
	for i := range p.l.log {
		if c := &p.l.log[i]; c.Kind == kind && (c.Name == name || c.Object == name) {
			return c
		}
	}
	return nil
}

// warmth is where the processor ends up for an activity, the fans turning as they
// then do.
func warmth(inlet, activity float64) float64 {
	cpu := 50.0
	for range 500 {
		fan := min(max(25, 25+(cpu-45)*2.2), 100)
		cpu += 0.2 * (inlet + (8+activity/2)*1.5/(0.6+0.016*fan) - cpu)
	}
	return cpu
}

// What follows another does so with the autopilot off too: it starts where it settles,
// stays there while nothing moves, and goes where what it follows sends it, in the time
// it takes.
func TestWhatFollowsGoesAfter(t *testing.T) {
	p := pilotedAt(t, noon, nil)
	cold := warmth(21, 30)
	p.near("cpu", cold, 0.05)
	p.goes(time.Hour)
	p.near("cpu", cold, 0.05)
	if next, ok := p.l.due(p.now); ok {
		t.Errorf("a device where nothing moves is looked at again in %v", next.Sub(p.now))
	}
	if n := len(p.l.kept()); n != 0 {
		t.Errorf("%d values are kept as a person's: %v", n, p.l.kept())
	}

	p.set("activity", 100)
	hot := warmth(21, 100)
	p.goes(30 * time.Second)
	if x := p.is("cpu"); x < cold+3 || x > hot-5 {
		t.Errorf("half a minute after, the processor is at %.1f, not on its way from %.1f to %.1f", x, cold, hot)
	}
	p.goes(15 * time.Minute)
	p.near("cpu", hot, 0.3)
	if x := p.is("fan"); x < 60 {
		t.Errorf("the fans turn at %.0f %%", x)
	}
	p.goes(time.Hour)
	if _, ok := p.l.due(p.now); ok {
		t.Error("it settled, and is looked at all the same")
	}
	if got := p.l.kept(); !reflect.DeepEqual(got, map[string]float64{"activity": 100}) {
		t.Errorf("a person set the activity alone, and what is kept is %v", got)
	}

	// Held by a person it stays there, and what follows it goes after.
	p.set("cpu", 90)
	p.goes(10 * time.Minute)
	p.near("cpu", 90, 0)
	p.near("fan", 100, 0.1)
	if got := p.l.kept()["cpu"]; got != 90 {
		t.Errorf("what is held is kept: %v", p.l.kept())
	}
	if err := p.l.release("cpu", p.now); err != nil {
		t.Fatal(err)
	}
	p.goes(time.Second)
	p.near("cpu", 90, 2) // from where it was
	p.goes(time.Hour)
	p.near("cpu", hot, 0.1)
	if _, held := p.l.kept()["cpu"]; held {
		t.Error("given back, it is kept no more")
	}

	p.l.restore(p.now)
	p.near("cpu", cold, 0.05)
	p.near("activity", 30, 0)
}

// A battery goes down by what is asked of it, and up again, and stays full once it is.
func TestALevelGoesAtARate(t *testing.T) {
	p := pilotedAt(t, noon, nil)
	p.goes(time.Hour)
	p.near("battery", 100, 0)
	p.set("mains", 2)
	p.goes(30 * time.Minute)
	p.near("battery", 100-25, 0.1)
	p.set("activity", 80)
	p.goes(30 * time.Minute)
	p.near("battery", 25, 0.1)
	p.goes(time.Hour)
	p.near("battery", 0, 0)
	p.set("mains", 1)
	p.goes(time.Hour)
	p.near("battery", 60, 0.1)
	p.goes(time.Hour)
	p.near("battery", 100, 0)
}

// Switched on, the device begins cold and warms up; its values live by its day; and
// what a person holds stays.
func TestTheAutopilotHasTheDeviceLive(t *testing.T) {
	p := pilotedAt(t, noon, func(d *Device) { d.Pilot.On = true })
	p.near("cpu", 23, 0.5)
	if p.said(ChangeStarted, "") == nil {
		t.Error("nothing says that it started")
	}
	p.near("fan", 25, 0.1)
	p.goes(20 * time.Second)
	if x := p.is("cpu"); x < 28 || x > 50 {
		t.Errorf("after twenty seconds it is at %.1f", x)
	}
	p.goes(30 * time.Minute)
	busy := p.is("activity")
	if busy < 55 || busy > 70 {
		t.Errorf("before noon its activity is %.0f %%", busy)
	}
	p.near("cpu", warmth(21, busy), 1)
	p.goes(12 * time.Hour) // half past eleven at night
	p.near("activity", 8, 1)
	p.near("cpu", warmth(21, 8), 0.5)
	if len(p.l.kept()) != 0 {
		t.Errorf("nobody set anything: %v", p.l.kept())
	}

	p.set("activity", 95)
	p.goes(time.Hour)
	p.near("activity", 95, 0)
	if got := p.l.kept(); !reflect.DeepEqual(got, map[string]float64{"activity": 95}) {
		t.Errorf("one is held, and what is kept is %v", got)
	}
	_ = p.l.release("activity", p.now)
	p.goes(5 * time.Second)
	if x := p.is("activity"); x > 90 || x < 30 {
		t.Errorf("let go of, it goes back at its pace and is at %.0f after five seconds", x)
	}
	p.goes(5 * time.Minute)
	p.near("activity", 8, 1)

	// Off, everything stays where it is; on again, it takes everything.
	p.goes(10 * time.Hour)
	p.l.setPilot(Pilot{}, p.now)
	at := p.is("activity")
	p.goes(6 * time.Hour)
	p.near("activity", at, 1e-9)
	if got := p.l.kept()["activity"]; got != at {
		t.Errorf("it stayed at %v, and %v is kept", at, got)
	}
	p.set("cpu", 30)
	p.l.setPilot(Pilot{On: true}, p.now)
	if n := len(p.l.kept()); n != 0 {
		t.Errorf("the autopilot has everything, and %v is kept", p.l.kept())
	}
}

// The rhythm says how busy it is.
func TestTheRhythmOfADevice(t *testing.T) {
	night := noon.Add(-8 * time.Hour)
	for rhythm, want := range map[string]float64{RhythmOffice: 8, RhythmAlways: 70, RhythmQuiet: 14.2} {
		p := pilotedAt(t, night, func(d *Device) { d.Pilot = Pilot{On: true, Rhythm: rhythm} })
		p.goes(time.Minute)
		p.near("activity", want, 1)
	}
}

// Its time goes faster when it is asked, and its uptime does not: what takes four
// minutes takes four seconds, a breakdown's steps included.
func TestTheDevicesTimeGoesFaster(t *testing.T) {
	p := pilotedAt(t, noon, nil)
	p.l.setPilot(Pilot{Speed: 60}, p.now)
	p.set("activity", 100)
	p.goes(20 * time.Second)
	p.near("cpu", warmth(21, 100), 0.3)
	if err := p.l.start("cooling", 1, p.now); err != nil {
		t.Fatal(err)
	}
	p.goes(5 * time.Second)
	p.near("inlet", 31, 0.2)
	// Slowed down on the way, it takes its time for what is left.
	p.l.setPilot(Pilot{}, p.now)
	p.goes(5 * time.Second)
	p.near("inlet", 31.2, 0.2)
	p.goes(5 * time.Minute)
	p.near("inlet", 41, 0.2)
	own := p.l.state.Load().ownAt(p.now)
	if gone := own.Sub(p.t0); gone < 30*time.Minute || gone > 31*time.Minute {
		t.Errorf("by its own time %v went by", gone)
	}

	// Six hundred times faster, the loop of the processor and its fans still settles.
	p = pilotedAt(t, noon, func(d *Device) { d.Pilot = Pilot{On: true, Speed: 600, Rhythm: RhythmAlways} })
	p.goes(time.Minute)
	p.near("cpu", warmth(21, 70), 0.5)
	x := p.is("cpu")
	p.goes(time.Second)
	p.near("cpu", x, 0.2)
}

// Steps go one after another, each for its time or until what it waits for.
func TestAClockGoesByItsSteps(t *testing.T) {
	p := pilotedAt(t, noon, nil)
	p.near("clock", 3, 0) // off, it starts settled
	p.goes(time.Hour)
	p.near("clock", 3, 0)

	p = pilotedAt(t, noon, func(d *Device) { d.Pilot.On = true })
	p.near("clock", 1, 0)
	p.goes(10 * time.Minute)
	p.near("clock", 2, 0)
	if c := p.said(ChangeValue, "clock.0"); c == nil || c.Why == nil || c.Why.Kind != CauseOver || c.Why.Name != "Processor" || c.Why.Limit != 40 {
		t.Errorf("why it goes on is not said: %+v", c)
	}
	p.goes(10 * time.Minute)
	p.near("clock", 3, 0)
	p.goes(time.Hour)
	p.near("clock", 3, 0)
	p.set("antenna", 2)
	p.goes(10 * time.Second)
	p.near("clock", 4, 0)
	p.goes(time.Hour)
	p.near("clock", 4, 0)
	p.set("antenna", 1)
	p.goes(10 * time.Second)
	p.near("clock", 3, 0)
	// Put elsewhere by a person and given back, it goes on from there.
	p.set("clock", 2)
	p.goes(time.Hour)
	p.near("clock", 2, 0)
	_ = p.l.release("clock", p.now)
	p.goes(13 * time.Minute)
	p.near("clock", 3, 0)
}

// Something that has states goes from one to the other for the times its file says,
// while the autopilot is on alone.
func TestStatesTakeTurns(t *testing.T) {
	p := pilotedAt(t, noon, func(d *Device) { d.Pilot.On = true })
	turns, last, printing := 0, p.is("printer"), 0
	for range 24 * 60 {
		p.goes(time.Minute)
		if x := p.is("printer"); x != last {
			turns, last = turns+1, x
		}
		if last == 2 {
			printing++
		}
	}
	// A turn is 14.5 minutes on average, and two minutes of them it prints.
	if turns < 130 || turns > 280 || printing < 100 || printing > 330 {
		t.Errorf("in a day it changed %d times and printed for %d minutes", turns, printing)
	}
	p.l.setPilot(Pilot{}, p.now)
	was := p.is("printer")
	p.goes(3 * time.Hour)
	p.near("printer", was, 0)
}

// A breakdown brings another: the air is too hot for too long, and a power supply
// stops. It is said why, and it goes with what brought it.
func TestABreakdownBringsAnother(t *testing.T) {
	p := pilotedAt(t, noon, nil)
	if err := p.l.start("cooling", 1, p.now); err != nil {
		t.Fatal(err)
	}
	p.goes(20 * time.Minute)
	p.near("psu.2", 1, 0)
	p.goes(15 * time.Minute)
	p.near("psu.2", 2, 0)
	p.near("psu.1", 1, 0)
	c := p.said(ChangeBreakdown, "A power supply stops")
	if c == nil || c.Why == nil || c.Why.Kind != CauseOver || c.Why.Name != "Air intake" || c.Why.Limit != 38 || c.Why.Unit != "°C" {
		t.Fatalf("why it broke down is not said: %+v", c)
	}
	if n := p.said(ChangeNotification, "psuFailed"); n == nil || n.Why == nil || n.Why.Kind != CauseBreakdown {
		t.Errorf("the notification does not say what it comes from: %+v", n)
	}
	// Mended by hand while it is still as hot, it does not break again at once.
	if err := p.l.stop("too-hot", 1, p.now); err != nil {
		t.Fatal(err)
	}
	p.goes(30 * time.Minute)
	p.near("psu.2", 1, 0)
	// Cooled down and hot again, it does, and is mended once it has cooled for as long.
	p.goes(3 * time.Hour)
	p.near("inlet", 21, 0.01)
	_ = p.l.start("cooling", 1, p.now)
	p.goes(time.Hour)
	p.near("psu.2", 2, 0)
	p.goes(70 * time.Minute)
	p.near("psu.2", 2, 0)
	p.goes(30 * time.Minute)
	p.near("psu.2", 1, 0)
	if c := p.said(ChangeMended, "A power supply stops"); c == nil {
		t.Error("that it was mended is not said")
	}
}

// Past a limit, a value has to come back further than it to be no longer past it; and
// what it crossed is said.
func TestALimitIsComeBackFrom(t *testing.T) {
	p := pilotedAt(t, noon, nil)
	heat := func() any {
		return readAt(p.tr, "1.3.6.1.4.1.32473.9.2.0", clock{started: p.t0, now: p.now, live: p.l.state.Load().view(p.now)})
	}
	for _, step := range []struct {
		cpu  float64
		want int
	}{{69, 2}, {71, 3}, {69, 3}, {67.5, 3}, {66.9, 2}, {69, 2}} {
		p.set("cpu", step.cpu)
		p.goes(2 * time.Second)
		if got := heat(); got != step.want {
			t.Errorf("at %v it is %v, not %d", step.cpu, got, step.want)
		}
	}
	c := p.said(ChangeValue, "heat.0")
	if c == nil || c.Why == nil || c.Why.Kind != CauseOver || c.Why.Name != "Processor" || c.Why.Limit != 70 || c.Why.Value != 71 {
		t.Errorf("why it is warm is not said: %+v %+v", c, c.Why)
	}
}

// Breakdowns come by themselves about as often as it is asked, are mended after a
// while, and leave out those that never do.
func TestBreakdownsComeByThemselves(t *testing.T) {
	p := pilotedAt(t, noon, func(d *Device) { d.Pilot = Pilot{On: true, Every: "6h", Speed: 600} })
	came := 0
	seen := map[time.Time]bool{}
	n := days(60, 15)
	for range n * 24 {
		p.goes(time.Hour / 600)
		for _, c := range p.l.log {
			if c.Kind != ChangeBreakdown || seen[c.At] {
				continue
			}
			seen[c.At] = true
			switch {
			case c.Name == "Never by itself":
				t.Fatal("one that never comes by itself did")
			case c.Name == "The cooling fails":
				if came++; c.Why == nil || c.Why.Kind != CauseChance {
					t.Fatalf("it came by chance: %+v", c.Why)
				}
			}
		}
	}
	// It lasts two hours, during which it does not come again.
	if came < 130*n/60 || came > 300*n/60 {
		t.Errorf("in %d days it came %d times, about every six hours", n, came)
	}
	p.l.setPilot(Pilot{On: true, Speed: 600}, p.now)
	p.goes(time.Minute)
	if len(p.l.runs) != 0 {
		t.Error("what broke by itself was never mended")
	}
	before := len(p.l.log)
	p.goes(time.Hour)
	for _, c := range p.l.log[min(before, len(p.l.log)):] {
		if c.Kind == ChangeBreakdown {
			t.Errorf("not asked to, it breaks down: %+v", c)
		}
	}
}

// What counts what goes by itself never goes back, and adds up what it was.
func TestACounterAddsUpWhatGoesByItself(t *testing.T) {
	p := pilotedAt(t, noon.Add(-5*time.Hour), func(d *Device) { d.Pilot.On = true })
	count := func(at time.Time) uint64 {
		return readAt(p.tr, "1.3.6.1.4.1.32473.9.4.0", clock{started: p.t0, now: at, live: p.l.state.Load().view(at)}).(uint64)
	}
	first, last := count(p.now), count(p.now)
	area := 0.0
	for i := range 12 * 360 {
		p.goes(10 * time.Second)
		n := count(p.now)
		if n < last {
			t.Fatalf("after %v it went from %d back to %d", p.now.Sub(p.t0), last, n)
		}
		last = n
		area += p.is("activity") * 1000 * 10
		if i%500 == 0 {
			p.set("activity", float64(i%97))
		} else if i%500 == 100 {
			_ = p.l.release("activity", p.now)
		}
	}
	if got := float64(last - first); math.Abs(got/area-1) > 0.01 {
		t.Errorf("it counted %.0f where the activity adds up to %.0f", got, area)
	}
}

// A person gives a value a shape of their own, kept with the device and written as a
// model file writes one.
func TestAPersonGivesAValueAShape(t *testing.T) {
	wave := Auto{Shape: ShapeWave, Set: map[string]float64{"low": 20, "high": 30, "every": 3600}}
	after := Auto{Shape: ShapeFollow, Of: "activity", Set: map[string]float64{"base": 10, "adds": 40, "rise": 60, "fall": 60}}
	p := pilotedAt(t, noon, func(d *Device) {
		d.Pilot = Pilot{On: true, Shapes: map[string]Auto{"inlet": wave, "fan": after}}
	})
	p.near("inlet", 20, 0.1)
	p.goes(30 * time.Minute)
	p.near("inlet", 30, 0.1)
	p.near("fan", 10+40*p.is("activity")/100, 0.5)
	page := p.l.page(p.now)
	i := slices.IndexFunc(page.Controls, func(c PageControl) bool { return c.Key == "inlet" })
	if c := page.Controls[i]; c.Goes != GoesAlone || !c.Own || c.Shape == nil || c.Shape.Shape != ShapeWave || len(c.Trace) < 25 {
		t.Errorf("the page says of it %+v", c)
	}
	i = slices.IndexFunc(page.Controls, func(c PageControl) bool { return c.Key == "cpu" })
	if c := page.Controls[i]; c.Goes != GoesAfter || c.Own || !slices.Equal(c.After, []string{"Air intake", "Activity", "Fans"}) {
		t.Errorf("the page says of the processor %+v", c)
	}
	// Taken away, it goes as its model says.
	p.l.setPilot(Pilot{On: true}, p.now)
	p.goes(10 * time.Minute)
	p.near("inlet", 21, 0) // the model has it go nowhere
	p.near("fan", 25+(p.is("cpu")-45)*2.2, 0.5)
}

// What a device lives by goes through its file and comes back the same.
func TestAShapeIsWrittenAsAFileWritesIt(t *testing.T) {
	noise := 2.5
	for _, shape := range AutoShapes {
		l := Level{Min: 0, Max: 100, Step: 1}
		a := DefaultAuto(shape, l, 40)
		a.Noise, a.Spikes = &noise, &Spikes{Height: 20, Every: 7200, Lasts: 420}
		if shape == ShapeFollow {
			a.Of = "activity"
		}
		if err := a.check(&l); err != nil {
			t.Errorf("%s as it is first offered: %v", shape, err)
		}
		raw, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		var back Auto
		if err := json.Unmarshal(raw, &back); err != nil {
			t.Errorf("%s: %v", raw, err)
		} else if !reflect.DeepEqual(a, back) {
			t.Errorf("%s came back as %+v", raw, back)
		}
		s := a.Sample(l, 200)
		if len(s.Values) != 200 || s.Span <= 0 {
			t.Errorf("%s is drawn as %+v", shape, s)
		}
		if lo, hi := slices.Min(s.Values), slices.Max(s.Values); lo < 0 || hi > 100 || hi-lo < 1 {
			t.Errorf("%s is drawn from %.1f to %.1f", shape, lo, hi)
		}
	}
	raw, _ := json.Marshal(DefaultAuto(ShapeDay, Level{Min: 0, Max: 100, Step: 1}, 40))
	if want := `{"day":{"night":25,"day":55,"start":"08:30","stop":"18:00","days":"mon-fri"}}`; string(raw) != want {
		t.Errorf("a day is written %s", raw)
	}
	for text, want := range map[string]string{
		`{"wave": {"low": 1, "high": 2}}`:                            `"every" is missing`,
		`{"wave": {"low": 1, "high": 2, "every": "2x"}}`:             "no length of time",
		`{"wave": {"low": 1, "high": 2, "every": "2h", "speed": 3}}`: `no setting "speed"`,
		`{"zigzag": {}}`: `"zigzag" is no shape`,
		`{"noise": 3}`:   "names a shape",
		`{"steady": {"at": 3}, "fill": {"from": 0, "to": 1, "every": "2h"}}`:           "one shape",
		`{"timed": {"base": 1, "high": 2, "at": "25:00", "lasts": "2h", "days": "x"}}`: "no time of the day",
		`{"follow": {"base": 1, "adds": 2, "rise": "1m", "fall": "1m"}}`:               `"of" is the control`,
	} {
		var a Auto
		if err := json.Unmarshal([]byte(text), &a); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, not %q", text, err, want)
		}
	}
}

// What a file says wrong of what goes by itself is refused, naming it.
// A switch behind a battery: its ports all go by one activity, each from where it starts.
const linksModel = `{
  "kind": "snmplens-simulator-model", "formatVersion": 2, "id": "links", "name": "Links", "category": "power",
  "system": { "descr": "links", "objectId": "1.3.6.1.4.1.32473.1.4" },
  "parameters": [{ "id": "ports", "name": "Ports", "min": 1, "max": 4, "default": 4 }],
  "controls": [
    { "id": "activity", "name": "Activity", "level": { "min": 0, "max": 300, "start": 100, "unit": "%" } },
    { "id": "traffic", "name": "Traffic of {#}", "each": "ports", "level": { "min": 0, "max": 100, "start": [20, 4, 1], "unit": "%", "high": 90 },
      "follows": { "value": "start * activity / 100", "rise": "1m", "boot": "start / 2" } },
    { "id": "mains", "name": "Mains", "states": { "ok": 1, "lost": 2 }, "bad": ["lost"] },
    { "id": "volts", "name": "Voltage", "level": { "min": 0, "max": 300, "start": 230, "unit": "V", "low": 190, "high": 250 } },
    { "id": "charge", "name": "Battery", "level": { "min": 0, "max": 100, "start": 100, "unit": "%", "low": 30 },
      "follows": { "rate": "if(is(supply, battery), -(5 + work), if(is(mains, ok) > (charge > 99), 60, 0))", "per": "1h" } }
  ],
  "computed": [
    { "id": "supply", "name": "Supplied by", "formula": "1 + max(is(mains, lost), volts < 190)", "states": { "mains": 1, "battery": 2 }, "bad": ["battery"] },
    { "id": "work", "formula": "mean(traffic)" }
  ],
  "objects": [
    { "oid": "1.3.6.1.4.1.32473.9.1.{#}", "name": "traffic.{#}", "each": "ports", "type": "Integer32", "formula": "traffic" },
    { "oid": "1.3.6.1.4.1.32473.9.2.0", "name": "charge.0", "type": "Integer32", "formula": "charge" }
  ],
  "breakdowns": [
    { "id": "empty", "name": "It stops", "when": "charge < 1", "steps": [{ "set": { "volts": 0 } }] }
  ]
}`

// The rows of one control follow the same thing, each from where the file starts it.
func TestEachRowGoesFromItsOwnStart(t *testing.T) {
	p := pilotedOn(t, linksModel, noon, func(d *Device) { d.Pilot.On = true })
	p.near("traffic.1", 10, 0) // half of it while it starts
	p.goes(20 * time.Minute)
	for key, want := range map[string]float64{"traffic.1": 20, "traffic.2": 4, "traffic.3": 1, "traffic.4": 20} {
		p.near(key, want, 0.001)
	}
	p.set("activity", 250)
	p.goes(20 * time.Minute)
	for key, want := range map[string]float64{"traffic.1": 50, "traffic.2": 10, "traffic.3": 2.5, "traffic.4": 50} {
		p.near(key, want, 0.001)
	}
	// Nowhere else does it name anything.
	wrong := strings.Replace(linksModel, `"formula": "mean(traffic)"`, `"formula": "start"`, 1)
	if _, err := ParseCustomModel([]byte(wrong)); err == nil || !strings.Contains(err.Error(), `names "start"`) {
		t.Errorf("a computed value that starts: %v", err)
	}
}

// What brings what is said by its names: a computed value by its own when it has one, by
// what it is made of when it has none, and nothing twice. It is lit while its cause is
// wrong, and not because what follows it is.
func TestWhatBringsWhatIsSaid(t *testing.T) {
	p := pilotedOn(t, linksModel, noon, nil)
	links := func() map[string]PageLink {
		out := map[string]PageLink{}
		for _, l := range p.l.page(p.now).Links {
			out[l.To] = l
		}
		return out
	}
	is := func(when string, charge, stops bool) {
		t.Helper()
		all := links()
		want := map[string]PageLink{
			"Traffic of {#}": {From: []string{"Activity"}, To: "Traffic of {#}"},
			"Battery":        {From: []string{"Supplied by", "Traffic of {#}"}, To: "Battery", Slowly: true, Now: charge},
			"It stops":       {From: []string{"Battery"}, To: "It stops", Breaks: true, Now: stops},
		}
		for to, w := range want {
			got := all[to]
			got.Within = 0
			if !reflect.DeepEqual(got, w) {
				t.Errorf("%s: %+v, not %+v", when, got, w)
			}
		}
		if len(all) != len(want) {
			t.Errorf("%s: %+v", when, all)
		}
	}
	is("at rest", false, false)
	p.goes(20 * time.Minute)
	is("warm", false, false)
	p.set("volts", 150)
	p.goes(time.Minute)
	is("on its battery", true, false)
	p.set("volts", 230)
	p.set("charge", 20)
	is("low, and charging", false, false)
	p.set("charge", 0)
	is("empty", false, true)
}

func TestAWrongLawIsRefused(t *testing.T) {
	for _, c := range []struct{ from, to, want string }{
		{`"value": "inlet + (8`, `"value": "outlet + (8`, `names "outlet"`},
		{`"rise": "20s"`, `"rise": "soon"`, `"rise"`},
		{`"per": "1h"`, `"per": "0s"`, `"per" is a length of time`},
		{`"rate": "if(is(mains, lost), -(20 + activity), 60)", "per": "1h"`, `"rate": "1", "value": "2"`, `goes to a "value" or changes at a "rate"`},
		{`"boot": "warm"`, `"boot": "cold"`, `not "cold"`},
		{`"then": "locked"`, `"then": "off"`, `not "off"`},
		{`"for": "10m-12m"`, `"for": "12m-10m"`, "between what"},
		{`"every-day"`, `"sundays"`, `"mon-fri" or "every-day"`},
		{`"night": 8`, `"night": 800`, "goes from 0 to 100"},
		{`"lasting": "20m"`, `"lasting": "long"`, `"lasting"`},
		{`"when": "inlet > 38", `, ``, `"lasting" is for`},
		{`"when": "inlet > 38"`, `"when": "over(inlet, 38, 36)"`, "2 operands here"},
		{`"chance": "30d"`, `"chance": "often"`, `"chance" is about how often`},
		{`"auto": { "steps"`, `"auto": { "turns"`, `goes by "steps"`},
	} {
		if n := strings.Count(pilotModel, c.from); n != 1 {
			t.Fatalf("%q is there %d times", c.from, n)
		}
		_, err := ParseCustomModel([]byte(strings.Replace(pilotModel, c.from, c.to, 1)))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, not %q", c.to, err, c.want)
		}
	}
}

// Every shape keeps to what it is asked: a day is busy between its hours, a fixed time
// comes at its time, one that settles is there when it says.
func TestTheShapesOfAValue(t *testing.T) {
	at := func(a Auto, h float64) float64 {
		midnight := time.Date(2026, 12, 14, 0, 0, 0, 0, time.Local) // a Monday
		after := time.Duration(h * float64(time.Hour))
		return newCurve(a, 3).at(moment{ran: after.Seconds(), clock: midnight.Add(after)})
	}
	set := func(shape string, kv ...any) Auto {
		a := Auto{Shape: shape, Set: map[string]float64{}}
		for i := 0; i < len(kv); i += 2 {
			switch v := kv[i+1].(type) {
			case int:
				a.Set[kv[i].(string)] = float64(v)
			case float64:
				a.Set[kv[i].(string)] = v
			}
		}
		return a
	}
	office := set(ShapeDay, "night", 10, "day", 70, "start", 8*3600, "stop", 18*3600, "days", DaysWork)
	shift := set(ShapeDay, "night", 10, "day", 70, "start", 22*3600, "stop", 6*3600, "days", DaysAll)
	backup := set(ShapeTimed, "base", 5, "high", 80, "at", 23*3600, "lasts", 2*3600, "days", DaysWork)
	warm := set(ShapeRise, "from", 20, "to", 60, "within", 3600, "past", 10)
	for _, c := range []struct {
		name string
		a    Auto
		h    float64
		lo   float64
		hi   float64
	}{
		{"an office at night", office, 3, 10, 10.5}, {"in the morning", office, 10.5, 66, 70}, {"at noon", office, 13, 45, 56},
		{"in the evening", office, 21, 10, 11}, {"on Friday", office, 4*24 + 10.5, 66, 70}, {"on Saturday", office, 5*24 + 10.5, 10, 10.5},
		{"a night shift at two", shift, 26, 69, 70}, {"at noon", shift, 36, 10, 10.5}, {"at midnight", shift, 24, 68, 70},
		{"a backup at ten to eleven", backup, 22.8, 5, 5}, {"at eleven", backup, 23.1, 80, 80}, {"past midnight", backup, 24.5, 80, 80},
		{"after it", backup, 25.1, 5, 5}, {"one begun on Friday", backup, 5*24 + 0.5, 80, 80}, {"none on Saturday", backup, 5*24 + 23.5, 5, 5},
		{"cold", warm, 0, 20, 20}, {"warm", warm, 1, 58.8, 61.2}, {"for good", warm, 5, 59.99, 60.01},
	} {
		if x := at(c.a, c.h); x < c.lo || x > c.hi {
			t.Errorf("%s: %.2f, not from %v to %v", c.name, x, c.lo, c.hi)
		}
	}
	past := 0.0
	for i := range 200 {
		past = max(past, at(warm, float64(i)/100))
	}
	if past < 63.8 || past > 64.2 {
		t.Errorf("a tenth past where it settles is 64, and it went up to %.2f", past)
	}
}
