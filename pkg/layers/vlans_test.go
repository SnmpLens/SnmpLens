package layers

import (
	"encoding/json"
	"reflect"
	"testing"
)

func bitsOf(size int, ids ...int) []byte {
	b := make([]byte, size)
	for _, id := range ids {
		b[id/8] |= 0x80 >> (id % 8)
	}
	return b
}

func vlanPorts(v *VLANs) map[string]VLANPort {
	out := map[string]VLANPort{}
	for _, p := range v.Ports {
		p.Index = 0
		out[p.Name] = p
		p.Name = ""
	}
	return out
}

// A Cisco says which ports are trunks and what they let through, in four columns
// of a thousand VLANs: of those, the VLANs the switch has are what is carried.
func TestTheVLANsOfACisco(t *testing.T) {
	everything := make([]byte, 128)
	for i := range everything {
		everything[i] = 0xff
	}
	got := ReadVLANs(walked(
		vtpState+".1.1", 1, vtpState+".1.10", 1, vtpState+".1.20", 1, vtpState+".1.30", 2, vtpState+".1.1003", 1, vtpState+".1.2050", 1,
		vtpName+".1.1", []byte("default"), vtpName+".1.10", []byte("Users"), vtpName+".1.1003", []byte("trcrf-default"),
		ifDescr+".10101", []byte("GigabitEthernet1/0/1"), ifName+".10101", []byte("Gi1/0/1"), ifName+".10102", []byte("Gi1/0/2"),
		ifName+".10103", []byte("Gi1/0/3"), ifName+".5001", []byte("Po1"), ifName+".10124", []byte("Te1/1/1"),
		// Everything but VLAN 20, the native one being 10.
		trunkStatus+".10101", 1, trunkNative+".10101", 10, trunkAllowed+".10101", bitsOf(128, 1, 10, 500), trunkAllowed3k+".10101", bitsOf(128, 2050-2048),
		// A port that could be a trunk and is not.
		trunkStatus+".10102", 2, trunkNative+".10102", 1, trunkAllowed+".10102", everything, memberVLAN+".10102", 10, voiceVLAN+".10102", 20,
		trunkStatus+".10103", 2, memberVLAN+".10103", 20, voiceVLAN+".10103", 4096,
		// An aggregate, whose port says nothing of its own; the native VLAN is kept off it.
		trunkStatus+".5001", 1, trunkNative+".5001", 1, trunkAllowed+".5001", bitsOf(128, 10, 20), trunkStatus+".10124", 2, lagAttached+".10124", 5001,
	))
	if want := []VLAN{{1, "default"}, {10, "Users"}, {20, ""}, {2050, ""}}; !reflect.DeepEqual(got.List, want) {
		t.Errorf("%+v", got.List)
	}
	want := map[string]VLANPort{
		"Gi1/0/1": {Name: "Gi1/0/1", Trunk: true, Untagged: 10, Tagged: IDSet{1, 2050}},
		"Gi1/0/2": {Name: "Gi1/0/2", Untagged: 10, Voice: 20},
		"Gi1/0/3": {Name: "Gi1/0/3", Untagged: 20},
		"Po1":     {Name: "Po1", Trunk: true, Tagged: IDSet{10, 20}},
		"Te1/1/1": {Name: "Te1/1/1", Trunk: true, Tagged: IDSet{10, 20}},
	}
	if ports := vlanPorts(got); !reflect.DeepEqual(ports, want) {
		t.Errorf("%+v", ports)
	}
}

// The others say it VLAN by VLAN, a bit a port, by the number the bridge gives it:
// what is so now is preferred to what was told.
func TestTheVLANsOfABridge(t *testing.T) {
	base := []any{basePortIfIndex + ".1", 101, basePortIfIndex + ".2", 102, basePortIfIndex + ".3", 103, basePortIfIndex + ".60", 160,
		ifName + ".101", []byte("1"), ifName + ".102", []byte("2"), ifName + ".103", []byte("3"), ifName + ".160", []byte("Trk1"),
		qPVID + ".1", uint(10), qPVID + ".2", uint(20), qPVID + ".3", uint(1), qPVID + ".60", uint(1),
		qStaticName + ".1", []byte("DEFAULT"), qStaticName + ".10", []byte("Users"), qStaticName + ".20", []byte("Voice"),
		qStaticEgress + ".1", bitsOf(8, 2, 59), qStaticUntagged + ".1", bitsOf(8, 2, 59), qStaticEgress + ".10", bitsOf(8, 0, 59), qStaticUntagged + ".10", bitsOf(8, 0),
		qStaticEgress + ".20", bitsOf(8, 0, 1, 59), qStaticUntagged + ".20", bitsOf(8, 1)}
	want := map[string]VLANPort{
		"1":    {Name: "1", Trunk: true, Untagged: 10, Tagged: IDSet{20}},
		"2":    {Name: "2", Untagged: 20},
		"3":    {Name: "3", Untagged: 1},
		"Trk1": {Name: "Trk1", Trunk: true, Untagged: 1, Tagged: IDSet{10, 20}},
	}
	got := ReadVLANs(walked(base...))
	if ports := vlanPorts(got); !reflect.DeepEqual(ports, want) {
		t.Errorf("%+v", ports)
	}
	if want := []VLAN{{1, "DEFAULT"}, {10, "Users"}, {20, "Voice"}}; !reflect.DeepEqual(got.List, want) {
		t.Errorf("%+v", got.List)
	}
	// Port 3 has been put in VLAN 30 by what it authenticated as.
	now := append(base, qCurrentEgress+".0.30", bitsOf(8, 2), qCurrentUntagged+".0.30", bitsOf(8, 2), qCurrentEgress+".0.1", bitsOf(8, 59), qCurrentUntagged+".0.1", bitsOf(8, 59))
	if ports := vlanPorts(ReadVLANs(walked(now...))); !reflect.DeepEqual(ports, map[string]VLANPort{"3": {Name: "3", Untagged: 30}, "Trk1": {Name: "Trk1", Untagged: 1}}) {
		t.Errorf("now: %+v", ports)
	}
	if s := (Said{VLANs: ReadVLANs(nil)}); !s.Nothing(Vlans) || !s.Has(Vlans) {
		t.Error("a device with no such table is not known as one")
	}
}

func TestASetOfVLANsIsWrittenShort(t *testing.T) {
	for words, s := range map[string]IDSet{"": nil, "7": {7}, "1-3,10,20-21": {1, 2, 3, 10, 20, 21}} {
		b, err := json.Marshal(s)
		if err != nil || string(b) != `"`+words+`"` {
			t.Errorf("%v: %s, %v", s, b, err)
		}
		var back IDSet
		if err := json.Unmarshal(b, &back); err != nil || !reflect.DeepEqual(back, s) {
			t.Errorf("%s: %v, %v", words, back, err)
		}
	}
	for _, bad := range []string{`"a"`, `"5-"`, `"9-2"`, `"1-99999999"`, `"-3"`, `7`} {
		if err := json.Unmarshal([]byte(bad), new(IDSet)); err == nil {
			t.Errorf("%s is read", bad)
		}
	}
}
