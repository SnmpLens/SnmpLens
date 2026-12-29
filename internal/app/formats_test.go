package app

import (
	"testing"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// A server from before would keep a limit without the states it names, and the port would be
// watched for nothing: it is not given one.
func TestAServerFromBeforeIsGivenNoLimitItWouldLose(t *testing.T) {
	a := &App{}
	port := preset.Widget{Kind: "status", Title: "Port", OIDs: []string{"1.3.6.1.2.1.2.2.1.8.1"}, Labels: map[string]string{"1": "up", "2": "down"}}
	plain := []preset.Widget{port}
	port.Threshold = &preset.Threshold{Is: []string{"2"}}
	watched := []preset.Widget{port}
	for format, refused := range map[int]bool{0: false, formatBefore: true, preset.FormatVersion: false} {
		a.team = &teamWindow{a: a, format: format}
		if err := a.keeps(plain); err != nil {
			t.Errorf("format %d: a dashboard it knows all of: %v", format, err)
		}
		if err := a.keeps(watched); team.Earlier.Is(err) != refused {
			t.Errorf("format %d: %v", format, err)
		}
	}
	a.team = &teamWindow{a: a, format: formatBefore}
	if _, err := a.keepBoard("one", engine.Board{Widgets: watched}); !team.Earlier.Is(err) {
		t.Errorf("a dashboard: %v", err)
	}
	if _, err := a.startBoard(engine.SessionDraft{Preset: &storage.SessionPreset{Widgets: watched}}); !team.Earlier.Is(err) {
		t.Errorf("a new one: %v", err)
	}
}

// Nor is it given a plan it would refuse once it was drawn.
func TestAServerFromBeforeIsGivenNoPlan(t *testing.T) {
	a := &App{}
	drawn := `{"p1":{"name":"Lyon","plan":{"devices":[{"id":"d"}]}}}`
	if err := (teamDocs{t: &teamWindow{a: a}}).save(plansKey, "", drawn); !team.Earlier.Is(err) {
		t.Errorf("%v", err)
	}
	// One that was only looked at is no change of the team's.
	if err := (teamDocs{t: &teamWindow{a: a}}).save(plansKey, drawn, drawn); err != nil {
		t.Errorf("nothing changed: %v", err)
	}
	if (TeamState{Joined: true}).KeepsPlans() || !(TeamState{Joined: true, State: team.State{Welcome: team.Welcome{Shares: TeamShares()}}}).KeepsPlans() || !(TeamState{}).KeepsPlans() {
		t.Error("which windows can draw")
	}
}
