package snmp

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"github.com/gosnmp/gosnmp"
)

// walkRepetitions is the max-repetitions of a walk's GETBULK: gosnmp's own
// BulkWalk default (defaultMaxRepetitions, unexported), so a walk asks for as
// much per request as it did when gosnmp ran it. SnmpRequest.Repetitions asks for
// another number.
const walkRepetitions = 50

// walk visits every object under root, in the agent's order: GETBULK in SNMPv2c
// and v3, GETNEXT in v1, and a GET of root itself when the first object after
// it lies outside it (a scalar's instance walked as a subtree).
//
// It is the walk of gosnmp v1.47.0's walk.go with the error-status read, and
// that is why it exists. gosnmp ends a walk on ANY error-status with no error
// (TestGosnmpHandsOverARefusalAsAnAnswer): a v3 user below its level, answered
// authorizationError, walked to an empty table that looked like a device with
// nothing there; a genErr half way through a table cut it short with nothing to
// say the rest was missing. Here noSuchName
// ends the walk, as net-snmp's snmpwalk reads it ("End of MIB") in every
// version — it is SNMPv1's end of the MIB view, and what some SNMPv2c agents
// still answer in place of endOfMibView. Every other status is an error.
//
// tooBig to a GETBULK is answered by asking for half as many repetitions, down
// to one. RFC 3416 4.2.3 has the agent send fewer varbinds rather than refuse,
// so an agent that refuses is not following it; asking for less is what gets
// the walk done anyway. Bounded: fifty halves to one in six steps.
func walk(g *gosnmp.GoSNMP, root string, visit gosnmp.WalkFunc) error {
	return walkFrom(g, root, "", visit)
}

// walkFrom is walk resumed after the object after, which an earlier part of the
// same walk ended on; "" starts at root.
func walkFrom(g *gosnmp.GoSNMP, root, after string, visit gosnmp.WalkFunc) error {
	if root == "" || root == "." {
		root = ".1.3.6.1"
	}
	if !strings.HasPrefix(root, ".") {
		root = "." + root
	}
	bulk := g.Version != gosnmp.Version1
	reps := g.MaxRepetitions
	if reps == 0 {
		reps = walkRepetitions
	}

	oid := root
	first := true // no answer has been read yet
	leaf := false // root is an object, asked for with a GET
	if after != "" {
		oid, first = "."+strings.TrimPrefix(after, "."), false
		if !strings.HasPrefix(oid, root+".") {
			return fmt.Errorf("%s is not under %s", after, root)
		}
	}
	for {
		var packet *gosnmp.SnmpPacket
		var err error
		switch {
		case leaf:
			packet, err = g.Get([]string{root})
		case bulk:
			packet, err = g.GetBulk([]string{oid}, 0, reps)
		default:
			packet, err = g.GetNext([]string{oid})
		}
		if err != nil {
			return explain(err)
		}

		switch {
		case packet.Error == gosnmp.NoSuchName:
			return nil
		case packet.Error == gosnmp.TooBig && bulk && !leaf && reps > 1:
			reps /= 2
			continue
		case packet.Error != gosnmp.NoError:
			if oid != root {
				return fmt.Errorf("after %s, %v", oid, answered(packet.Error))
			}
			return answered(packet.Error)
		case len(packet.Variables) == 0:
			return nil
		}

		switched := false
		for i, pdu := range packet.Variables {
			switch pdu.Type {
			case gosnmp.EndOfMibView, gosnmp.NoSuchObject, gosnmp.NoSuchInstance:
				return nil
			}
			if !strings.HasPrefix(pdu.Name, root+".") {
				if first && i == 0 && !leaf {
					// Nothing below root: it may be an object itself, which a
					// GETNEXT steps over (gosnmp issues #78 and #93).
					leaf, switched = true, true
					break
				}
				if leaf && pdu.Name == root {
					return visit(pdu)
				}
				return nil
			}
			// An agent that answers an object at or before the one asked for
			// would be walked for ever.
			if compareOIDs(oid, pdu.Name) >= 0 {
				return fmt.Errorf("OID not increasing: %s >= %s", oid, pdu.Name)
			}
			if err := visit(pdu); err != nil {
				return err
			}
		}
		switch {
		case switched:
			continue // ask for root itself
		case leaf:
			return nil // the GET was the whole walk
		}
		oid = packet.Variables[len(packet.Variables)-1].Name
		first = false
	}
}

// compareOIDs orders two dotted OIDs arc by arc, numerically, a prefix before
// what extends it: net-snmp's snmp_oid_compare, which gosnmp's walk uses too.
func compareOIDs(a, b string) int {
	as := strings.Split(strings.TrimPrefix(a, "."), ".")
	bs := strings.Split(strings.TrimPrefix(b, "."), ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		x, _ := strconv.ParseUint(as[i], 10, 64)
		y, _ := strconv.ParseUint(bs[i], 10, 64)
		if c := cmp.Compare(x, y); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(as), len(bs))
}
