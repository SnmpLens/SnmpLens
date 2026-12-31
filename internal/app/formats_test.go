package app

import (
	"context"
	"slices"
	"testing"
	"time"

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

// Nor what its cables are, while the rest of the map is kept.
func TestAServerFromBeforeIsGivenNoCable(t *testing.T) {
	before := &teamWindow{a: &App{}, shares: []string{mapsKey, plansKey, settingsKey}}
	if err := (teamDocs{t: before}).save(cablesKey, "", `{"10.0.0.1|gi1":{"id":"LY-1"}}`); !team.Earlier.Is(err) {
		t.Errorf("%v", err)
	}
	joined := func(shares []string) TeamState {
		return TeamState{Joined: true, State: team.State{Welcome: team.Welcome{Shares: shares}}}
	}
	if joined(before.shares).KeepsCables() || !joined(TeamShares()).KeepsCables() || !(TeamState{}).KeepsCables() {
		t.Error("which windows can describe them")
	}
}

// Nor the day a target came: an earlier server would refuse an operator the name that was
// changed with it, and show the address to somebody who does not see the target.
func TestAServerFromBeforeIsNotToldWhenATargetCame(t *testing.T) {
	const was = `{"targets":"10.0.0.1 # core","targetSince":{"10.0.0.1":{"added":"2026-12-01T10:00:00Z"}}}`
	const is = `{"targets":"10.0.0.1 # edge","targetSince":{"10.0.0.1":{"added":"2026-12-01T10:00:00Z","changed":"2026-12-02T10:00:00Z"}}}`
	for name, c := range map[string]struct {
		shares []string
		sent   []string
	}{
		"v1.17.0":  {nil, []string{"targets"}},
		"v1.19.0":  {[]string{mapsKey, plansKey, settingsKey}, []string{"targets"}},
		"this one": {TeamShares(), []string{"targetSince", "targets"}},
	} {
		got := make(chan []team.Edit, 1)
		w := &teamWindow{a: &App{}, shares: c.shares, shared: &team.Shared{Shapes: map[string]team.Shape{settingsKey: teamDocuments[settingsKey].shape},
			Read: func(context.Context) (team.Documents, error) { return team.Documents{Version: 1}, nil },
			Send: func(_ context.Context, _ string, edits []team.Edit) (int, error) { got <- edits; return 1, nil }}}
		if err := (teamDocs{t: w}).save(settingsKey, was, is); err != nil {
			t.Fatal(err)
		}
		var fields []string
		select {
		case edits := <-got:
			for _, e := range edits {
				fields = append(fields, e.Path[0].Field)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("%s: nothing is sent", name)
		}
		if slices.Sort(fields); !slices.Equal(slices.Compact(fields), c.sent) {
			t.Errorf("%s is sent %q", name, fields)
		}
		if left := w.shared.Settle(t.Context()); left != 0 {
			t.Errorf("%s: %d changes wait", name, left)
		}
	}
}
