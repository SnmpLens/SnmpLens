package snmp

import (
	"reflect"
	"testing"

	"github.com/gosnmp/gosnmp"
)

// A value goes as the type pkg/mib says, or as the one a person gave an object that no loaded
// MIB describes: an unsigned number is not an INTEGER, which every agent refuses as wrongType.
func TestTheTypeAValueIsSentAs(t *testing.T) {
	for _, c := range []struct {
		v    SetVar
		tag  gosnmp.Asn1BER
		want any
	}{
		{SetVar{Type: "Gauge32", Value: "7"}, gosnmp.Gauge32, uint32(7)},
		{SetVar{Type: "Unsigned32", Value: "4294967295"}, gosnmp.Gauge32, uint32(4294967295)},
		{SetVar{Type: "InetAddressPrefixLength (Unsigned32)", Value: "24"}, gosnmp.Gauge32, uint32(24)},
		{SetVar{Type: "Counter32", Value: "7"}, gosnmp.Counter32, uint32(7)},
		{SetVar{Type: "TimeTicks", Value: "7"}, gosnmp.TimeTicks, uint32(7)},
		{SetVar{Type: "Integer32", Value: "-7"}, gosnmp.Integer, -7},
		{SetVar{Type: "RowStatus", Value: "4"}, gosnmp.Integer, 4},
		{SetVar{Type: "IpAddress", Value: "10.0.0.1"}, gosnmp.IPAddress, "10.0.0.1"},
		{SetVar{Type: "DisplayString", Value: "12"}, gosnmp.OctetString, []byte("12")},
		{SetVar{Type: "OCTET STRING", Value: "12"}, gosnmp.OctetString, []byte("12")},
		{SetVar{Type: "OBJECT IDENTIFIER", Value: "1.3.6.1"}, gosnmp.ObjectIdentifier, "1.3.6.1"},
		{SetVar{Type: "OctetString", Value: "core"}, gosnmp.OctetString, []byte("core")},
		{SetVar{Type: "Something", Value: "12"}, gosnmp.Integer, 12},
		{SetVar{Type: "Something", Value: "core"}, gosnmp.OctetString, []byte("core")},
		{SetVar{Type: "OctetString", Value: "00:1A", Octets: []byte{0, 0x1a}}, gosnmp.OctetString, []byte{0, 0x1a}},
		{SetVar{Type: "MacAddress", Value: "12", Octets: []byte{}}, gosnmp.OctetString, []byte{}},
		{SetVar{Type: "Opaque", Octets: []byte{0x9f}}, gosnmp.Opaque, []byte{0x9f}},
	} {
		pdu, err := buildPDU(c.v)
		if err != nil || pdu.Type != c.tag || !reflect.DeepEqual(pdu.Value, c.want) {
			t.Errorf("%+v goes as %v %#v (%v), not %v %#v", c.v, pdu.Type, pdu.Value, err, c.tag, c.want)
		}
	}
	for _, v := range []SetVar{{Type: "Unsigned32", Value: "-1"}, {Type: "IpAddress", Value: "2001:db8::1"}, {Type: "IpAddress", Value: "10.0.0"}, {Type: "Integer", Value: "ten"}} {
		if err := CheckSetValue(v); err == nil {
			t.Errorf("%+v would be sent", v)
		}
	}
}
