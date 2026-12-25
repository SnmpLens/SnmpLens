package snmp

import (
	"encoding/json"
	"fmt"

	"github.com/gosnmp/gosnmp"
)

// What a request brings back, for another process to have it as it was read
// here: a Result says its value through an interface, which JSON gives back as
// another type — a Counter64 as a float64 —, and keeps its octets to itself.

// Wire is a Result that crosses.
type Wire struct {
	OID    string  `json:"o"`
	Type   string  `json:"t"`
	Value  wireAny `json:"v,omitzero"`
	List   []*Wire `json:"l,omitempty"`
	Listed bool    `json:"w,omitempty"`
	Octets []byte  `json:"x,omitempty"`
	Has    bool    `json:"h,omitempty"`
}

// wireAny is a value with its Go type.
type wireAny struct{ v any }

func (w wireAny) IsZero() bool { return w.v == nil }

func (w wireAny) MarshalJSON() ([]byte, error) {
	kind := ""
	switch w.v.(type) {
	case nil:
		return []byte("null"), nil
	case string:
		return json.Marshal(w.v)
	case int64:
		kind = "l"
	case uint64:
		kind = "L"
	case int:
		kind = "i"
	case uint:
		kind = "u"
	case uint32:
		kind = "w"
	case float32:
		kind = "f"
	case float64:
		kind = "d"
	case bool:
		kind = "b"
	case []byte:
		kind = "x"
	default:
		return nil, fmt.Errorf("a %T cannot cross", w.v)
	}
	return json.Marshal(map[string]any{kind: w.v})
}

func (w *wireAny) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	if b[0] == '"' {
		var s string
		err := json.Unmarshal(b, &s)
		w.v = s
		return err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	for kind, raw := range m {
		var err error
		switch kind {
		case "l":
			w.v, err = wired[int64](raw)
		case "L":
			w.v, err = wired[uint64](raw)
		case "i":
			w.v, err = wired[int](raw)
		case "u":
			w.v, err = wired[uint](raw)
		case "w":
			w.v, err = wired[uint32](raw)
		case "f":
			w.v, err = wired[float32](raw)
		case "d":
			w.v, err = wired[float64](raw)
		case "b":
			w.v, err = wired[bool](raw)
		case "x":
			w.v, err = wired[[]byte](raw)
		default:
			err = fmt.Errorf("no value is a %q", kind)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func wired[T any](raw json.RawMessage) (T, error) {
	var v T
	err := json.Unmarshal(raw, &v)
	return v, err
}

// ToWire is r as it crosses, nil for nil.
func ToWire(r *Result) *Wire {
	if r == nil {
		return nil
	}
	w := &Wire{OID: r.Oid, Type: r.Type, Octets: r.octets, Has: r.octets != nil}
	if list, ok := r.Value.([]*Result); ok {
		w.Listed = true
		for _, x := range list {
			w.List = append(w.List, ToWire(x))
		}
		return w
	}
	w.Value = wireAny{r.Value}
	return w
}

// Result is what w was made from.
func (w *Wire) Result() *Result {
	if w == nil {
		return nil
	}
	r := &Result{Oid: w.OID, Type: w.Type, Value: w.Value.v, octets: w.Octets}
	if w.Has && r.octets == nil {
		r.octets = []byte{}
	}
	if w.Listed {
		list := make([]*Result, 0, len(w.List))
		for _, x := range w.List {
			list = append(list, x.Result())
		}
		r.Value = list
	}
	return r
}

// WirePDU is a varbind as gosnmp decoded it, that crosses.
type WirePDU struct {
	Name  string         `json:"n"`
	Type  gosnmp.Asn1BER `json:"t"`
	Value wireAny        `json:"v,omitzero"`
}

// ToWirePDU is p as it crosses.
func ToWirePDU(p gosnmp.SnmpPDU) WirePDU { return WirePDU{p.Name, p.Type, wireAny{p.Value}} }

// PDU is what it was made from.
func (w WirePDU) PDU() gosnmp.SnmpPDU {
	return gosnmp.SnmpPDU{Name: w.Name, Type: w.Type, Value: w.Value.v}
}
