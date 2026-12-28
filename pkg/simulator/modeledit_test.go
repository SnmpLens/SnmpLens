package simulator

import (
	"os"
	"strings"
	"testing"
	"time"
)

// A breakdown goes into a file without a byte of the rest changing, comes out of
// it the same way, and does what its draft says.
func TestABreakdownIsPutInAFileAndTakenOut(t *testing.T) {
	raw := []byte(benchModel)
	d := BreakdownDraft{Name: `Dust, "everywhere"`, Choose: "fans", Notify: "tooWarm", EndNotify: "fanOk", For: 30 * time.Minute, Every: 2 * time.Hour, EndOver: 90 * time.Second,
		Steps: []BreakdownStep{{Over: 10 * time.Minute, Set: map[string]BreakdownValue{"temp": {Number: 74.5}}},
			{After: 8 * time.Minute, Set: map[string]BreakdownValue{"fan": {State: "failed"}, "fan.4": {State: "failed"}}}}}
	with, err := AddBreakdown(raw, d)
	if err != nil {
		t.Fatal(err)
	}
	const line = `,
    { "id": "dust-everywhere", "name": "Dust, \"everywhere\"", "choose": "fans", "steps": [{ "notify": "tooWarm" }, { "set": { "temp": 74.5 }, "over": "10m" }, ` +
		`{ "after": "8m", "set": { "fan": "failed", "fan.4": "failed" } }], "for": "30m", "every": "2h", "end": { "over": "1m30s", "notify": "fanOk" } }`
	if got := strings.Replace(string(with), line, "", 1); got != benchModel {
		t.Fatalf("the file is now\n%s", with)
	}
	again, err := AddBreakdown(with, d)
	if err != nil || !strings.Contains(string(again), `"id": "dust-everywhere-2"`) {
		t.Fatalf("a second of the same name: %v", err)
	}
	again, err = RemoveBreakdown(again, "dust-everywhere-2")
	if err != nil || string(again) != string(with) {
		t.Errorf("taken out, the file is not what it was: %v", err)
	}
	m, err := ParseCustomModel(with)
	if err != nil {
		t.Fatal(err)
	}
	useCustomModels(t, m)
	t0 := time.Now()
	l, tr := benchLive(t, Device{ID: "x", Name: "x", Model: m.ID()}, t0)
	var sent []string
	l.send = func(name string, row int) []string { sent = append(sent, name); return nil }
	if err := l.start("dust-everywhere", 2, t0); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		at        time.Duration
		temp, fan int
	}{{0, 40, 2}, {5 * time.Minute, 57, 2}, {8 * time.Minute, 68, 4}, {29 * time.Minute, 75, 4}, {30 * time.Minute, 75, 2}, {32 * time.Minute, 40, 2},
		{119 * time.Minute, 40, 2}, {120 * time.Minute, 40, 2}, {130 * time.Minute, 75, 4}, {150 * time.Minute, 75, 2}, {155 * time.Minute, 40, 2}} {
		now := t0.Add(c.at)
		l.advance(now)
		if temp, fan := l.read(tr, "1.0", t0, now), l.read(tr, "2.2", t0, now); temp != c.temp || fan != c.fan {
			t.Errorf("after %v: %v and %v, not %d and %d", c.at, temp, fan, c.temp, c.fan)
		}
	}
	if p := l.page(t0.Add(155 * time.Minute)); len(p.Runs) != 1 || !p.Runs[0].Resting || !p.Runs[0].Next.Equal(t0.Add(4*time.Hour)) {
		t.Errorf("one that comes back is under way as %+v", p.Runs)
	}
	if got := strings.Join(sent, " "); strings.Count(got, "tooWarm") < 2 || !strings.Contains(got, "fanOk") {
		t.Errorf("sent %s", got)
	}
	if err := l.stop("dust-everywhere", 2, t0.Add(3*time.Hour)); err != nil || len(l.runs) > 0 {
		t.Errorf("stopped while it rests: %v, %d under way", err, len(l.runs))
	}

	if err := l.try(d, 1, t0.Add(5*time.Hour)); err != nil {
		t.Error(err)
	}
	if err := l.try(d, 3, t0.Add(5*time.Hour)); err != nil || len(l.runs) != 1 || l.runs[0].row != 3 {
		t.Errorf("tried again: %v, %d under way", err, len(l.runs))
	}
	if _, err := AddBreakdown(raw, BreakdownDraft{Name: "Nothing"}); err == nil {
		t.Error("a breakdown of nothing was taken")
	}
}

// Every shape a list may have in a file somebody wrote.
func TestABreakdownIsPutInAnyList(t *testing.T) {
	d := BreakdownDraft{Name: "失败", Steps: []BreakdownStep{{Set: map[string]BreakdownValue{"temp": {Number: 1}}}}}
	start, end := strings.Index(benchModel, `"breakdowns"`), strings.Index(benchModel, `"notifications"`)
	for name, list := range map[string]string{"none": "", "empty": `"breakdowns": [], `, "empty, on lines": "\"breakdowns\": [\n  ],\n"} {
		raw := []byte(benchModel[:start] + list + benchModel[end:])
		with, err := AddBreakdown(raw, d)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		m, err := ParseCustomModel(with)
		if err != nil || len(m.m.live.breakdowns) != 1 || m.m.live.breakdowns[0].id != "breakdown" {
			t.Errorf("%s: %v\n%s", name, err, with)
			continue
		}
		without, err := RemoveBreakdown(with, "breakdown")
		if err != nil {
			t.Errorf("%s: %v", name, err)
		} else if m, err := ParseCustomModel(without); err != nil || len(m.m.live.breakdowns) != 0 {
			t.Errorf("%s, taken out: %v", name, err)
		}
	}
	first, err := RemoveBreakdown([]byte(benchModel), "fan-stops")
	if err != nil {
		t.Fatal(err)
	}
	if m, err := ParseCustomModel(first); err != nil || len(m.m.live.breakdowns) != 2 {
		t.Errorf("without its first: %v", err)
	}
}

// A person's own copy of a model that comes with SnmpLens is that model, and is
// read as any file they would import.
func TestAnOwnCopyIsTheModel(t *testing.T) {
	for _, m := range shipped() {
		raw, _ := ShippedModel(m.ID)
		own, err := OwnCopy(raw, m.ID, m.Name+" (mine)")
		if err != nil {
			t.Fatal(err)
		}
		c, err := ParseCustomModel(own)
		if err != nil || c.ID() != "custom:"+m.ID || c.Name() != m.Name+" (mine)" {
			t.Fatalf("%s: %q, %q, %v", m.ID, c.ID(), c.Name(), err)
		}
		useCustomModels(t, c)
		_, _, l, err := Device{ID: "x", Name: "x", Model: m.ID}.made()
		if err != nil || !l.adopt(c.m.live) {
			t.Errorf("%s: a running device does not take its copy: %v", m.ID, err)
		}
	}
	raw, err := os.ReadFile("testdata/custom-model.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OwnCopy(raw, "Not An Id", "x"); err == nil {
		t.Error("an id that is none was taken")
	}
}
