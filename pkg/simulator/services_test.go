package simulator

import (
	"net/netip"
	"strings"
	"testing"
)

// A device says who its notifications are sent to in SNMP-TARGET-MIB, whether it
// is of a network or not: the destinations given as an address.
func TestADeviceSaysWhoItNotifies(t *testing.T) {
	d := Device{ID: "a", Name: "probe", Model: linuxServer.ID, Address: "127.0.0.2", Port: 1161, Versions: []string{"v2c"}, Community: "public",
		Traps: Traps{Destinations: []Destination{{Host: "127.0.0.1", Port: 162}, {Host: "collector.example.com", Port: 162}, {Host: "::1", Port: 1162}}}}
	if got := d.Traps.receivers(); len(got) != 2 || got[0] != netip.MustParseAddrPort("127.0.0.1:162") || got[1] != netip.MustParseAddrPort("[::1]:1162") {
		t.Fatalf("%v", got)
	}
	list, err := d.objects()
	if err != nil {
		t.Fatal(err)
	}
	said := 0
	for _, o := range list {
		if strings.HasPrefix(strings.TrimPrefix(o.OID, "."), "1.3.6.1.6.3.12.1.2.1.3.") {
			said++
		}
	}
	if said != 2 {
		t.Errorf("%d receivers said", said)
	}
}
