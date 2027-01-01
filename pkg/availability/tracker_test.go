package availability

import (
	"cmp"
	"slices"
	"testing"
)

func all(string) bool { return true }

func sorted(list []Stretch) []Stretch {
	slices.SortFunc(list, func(a, b Stretch) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.Session, b.Session), cmp.Compare(a.Target, b.Target))
	})
	return list
}

func same(t *testing.T, got []Stretch, want ...Stretch) {
	t.Helper()
	if !slices.Equal(sorted(got), sorted(want)) {
		t.Errorf("found\n %+v\nand not\n %+v", got, want)
	}
}

func TestRoundsMakeStretches(t *testing.T) {
	tr := new(Tracker)
	round := func(at int64, up bool) { tr.Round("s", at, minute, map[string]bool{"sw": up}) }
	seen := func(up bool, from, to int64, ended string) Stretch {
		return Stretch{Target: "sw", Session: "s", Up: up, From: from, To: to, Every: minute, Ended: ended}
	}
	round(0, true)
	round(minute, true)
	round(2*minute, false)
	round(3*minute, false)
	same(t, tr.Take(), seen(true, 0, 2*minute, ""), seen(false, 2*minute, 3*minute, ""))
	same(t, tr.Take())
	round(4*minute, true)
	round(4*minute+3*minute, true) // late, and in time still
	same(t, tr.Take(), seen(false, 2*minute, 4*minute, ""), seen(true, 4*minute, 7*minute, ""))
	round(20*minute, true) // the computer slept
	same(t, tr.Take(), seen(true, 4*minute, 7*minute, ""), seen(true, 20*minute, 20*minute, ""))
	round(10*minute, true) // the clock was put back
	same(t, tr.Take(), seen(true, 20*minute, 20*minute, ""), seen(true, 10*minute, 10*minute, ""))
	tr.Stop("other", 11*minute, Stopped)
	same(t, tr.Take())
	tr.Stop("s", 10*minute+30*second, Stopped)
	same(t, tr.Take(), seen(true, 10*minute, 10*minute+30*second, Stopped))
	round(12*minute, true)
	tr.Stop("", 30*minute, Off) // long after its last round: nothing says it was up till then
	same(t, tr.Take(), seen(true, 12*minute, 12*minute, Off))
}

func TestADeviceASessionLeaves(t *testing.T) {
	tr := new(Tracker)
	tr.Round("s", 0, minute, map[string]bool{"a": true, "b": true})
	tr.Round("other", 0, minute, map[string]bool{"b": true})
	tr.Round("s", minute, minute, map[string]bool{"a": true})
	same(t, tr.Take(), Stretch{Target: "a", Session: "s", Up: true, To: minute, Every: minute},
		Stretch{Target: "b", Session: "s", Up: true, To: minute, Every: minute, Ended: Stopped},
		Stretch{Target: "b", Session: "other", Up: true, Every: minute})
	tr.Forget("s")
	same(t, tr.Over(nil, all), Stretch{Target: "b", Session: "other", Up: true, Every: minute})
}

func TestWhatCouldNotBeWrittenIsGivenAgain(t *testing.T) {
	tr := new(Tracker)
	round := func(at int64, up bool) { tr.Round("s", at, minute, map[string]bool{"sw": up}) }
	round(0, true)
	round(minute, false)
	taken := tr.Take()
	round(2*minute, false) // meanwhile
	tr.Back(taken)
	want := []Stretch{{Target: "sw", Session: "s", Up: true, To: minute, Every: minute}, {Target: "sw", Session: "s", From: minute, To: 2 * minute, Every: minute}}
	same(t, tr.Take(), want...)

	round(3*minute, false)
	got := tr.Over(slices.Clone(want), all)
	want[1].To = 3 * minute
	same(t, got, want...)
	same(t, tr.Over(nil, func(target string) bool { return target != "sw" }))
}
