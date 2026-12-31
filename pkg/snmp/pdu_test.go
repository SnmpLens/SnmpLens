package snmp

import (
	"testing"

	"github.com/gosnmp/gosnmp"
)

// What is typed back is what is shown, so it is only what was sent when that was a text.
func TestWhatIsShownInHexCannotBeTypedBack(t *testing.T) {
	for octets, want := range map[string]bool{
		"": true, "core": true, "Étage 2": true, "80": true, "0A:FF": true,
		"\x80": false, "\x00\x1a\xff": false, "\x00": false, "two\nlines": false, "a\tb": false,
	} {
		r := ResultOf(gosnmp.SnmpPDU{Name: ".1.4", Type: gosnmp.OctetString, Value: []byte(octets)})
		if got := r.Typable(); got != want {
			t.Errorf("%q, shown as %q: %v", octets, r.Value, got)
		}
	}
	// Read back from the history, the octets are gone.
	for _, c := range []struct {
		value any
		want  bool
	}{{int64(3), true}, {nil, true}, {"core", true}, {"00:1A:FF", false}} {
		if got := (&Result{Type: "OctetString", Value: c.value}).Typable(); got != c.want {
			t.Errorf("%v without its octets: %v", c.value, got)
		}
	}
}
