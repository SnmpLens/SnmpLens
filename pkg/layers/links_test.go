package layers

import (
	"testing"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/portmap"
)

func walked(pairs ...any) portmap.Walk {
	var w portmap.Walk
	for i := 0; i < len(pairs); i += 2 {
		w = append(w, gosnmp.SnmpPDU{Name: "." + pairs[i].(string), Value: pairs[i+1]})
	}
	return w
}

func portsOf(p *Ports) map[int]Port {
	out := map[int]Port{}
	for _, x := range p.Ports {
		out[x.Index] = x
	}
	return out
}

func TestWhatAPortIs(t *testing.T) {
	w := walked(
		ifType+".1", 6, ifOperStatus+".1", 1, ifName+".1", []byte("Gi1/0/1"), ifSpeed+".1", uint(4294967295), ifHighSpeed+".1", uint(1000), dot3Duplex+".1", 3,
		ifType+".2", 6, ifOperStatus+".2", 1, ifDescr+".2", []byte("Ethernet 2"), ifSpeed+".2", uint(100_000_000), dot3Duplex+".2", 2,
		ifType+".3", 6, ifOperStatus+".3", 2, ifName+".3", []byte("Gi1/0/3"),
		ifType+".4", 6, ifOperStatus+".4", 1, ifName+".4", []byte("Te1/1/1"), ifHighSpeed+".4", uint(10000),
		ifType+".9", 53, ifOperStatus+".9", 1, ifName+".9", []byte("Vl1"), ifHighSpeed+".9", uint(1000),
		// A combination port gives its two halves: the first is taken.
		ifMauType+".1.1", ".1.3.6.1.2.1.26.4.30", ifMauType+".1.2", ".1.3.6.1.2.1.26.4.26",
		ifMauType+".2.1", ".1.3.6.1.2.1.26.4.15", ifMauType+".4.1", ".0.0",
	)
	got := portsOf(ReadPorts(w))
	want := map[int]Port{
		1: {Index: 1, Name: "Gi1/0/1", Mbps: 1000, Type: "1000BASE-T", Medium: Copper, Duplex: Full},
		2: {Index: 2, Name: "Ethernet 2", Mbps: 100, Type: "100BASE-TX", Medium: Copper, Duplex: Half},
		4: {Index: 4, Name: "Te1/1/1", Mbps: 10000},
	}
	if len(got) != len(want) {
		t.Errorf("%+v", got)
	}
	for i, p := range want {
		if got[i] != p {
			t.Errorf("port %d: %+v, want %+v", i, got[i], p)
		}
	}
	if SaysParts(w) {
		t.Error("nothing says which part is which port")
	}
	if s := (Said{Ports: ReadPorts(nil)}); !s.Nothing(Links) || (&Said{}).Nothing(Links) {
		t.Error("a device with no such table is not known as one")
	}
}

// Each of the four tables says which ports are one, and a port that is an
// aggregate of its own is in none.
func TestPortsThatAreOne(t *testing.T) {
	base := walked(ifType+".1", 6, ifOperStatus+".1", 1, ifType+".2", 6, ifOperStatus+".2", 2, ifType+".3", 6, ifOperStatus+".3", 1,
		ifType+".50", 161, ifName+".50", []byte("Po1"))
	agport := walked(ifType+".1", 6, ifOperStatus+".1", 1, ifType+".2", 6, ifOperStatus+".2", 2, ifType+".3", 6, ifOperStatus+".3", 1,
		ifType+".50", 53, ifName+".50", []byte("Po1"))
	for name, w := range map[string]portmap.Walk{
		"LACP": append(walked(lagAttached+".1", 50, lagAttached+".2", 0, lagSelected+".2", 50, lagAttached+".3", 3), base...),
		"PAgP": append(walked(pagpGroup+".1", 50, pagpGroup+".2", 50, pagpGroup+".3", 3), agport...),
		"stack": append(walked(ifStackStatus+".50.1", 1, ifStackStatus+".50.2", 1, ifStackStatus+".50.0", 1, ifStackStatus+".0.3", 1,
			ifStackStatus+".3.0", 1), base...),
	} {
		got := portsOf(ReadPorts(w))
		if got[1].Into != 50 || got[1].IntoAs != "Po1" || got[2].Into != 50 || !got[2].Down || got[3].Into != 0 || len(got) != 3 {
			t.Errorf("%s: %+v", name, got)
		}
	}
	// A stack over an interface that is no aggregate says nothing of the kind.
	if got := portsOf(ReadPorts(append(walked(ifStackStatus+".50.1", 1), agport...))); got[1].Into != 0 {
		t.Errorf("%+v", got[1])
	}
}

// A module holds the port, or is in it; the card a port is on is neither.
func TestTheModuleInAPort(t *testing.T) {
	alias := func(i string) string { return ".1.3.6.1.2.1.2.2.1.1." + i }
	w := walked(
		ifType+".1", 6, ifOperStatus+".1", 1, ifType+".2", 6, ifOperStatus+".2", 1, ifType+".3", 6, ifOperStatus+".3", 1,
		ifMauType+".3.1", ".1.3.6.1.2.1.26.4.30",
		entClass+".10", 9, entDescr+".10", []byte("48-port SFP line card"), entContainedIn+".10", 0,
		entClass+".20", 9, entDescr+".20", []byte("SFP-10GBase-SR"), entModel+".20", []byte("SFP-10G-SR"), entContainedIn+".20", 10,
		entClass+".21", 10, entContainedIn+".21", 20, entAlias+".21.0", alias("1"),
		entClass+".31", 10, entContainedIn+".31", 10, entAlias+".31.0", alias("2"),
		entClass+".32", 9, entDescr+".32", []byte("QSFP-H40G-CU3M"), entContainedIn+".32", 31,
		entClass+".41", 10, entContainedIn+".41", 10, entAlias+".41.0", alias("3"),
		entClass+".42", 10, entContainedIn+".42", 10, entClass+".43", 10, entContainedIn+".43", 10, entClass+".44", 10, entContainedIn+".44", 10,
	)
	got := portsOf(ReadPorts(w))
	if p := got[1]; p.Module != "SFP-10G-SR" || p.Medium != Fibre {
		t.Errorf("held by its module: %+v", p)
	}
	if p := got[2]; p.Module != "QSFP-H40G-CU3M" || p.Medium != Copper {
		t.Errorf("holding its module: %+v", p)
	}
	if p := got[3]; p.Module != "" || p.Medium != Copper {
		t.Errorf("on a card: %+v", p)
	}
	if !SaysParts(w) {
		t.Error("the parts are not asked for")
	}
}

func TestWhatAModuleIsCalled(t *testing.T) {
	for words, want := range map[string]struct {
		m       Medium
		plugged bool
	}{
		"1000BaseSX SFP": {Fibre, true}, "GLC-SX-MMD": {Fibre, true}, "GLC-LH-SMD": {Fibre, true}, "GLC-T": {Copper, true}, "GLC-TE": {Copper, true},
		"SFP-10G-LRM": {Fibre, true}, "SFP-H10GB-CU1M": {Copper, true}, "QSFP-100G-SR4-S": {Fibre, true}, "QSFP-40G-CR4": {Copper, true},
		"SFP+ 10GBASE-LR": {Fibre, true}, "10/100/1000BaseTX SFP": {Copper, true}, "Unknown SFP": {"", true}, "SFP-10G-AOC3M": {Fibre, true},
		"QSFP-100G-PSM4": {Fibre, true}, "Power Supply 1": {"", false}, "GigabitEthernet1/0/1 Container": {"", false}, "Fan Tray": {"", false},
	} {
		if m, plugged := moduleMedium(words); m != want.m || plugged != want.plugged {
			t.Errorf("%q: %q %v", words, m, plugged)
		}
	}
}
