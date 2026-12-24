package simulator

import (
	"reflect"
	"testing"

	"github.com/gosnmp/gosnmp"
)

// What is written for a person to change reads back as it was.
func TestSnmpwalkLinesReadBack(t *testing.T) {
	want := []gosnmp.SnmpPDU{
		{Name: ".1.3.6.1.2.1.2.2.1.1.3", Type: gosnmp.Integer, Value: -3},
		{Name: ".1.3.6.1.2.1.2.2.1.2.3", Type: gosnmp.OctetString, Value: []byte(`Gi0/3 "uplink"`)},
		{Name: ".1.3.6.1.2.1.2.2.1.6.3", Type: gosnmp.OctetString, Value: []byte{0, 0x1b, 0xff}},
		{Name: ".1.3.6.1.2.1.2.2.1.10.3", Type: gosnmp.Counter32, Value: uint32(7)},
		{Name: ".1.3.6.1.2.1.31.1.1.1.6.3", Type: gosnmp.Counter64, Value: uint64(1) << 60},
		{Name: ".1.3.6.1.2.1.31.1.1.1.15.3", Type: gosnmp.Gauge32, Value: uint32(1000)},
		{Name: ".1.3.6.1.2.1.31.1.1.1.19.3", Type: gosnmp.TimeTicks, Value: uint32(4200)},
		{Name: ".1.3.6.1.2.1.31.1.1.1.20.3", Type: gosnmp.ObjectIdentifier, Value: ".1.3.6.1.4.1.9"},
		{Name: ".1.3.6.1.2.1.31.1.1.1.21.3", Type: gosnmp.IPAddress, Value: "10.0.0.1"},
	}
	text := SnmpwalkLines(append(want, gosnmp.SnmpPDU{Name: ".1.3.6.1.2.1.99.0", Type: gosnmp.Null}))
	got, err := ReadWalk([]byte(text))
	if err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	if again := SnmpwalkLines(got.PDUs); again != text || len(got.PDUs) != len(want) {
		t.Errorf("read back as\n%s\nwant\n%s", again, text)
	}
	for i := range min(len(want), len(got.PDUs)) {
		if got.PDUs[i].Name != want[i].Name || got.PDUs[i].Type != want[i].Type || !reflect.DeepEqual(ofOctets(got.PDUs[i].Value), ofOctets(want[i].Value)) {
			t.Errorf("%+v, want %+v", got.PDUs[i], want[i])
		}
	}
}

func ofOctets(v any) any {
	if s, ok := v.(string); ok {
		return []byte(s)
	}
	return v
}
