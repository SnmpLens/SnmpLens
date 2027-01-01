package snmp

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/gosnmp/gosnmp"
)

// SetVar is one varbind of a multi-varbind SET.
type SetVar struct {
	Oid   string `json:"oid"`
	Value string `json:"value"`
	Type  string `json:"type"`
	// Octets are what is written in the place of Value: octets that are no text would not come
	// through JSON in a string.
	Octets []byte `json:"-"`
}

// SetMultiple writes several varbinds in ONE PDU.
//
// This is not a convenience. Creating a conceptual row means setting its
// RowStatus to createAndGo together with every column the agent requires in
// the same request: RFC 2579 says an agent may refuse createAndGo when the row
// would be incomplete, and sending the columns one at a time gives it a row
// that is incomplete at every step. A SET is also atomic per RFC 3416 — all
// varbinds apply or none do — which one-at-a-time throws away, leaving half a
// row behind on the first failure.
func (c *Client) SetMultiple(targets []string, vars []SetVar, community, version string, port, timeoutSec, retries int, v3 V3Params) []*BulkResult {
	req := SnmpRequest{targets, "", community, version, port, timeoutSec, retries, v3, 0}
	return c.operate(req, nil, func(_ string, g *gosnmp.GoSNMP) (*Result, error) { return setAll(g, vars) })
}

func setAll(g *gosnmp.GoSNMP, vars []SetVar) (*Result, error) {
	if len(vars) == 0 {
		return nil, fmt.Errorf("no varbinds to set")
	}
	pdus := make([]gosnmp.SnmpPDU, 0, len(vars))
	for _, v := range vars {
		pdu, err := buildPDU(v)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", v.Oid, err)
		}
		pdus = append(pdus, pdu)
	}

	packet, err := g.Set(pdus)
	if err != nil {
		return nil, fmt.Errorf("set failed: %v", explain(err))
	}
	if packet.Error != gosnmp.NoError {
		// error-index is 1-based and names WHICH varbind was refused, which is
		// the only way to tell "the agent rejected this table" from "column 3
		// is read-only" when a row has a dozen of them.
		if idx := int(packet.ErrorIndex); idx >= 1 && idx <= len(vars) {
			return nil, fmt.Errorf("set failed on %s: %s", vars[idx-1].Oid, packet.Error.String())
		}
		return nil, errors.New(setRefused + packet.Error.String())
	}
	if len(packet.Variables) == 0 {
		return nil, fmt.Errorf("the agent returned no varbinds")
	}
	v := packet.Variables[0]
	return ResultOf(v), nil
}

// CheckSetValue says why a value cannot be sent as its type, before anything is.
func CheckSetValue(v SetVar) error {
	_, err := buildPDU(v)
	return err
}

// buildPDU maps a textual value and SMI type onto a varbind.
//
// Shared with the single-varbind SET rather than copied: two mappings of MIB
// syntax to ASN.1 tag are two mappings that drift, and a wrong tag is refused
// by the agent as wrongType with nothing saying which of the two was used.
func buildPDU(v SetVar) (gosnmp.SnmpPDU, error) {
	pdu := gosnmp.SnmpPDU{Name: v.Oid, Type: typeNamed(v.Type, v.Value)}
	if v.Octets != nil {
		if pdu.Type != gosnmp.Opaque {
			pdu.Type = gosnmp.OctetString
		}
		pdu.Value = v.Octets
		return pdu, nil
	}
	var err error
	pdu.Value, err = encodeWire(pdu.Type, v.Value)
	return pdu, err
}

// typeNamed is the tag of a type by its name. pkg/mib works one out from the
// object's BASE type, which is the only place the answer actually is; the
// substrings are for an object no loaded MIB describes, sent as the type somebody
// gave it, and for a name nothing here knows, which goes by its value.
func typeNamed(name, value string) gosnmp.Asn1BER {
	if t, ok := wireTypes[name]; ok {
		return t
	}
	name = strings.ToLower(strings.ReplaceAll(name, " ", "")) // OBJECT IDENTIFIER
	has := func(parts ...string) bool {
		return slices.ContainsFunc(parts, func(p string) bool { return strings.Contains(name, p) })
	}
	switch {
	case has("gauge", "unsigned"):
		return gosnmp.Gauge32
	case has("counter32"):
		return gosnmp.Counter32
	case has("counter64"):
		return gosnmp.Counter64
	case has("timeticks"):
		return gosnmp.TimeTicks
	case has("integer"), name == "truthvalue", name == "testandincr", name == "rowstatus", name == "storagetype":
		return gosnmp.Integer
	case has("ipaddress"):
		return gosnmp.IPAddress
	case has("octet", "string"):
		return gosnmp.OctetString
	case has("objectidentifier", "oid"):
		return gosnmp.ObjectIdentifier
	}
	if _, err := strconv.ParseInt(value, 10, 32); err == nil {
		return gosnmp.Integer
	}
	return gosnmp.OctetString
}

// RowStatus values from RFC 2579. Only the three a manager sends are named
// here; the others are states an agent reports.
const (
	RowStatusCreateAndGo   = 4
	RowStatusCreateAndWait = 5
	RowStatusDestroy       = 6
)

// wireTypes maps the exact names pkg/mib emits onto ASN.1 tags.
var wireTypes = map[string]gosnmp.Asn1BER{
	"Integer":     gosnmp.Integer,
	"Gauge32":     gosnmp.Gauge32,
	"Counter32":   gosnmp.Counter32,
	"Counter64":   gosnmp.Counter64,
	"TimeTicks":   gosnmp.TimeTicks,
	"IpAddress":   gosnmp.IPAddress,
	"OctetString": gosnmp.OctetString,
	// 0x44, not OpaqueFloat (0x78): Opaque wraps arbitrary bytes, and the
	// float variants are a different tag with a different payload.
	"Opaque":           gosnmp.Opaque,
	"ObjectIdentifier": gosnmp.ObjectIdentifier,
}

// encodeWire turns the text a person typed into the Go value gosnmp expects
// for that tag.
func encodeWire(t gosnmp.Asn1BER, value string) (interface{}, error) {
	switch t {
	case gosnmp.Integer:
		n, err := strconv.ParseInt(value, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("value %q is not an integer", value)
		}
		return int(n), nil
	case gosnmp.Gauge32, gosnmp.Counter32, gosnmp.TimeTicks:
		n, err := strconv.ParseUint(value, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("value %q is not an unsigned 32-bit number", value)
		}
		return uint32(n), nil
	case gosnmp.Counter64:
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("value %q is not an unsigned 64-bit number", value)
		}
		return n, nil
	case gosnmp.IPAddress:
		if a, err := netip.ParseAddr(value); err != nil || !a.Is4() {
			return nil, fmt.Errorf("value %q is not an IPv4 address", value)
		}
		return value, nil
	case gosnmp.ObjectIdentifier:
		return value, nil
	}
	return []byte(value), nil
}
