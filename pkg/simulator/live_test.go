package simulator

import (
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
)

const benchModel = `{
  "kind": "snmplens-simulator-model", "formatVersion": 2, "id": "bench", "name": "Bench", "category": "server",
  "system": { "descr": "bench", "objectId": "1.3.6.1.4.1.32473.1.2" },
  "interfaces": [{ "index": 4, "descr": "Port", "name": "p4", "type": 6, "speedMbps": 1000, "up": true }],
  "network": { "interface": 4, "packetsPerSec": 5, "tcp": [22, 443], "udp": [161] },
  "parameters": [
    { "id": "fans", "name": "Fans", "min": 2, "max": 4, "default": 3 },
    { "id": "ports", "name": "Ports", "min": 0, "max": 2, "default": 1 }
  ],
  "controls": [
    { "id": "temp", "name": "Temperature", "level": { "min": 0, "max": 100, "start": 40, "high": 70 } },
    { "id": "fan", "name": "Fan", "each": "fans", "states": { "ok": 2, "failed": 4 }, "bad": ["failed"], "notify": { "failed": "fanFailed", "ok": "fanOk" } },
    { "id": "rate", "name": "Rate", "level": { "min": 0, "max": 1000, "start": 10 } },
    { "id": "level", "name": "Level {#}", "each": "ports", "level": { "min": -10, "max": 10, "start": [1, 2] } }
  ],
  "computed": [
    { "id": "state", "name": "State", "formula": "max(fan, 2 + over(temp, 70))", "states": { "ok": 2, "warm": 3, "failed": 4 },
      "warn": ["warm"], "bad": ["failed"], "notify": { "warm": "tooWarm" } }
  ],
  "objects": [
    { "oid": "1.3.6.1.4.1.32473.9.1.0", "name": "temp.0", "type": "Integer32", "formula": "temp" },
    { "oid": "1.3.6.1.4.1.32473.9.2.{#}", "name": "fan.{#}", "each": "fans", "type": "Integer32", "formula": "fan" },
    { "oid": "1.3.6.1.4.1.32473.9.3.0", "name": "state.0", "type": "Integer32", "formula": "state" },
    { "oid": "1.3.6.1.4.1.32473.9.4.0", "name": "count.0", "type": "Counter64", "counter": { "formula": "rate * 1000", "start": 500, "swing": 0.5 } },
    { "oid": "1.3.6.1.4.1.32473.9.5.0", "name": "word.0", "type": "OctetString", "formula": "state", "values": { "2": "fine", "4": "broken" } },
    { "oid": "1.3.6.1.4.1.32473.9.6.0", "name": "tenths.0", "type": "OctetString", "formula": "temp / 3", "decimals": 1 },
    { "oid": "1.3.6.1.4.1.32473.9.7.{#+10}", "each": "fans", "type": "Integer32", "value": "{#}" },
    { "oid": "1.3.6.1.4.1.32473.9.9.0", "name": "rate.0", "type": "Gauge32", "formula": "rate" },
    { "oid": "1.3.6.1.4.1.32473.9.8.{#}", "each": "fans", "type": "OctetString", "value": ["left {#}", "right {#}"] }
  ],
  "breakdowns": [
    { "id": "fan-stops", "name": "A fan stops", "choose": "fans",
      "steps": [{ "set": { "fan": "failed" } }, { "set": { "temp": 90 }, "over": "100s" }], "end": { "over": "10s" } },
    { "id": "all-stop", "name": "All stop", "steps": [{ "set": { "fan": "failed" } }] },
    { "id": "hot", "name": "Hot", "steps": [{ "after": "5s", "set": { "temp": 80 } }], "for": "20s", "end": { "notify": "fanOk1" } }
  ],
  "notifications": [
    { "name": "fanFailed", "oid": "1.3.6.1.4.1.32473.0.1", "each": "fans", "objects": ["1.3.6.1.4.1.32473.9.2.{#}"] },
    { "name": "fanOk", "oid": "1.3.6.1.4.1.32473.0.2", "each": "fans", "objects": ["1.3.6.1.4.1.32473.9.2.{#}"] },
    { "name": "fanOk1", "oid": "1.3.6.1.4.1.32473.0.4", "objects": [] },
    { "name": "tooWarm", "oid": "1.3.6.1.4.1.32473.0.3", "objects": ["1.3.6.1.4.1.32473.9.1.0"] }
  ]
}`

func useBench(t *testing.T) Device {
	t.Helper()
	m, err := ParseCustomModel([]byte(benchModel))
	if err != nil {
		t.Fatal(err)
	}
	useCustomModels(t, m)
	return Device{ID: "bench-1", Name: "bench", Model: m.ID(), Address: "127.0.0.1", Versions: []string{"v2c"}, Community: "public"}
}

// benchLive is a device's settings as if it started at t0, nothing following
// them but the test.
func benchLive(t *testing.T, d Device, t0 time.Time) (*live, *tree) {
	t.Helper()
	objs, _, l, err := d.made()
	if err != nil {
		t.Fatal(err)
	}
	tr, err := newTree(objs)
	if err != nil {
		t.Fatal(err)
	}
	l.state.Store(l.shape.first(l.effective(), t0))
	v := l.state.Load().view(t0)
	for i := range l.watch {
		l.watch[i].seen = l.watch[i].read(v)
	}
	return l, tr
}

func (l *live) read(tr *tree, oid string, t0, now time.Time) any {
	return readAt(tr, "1.3.6.1.4.1.32473.9."+oid, clock{started: t0, now: now, live: l.state.Load().view(now)})
}

// A formula says what it reads as saying: signs in their order, the row's own
// control, all of them inside max, min, sum and mean.
func TestFormulas(t *testing.T) {
	useBench(t)
	m, _ := findModel("custom:bench")
	of := m.live.shape(Identity{Params: map[string]int{"fans": 4, "ports": 2}})
	st := of.first(of.starts(map[string]float64{"fan.2": 4, "temp": 75}), time.Time{})
	for src, want := range map[string]float64{
		"1 + 2 * 3":                          7,
		"(1 + 2) * 3":                        9,
		"-temp + 80":                         5,
		"10 - 4 - 3":                         3,
		"8 / 4 / 2":                          1,
		"temp / 0":                           0,
		"fans":                               4,
		"fan":                                4,
		"fan.1":                              2,
		"{#} * 10":                           20,
		"max(fan)":                           4,
		"min(fan)":                           2,
		"sum(fan)":                           10,
		"mean(fan)":                          2.5,
		"sum(is(fan, failed))":               1,
		"sum({#} * is(fan, ok))":             8,
		"max(temp, 80, fan)":                 80,
		"over(temp, 70) + under(temp, 70)":   1,
		"over(temp, 75)":                     0,
		"if(is(fan, failed), 0, 100)":        0,
		"if(over(temp, 90), 1, 2)":           2,
		"round(temp / 2)":                    38,
		"is(state, failed)":                  1,
		"max(state, sum(is(fan, ok)) * 100)": 300,
		"min(3, max(fan))":                   3,
		"sum(level)":                         3,
		"max(if(is(fan, ok), {#}, 0))":       4,
	} {
		f, err := m.live.parseFormula(src, 0)
		if err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		if got := f.at(st.view(time.Time{}), 2); got != want {
			t.Errorf("%s = %v, not %v", src, got, want)
		}
	}
	for src, want := range map[string]string{
		"":                        "empty",
		"1 +":                     "stops before its end",
		"1 2":                     `"2" is not expected`,
		"temp $ 2":                `"$" is not expected at character 6`,
		"speed":                   `names "speed"`,
		"level":                   "there are several of \"level\"",
		"fan.9":                   "as few as 2",
		"temp.1":                  "names no row",
		"cos(1)":                  `no function "cos"`,
		"over(temp)":              "over takes 2 operands",
		"is(fan, broken)":         `"broken" is no state of fan`,
		"is(temp, ok)":            `"ok" is no state of temp`,
		"sum(fan + level)":        "not as many ports as fans",
		"sum(fan * sum(fan))":     "inside another",
		"1..2":                    "is not a number",
		"max()":                   "not expected",
		strings.Repeat("(", 40):   "more than 32 brackets",
		strings.Repeat("1+", 600): "at most 1000 characters",
	} {
		if _, err := m.live.parseFormula(src, 0); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, not %q", src, err, want)
		}
	}
	wide := &liveModel{params: []ModelParam{{Name: "rows", Max: 1024}}, rows: []paramRows{{per: -1, most: 1024}}, controls: []control{{level: &Level{}}},
		symbols: map[string]symbol{"x": {kind: symControl, each: 0}}}
	if _, err := wide.parseFormula(strings.Repeat("sum(x) + ", 90)+"1", 0); err == nil {
		t.Error("ninety sums over a thousand rows, for each of a thousand rows, were taken")
	}
	if _, err := m.live.parseFormula("{#}", -1); err == nil {
		t.Error("a row was read where there is one value")
	}
}

// What is set is what a manager reads, texts and rows included.
func TestAValueFollowsWhatIsSet(t *testing.T) {
	d := useBench(t)
	t0 := time.Now()
	l, tr := benchLive(t, d, t0)
	read := func(oid string) any { return l.read(tr, oid, t0, t0) }
	for oid, want := range map[string]any{"1.0": 40, "2.3": 2, "3.0": 2, "5.0": "fine", "6.0": "13.3", "7.11": 1, "7.13": 3, "8.1": "left 1", "8.2": "right 2", "8.3": "left 3"} {
		if got := read(oid); got != want {
			t.Errorf("%s is %v, not %v", oid, got, want)
		}
	}
	for key, v := range map[string]float64{"temp": 75, "fan.3": 4} {
		if err := l.set(key, v, t0); err != nil {
			t.Fatal(err)
		}
	}
	for oid, want := range map[string]any{"1.0": 75, "2.3": 4, "2.1": 2, "3.0": 4, "5.0": "broken", "6.0": "25.0"} {
		if got := read(oid); got != want {
			t.Errorf("set, %s is %v, not %v", oid, got, want)
		}
	}
	for key, v := range map[string]float64{"temp": 101, "fan.1": 3, "fan": 2, "fan.4": 2, "fan.0": 2, "nothing": 1, "temp.1": 2, "state": 2, "fans": 2} {
		if err := l.set(key, v, t0); err == nil {
			t.Errorf("%s was set to %v", key, v)
		}
	}
	if kept := l.kept(); len(kept) != 2 || kept["temp"] != 75 || kept["fan.3"] != 4 {
		t.Errorf("kept %v", kept)
	}
	d.Controls = l.kept()
	d.Controls["gone"], d.Controls["fan.1"] = 3, 99 // of a model that has changed since
	l, tr = benchLive(t, d, t0)
	if read("1.0") != 75 || read("2.3") != 4 || read("2.1") != 2 {
		t.Error("what was kept is not what it starts as")
	}
}

// A breakdown lays what it sets over what a person did, and gives that back.
func TestABreakdownIsLaidOverWhatWasSet(t *testing.T) {
	d := useBench(t)
	t0 := time.Now()
	l, tr := benchLive(t, d, t0)
	at := func(s float64) time.Time { return t0.Add(time.Duration(s * float64(time.Second))) }
	want := func(s float64, oid string, x any) {
		t.Helper()
		l.advance(at(s))
		if got := l.read(tr, oid, t0, at(s)); got != x {
			t.Errorf("at %v s, %s is %v, not %v", s, oid, got, x)
		}
	}
	do := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	do(l.set("temp", 50, at(0)))
	do(l.start("fan-stops", 2, at(0)))
	do(l.start("fan-stops", 2, at(1))) // under way: no second one
	if n := len(l.page(at(1)).Runs); n != 1 {
		t.Fatalf("%d breakdowns under way", n)
	}
	want(0, "2.2", 4)
	want(0, "2.1", 2)
	want(50, "1.0", 70)
	want(100, "1.0", 90)
	want(200, "1.0", 90)

	// Another that sets the same fan: stopping the first leaves it stopped.
	do(l.start("all-stop", 1, at(200)))
	want(200, "2.1", 4)
	do(l.stop("fan-stops", 2, at(200)))
	want(200, "2.2", 4)
	want(205, "1.0", 70)
	want(210, "1.0", 50)

	// Put right by hand, a fan is the person's; the last one ends it.
	do(l.set("fan.1", 2, at(210)))
	want(210, "2.1", 2)
	want(210, "2.3", 4)
	do(l.set("fan.2", 2, at(210)))
	if n := len(l.page(at(210)).Runs); n != 1 {
		t.Errorf("%d breakdowns under way, with a fan still stopped", n)
	}
	do(l.set("fan.3", 2, at(210)))
	if p := l.page(at(210)); len(p.Runs) != 0 {
		t.Errorf("%+v is under way and sets nothing", p.Runs)
	}

	// One that comes later and ends by itself.
	do(l.start("hot", 0, at(300)))
	want(304, "1.0", 50)
	want(305, "1.0", 80)
	want(305, "3.0", 3)
	want(320, "1.0", 50)
	want(320, "3.0", 2)

	do(l.start("fan-stops", 3, at(400)))
	l.restore(at(450))
	want(450, "1.0", 40)
	want(450, "2.3", 2)
	if p := l.page(at(450)); p.Changed || len(p.Runs) > 0 {
		t.Errorf("put back in order, and changed: %+v", p.Runs)
	}
	if err := l.start("fan-stops", 4, at(500)); err == nil {
		t.Error("a fan the device does not have broke down")
	}
	if err := l.start("nothing", 1, at(500)); err == nil {
		t.Error("a breakdown the model does not have was started")
	}
}

// A counter whose rate is a formula counts what the rate was, and never goes
// back: a manager would read it as having wrapped.
func TestACounterFollowsItsRateAndNeverGoesBack(t *testing.T) {
	d := useBench(t)
	t0 := time.Now()
	l, tr := benchLive(t, d, t0)
	count := func(s float64) uint64 {
		return l.read(tr, "4.0", t0, t0.Add(time.Duration(s*float64(time.Second)))).(uint64)
	}
	if n := count(0); n != 500 {
		t.Errorf("starts at %d", n)
	}
	// 600 s of a swing of 300 s: what swings evens out.
	if n := count(600) - count(0); n < 5_900_000 || n > 6_100_000 {
		t.Errorf("10 000 a second for ten minutes counted %d", n)
	}
	r := rand.New(rand.NewPCG(1, 2))
	last, s := count(0), 0.0
	for i := range 4000 {
		s += r.Float64() * 20
		now := t0.Add(time.Duration(s * float64(time.Second)))
		l.advance(now)
		if n := count(s); n < last {
			t.Fatalf("change %d: from %d back to %d", i, last, n)
		} else {
			last = n
		}
		switch r.IntN(4) {
		case 0:
			_ = l.set("rate", float64(r.IntN(1001)), now)
		case 1:
			l.setSpeed([]float64{1, 10, 100, 1000}[r.IntN(4)], now)
		case 2:
			_ = l.start([]string{"hot", "fan-stops"}[r.IntN(2)], 1, now)
		case 3:
			// A rate on its way, as a breakdown would have it.
			l.mu.Lock()
			from := l.state.Load().motions[2][0].at(now)
			l.rebase([2]int{2, 1}, motion{from: from, to: float64(r.IntN(1001)), start: now, over: time.Duration(r.IntN(60)) * time.Second})
			l.commit(now)
			l.mu.Unlock()
		}
		if n := count(s); n+1 < last {
			t.Fatalf("change %d took it from %d back to %d", i, last, n)
		}
	}

	l, tr = benchLive(t, d, t0)
	_ = l.set("rate", 0, t0)
	if a, b := count(0), count(1000); a != b {
		t.Errorf("a rate of nothing counted %d", b-a)
	}
	// From nothing to 1000 in 300 s, a swing's period: the triangle's area.
	l.rebase([2]int{2, 1}, motion{from: 0, to: 1000, start: t0, over: 300 * time.Second})
	l.commit(t0)
	if n := float64(count(300)-count(0)) / 150_000_000; n < 0.8 || n > 1.2 {
		t.Errorf("a rate that rises counted %.2f times what it should", n)
	}
}

// What changed is said as a manager reads it, a slider drawn along being one
// change; and a state notifies whatever brought it there.
func TestWhatChangedIsSaid(t *testing.T) {
	d := useBench(t)
	t0 := time.Now()
	l, _ := benchLive(t, d, t0)
	var sent []string
	l.send = func(name string, _ Spot) []string {
		sent = append(sent, name)
		return []string{"127.0.0.1:162"}
	}
	for i, v := range []float64{45, 50, 55, 60} {
		if err := l.set("temp", v, t0.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	lines := func() []string {
		var out []string
		for _, c := range l.page(t0).Changes {
			switch c.Kind {
			case ChangeValue:
				line := c.Object + " " + c.From + " > " + c.To
				if c.Over > 0 {
					line += " in " + c.Over.String()
				}
				out = append(out, line)
			case ChangeNotification:
				out = append(out, "sent "+c.Name+" to "+strings.Join(c.Sent, ","))
			default:
				out = append(out, c.Kind+" "+c.Name)
			}
		}
		return out
	}
	if got, want := lines(), []string{"temp.0 40 > 60", "tenths.0 13.3 > 20.0"}; !slices.Equal(got, want) {
		t.Errorf("a slider drawn along is said as %q", got)
	}
	l.log = nil
	if err := l.set("temp", 75, t0.Add(10*time.Second)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sent, []string{"tooWarm"}) {
		t.Errorf("sent %v", sent)
	}
	l.log, sent = nil, nil
	if err := l.start("fan-stops", 2, t0.Add(20*time.Second)); err != nil {
		t.Fatal(err)
	}
	if got, want := lines(), []string{"breakdown A fan stops", "fan.2 ok(2) > failed(4)", "state.0 warm(3) > failed(4)", "word.0 3 > broken",
		"sent fanFailed to 127.0.0.1:162", "temp.0 75 > 90 in 1m40s", "tenths.0 25.0 > 30.0 in 1m40s"}; !slices.Equal(got, want) {
		t.Errorf("a breakdown is said as\n%s", strings.Join(got, "\n"))
	}
	// What is set meanwhile is there at once, whatever the breakdown is still moving.
	l.log = nil
	if err := l.set("rate", 500, t0.Add(30*time.Second)); err != nil {
		t.Fatal(err)
	}
	if got, want := lines(), []string{"rate.0 10 > 500"}; !slices.Equal(got, want) {
		t.Errorf("a level set during a breakdown is said as %q", got)
	}
}

// Over the wire: what is set is answered at once, a state sends its
// notification about its own row, and steps come by themselves.
func TestABreakdownIsSeenOverTheWire(t *testing.T) {
	useBench(t)
	raw := strings.NewReplacer(`"after": "5s"`, `"after": "300ms"`, `"for": "20s"`, `"for": "900ms"`).Replace(benchModel)
	m, err := ParseCustomModel([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	useCustomModels(t, m)
	rec := listenForTraps(t)
	d := Device{ID: "bench-1", Name: "bench", Model: m.ID(), Address: "127.0.0.1", Versions: []string{"v2c"}, Community: "public",
		EngineID: mustDeviceEngine(t, m.ID()),
		Traps:    Traps{Destinations: []Destination{{ID: "a", Host: "127.0.0.1", Port: rec.port(), Version: "v2c", Community: "public"}}}}
	f := NewFleet()
	t.Cleanup(f.StopAll)
	d = startOnFreePort(t, f, d)
	g := connect(t, &gosnmp.GoSNMP{Target: d.Address, Port: uint16(d.Port), Version: gosnmp.Version2c, Community: "public", Timeout: 2 * time.Second})
	get := func(oid string) int64 {
		return gosnmp.ToBigInt(getOne(t, g, ".1.3.6.1.4.1.32473.9."+oid).Value).Int64()
	}
	next := func() *gosnmp.SnmpPacket {
		t.Helper()
		raw, _ := rec.next(t)
		return decodeTrap(t, raw, gosnmp.Version2c)
	}
	if err := f.BreakDown(d.ID, "fan-stops", 3); err != nil {
		t.Fatal(err)
	}
	if get("2.3") != 4 || get("2.2") != 2 || get("3.0") != 4 {
		t.Error("the fan that stopped is not the one that answers so")
	}
	p := next()
	if got := trapOIDOf(t, p); got != ".1.3.6.1.4.1.32473.0.1" {
		t.Errorf("sent %s", got)
	}
	if v := p.Variables[2]; v.Name != ".1.3.6.1.4.1.32473.9.2.3" || gosnmp.ToBigInt(v.Value).Int64() != 4 {
		t.Errorf("the notification carries %s = %v", v.Name, v.Value)
	}
	if err := f.Restore(d.ID); err != nil {
		t.Fatal(err)
	}
	if got := trapOIDOf(t, next()); got != ".1.3.6.1.4.1.32473.0.2" {
		t.Errorf("put right, sent %s", got)
	}
	if err := f.BreakDown(d.ID, "hot", 0); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int64{80, 40} { // the step that comes later, then its end
		for limit := time.Now().Add(30 * time.Second); get("1.0") != want; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(limit) {
				t.Fatalf("waited for %d, and it is %d", want, get("1.0"))
			}
		}
	}
	if kept, err := f.Settings(d.ID); err != nil || len(kept) != 0 {
		t.Errorf("a breakdown that ended is kept: %v, %v", kept, err)
	}
	if err := f.SetControl(d.ID, "temp", 33); err != nil || get("1.0") != 33 {
		t.Errorf("set to 33: %v, %d", err, get("1.0"))
	}
	if p, err := f.Page(d); err != nil || !p.Changed || len(p.Changes) == 0 || p.Controls[0].Value != 33 {
		t.Errorf("its page: %+v, %v", p, err)
	}
	f.StopAll()
	if err := f.SetControl(d.ID, "temp", 50); err == nil {
		t.Error("a stopped device was set")
	}
	d, err = d.SetOf("temp", 50)
	if err != nil || d.Controls["temp"] != 50 {
		t.Errorf("a stopped device keeps %v, %v", d.Controls, err)
	}
	if p, err := f.Page(d); err != nil || p.Controls[0].Value != 50 || !p.Changed {
		t.Errorf("a stopped device's page: %+v, %v", p.Controls, err)
	}
}

// Faults limited to a subtree touch what reads it and nothing else.
func TestAFaultIsLimitedToAPart(t *testing.T) {
	a := startAgent(t, Config{Versions: []string{"v2c"}, Community: "public"})
	g := manager(a, gosnmp.Version2c, "public")
	g.Timeout = silent
	connect(t, g)
	ok := func(oids ...string) bool {
		res, err := g.Get(oids)
		return err == nil && res.Error == gosnmp.NoError
	}
	const other = ".1.3.6.1.2.1.1.5.0"
	for _, f := range []Faults{{Mute: true}, {LossPercent: 100}, {Error: FaultGenErr, ErrorPercent: 100}} {
		f.Under = "1.3.6.1.2.1.1.1"
		if err := a.SetFaults(f); err != nil {
			t.Fatal(err)
		}
		if ok(sysDescrOID) || ok(other, sysDescrOID) {
			t.Errorf("%+v: the part answered", f)
		}
		if !ok(other) {
			t.Errorf("%+v: what is outside of the part did not", f)
		}
	}
	// What a GETNEXT reaches is what counts, not where it starts.
	res, err := g.GetNext([]string{".1.3.6.1.2.1.1"})
	if err == nil && res.Error == gosnmp.NoError {
		t.Error("a GETNEXT that reaches the part was answered")
	}
	if err := a.SetFaults(Faults{Mute: true, Under: "nothing"}); err == nil {
		t.Error("a part that is no OID was taken")
	}
}

func mustDeviceEngine(t *testing.T, model string) string {
	t.Helper()
	id, err := NewEngineID(model, "bench-1")
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// What a file of the second version gets wrong is refused, and said.
func TestASecondVersionFileIsRefusedForWhatIsWrong(t *testing.T) {
	for _, c := range []struct{ name, from, to, want string }{
		{"written as the first version", `"formatVersion": 2`, `"formatVersion": 1`, `"formatVersion": 2`},
		{"two of one name", `"id": "temp"`, `"id": "fans"`, "already the id"},
		{"a name that is a function", `"id": "rate"`, `"id": "max"`, "is a function"},
		{"rows of nothing", `"name": "Fan", "each": "fans"`, `"name": "Fan", "each": "blades"`, `"blades" is no parameter`},
		{"a start out of its bounds", `"start": 40`, `"start": 400`, "outside of the level's bounds"},
		{"a start that is no state", `"bad": ["failed"], "notify": { "failed"`, `"start": "broken", "notify": { "failed"`, `"broken" is none of its states`},
		{"two states of one number", `"ok": 2, "failed": 4 }, "bad"`, `"ok": 2, "failed": 2 }, "bad"`, "given twice"},
		{"a tone for no state", `"warn": ["warm"]`, `"warn": ["cold"]`, `"cold" is none of its states`},
		{"a notification nobody has", `"warm": "tooWarm"`, `"warm": "tooCold"`, "none of the model's notifications"},
		{"a notification about a row, and none said", `"warm": "tooWarm"`, `"warm": "fanFailed"`, "nothing says which"},
		{"a formula that names what comes later", `"formula": "max(fan, 2 + over(temp, 70))"`, `"formula": "state"`, `names "state"`},
		{"a step that sets no control", `"steps": [{ "set": { "fan": "failed" } }] }`, `"steps": [{ "set": { "state": "failed" } }] }`, "which is no control"},
		{"a step past a level's bounds", `"set": { "temp": 80 }`, `"set": { "temp": 800 }`, "a number from 0 to 100"},
		{"a step to no state", `"steps": [{ "set": { "fan": "failed" } }] }`, `"steps": [{ "set": { "fan": "gone" } }] }`, "one of its states"},
		{"a step for a row no device has", `"steps": [{ "set": { "fan": "failed" } }] }`, `"steps": [{ "set": { "fan.5": "failed" } }] }`, "no device"},
		{"a step once it is over", `"after": "5s"`, `"after": "20s"`, "once the breakdown is over"},
		{"one that comes back before its end", `"for": "20s"`, `"for": "20s", "every": "10s"`, "longer than"},
		{"a state that takes its time", `"steps": [{ "set": { "fan": "failed" } }] }`, `"steps": [{ "set": { "fan": "failed" }, "over": "5s" }] }`, "changes at once"},
		{"a time that is none", `"for": "20s"`, `"for": "20 seconds"`, `"for" is a time`},
		{"a breakdown of nothing", `"steps": [{ "set": { "fan": "failed" } }] }`, `"steps": [] }`, "1 to 16 steps"},
		{"rows without their place", `"oid": "1.3.6.1.4.1.32473.9.2.{#}"`, `"oid": "1.3.6.1.4.1.32473.9.2.1"`, "needs {#} in the OID"},
		{"a formula for an address", `"type": "Integer32", "formula": "temp"`, `"type": "IpAddress", "formula": "temp"`, "a number or a text"},
		{"rows on one another", `9.7.{#+10}`, `9.2.{#+1}`, "declared twice"},
		{"a notification of what is not there", `"each": "fans", "objects": ["1.3.6.1.4.1.32473.9.2.{#}"] },
    { "name": "fanOk"`, `"each": "fans", "objects": ["1.3.6.1.4.1.32473.9.2.{#+1}"] },
    { "name": "fanOk"`, "does not answer"},
		{"an address on no interface", `"interface": 4`, `"interface": 1`, "an interface every such device has, not 1"},
		{"a port that is none", `"tcp": [22, 443]`, `"tcp": [0, 443]`, "a port is 1 to 65535"},
		{"a port given twice", `"tcp": [22, 443]`, `"tcp": [443, 443]`, "given once"},
		{"too many packets", `"packetsPerSec": 5`, `"packetsPerSec": 5e9`, "0 to 1000000"},
		{"a counter both ways", `"formula": "rate * 1000"`, `"formula": "rate * 1000", "perSecond": 3`, "how fast it grows"},
	} {
		if !strings.Contains(benchModel, c.from) {
			t.Fatalf("%s: the model does not say %s", c.name, c.from)
		}
		_, err := ParseCustomModel([]byte(strings.Replace(benchModel, c.from, c.to, 1)))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, not %q", c.name, err, c.want)
		}
	}
}

// Whatever a file says, it is read or refused, and one that is read makes
// devices whose every value can be read and whose every breakdown can be started.
func FuzzModelFile(f *testing.F) {
	raw, err := os.ReadFile("testdata/custom-model.json")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(raw)
	f.Add([]byte(benchModel))
	f.Add([]byte(stackModel))
	f.Add([]byte(hostModel))
	f.Fuzz(func(t *testing.T, raw []byte) {
		c, err := ParseCustomModel(raw)
		if err != nil {
			return
		}
		now := time.Now()
		id := Identity{Name: "fuzz", Seed: 1, live: c.m.live.shape(Identity{})}
		objs := c.m.build(id)
		l := newLive(id.live, objs, nil, Pilot{})
		for _, b := range c.m.live.breakdowns {
			_ = l.start(b.id, 1, now)
			l.advance(now.Add(time.Minute))
		}
		k := clock{started: now, now: now.Add(time.Hour), live: l.state.Load().view(now.Add(time.Hour))}
		for _, o := range objs {
			if err := checkValue(o.Type, o.Value.read(k)); err != nil {
				t.Fatalf("%s: %v", o.OID, err)
			}
		}
		l.page(now)
	})
}

// How long something has lasted is counted from when it began, by whatever began it, and
// what follows from it is noticed with nothing set meanwhile.
func TestSinceCountsHowLongAStateHasLasted(t *testing.T) {
	const model = `{
	  "kind": "snmplens-simulator-model", "formatVersion": 2, "id": "machine", "name": "UPS", "category": "power",
	  "system": { "descr": "ups", "objectId": "1.3.6.1.4.1.32473.1.4" },
	  "controls": [ { "id": "mains", "name": "Mains", "states": { "present": 1, "lost": 2 } } ],
	  "computed": [ { "id": "battery", "name": "Battery", "formula": "if(over(since(mains, lost), 60), 2, 1)", "states": { "normal": 1, "low": 2 }, "notify": { "low": "batteryLow" } } ],
	  "breakdowns": [ { "id": "cut", "name": "Power cut", "steps": [ { "set": { "mains": "lost" } } ], "for": "2m" } ],
	  "objects": [
	    { "oid": "1.3.6.1.4.1.32473.9.1.0", "name": "secondsOnBattery.0", "type": "Integer32", "formula": "since(mains, lost)" },
	    { "oid": "1.3.6.1.4.1.32473.9.2.0", "name": "batteryState.0", "type": "Integer32", "formula": "battery" },
	    { "oid": "1.3.6.1.4.1.32473.9.3.0", "name": "secondsOnMains.0", "type": "Integer32", "formula": "since(mains, present)" }
	  ],
	  "notifications": [ { "name": "batteryLow", "oid": "1.3.6.1.4.1.32473.0.2", "objects": ["1.3.6.1.4.1.32473.9.2.0"] } ]
	}`
	d := useMachine(t, model)
	t0 := time.Now()
	l, tr := benchLive(t, d, t0)
	at := func(s float64) time.Time { return t0.Add(time.Duration(s * float64(time.Second))) }
	want := func(s float64, onBattery, state, onMains int) {
		t.Helper()
		l.advance(at(s))
		for oid, x := range map[string]int{"1.0": onBattery, "2.0": state, "3.0": onMains} {
			if got := l.read(tr, oid, t0, at(s)); got != x {
				t.Errorf("at %v s, %s is %v, not %d", s, oid, got, x)
			}
		}
	}
	do := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want(5, 0, 1, 5)
	do(l.set("mains", 2, at(10)))
	want(30, 20, 1, 0)
	do(l.set("mains", 2, at(40))) // as it is: it began before
	want(70, 60, 1, 0)
	if _, waits := l.due(at(70)); !waits {
		t.Error("nothing is looked at again, and the battery will be low in a second")
	}
	if n := len(l.page(at(70)).Changes); n == 0 {
		t.Error("what was set was not said")
	}
	want(72, 62, 2, 0)
	said := l.page(at(72)).Changes
	if !slices.ContainsFunc(said, func(c Change) bool { return c.Kind == ChangeNotification && c.Name == "batteryLow" }) {
		t.Errorf("the battery is low, and only this was said: %+v", said)
	}
	do(l.set("mains", 1, at(80)))
	want(90, 0, 1, 10)
	do(l.start("cut", 0, at(100)))
	want(130, 30, 1, 0)
	want(170, 70, 2, 0)
	want(220, 0, 1, 140) // the person's setting is the one there was

	for from, c := range map[string]struct{ to, want string }{
		`"formula": "battery"`:                                    {`"formula": "since(battery, low)"`, "worked out"},
		`"formula": "since(mains, lost)"`:                         {`"formula": "since(mains, off)"`, `"off" is no state`},
		`"type": "Integer32", "formula": "since(mains, present)"`: {`"type": "Counter32", "counter": { "formula": "over(since(mains, lost), 5)" }`, "does not follow the time"},
	} {
		if _, err := ParseCustomModel([]byte(strings.Replace(model, from, c.to, 1))); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.to, err)
		}
	}
}

// A notification may say something of its own in an object: what every event of some
// devices goes through, and what no request reads there.
func TestANotificationSaysItsOwnText(t *testing.T) {
	const model = `{
	  "kind": "snmplens-simulator-model", "formatVersion": 2, "id": "machine", "name": "Storage", "category": "storage",
	  "system": { "descr": "nas", "objectId": "1.3.6.1.4.1.32473.1.5" },
	  "parameters": [ { "id": "disks", "name": "Disks", "count": 3 } ],
	  "controls": [
	    { "id": "disk", "name": "Disk {#}", "each": "disks", "states": { "good": 1, "failed": 2 }, "notify": { "failed": "diskFailed" } },
	    { "id": "fan", "name": "Fan", "states": { "ok": 1, "failed": 2 }, "notify": { "failed": "fanFailed" } }
	  ],
	  "objects": [ { "oid": "1.3.6.1.4.1.32473.9.1.{#}", "name": "disk.{#}", "each": "disks", "type": "Integer32", "formula": "disk" } ],
	  "notifications": [
	    { "name": "diskFailed", "oid": "1.3.6.1.4.1.32473.0.1", "each": "disks", "objects": ["1.3.6.1.4.1.32473.9.1.{#}", { "oid": "1.3.6.1.4.1.32473.9.2.0", "text": "Disk {#} failed." }] },
	    { "name": "fanFailed", "oid": "1.3.6.1.4.1.32473.0.2", "objects": [{ "oid": "1.3.6.1.4.1.32473.9.2.0", "text": "The fan stopped." }] }
	  ]
	}`
	useMachine(t, model)
	rec := listenForTraps(t)
	d := Device{ID: "nas-1", Name: "nas", Model: "custom:machine", Address: "127.0.0.1", Versions: []string{"v2c"}, Community: "public",
		EngineID: mustDeviceEngine(t, "custom:machine"),
		Traps:    Traps{Destinations: []Destination{{ID: "a", Host: "127.0.0.1", Port: rec.port(), Version: "v2c", Community: "public"}}}}
	f := NewFleet()
	t.Cleanup(f.StopAll)
	d = startOnFreePort(t, f, d)
	said := func(k int) string {
		t.Helper()
		raw, _ := rec.next(t)
		v := decodeTrap(t, raw, gosnmp.Version2c).Variables[k]
		if v.Name != ".1.3.6.1.4.1.32473.9.2.0" {
			t.Fatalf("the notification carries %s = %v", v.Name, v.Value)
		}
		return string(v.Value.([]byte))
	}
	if err := f.SetControl(d.ID, "disk.2", 2); err != nil {
		t.Fatal(err)
	}
	if s := said(3); s != "Disk 2 failed." {
		t.Errorf("the disk says %q", s)
	}
	if err := f.SetControl(d.ID, "fan", 2); err != nil {
		t.Fatal(err)
	}
	if s := said(2); s != "The fan stopped." {
		t.Errorf("the fan says %q", s)
	}
	for from, c := range map[string]struct{ to, want string }{
		`"text": "The fan stopped."`:                                                    {`"text": ""`, "1 to 255 octets"},
		`"text": "The fan stopped." }`:                                                  {`"txt": "The fan stopped." }`, "neither an OID nor"},
		`{ "oid": "1.3.6.1.4.1.32473.9.2.0", "text": "The`:                              {`{ "oid": "1.3.6.1.4.1.32473.9.2.0", "text": "Fan {#}: the`, "does not say of what"},
		`"objects": [{ "oid": "1.3.6.1.4.1.32473.9.2.0", "text": "The fan stopped." }]`: {`"objects": ["1.3.6.1.4.1.32473.9.2.0"]`, "does not answer"},
	} {
		if !strings.Contains(model, from) {
			t.Fatalf("the model has no %s", from)
		}
		if _, err := ParseCustomModel([]byte(strings.Replace(model, from, c.to, 1))); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.to, err)
		}
	}
}

// Octets that are no text are said in hex, as they are in the device's data: a bit
// string would be a character, or nothing.
func TestOctetsThatChangeAreSaidInHex(t *testing.T) {
	r := &formulaReading{typ: gosnmp.OctetString, words: map[int]string{0: "\x10", 1: "\x00", 2: "ok"}}
	for x, want := range map[float64]string{0: "10", 1: "00", 2: "ok"} {
		if got := r.written(x); got != want {
			t.Errorf("%v is said %q, not %q", x, got, want)
		}
	}
}
