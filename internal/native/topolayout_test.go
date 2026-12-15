package native

import (
	"encoding/json"
	"math"
	"os"
	"testing"

	"SnmpLens/pkg/topology"
)

// The map is laid out as the webview lays it out: topology.js's positions
// for three maps, which its own test holds it to. A small map lands where the
// webview puts it; a larger one within a hundredth of its size, since Go's
// sine and cosine differ from V8's in the last bit and three hundred steps
// carry it.
func TestTheMapIsLaidOutAsTheWebviewLaysItOut(t *testing.T) {
	raw, err := os.ReadFile("testdata/topolayout.json")
	if err != nil {
		t.Fatal(err)
	}
	var shared struct {
		Graphs []struct {
			Width, Height float64
			Graph         topology.Graph
			Positions     map[string]topoPoint
		}
	}
	if err := json.Unmarshal(raw, &shared); err != nil {
		t.Fatal(err)
	}
	for i, g := range shared.Graphs {
		got := topoLayout(g.Graph, g.Width, g.Height)
		if len(got) != len(g.Positions) {
			t.Errorf("map %d: %d devices placed, want %d", i, len(got), len(g.Positions))
		}
		worst := 0.0
		for id, want := range g.Positions {
			p := got[id]
			if p == nil {
				t.Errorf("map %d: %s is not placed", i, id)
				continue
			}
			worst = max(worst, math.Abs(p.X-want.X), math.Abs(p.Y-want.Y))
		}
		bound := 0.01 * max(g.Width, g.Height)
		if len(g.Positions) <= 6 {
			bound = 1e-6
		}
		if worst > bound {
			t.Errorf("map %d: a device is drawn %.4g units from where the webview draws it", i, worst)
		}
	}
}
