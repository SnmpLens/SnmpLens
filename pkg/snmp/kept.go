package snmp

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/events"
)

// keptVarbind is a varbind as the journal keeps it: what is shown of it, and
// its octets when what is shown is not them. A MAC address is shown as hex, and
// "00:1A" is also a text a device may send, so a notification forwarded from
// what was shown alone would say something else than the one that came.
type keptVarbind struct {
	Result
	Octets *string `json:"octets,omitempty"` // in hex
}

// keepVarbinds writes a notification's varbinds as readKept reads them back.
func keepVarbinds(vars []Result) ([]byte, error) {
	kept := make([]keptVarbind, len(vars))
	for i, r := range vars {
		kept[i].Result = r
		if r.octets == nil {
			continue
		}
		if s, ok := r.Value.(string); !ok || s != string(r.octets) || r.Sent != "" {
			h := hex.EncodeToString(r.octets)
			kept[i].Octets = &h
		}
	}
	return json.Marshal(kept)
}

func readKept(payload string) ([]keptVarbind, error) {
	dec := json.NewDecoder(strings.NewReader(payload))
	dec.UseNumber() // a Counter64 past 2^53 keeps every figure
	var kept []keptVarbind
	if err := dec.Decode(&kept); err != nil {
		return nil, fmt.Errorf("the notification kept in the journal cannot be read: %w", err)
	}
	return kept, nil
}

// varbinds is what was kept as gosnmp sends it: each object of the type it came
// with, holding the Go value gosnmp encodes for that type.
func varbinds(kept []keptVarbind) ([]gosnmp.SnmpPDU, error) {
	vars := make([]gosnmp.SnmpPDU, len(kept))
	for i, k := range kept {
		v, err := k.varbind()
		if err != nil {
			return nil, fmt.Errorf("%s, a %s of %v, cannot be sent on: %w", k.Oid, k.Type, k.Value, err)
		}
		vars[i] = v
	}
	return vars, nil
}

func (k keptVarbind) varbind() (gosnmp.SnmpPDU, error) {
	r := k.Result
	text := fmt.Sprint(r.Value)
	if k.Octets == nil {
		r.octets = []byte(text)
	} else {
		b, err := hex.DecodeString(*k.Octets)
		if err != nil {
			return gosnmp.SnmpPDU{}, err
		}
		r.octets = b
	}
	v, ok := r.PDU()
	if !ok {
		// A NULL, an exception, a type nothing knows: the object is named and
		// has no value, which is what a NULL says.
		return gosnmp.SnmpPDU{Name: r.Oid, Type: gosnmp.Null}, nil
	}
	switch v.Type {
	case gosnmp.Integer:
		n, err := strconv.ParseInt(text, 10, 32)
		if err != nil {
			return v, err
		}
		v.Value = int(n)
	case gosnmp.Counter32, gosnmp.Gauge32, gosnmp.TimeTicks, gosnmp.Uinteger32:
		n, err := strconv.ParseUint(text, 10, 32)
		if err != nil {
			return v, err
		}
		v.Value = uint32(n)
	case gosnmp.Counter64:
		n, err := strconv.ParseUint(text, 10, 64)
		if err != nil {
			return v, err
		}
		v.Value = n
	case gosnmp.IPAddress:
		// As octets, and none for an address of none, which devices send:
		// gosnmp panics on a text that is no address.
		v.Value = []byte{}
		if a, err := netip.ParseAddr(text); err == nil {
			v.Value = a.AsSlice()
		}
	case gosnmp.ObjectIdentifier:
		if strings.Trim(text, ".") == "" {
			return v, errors.New("it names nothing")
		}
		v.Value = text
	}
	return v, nil
}

// Varbind is one object a notification carried, for who reads it outside
// SnmpLens: its OID, and an OID it holds, without a leading dot.
type Varbind struct {
	OID   string `json:"oid"`
	Type  string `json:"type"`
	Value any    `json:"value"`
	// Hex is the octets of a value that is not the text it is shown as.
	Hex string `json:"hex,omitempty"`
}

// Varbinds is what a journalled notification carried, less the community a
// proxy may have appended: that one is a credential.
func Varbinds(payload string) ([]Varbind, error) {
	kept, err := readKept(payload)
	if err != nil {
		return nil, err
	}
	out := make([]Varbind, 0, len(kept))
	for _, k := range kept {
		if isTrapCommunity(k.Oid) {
			continue
		}
		v := Varbind{OID: strings.TrimLeft(k.Oid, "."), Type: k.Type, Value: k.Value}
		if s, ok := k.Value.(string); ok && k.Type == gosnmp.ObjectIdentifier.String() {
			v.Value = strings.TrimLeft(s, ".")
		}
		if k.Octets != nil {
			v.Hex = *k.Octets
		}
		out = append(out, v)
	}
	return out, nil
}

// DescribeTrap completes the event of a trap nobody sent, from the source and
// the OID it is given and from what it would carry, as one that came is.
func DescribeTrap(ev events.Event, payload string) (events.Event, error) {
	var vars []Result
	if payload != "" {
		kept, err := readKept(payload)
		if err != nil {
			return ev, err
		}
		for _, k := range kept {
			vars = append(vars, k.Result)
		}
	}
	if ev.Params = maps.Clone(ev.Params); ev.Params == nil {
		ev.Params = map[string]any{}
	}
	describeTrap(&ev, ev.Source, ev.OID, vars)
	return ev, nil
}

// KeepTrap is what the journal would keep of a trap: its OID, then the objects
// it carries.
func KeepTrap(trapOID string, carries []gosnmp.SnmpPDU) (string, error) {
	vars := make([]Result, 0, len(carries)+2)
	vars = append(vars,
		Result{Oid: oidSysUpTimeInstance, Type: gosnmp.TimeTicks.String(), Value: 8640000}, // a day
		Result{Oid: oidSnmpTrapOID, Type: gosnmp.ObjectIdentifier.String(), Value: trapOID})
	for _, p := range carries {
		vars = append(vars, *ResultOf(p))
	}
	b, err := keepVarbinds(vars)
	return string(b), err
}

// TrapCarries is the objects a journalled trap carried, less what every trap
// has: its uptime and its OID, and the community a proxy may have appended.
func TrapCarries(payload string) ([]gosnmp.SnmpPDU, error) {
	kept, err := readKept(payload)
	if err != nil {
		return nil, err
	}
	kept = slices.DeleteFunc(kept, func(k keptVarbind) bool {
		return isTrapCommunity(k.Oid) || sameOID(k.Oid, oidSysUpTimeInstance) || sameOID(k.Oid, oidSnmpTrapOID)
	})
	return varbinds(kept)
}
