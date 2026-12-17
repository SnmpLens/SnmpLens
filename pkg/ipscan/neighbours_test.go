package ipscan

import (
	"maps"
	"net/netip"
	"testing"
)

func macs(pairs ...string) map[netip.Addr]string {
	out := map[netip.Addr]string{}
	for i := 0; i < len(pairs); i += 2 {
		out[netip.MustParseAddr(pairs[i])] = pairs[i+1]
	}
	return out
}

// The neighbour tables are read as each system writes them, the entries still
// being resolved and the addresses no station holds left out.
func TestTheNeighbourTablesAreReadAsTheSystemsWriteThem(t *testing.T) {
	linux := `IP address       HW type     Flags       HW address            Mask     Device
192.168.1.1      0x1         0x2         AA:bb:cc:00:11:22     *        wlp2s0
192.168.1.23     0x1         0x0         00:00:00:00:00:00     *        wlp2s0
192.168.1.40     0x1         0x6         3c:22:fb:01:02:03     *        wlp2s0
`
	if got, want := parseProcARP(linux), macs("192.168.1.1", "aa:bb:cc:00:11:22", "192.168.1.40", "3c:22:fb:01:02:03"); !maps.Equal(got, want) {
		t.Errorf("Linux: %v", got)
	}
	mac := `? (192.168.1.1) at 0:11:2:a:b:c on en0 ifscope [ethernet]
? (192.168.1.5) at (incomplete) on en0 ifscope [ethernet]
? (192.168.1.255) at ff:ff:ff:ff:ff:ff on en0 ifscope [ethernet]
? (224.0.0.251) at 1:0:5e:0:0:fb on en0 ifscope permanent [ethernet]
nas.local (192.168.1.9) at 0:11:32:aa:bb:cc on en0 ifscope [ethernet]
`
	if got, want := parseArpAN(mac), macs("192.168.1.1", "00:11:02:0a:0b:0c", "192.168.1.9", "00:11:32:aa:bb:cc"); !maps.Equal(got, want) {
		t.Errorf("macOS: %v", got)
	}
	windows := `
Interface : 192.168.1.20 --- 0x7
  Adresse Internet      Adresse physique      Type
  192.168.1.1           00-11-22-33-44-55     dynamique
  192.168.1.255         ff-ff-ff-ff-ff-ff     statique
  224.0.0.22            01-00-5e-00-00-16     statique
  192.168.1.30          3C-22-FB-01-02-03     dynamique
`
	if got, want := parseArpA(windows), macs("192.168.1.1", "00:11:22:33:44:55", "192.168.1.30", "3c:22:fb:01:02:03"); !maps.Equal(got, want) {
		t.Errorf("Windows: %v", got)
	}
}
