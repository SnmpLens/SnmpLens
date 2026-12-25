package routes

import (
	"net"
	"net/netip"
	"strconv"
	"strings"

	"SnmpLens/pkg/netaddr"
)

// Which route takes one address is asked without reading the table, which a
// router may have a hundred thousand rows of: the tables are indexed by
// destination, so a GETNEXT says whether there is a route to a given prefix, and
// an IPv4 address is in thirty-three.

// Question asks whether a table has a route to one prefix.
type Question struct {
	// OID is what to ask the next of. After is its instance, which rows are read
	// from, and Under what the instance of a route to the prefix begins with.
	OID, After, Under string
}

// Holds says that an instance is a route to the prefix asked about.
func (q Question) Holds(instance string) bool {
	return instance == q.Under || strings.HasPrefix(instance, q.Under+".")
}

// Instance is what follows the table's column in an OID, "" for one outside it.
func (s Source) Instance(oid string) string {
	instance, inside := strings.CutPrefix(strings.TrimPrefix(oid, "."), s.Columns[0]+".")
	if !inside {
		return ""
	}
	return instance
}

// Any asks whether the table has routes to addresses like to at all.
func (s Source) Any(to netip.Addr) Question {
	q := Question{OID: s.Columns[0]}
	if s.entry == inetCidrRouteEntry {
		q.Under = "1.4"
		if to.Is6() {
			q.Under = "2.16"
		}
		q.After = q.Under
		q.OID += "." + q.Under
	}
	return q
}

// Questions are those that find the routes to an address, the longest prefix
// first: none for an address the table cannot hold.
func (s Source) Questions(to netip.Addr) []Question {
	to = to.Unmap().WithZone("")
	if !to.IsValid() || to.Is6() && s.entry != inetCidrRouteEntry {
		return nil
	}
	var out []Question
	last := ""
	for bits := to.BitLen(); bits >= 0; bits-- {
		net4, _ := to.Prefix(bits)
		at := net4.Addr()
		var q Question
		switch s.entry {
		case inetCidrRouteEntry:
			q.Under = netaddr.IndexOf(at) + "." + strconv.Itoa(bits)
			q.After = q.Under
		case ipCidrRouteEntry:
			q.Under = at.String() + "." + net.IP(net.CIDRMask(bits, 32)).String()
			q.After = q.Under
		default:
			// Indexed by the destination alone, which several prefixes share: what
			// comes just before it is asked, and the mask read says which it is.
			q.Under = at.String()
			if q.Under == last {
				continue
			}
			last = q.Under
			b := at.As4()
			q.After = strings.TrimSuffix(q.Under, ".0")
			if b[3] > 0 {
				b[3]--
				q.After = netip.AddrFrom4(b).String()
			}
		}
		q.OID = s.Columns[0] + "." + q.After
		out = append(out, q)
	}
	return out
}
