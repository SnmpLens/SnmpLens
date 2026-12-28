package native

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/watch"
)

// follows is a session as binding a bundled model to a device makes it, rows being what
// each of its walks finds there.
func follows(t *testing.T, id, file, target string, rows map[string][]preset.Instance) storage.Session {
	t.Helper()
	p, errs, err := preset.LoadFile(filepath.Join("..", "..", "presets", file))
	if err != nil || len(errs) > 0 {
		t.Fatal(err, errs)
	}
	found := map[int][]preset.Instance{}
	for i, w := range p.Widgets {
		if w.Discover != nil {
			found[i] = rows[strings.TrimPrefix(w.Discover.Walk, ".")]
		}
	}
	p, calcs := preset.Materialise(preset.Expand(p, found))
	return storage.Session{ID: id, Name: p.Name, Targets: []string{target}, IntervalMs: p.IntervalSec * 1000,
		OID: strings.Join(preset.PollOIDs(p), ","), Calcs: calcs, Thresholds: engine.BandsOf(p.Widgets),
		Preset: &storage.SessionPreset{File: file, Name: p.Name, Widgets: p.Widgets}}
}

// named are names with no MIB loaded, in English.
func named(t *testing.T) naming {
	tr := inWords(t, "en")
	return naming{of: func(string) (string, string) { return "", "" }, say: tr.T, word: func(s string) string { return modelWord(tr, s) }}
}

func aFigure(v float64) *float64 { return &v }

// watched is a book over sessions that all poll.
func watched(t *testing.T, sessions ...storage.Session) (*watchBook, frame) {
	f := frame{monitor: sessions, running: map[string]bool{}, watch: watchNews{rev: 1, latest: map[string]*round{}}}
	for _, s := range sessions {
		f.running[s.ID] = true
	}
	b := &watchBook{}
	b.follow(f, "", named(t))
	return b, f
}

func partNames(d *watchedDevice) (out []string) {
	for _, p := range d.parts {
		out = append(out, string(p.family)+": "+p.name)
	}
	return out
}

var twoPorts = map[string][]preset.Instance{
	"1.3.6.1.2.1.31.1.1.1.1": {{Suffix: "3", Label: "GigabitEthernet1/0/3"}, {Suffix: "10", Label: "GigabitEthernet1/0/10"}},
}

// What a model reads of a port is one part of its device, whatever widget shows it.
func TestAPortIsOneLineWhateverReadsIt(t *testing.T) {
	b, _ := watched(t, follows(t, "s", "port-traffic.json", "10.0.0.2", twoPorts))
	if len(b.devices) != 1 {
		t.Fatalf("%d devices", len(b.devices))
	}
	d := b.devices[0]
	if got := partNames(d); !slices.Equal(got, []string{"port: Gi1/0/3", "port: Gi1/0/10"}) {
		t.Fatalf("the parts are %q", got)
	}
	var of []watch.Quantity
	for _, v := range d.parts[0].values {
		of = append(of, v.place.Quantity)
	}
	if !slices.Contains(of, watch.InUse) || !slices.Contains(of, watch.OutUse) {
		t.Errorf("a port is told by %q", of)
	}
	if d.count != b.count || d.count != len(d.parts[0].values)*2 {
		t.Errorf("%d values of the device, %d in all, %d of its first port", d.count, b.count, len(d.parts[0].values))
	}
}

// Traffic's "Keep watching" gives a session no model: the names it wrote say the port.
func TestWhatTheTrafficViewKeepsIsFiledByPort(t *testing.T) {
	say := named(t).say
	in, out := "1.3.6.1.2.1.31.1.1.1.6.3", "1.3.6.1.2.1.31.1.1.1.10.3"
	speed := "1.3.6.1.2.1.31.1.1.1.15.3"
	var calcs []calc.Value
	for key, oid := range map[string]string{"native.traffic.seriesIn": in, "native.traffic.seriesOut": out} {
		f := "rate(" + oid + ") * 8 / (" + speed + " * 1000000) * 100"
		calcs = append(calcs, calc.Value{Key: calc.Key(f, ""), Name: say(key, "port", "Uplink in the hall"), Formula: f, Unit: "%"})
	}
	b, _ := watched(t, storage.Session{ID: "s", Targets: []string{"10.0.0.2"}, IntervalMs: 10000, Calcs: calcs})
	d := b.devices[0]
	if got := partNames(d); !slices.Equal(got, []string{"port: Uplink in the hall"}) {
		t.Fatalf("the parts are %q", got)
	}
	if d.hand != 2 {
		t.Errorf("%d of its values are said to be asked for by hand", d.hand)
	}
}

// Two sessions may read the same thing of one device: it is one value, of the one that
// polls.
func TestAValueReadTwiceIsOne(t *testing.T) {
	uptime := "1.3.6.1.2.1.1.3.0"
	a := storage.Session{ID: "a", Targets: []string{"10.0.0.2"}, IntervalMs: 60000, OID: uptime}
	z := a
	z.ID = "z"
	f := frame{monitor: []storage.Session{a, z}, running: map[string]bool{"z": true}, watch: watchNews{rev: 1}}
	b := &watchBook{}
	b.follow(f, "", named(t))
	d := b.devices[0]
	if d.count != 1 || len(d.parts) != 1 || d.parts[0].values[0].session.ID != "z" {
		t.Fatalf("%d values in %d parts", d.count, len(d.parts))
	}
}

// The state of a device: what does not answer is over what is in alert, which is over
// what is past its limit and has raised nothing yet; what is polled by nobody is paused,
// whatever it last read.
func TestADeviceIsAsItsWorstValueIs(t *testing.T) {
	s := follows(t, "s", "port-traffic.json", "10.0.0.2", twoPorts)
	b, f := watched(t, s)
	d := b.devices[0]
	use := d.parts[0].values[0]
	if use.limits.Max == nil {
		t.Fatal("the use of a port has no limit")
	}
	at := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	reads := func(value float64) {
		r := &round{at: at, of: map[curveOf]point{}}
		for _, p := range d.parts {
			for _, v := range p.values {
				r.of[v.curveOf] = point{at: at, target: d.address, value: aFigure(0), latency: 12}
			}
		}
		r.of[use.curveOf] = point{at: at, target: d.address, value: aFigure(value), latency: 12}
		f.watch.latest = map[string]*round{"s": r}
	}
	is := func(what string, want watch.Condition) {
		t.Helper()
		b.follow(f, "", named(t))
		if d.cond != want {
			t.Errorf("%s: %d, want %d", what, d.cond, want)
		}
	}
	is("read by nobody yet", watch.Unread)
	reads(40)
	is("within its limits", watch.Normal)
	if d.worst == nil || d.worst.head != use {
		t.Error("a device with nothing wrong is not told by what is nearest its limit")
	}
	reads(*use.limits.Max + 3)
	is("past its limit for a moment", watch.Attention)
	raised := monitor.Standing{SessionID: "s", Target: d.address, OID: use.reading, Since: at.Add(-12 * time.Minute).Format(time.RFC3339Nano)}
	f.watch.stand = standingOf([]monitor.Standing{raised})
	is("raised", watch.Alert)
	if got := at.Sub(use.raised); got != 12*time.Minute {
		t.Errorf("raised %s ago", got)
	}
	f.watch.stand = standingOf([]monitor.Standing{raised, {SessionID: "s", Target: d.address, Kind: monitor.KindSilent, Since: at.Format(time.RFC3339Nano)}})
	is("not answering", watch.Silent)
	f.running, f.watch.rev = map[string]bool{}, 2
	b.follow(f, "", named(t))
	if d = b.devices[0]; d.cond != watch.Paused {
		t.Errorf("stopped: %d", d.cond)
	}
}

// A port that is down has no limit on its state: most ports of a switch are unused.
func TestAnUnusedPortIsNothingWrong(t *testing.T) {
	s := follows(t, "s", "switch-ports.json", "10.0.0.2", map[string][]preset.Instance{"1.3.6.1.2.1.2.2.1.2": {{Suffix: "3", Label: "Gi1/0/3"}, {Suffix: "4", Label: "Gi1/0/4"}}})
	b, f := watched(t, s)
	d := b.devices[0]
	r := &round{at: time.Now(), of: map[curveOf]point{}}
	for _, oid := range s.Series() {
		r.of[curveOf{oid, d.address}] = point{at: r.at, target: d.address, value: aFigure(2)}
	}
	f.watch.latest = map[string]*round{"s": r}
	b.follow(f, "", named(t))
	if d.cond != watch.Normal {
		t.Errorf("a switch with its ports down is %d", d.cond)
	}
	if !slices.ContainsFunc(d.parts, (*watchedPart).down) {
		t.Error("none of its ports is said to be down")
	}
}

// Only the devices of a session that read something are judged again.
func TestARoundTouchesItsOwnDevices(t *testing.T) {
	uptime := "1.3.6.1.2.1.1.3.0"
	b, f := watched(t, storage.Session{ID: "a", Targets: []string{"10.0.0.2"}, OID: uptime}, storage.Session{ID: "z", Targets: []string{"10.0.0.3"}, OID: uptime})
	was := b.version
	if b.follow(f, "", named(t)) || b.version != was {
		t.Error("nothing was read and the book changed")
	}
	f.watch.latest = map[string]*round{"z": {at: time.Now(), of: map[curveOf]point{{uptime, "10.0.0.3"}: {value: aFigure(5), at: time.Now()}}}}
	if !b.follow(f, "", named(t)) || b.version == was {
		t.Error("a round was read and the book did not change")
	}
	if b.of["10.0.0.2"].cond != watch.Unread || b.of["10.0.0.3"].cond != watch.Normal {
		t.Errorf("the two are %d and %d", b.of["10.0.0.2"].cond, b.of["10.0.0.3"].cond)
	}
	if b.conds[watch.Normal] != 1 || b.conds[watch.Unread] != 1 {
		t.Errorf("counted %v", b.conds)
	}
}

// Every bundled model gives each of its parts a name that is not an OID.
func TestEveryPartOfABundledModelHasAName(t *testing.T) {
	files, err := os.ReadDir(filepath.Join("..", "..", "presets"))
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string][]preset.Instance{}
	for _, f := range files {
		p, _, err := preset.LoadFile(filepath.Join("..", "..", "presets", f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range p.Widgets {
			if w.Discover != nil {
				rows[strings.TrimPrefix(w.Discover.Walk, ".")] = []preset.Instance{{Suffix: "1", Label: "one"}, {Suffix: "2", Label: "two"}}
			}
		}
	}
	for _, f := range files {
		b, _ := watched(t, follows(t, "s", f.Name(), "10.0.0.2", rows))
		for _, p := range b.devices[0].parts {
			t.Logf("%s: %s %q, %d values, first %q", f.Name(), p.family, p.name, len(p.values), p.values[0].own)
			if p.name == "" || strings.HasPrefix(p.name, "1.3.6") {
				t.Errorf("%s: a part of %s is called %q", f.Name(), p.family, p.name)
			}
		}
	}
}
