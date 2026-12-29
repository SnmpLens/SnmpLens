package app

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
)

// The models of a device that is added are those that are given to the next ones, one of
// those that tell of the same.
func TestWhichModelsTheNextOnesAreGiven(t *testing.T) {
	models := []preset.Info{
		{File: "switch.json", Match: preset.Match{Kinds: []string{"switch"}}}, {File: "ports.json", Match: preset.Match{Answers: []string{"1.3"}}},
		{File: "detail.json", Match: preset.Match{Answers: []string{"1.3"}, Addition: true}}, {File: "ours.json"}, {File: AvailabilityModel},
		{File: "broken.json", Problems: 1},
	}
	is := Recognised{Models: []ModelFor{{"switch.json", false}, {"ports.json", false}, {"detail.json", true}}}
	all, of := NextModel{}, func(group string) NextModel { return NextModel{Group: group} }
	for name, c := range map[string]struct {
		is      Recognised
		rules   map[string]NextModel
		group   string
		follows []string
		want    []string
	}{
		"none is given":              {is: is},
		"the one that knows it best": {is: is, rules: map[string]NextModel{"switch.json": all, "ports.json": all}, want: []string{"switch.json"}},
		"the one there is":           {is: is, rules: map[string]NextModel{"ports.json": all, AvailabilityModel: all}, want: []string{"ports.json"}},
		"what goes beside":           {is: is, rules: map[string]NextModel{"switch.json": all, "detail.json": all}, want: []string{"switch.json", "detail.json"}},
		"one it follows already":     {is: is, rules: map[string]NextModel{"switch.json": all, "detail.json": all}, follows: []string{"ports.json"}, want: []string{"detail.json"}},
		"its group":                  {is: is, rules: map[string]NextModel{"switch.json": of("a"), "ours.json": of("a")}, group: "a", want: []string{"switch.json", "ours.json"}},
		"another group":              {is: is, rules: map[string]NextModel{"switch.json": of("a"), "ours.json": of("a")}, group: "b"},
		"one that knows nothing":     {is: is, rules: map[string]NextModel{"ours.json": all}},
		"nobody knows it":            {rules: map[string]NextModel{"switch.json": all, AvailabilityModel: all}, want: []string{AvailabilityModel}},
		"one that is wrong":          {is: Recognised{Models: []ModelFor{{"broken.json", false}}}, rules: map[string]NextModel{"broken.json": of("a"), "gone.json": of("a")}, group: "a"},
	} {
		if got := nextFor(c.is, models, c.rules, c.group, c.follows); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, not %q", name, got, c.want)
		}
	}
}

// waits is the document of those that wait.
func (l *Lifecycle) waits(t *testing.T) nextDevices {
	t.Helper()
	text, _, err := l.a.documents().get(nextDevicesKey)
	if err != nil {
		t.Fatal(err)
	}
	var is nextDevices
	if text != "" {
		if err := json.Unmarshal([]byte(text), &is); err != nil {
			t.Fatal(err)
		}
	}
	return is
}

// followed are the models the devices follow.
func (l *Lifecycle) followed(t *testing.T) map[string][]string {
	t.Helper()
	is, err := l.a.next.follows()
	if err != nil {
		t.Fatal(err)
	}
	return is
}

func TestTheNextDevicesAreGivenTheirModel(t *testing.T) {
	start := func(model string) string {
		return simtest.Start(t, simulator.Device{Name: model, Model: model}).Target()
	}
	first, second, server := start("cisco-catalyst-24"), start("cisco-catalyst-24"), start("linux-server")
	gone := simtest.Start(t, simulator.Device{Name: "late", Model: "cisco-catalyst-24"})
	late := gone.Target()
	gone.Stop()

	a, _ := newBindApp(t)
	a.presets = presets
	a.ensureBundledPresets()
	a.next = newNextGiver(a)
	l := &Lifecycle{a: a}
	saveSettings(t, a, map[string]any{"targets": first, "timeout": 1, "retries": 0, "targetGroups": []any{map[string]any{"id": "default", "name": "Default"}, map[string]any{"id": "g1", "name": "Servers"}}})

	// Nothing is given to anybody before it is asked for, nor to those there are.
	if a.next.round(t.Context()); l.waits(t).Known != nil {
		t.Error("the targets are followed, and nobody asked")
	}
	if err := l.GiveNext(&NextModel{}, "switch.json"); err != nil {
		t.Fatal(err)
	}
	if err := l.GiveNext(&NextModel{Group: "g1"}, "server.json"); err != nil {
		t.Fatal(err)
	}
	if want := map[string]NextModel{"switch.json": {}, "server.json": {Group: "g1"}}; !reflect.DeepEqual(l.NextModels(), want) {
		t.Errorf("%v", l.NextModels())
	}
	a.next.round(t.Context())
	if is := l.waits(t); len(is.Waiting) != 0 || !slices.Equal(is.Known, []string{first}) {
		t.Errorf("%+v", is)
	}

	// Three are added: a switch, a server that is not of the group, and a switch that is
	// not plugged in yet.
	if err := a.changeTargets(func(b *TargetBook) error {
		b.AddAll([]NewTarget{{Address: second, Label: "sw-2"}, {Address: server}, {Address: late}}, "", TargetPlace{})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if wait := a.next.round(t.Context()); wait <= 0 || wait > time.Minute {
		t.Errorf("the one that did not answer is asked again in %v", wait)
	}
	if want := map[string][]string{second: {"switch.json"}}; !reflect.DeepEqual(l.followed(t), want) {
		t.Errorf("%v, not %v", l.followed(t), want)
	}
	if is := l.waits(t); len(is.Waiting) != 1 || is.Waiting[0].Address != late || is.Waiting[0].Tries != 1 {
		t.Errorf("%+v", is.Waiting)
	}
	told := func() []events.Event {
		p, err := a.host.EventsQuery(events.Filter{Categories: []string{events.CategorySystem}, Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		return slices.DeleteFunc(p.Items, func(e events.Event) bool { return !strings.HasPrefix(e.Kind, "system.model_") })
	}
	if e := told(); len(e) != 1 || e[0].Kind != events.KindSystemModelGiven || e[0].Source != second || e[0].Summary != `Model "Switch" was given to 1 new device: `+second+" (sw-2)" {
		t.Errorf("%+v", e)
	}

	// One is added to the group, which is what its model asks for.
	third := start("linux-server")
	if err := a.changeTargets(func(b *TargetBook) error {
		b.AddAll([]NewTarget{{Address: third}}, "g1", TargetPlace{})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.next.round(t.Context())
	if got := l.followed(t); !slices.Equal(got[third], []string{"server.json"}) || got[server] != nil {
		t.Errorf("%v", got)
	}

	// The last time it is asked is the last, and it is said.
	is, was := a.next.read()
	is.Waiting[0].Tries, is.Waiting[0].Next = len(nextTries), time.Now().Add(-time.Second)
	a.next.write(was, is)
	if wait := a.next.round(t.Context()); wait != 0 || len(l.waits(t).Waiting) != 0 {
		t.Errorf("%v, %+v", wait, l.waits(t).Waiting)
	}
	if e := told(); len(e) != 3 || e[0].Kind != events.KindSystemModelNotGiven || e[0].Source != late {
		t.Errorf("%+v", e)
	}

	// Those a backup brings are not devices that were added.
	a.next.restoring(func() {
		saveSettings(t, a, map[string]any{"targets": strings.Join([]string{first, second, server, third, late}, "\n"), "nextModels": map[string]any{"server.json": map[string]any{}}})
	})
	a.next.round(t.Context())
	if is := l.waits(t); len(is.Waiting) != 0 || len(is.Known) != 5 || len(l.followed(t)) != 2 {
		t.Errorf("%+v, %v", is, l.followed(t))
	}

	// Asked for no more, nothing is remembered.
	if err := l.GiveNext(nil, "server.json"); err != nil {
		t.Fatal(err)
	}
	if a.next.round(t.Context()); l.waits(t).Known != nil {
		t.Errorf("%+v", l.waits(t))
	}
}
