package native

import (
	"encoding/json"
	"math"
	"os"
	"testing"

	"SnmpLens/pkg/mib"
)

// A module's dependencies are laid out as the webview lays them out:
// mibDiagram.js's diagrams of fifteen graphs, which its own test holds it to —
// the same boxes at the same places and the same arrows, to the tenth of a
// pixel the SVG writes.
func TestTheDependencyDiagramIsTheWebviews(t *testing.T) {
	raw, err := os.ReadFile("testdata/mibdiagram.json")
	if err != nil {
		t.Fatal(err)
	}
	var shared struct {
		Cases []struct {
			Graph   []mib.GraphNode
			Root    string
			Options struct {
				RootImports  []string
				RootStatus   string
				MaxImporters int
				MaxNodes     int
				MaxDepth     int
				Every        bool
			}
			Diagram struct {
				diagram
				Edges []struct {
					From, To      string
					Back, Implied bool
					Path          string
				} `json:"edges"`
			}
		}
	}
	if err := json.Unmarshal(raw, &shared); err != nil {
		t.Fatal(err)
	}
	if len(shared.Cases) < 10 {
		t.Fatalf("%d cases", len(shared.Cases))
	}
	for i, c := range shared.Cases {
		o := c.Options
		got := diagramOf(c.Graph, c.Root, diagOptions{rootImports: o.RootImports, rootStatus: o.RootStatus,
			maxImporters: o.MaxImporters, maxNodes: o.MaxNodes, maxDepth: o.MaxDepth, every: o.Every})
		want := c.Diagram
		if got.Width != want.Width || got.Height != want.Height || got.Needs != want.Needs || got.Importers != want.Importers ||
			got.More != want.More || got.Hidden != want.Hidden || got.Implied != want.Implied {
			t.Errorf("%d (%s): %+v, want %+v", i, c.Root, sizes(got), sizes(want.diagram))
		}
		if len(got.Nodes) != len(want.Nodes) {
			t.Errorf("%d (%s): %d boxes, want %d", i, c.Root, len(got.Nodes), len(want.Nodes))
			continue
		}
		for j, n := range got.Nodes {
			w := want.Nodes[j]
			if n.ID != w.ID || n.Module != w.Module || n.Label != w.Label || n.Status != w.Status || n.Root != w.Root ||
				n.More != w.More || n.Layer != w.Layer || !near(n.X, w.X) || !near(n.Y, w.Y) || n.W != w.W || n.H != w.H {
				t.Errorf("%d (%s): box %d is %+v, want %+v", i, c.Root, j, n, w)
			}
		}
		if len(got.Edges) != len(want.Edges) {
			t.Errorf("%d (%s): %d arrows, want %d", i, c.Root, len(got.Edges), len(want.Edges))
			continue
		}
		for j, e := range got.Edges {
			w := want.Edges[j]
			if e.From != w.From || e.To != w.To || e.Back != w.Back || e.Implied != w.Implied || e.path() != w.Path {
				t.Errorf("%d (%s): arrow %d is %s>%s %v %v %q, want %s>%s %v %v %q", i, c.Root, j,
					e.From, e.To, e.Back, e.Implied, e.path(), w.From, w.To, w.Back, w.Implied, w.Path)
			}
		}
	}
}

func sizes(d diagram) [7]float64 {
	return [7]float64{d.Width, d.Height, float64(d.Needs), float64(d.Importers), float64(d.More), float64(d.Hidden), float64(d.Implied)}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// What a hover lights is the module's arrows and the modules at their ends.
func TestAHoverLightsAModulesArrows(t *testing.T) {
	g := []mib.GraphNode{
		{Module: "A", Present: true, Loaded: true, Imports: []string{"B", "C"}},
		{Module: "B", Present: true, Loaded: true, Imports: []string{"D"}, ImportedBy: []string{"A"}},
		{Module: "C", Present: true, Loaded: true, ImportedBy: []string{"A"}},
		{Module: "D", Present: true, Loaded: true, ImportedBy: []string{"B"}},
	}
	d := diagramOf(g, "A", diagOptions{})
	nodes, edges := diagNeighbourhood(d, "B")
	if len(nodes) != 3 || !nodes["A"] || !nodes["D"] || nodes["C"] || len(edges) != 2 {
		t.Errorf("%v %v", nodes, edges)
	}
	if n, e := diagNeighbourhood(d, ""); len(n)+len(e) != 0 {
		t.Errorf("nothing pointed at lights %v %v", n, e)
	}
}
