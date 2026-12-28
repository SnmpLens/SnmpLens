package topology

import "testing"

// A device that says it routes is a switch all the same when it bridges as many ports as
// one: some makes give every switch of theirs the layers of a router.
func TestServesAsReadsTheLayersAndThePorts(t *testing.T) {
	for _, c := range []struct {
		services, bridged int
		want              string
	}{
		{2, 24, "switch"}, {6, 48, "switch"}, {78, 0, "router"}, {78, 8, "router"}, {78, 52, "switch"},
		{0, 24, "switch"}, {0, 0, ""}, {72, 0, "host"}, {72, 2, "host"},
	} {
		if got := ServesAs(c.services, c.bridged); got != c.want {
			t.Errorf("%d with %d ports is %q, not %q", c.services, c.bridged, got, c.want)
		}
	}
}
