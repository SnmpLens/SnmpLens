package scanplan

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func addresses(list []Found) (out []string) {
	for _, f := range list {
		out = append(out, f.Address)
	}
	return out
}

var night = time.Date(2026, 12, 28, 2, 0, 0, 0, time.UTC)

func TestWhatIsNewWaits(t *testing.T) {
	p := &Plans{Plans: []Plan{{ID: "a"}, {ID: "b"}}}
	targets := Targets{"10.0.0.1": true}
	answers := []Answer{
		{Address: "10.0.0.10", Name: "ap", Credential: "ops"}, {Address: "10.0.0.2", Name: "sw", Vendor: "Cisco"}, {Address: "10.0.0.1", Name: "core"},
	}
	out := p.Take(p.Plans[0], answers, targets, night)
	if want := (Counts{Answered: 3, Known: 1, New: 2}); out.Counts != want {
		t.Errorf("%+v, not %+v", out.Counts, want)
	}
	if got := addresses(out.Wait); !reflect.DeepEqual(got, []string{"10.0.0.2", "10.0.0.10"}) || len(out.Add) != 0 {
		t.Errorf("%v wait, and %v are added", got, addresses(out.Add))
	}
	// The night after, they are not new, and what they say now is what is shown. The other
	// plan finds one of them as well, which waits once.
	answers[0].Name = "ap-2"
	out = p.Take(p.Plans[0], answers, targets, night.AddDate(0, 0, 1))
	if out.New != 0 || len(p.Found) != 2 || p.Found[1].Name != "ap-2" || !p.Found[1].First.Equal(night) || p.Found[1].Last.Equal(night) {
		t.Errorf("%+v, %+v", out.Counts, p.Found)
	}
	if out = p.Take(p.Plans[1], answers[:1], targets, night); out.New != 0 || len(p.Found) != 2 {
		t.Errorf("another plan: %+v, %+v", out.Counts, p.Found)
	}

	// One that is ignored is by the plan that found it, and by none other.
	p.Ignore([]Key{{"a", "10.0.0.10"}}, true)
	if out = p.Take(p.Plans[0], answers, targets, night); out.New != 0 || !p.Found[1].Ignored {
		t.Errorf("ignored: %+v, %+v", out.Counts, p.Found)
	}
	if out = p.Take(p.Plans[1], answers[:1], targets, night); out.New != 1 || p.Found[2].Plan != "b" {
		t.Errorf("ignored by the other: %+v, %+v", out.Counts, p.Found)
	}
	p.Ignore([]Key{{"a", "10.0.0.10"}}, false)
	if p.Found[1].Ignored {
		t.Error("it is still ignored")
	}

	// One that somebody added to the targets waits no longer.
	targets["10.0.0.2"] = true
	if !p.Settle(targets) || p.Settle(targets) || !reflect.DeepEqual(addresses(p.Found), []string{"10.0.0.10", "10.0.0.10"}) {
		t.Errorf("%+v", p.Found)
	}
	p.Remove("b")
	if p.Plan("b") != nil || p.Plan("a") == nil || len(p.Found) != 1 {
		t.Errorf("%+v", p)
	}
}

func TestAPlanThatAddsByItself(t *testing.T) {
	plan := Plan{ID: "a", Add: true, Group: "lab"}
	p := &Plans{Plans: []Plan{plan}}
	targets := Targets{"10.0.0.1": true}
	start := night.Add(-time.Hour)
	answers := []Answer{
		{Address: "10.0.0.1", Name: "rtr", ObjectID: "1.9", Started: start},
		// The router again, by its start and by what it says of its addresses.
		{Address: "10.0.0.2", Name: "rtr", ObjectID: "1.9", Started: start.Add(2 * time.Second)},
		{Address: "10.0.0.3", Own: []string{"10.0.0.3", "10.0.0.1"}},
		// Two switches with the name they came with, started a day apart.
		{Address: "10.0.0.4", Name: "Switch", ObjectID: "1.9", Started: start},
		{Address: "10.0.0.5", Name: "Switch", ObjectID: "1.9", Started: start.AddDate(0, 0, -1)},
		// One device nobody knew, by its two addresses.
		{Address: "10.0.0.6", Own: []string{"10.0.0.7"}},
		{Address: "10.0.0.7"},
		{Address: "10.0.0.8"}, {Address: "10.0.0.9"}, // which say nothing of themselves
	}
	out := p.Take(plan, answers, targets, night)
	if got := addresses(out.Add); !reflect.DeepEqual(got, []string{"10.0.0.4", "10.0.0.5", "10.0.0.6", "10.0.0.8", "10.0.0.9"}) {
		t.Errorf("it adds %v", got)
	}
	want := map[string]string{"10.0.0.2": "10.0.0.1", "10.0.0.3": "10.0.0.1", "10.0.0.7": "10.0.0.6"}
	for _, f := range p.Found {
		if want[f.Address] != f.Same || f.Why != WhySame {
			t.Errorf("%s is %q (%s), not %q", f.Address, f.Same, f.Why, want[f.Address])
		}
	}
	if len(p.Found) != len(want) || out.New != 8 || out.Counts.Added != 5 || out.Known != 1 {
		t.Errorf("%+v, %+v", out.Counts, p.Found)
	}

	// Somebody takes away one it added and the one it knew: it does not put them back.
	p.Added(plan.ID, out.Add)
	left := Targets{"10.0.0.5": true, "10.0.0.6": true, "10.0.0.8": true, "10.0.0.9": true}
	out = p.Take(plan, answers, left, night)
	if len(out.Add) != 0 {
		t.Errorf("it adds %v again", addresses(out.Add))
	}
	for _, f := range out.Wait {
		if f.Why != WhyGone {
			t.Errorf("%+v", f)
		}
	}
	if got := addresses(out.Wait); !reflect.DeepEqual(got, []string{"10.0.0.1", "10.0.0.4"}) {
		t.Errorf("%v wait", got)
	}
}

// A firewall that answers for a whole network does not fill the targets.
func TestAPlanAddsOnlySoMany(t *testing.T) {
	plan := Plan{ID: "a", Add: true}
	p := &Plans{Plans: []Plan{plan}}
	var answers []Answer
	for i := range MostAdded + MostWaiting + 10 {
		answers = append(answers, Answer{Address: fmt.Sprintf("10.0.%d.%d", i/250, i%250+1)})
	}
	out := p.Take(plan, answers, Targets{}, night)
	if len(out.Add) != MostAdded || len(p.Found) != MostWaiting || out.Left != 10 || p.Found[0].Why != WhyMany {
		t.Errorf("%d added, %d wait and %d are left", len(out.Add), len(p.Found), out.Left)
	}
	b, err := json.Marshal(p)
	if err != nil || len(b) > 1<<20 {
		t.Errorf("%d bytes: %v", len(b), err)
	}
}

func TestAPlanIsChecked(t *testing.T) {
	ok := Plan{Name: " Site ", CIDR: " 10.0.0.0/24 ", Profiles: []string{"", "ops", ""}, Timeout: 99, When: When{Every: 6}}
	got, err := ok.Check()
	if err != nil || got.Name != "Site" || got.CIDR != "10.0.0.0/24" || !reflect.DeepEqual(got.Profiles, []string{"", "ops"}) || got.Timeout != 30 {
		t.Errorf("%+v: %v", got, err)
	}
	for _, bad := range []Plan{{Profiles: []string{""}}, {Name: "x"}, {Name: "x", Profiles: []string{""}, When: When{Every: 7}}} {
		if _, err := bad.Check(); err == nil {
			t.Errorf("%+v is kept", bad)
		}
	}
}
