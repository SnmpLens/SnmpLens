package snmp

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/gosnmp/gosnmp"
)

func TestAResultCrossesAsItWas(t *testing.T) {
	leaves := []*Result{
		{Oid: ".1.1", Type: "Counter64", Value: uint64(1<<64 - 1)},
		{Oid: ".1.2", Type: "Integer", Value: int64(-3)},
		{Oid: ".1.3", Type: "OpaqueFloat", Value: 0.35},
		{Oid: ".1.4", Type: "OctetString", Value: "00:1A:FF", octets: []byte{0, 0x1a, 0xff}},
		{Oid: ".1.5", Type: "OctetString", Value: "", octets: []byte{}},
		{Oid: ".1.6", Type: "NoSuchObject", Value: "noSuchObject"},
		{Oid: ".1.7", Type: "Null"},
	}
	for _, r := range append(leaves, nil, &Result{Oid: ".1", Type: "Walk", Value: leaves}, &Result{Oid: ".2", Type: "Walk", Value: []*Result{}}) {
		b, err := json.Marshal(ToWire(r))
		if err != nil {
			t.Fatal(err)
		}
		var w *Wire
		if err := json.Unmarshal(b, &w); err != nil {
			t.Fatal(err)
		}
		if got := w.Result(); !reflect.DeepEqual(got, r) {
			t.Errorf("%s\n got %+v\nwant %+v", b, got, r)
		}
	}
	for _, v := range []any{int(7), uint(7), uint32(7), uint64(7), "1.3.6", []byte{1, 0}, nil, float32(1.5)} {
		p := gosnmp.SnmpPDU{Name: ".1.3", Type: gosnmp.Gauge32, Value: v}
		b, _ := json.Marshal(ToWirePDU(p))
		var w WirePDU
		if err := json.Unmarshal(b, &w); err != nil {
			t.Fatal(err)
		}
		if got := w.PDU(); !reflect.DeepEqual(got, p) {
			t.Errorf("%s: %#v, want %#v", b, got, p)
		}
	}
}
