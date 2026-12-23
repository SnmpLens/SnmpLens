package snmp

import (
	"bytes"
	"fmt"
	"strconv"

	"github.com/gosnmp/gosnmp"
)

// ResultOf is a varbind as the application shows it.
func ResultOf(v gosnmp.SnmpPDU) *Result {
	r := &Result{Oid: v.Name, Type: v.Type.String(), Value: formatSnmpValue(v)}
	if v.Type == gosnmp.OctetString || v.Type == gosnmp.Opaque {
		if b, ok := v.Value.([]byte); ok {
			// A copy: gosnmp's are a part of the whole datagram.
			r.octets = append([]byte{}, b...)
		}
	}
	return r
}

// PDU is the varbind r was made from, for a file that keeps types, and false
// for what is no varbind: an exception, or a string whose octets are gone
// because the result was read back from the history, which kept what was
// shown of them.
func (r *Result) PDU() (gosnmp.SnmpPDU, bool) {
	p := gosnmp.SnmpPDU{Name: r.Oid, Value: r.Value}
	switch r.Type {
	case gosnmp.OctetString.String():
		p.Type = gosnmp.OctetString
	case gosnmp.Opaque.String():
		p.Type = gosnmp.Opaque
	case gosnmp.ObjectIdentifier.String():
		p.Type = gosnmp.ObjectIdentifier
	case gosnmp.IPAddress.String():
		p.Type = gosnmp.IPAddress
	case gosnmp.Integer.String():
		p.Type = gosnmp.Integer
	case gosnmp.Counter32.String():
		p.Type = gosnmp.Counter32
	case gosnmp.Gauge32.String():
		p.Type = gosnmp.Gauge32
	case gosnmp.TimeTicks.String():
		p.Type = gosnmp.TimeTicks
	case gosnmp.Counter64.String():
		p.Type = gosnmp.Counter64
	case gosnmp.Uinteger32.String():
		p.Type = gosnmp.Uinteger32
	case gosnmp.OpaqueFloat.String():
		p.Type = gosnmp.OpaqueFloat
	case gosnmp.OpaqueDouble.String():
		p.Type = gosnmp.OpaqueDouble
	default:
		return gosnmp.SnmpPDU{}, false
	}
	switch p.Type {
	case gosnmp.OctetString, gosnmp.Opaque:
		if r.octets == nil {
			return gosnmp.SnmpPDU{}, false
		}
		p.Value = bytes.Clone(r.octets)
	case gosnmp.OpaqueFloat, gosnmp.OpaqueDouble:
		f, err := strconv.ParseFloat(fmt.Sprint(r.Value), 64) // or NaN, in words
		if err != nil {
			return gosnmp.SnmpPDU{}, false
		}
		p.Value = f
		if p.Type == gosnmp.OpaqueFloat {
			p.Value = float32(f)
		}
	}
	return p, true
}
