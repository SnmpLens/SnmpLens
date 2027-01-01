package snmp

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/gosnmp/gosnmp"
)

// The octets a value was sent as are had back from it wherever it was kept: in the history,
// in the journal and by the window of a server. What is shown of them is not always enough.
func TestTheOctetsOfAValueAreHadBack(t *testing.T) {
	for _, c := range []struct {
		octets []byte
		shown  string
		sent   string // what is kept beside what is shown
	}{
		{[]byte("core-sw-01"), "core-sw-01", ""},
		{[]byte{0x00, 0x1a, 0x2b}, "00:1A:2B", ""},
		{[]byte("00:1A:2B"), "00:1A:2B", "30303a31413a3242"}, // a text that reads like octets
		{[]byte{0xa0}, "A0", "a0"},
		{[]byte("A0"), "A0", ""},
		{[]byte{0x07, 0xe6, 0x0c, 0x1f, 0x0c, 0, 0, 0}, "07:E6:0C:1F:0C:00:00:00", ""},
		{[]byte{}, "", ""},
	} {
		r := ResultOf(gosnmp.SnmpPDU{Name: ".1.3", Type: gosnmp.OctetString, Value: c.octets})
		if r.Value != c.shown || r.Sent != c.sent {
			t.Errorf("% x is shown %q with %q beside it, want %q and %q", c.octets, r.Value, r.Sent, c.shown, c.sent)
		}
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if got := bytes.Contains(raw, []byte("octets")); got != (c.sent != "") {
			t.Errorf("% x is written %s", c.octets, raw)
		}
		var read Result
		if err := json.Unmarshal(raw, &read); err != nil {
			t.Fatal(err)
		}
		switch b, ok := read.Octets(); {
		case string(c.octets) == "A0":
			// A history written before the octets were kept beside has the same for the octet
			// 0xA0: nothing says which of the two this one is.
			if ok {
				t.Errorf("two letters are taken for % x", b)
			}
		case !ok || !bytes.Equal(b, c.octets):
			t.Errorf("% x is read back from %s as % x, %v", c.octets, raw, b, ok)
		}
	}
	for _, r := range []*Result{nil, {Type: "Integer", Value: int64(3)}, {Type: "NoSuchInstance"}, {Type: "IPAddress", Value: "10.0.0.1"}, {Type: "OctetString", Value: "AB", Sent: "zz"}} {
		if b, ok := r.Octets(); ok {
			t.Errorf("%+v has octets, % x", r, b)
		}
	}
}
