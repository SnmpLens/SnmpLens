package snmp

import (
	"testing"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/events"
)

// What a person writes of a trap reads as one that came: its event names the
// link, and what it carries comes back without what every trap has.
func TestATrapNobodySentIsDescribedAsOneThatCame(t *testing.T) {
	carries := []gosnmp.SnmpPDU{
		{Name: "1.3.6.1.2.1.2.2.1.1.3", Type: gosnmp.Integer, Value: 3},
		{Name: "1.3.6.1.2.1.31.1.1.1.18.3", Type: gosnmp.OctetString, Value: []byte{0xff, 'a'}},
		{Name: "1.3.6.1.2.1.4.20.1.1.10.0.0.1", Type: gosnmp.IPAddress, Value: "10.0.0.1"},
		{Name: "1.3.6.1.2.1.31.1.1.1.6.3", Type: gosnmp.Counter64, Value: uint64(1) << 60},
	}
	payload, err := KeepTrap(".1.3.6.1.6.3.1.1.5.3", carries)
	if err != nil {
		t.Fatal(err)
	}
	back, err := TrapCarries(payload)
	if err != nil || len(back) != len(carries) || string(back[1].Value.([]byte)) != "\xffa" || back[3].Value != uint64(1)<<60 {
		t.Errorf("%v, %+v", err, back)
	}
	given := events.Event{Source: "10.0.0.1", OID: ".1.3.6.1.6.3.1.1.5.3", Params: map[string]any{"version": "2c"}}
	e, err := DescribeTrap(given, payload)
	if err != nil || e.Params["ifIndex"] != "3" || e.Params["version"] != "2c" || e.DedupKey != "trap|10.0.0.1|.1.3.6.1.6.3.1.1.5.3" || e.Category != events.CategoryTrap {
		t.Errorf("%v, %+v", err, e)
	}
	if len(given.Params) != 1 {
		t.Error("the event it was given was changed")
	}
	if e, err = DescribeTrap(events.Event{Source: "a", OID: "1.3"}, ""); err != nil || e.Params["trapOid"] != "1.3" {
		t.Errorf("carrying nothing: %v, %+v", err, e)
	}
}
