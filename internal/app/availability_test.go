package app

import (
	"testing"

	"SnmpLens/pkg/availability"
)

func TestTheGoalIsKeptInTheSettings(t *testing.T) {
	l := opApp(t, map[string]any{"theme": "dark"})
	if got := l.AvailabilityGoal(); got != availability.DefaultGoal {
		t.Errorf("before anybody gave one: %+v", got)
	}
	saveSettings(t, l.a, map[string]any{"theme": "dark", "availability": map[string]any{"goal": 250}})
	if got := l.AvailabilityGoal(); got != availability.DefaultGoal {
		t.Errorf("one no device could meet: %+v", got)
	}
	want := availability.Goal{Share: 99.95, Measured: 75}
	if err := l.SetAvailabilityGoal(want); err != nil {
		t.Fatal(err)
	}
	if got := l.AvailabilityGoal(); got != want || l.Settings().Theme != "dark" {
		t.Errorf("once it is given: %+v", got)
	}
	if l.SetAvailabilityGoal(availability.Goal{Share: 101, Measured: 1}) == nil || l.AvailabilityGoal() != want {
		t.Error("101 % is taken")
	}
}
