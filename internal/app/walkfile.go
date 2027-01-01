package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/snmp"
)

// A walk opened from a file, and one saved to a file: snmpsim's .snmprec, or
// what snmpwalk prints with -On, read by the reader the simulator has.

// OpenedWalk is a walk read from a file: what it holds as a walk of a device
// answers it, the file standing where the target does.
type OpenedWalk struct {
	Ran
	// Skipped counts the lines that could not be read, and First says where
	// the first of them was and why.
	Skipped int
	First   string
}

// OpenWalk reads the walk in path and keeps it in the history, where it is
// compared with another as two walks of a device are.
func (l *Lifecycle) OpenWalk(path string) (OpenedWalk, error) {
	start := time.Now()
	name := filepath.Base(path)
	f, err := os.Open(path)
	if err != nil {
		return OpenedWalk{}, err
	}
	defer f.Close()
	// One byte past what is read says there was more.
	data, err := io.ReadAll(io.LimitReader(f, simulator.MaxShownWalkBytes+1))
	if err != nil {
		return OpenedWalk{}, err
	}
	w, err := simulator.ReadWalk(data)
	if err != nil {
		return OpenedWalk{}, fmt.Errorf("%s: %w", name, err)
	}
	if len(w.PDUs) == 0 {
		if w.First != "" {
			return OpenedWalk{}, fmt.Errorf("%s: %s", name, w.First)
		}
		return OpenedWalk{}, fmt.Errorf("%s: the walk is empty", name)
	}
	varbinds := make([]*snmp.Result, len(w.PDUs))
	for i, p := range w.PDUs {
		varbinds[i] = snmp.ResultOf(p)
	}
	base := commonOID(w.PDUs)
	out := OpenedWalk{Skipped: w.Skipped, First: w.First, Ran: Ran{
		Targets: []string{name}, Total: len(varbinds),
		Results: []*snmp.BulkResult{{Target: name, Result: &snmp.Result{Oid: base, Type: "WalkResponse", Value: varbinds}}},
	}}
	l.a.remember(map[string]any{"operation": OpWalk, "targets": out.Targets, "oid": base, "version": "",
		"file": true, "results": out.Results, "success": true, "totalResults": out.Total}, start, "")
	return out, nil
}

// commonOID is the subtree every varbind is in, which is what was walked as
// far as a file says it; the object itself when there is one.
func commonOID(pdus []gosnmp.SnmpPDU) string {
	common := strings.Split(strings.TrimPrefix(pdus[0].Name, "."), ".")
	for _, p := range pdus[1:] {
		arcs := strings.Split(strings.TrimPrefix(p.Name, "."), ".")
		n := 0
		for n < len(common) && n < len(arcs) && common[n] == arcs[n] {
			n++
		}
		common = common[:n]
	}
	return strings.Join(common, ".")
}

// WalkFile writes a target's walk as a .snmprec, and says how many varbinds
// the format has no type for.
func WalkFile(varbinds []*snmp.Result) (data []byte, left int) {
	pdus := make([]gosnmp.SnmpPDU, 0, len(varbinds))
	for _, r := range varbinds {
		if p, ok := r.PDU(); ok {
			pdus = append(pdus, p)
		} else {
			left++
		}
	}
	data, more := simulator.WriteSnmprec(pdus)
	return data, left + more
}
