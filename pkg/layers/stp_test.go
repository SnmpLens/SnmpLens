package layers

import (
	"reflect"
	"testing"
	"time"
)

var (
	rootID   = []byte{0x60, 1, 0, 0x1b, 0x54, 0, 0, 1}
	noRootID = make([]byte, 8)
)

// A bridge gives the state of each port; a Cisco what each is in the tree of every
// VLAN, and one closed for some of them carries the others.
func TestTheSpanningTreeOfASwitch(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	base := []any{bridgeAddress + ".0", []byte{0, 0x1b, 0x54, 0, 0, 2}, stpRoot + ".0", rootID, stpRootPort + ".0", 1, stpChanges + ".0", uint(7),
		stpSinceChange + ".0", uint32(360_000), basePortIfIndex + ".1", 101, basePortIfIndex + ".2", 102, basePortIfIndex + ".3", 103, basePortIfIndex + ".60", 5001,
		ifName + ".101", []byte("Gi0/1"), ifName + ".102", []byte("Gi0/2"), ifName + ".103", []byte("Gi0/3"), ifName + ".5001", []byte("Po1"), ifName + ".110", []byte("Te1/1/1"),
		lagAttached + ".110", 5001,
		stpPortState + ".1", 5, stpPortState + ".2", 2, stpPortState + ".3", 1, stpPortState + ".60", 2}
	want := &SpanningTree{Bridge: "00:1b:54:00:00:02", Root: "00:1b:54:00:00:01", Priority: 24577, Way: []TreePort{{Index: 101, Name: "Gi0/1"}},
		Closed: []TreePort{{Index: 102, Name: "Gi0/2"}, {Index: 5001, Name: "Po1"}, {Index: 110, Name: "Te1/1/1"}}, Changes: 7, Changed: now.Add(-time.Hour)}
	if got := ReadTree(walked(base...), now); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
	// Gi0/2 is closed for VLAN 1 and not for 10, Gi0/3 for both, the aggregate for none.
	cisco := append(base, stpxPortRole+".1.1", 2, stpxPortRole+".10.1", 2, stpxPortRole+".20.2", 5, stpxPortRole+".1.2", 4, stpxPortRole+".10.2", 3,
		stpxPortRole+".1.3", 4, stpxPortRole+".10.3", 4, stpxPortRole+".1.60", 3)
	want.Closed = []TreePort{{Index: 102, Name: "Gi0/2", VLANs: IDSet{1, 20}}, {Index: 103, Name: "Gi0/3"}}
	if got := ReadTree(walked(cisco...), now); !reflect.DeepEqual(got, want) {
		t.Errorf("a Cisco: %+v", got)
	}
	// By an aggregate, it is by each of its ports, on which the neighbour is heard.
	if got := ReadTree(walked(append(base, stpRootPort+".0", 60)...), now); !reflect.DeepEqual(got.Way, []TreePort{{Index: 5001, Name: "Po1"}, {Index: 110, Name: "Te1/1/1"}}) {
		t.Errorf("by an aggregate: %+v", got.Way)
	}
	// A switch whose tree is off, and a device with no such table.
	for _, w := range [][]any{nil, {bridgeAddress + ".0", []byte{0, 0x1b, 0x54, 0, 0, 2}, stpRoot + ".0", noRootID, stpPortState + ".1", 2}} {
		if s := (Said{Tree: ReadTree(walked(w...), now)}); !s.Nothing(Tree) || !s.Has(Tree) {
			t.Errorf("%+v", s.Tree)
		}
	}
}
