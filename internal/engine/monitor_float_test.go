package engine

import (
	"testing"

	"SnmpLens/pkg/snmp"
)

// A sensor's decimal is a reading to chart, though it comes in an Opaque; an
// Opaque that wraps no number is none.
func TestADecimalIsAReading(t *testing.T) {
	r := toReading("10.0.0.5", "1.3", &snmp.Result{Type: "OpaqueFloat", Value: 0.35}, "", 1)
	if r.Value == nil || *r.Value != 0.35 {
		t.Errorf("0.35 is polled as %v", r.Value)
	}
	if r := toReading("10.0.0.5", "1.3", &snmp.Result{Type: "Opaque", Value: "01"}, "", 1); r.Value != nil {
		t.Errorf("octets are polled as %v", *r.Value)
	}
}
