package snmp

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"

	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"

	"github.com/gosnmp/gosnmp"
)

// net-snmp gives a load average as a Float wrapped in an Opaque, as many
// sensors give a decimal, and every one of them read as 0.
func TestADecimalReadsAsTheNumberItIs(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Model: "linux-server", Overrides: []simulator.Override{
		{OID: "1.3.6.1.4.1.2021.10.1.6.1", Type: "Opaque", Value: "9f78043eb33333", Hex: true},
		{OID: "1.3.6.1.4.1.2021.10.1.6.2", Type: "Opaque", Value: "0102ff", Hex: true},
	}})
	c := NewClient()
	for oid, want := range map[string]Result{
		"1.3.6.1.4.1.2021.10.1.6.1": {Type: "OpaqueFloat", Value: 0.35},
		"1.3.6.1.4.1.2021.10.1.6.2": {Type: "Opaque", Value: "01:02:FF"},
	} {
		res := c.Get([]string{d.Target()}, oid, "public", "v2c", 161, 2, 0, V3Params{})
		if len(res) != 1 || res[0].Result == nil {
			t.Fatalf("%s: %+v", oid, res[0])
		}
		if r := res[0].Result; r.Type != want.Type || r.Value != want.Value {
			t.Errorf("%s reads %s %v, want %s %v", oid, r.Type, r.Value, want.Type, want.Value)
		}
	}
}

// A decimal goes through what is shown of it and comes back as the bits the
// device sent; one JSON cannot write is said in words rather than losing the
// answer it is in.
func TestADecimalComesBackAsItWasSent(t *testing.T) {
	for _, v := range []gosnmp.SnmpPDU{
		{Name: ".1.3", Type: gosnmp.OpaqueFloat, Value: float32(0.35)},
		{Name: ".1.3", Type: gosnmp.OpaqueFloat, Value: math.Float32frombits(1)},
		{Name: ".1.3", Type: gosnmp.OpaqueDouble, Value: 1.0 / 3},
		{Name: ".1.3", Type: gosnmp.OpaqueDouble, Value: math.Inf(-1)},
	} {
		r := ResultOf(v)
		if _, err := json.Marshal(r); err != nil {
			t.Errorf("%v cannot be written: %v", v.Value, err)
		}
		if back, ok := r.PDU(); !ok || !reflect.DeepEqual(back, v) {
			t.Errorf("%#v came back as %#v", v, back)
		}
	}
	if r := ResultOf(gosnmp.SnmpPDU{Type: gosnmp.OpaqueFloat, Value: float32(math.NaN())}); r.Value != "NaN" {
		t.Errorf("a NaN reads %v", r.Value)
	}
}
