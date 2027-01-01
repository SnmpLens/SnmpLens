package topology

import (
	"slices"
	"testing"

	"SnmpLens/pkg/vpn"
)

// What the network depends on is its own: a provider's gateway two sites go through is
// none of the devices listed, and what it joins is still counted for the others.
func TestAFarEndIsNoWeakPoint(t *testing.T) {
	// Two sites of two devices each, joined by what is between them.
	between := func(kind string) *Graph {
		up := func(a, b string) Link {
			l := Link{A: a, B: b}
			if FarEnd(kind) && (a == "x" || b == "x") {
				l.Tunnel = &Tunnel{Health: vpn.Works}
			}
			return l
		}
		return &Graph{Nodes: []Node{{ID: "a1"}, {ID: "a2"}, {ID: "x", Kind: kind}, {ID: "b1"}, {ID: "b2"}},
			Links: []Link{up("a1", "a2"), up("a1", "x"), up("x", "b1"), up("b1", "b2")}}
	}
	ids := func(g *Graph) (out []string) {
		for _, w := range WeakPoints(g, nil) {
			out = append(out, w.ID)
		}
		slices.Sort(out)
		return out
	}
	if got := ids(between("switch")); !slices.Equal(got, []string{"a1", "b1", "x"}) {
		t.Errorf("joined by a switch: %q", got)
	}
	for _, kind := range []string{KindGateway, KindPeer, KindServer, KindSelf} {
		if got := ids(between(kind)); !slices.Equal(got, []string{"a1", "b1"}) {
			t.Errorf("joined by a %s: %q", kind, got)
		}
	}
	// Whose only link is a tunnel cuts off nothing of ours.
	alone := &Graph{Nodes: []Node{{ID: "a1"}, {ID: "x", Kind: KindGateway}}, Links: []Link{{A: "a1", B: "x", Tunnel: &Tunnel{Health: vpn.Works}}}}
	if got := ids(alone); len(got) != 0 {
		t.Errorf("a device with a tunnel: %q", got)
	}
}
