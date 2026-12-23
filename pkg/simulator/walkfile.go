package simulator

import (
	"bytes"
	"fmt"

	"github.com/gosnmp/gosnmp"
)

// A walk is a file people send each other, and not only what a simulated
// device is made of: these read and write one for the window that shows it.

// Walk is what a walk's file records, each varbind as gosnmp decodes one.
type Walk struct {
	PDUs []gosnmp.SnmpPDU
	// Skipped counts the lines that could not be read; First says where the
	// first of them was, and why.
	Skipped int
	First   string
}

// MaxShownWalkBytes and MaxShownObjects bound a walk opened to be read: more
// than a package keeps, since nothing is made of it.
const (
	MaxShownWalkBytes = 64 << 20
	MaxShownObjects   = 1 << 17
)

// ReadWalk reads a .snmprec, or what snmpwalk prints with -On.
func ReadWalk(data []byte) (Walk, error) {
	f, err := readWalkWithin(data, MaxShownWalkBytes, MaxShownObjects)
	if err != nil {
		return Walk{}, err
	}
	w := Walk{PDUs: make([]gosnmp.SnmpPDU, len(f.entries)), Skipped: f.skipped, First: f.first}
	for i, e := range f.entries {
		typ, v := e.typ, e.val
		if s, ok := v.(string); ok && (typ == gosnmp.OctetString || typ == gosnmp.Opaque) {
			v = []byte(s)
		}
		if b, ok := v.([]byte); ok && typ == gosnmp.Opaque {
			if t, f, ok := decimalIn(b); ok {
				typ, v = t, f
			}
		}
		w.PDUs[i] = gosnmp.SnmpPDU{Name: e.name, Type: typ, Value: v}
	}
	return w, nil
}

// WriteSnmprec writes varbinds as a .snmprec, which keeps their types, and
// says how many it has no tag for. Unlike a Recording it leaves nothing of the
// agent out: it is what a person is looking at, saved because they asked.
func WriteSnmprec(pdus []gosnmp.SnmpPDU) (data []byte, left int) {
	var b bytes.Buffer
	for _, p := range pdus {
		id, err := parseOID(p.Name)
		if err != nil {
			left++
			continue
		}
		line, ok := snmprecOf(id, p)
		if !ok {
			left++
			continue
		}
		fmt.Fprintln(&b, line)
	}
	return b.Bytes(), left
}
