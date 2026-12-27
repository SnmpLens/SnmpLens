//go:build !js

package dnscheck

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// saying is what a server said, without what may differ between two that say the same: the
// order of the records, how long they hold, and how their names are written. What comes back
// from a server is given, and what crossed from another computer has none.
type saying struct {
	code string
	// alias is what the name is another name of, and values the records of the type asked.
	alias  string
	values []string
}

// same says that nothing one says is contradicted by the other. A zone's own server says
// where an alias leads, and has nothing to say of what is there when that is another's.
func (s saying) same(o saying) bool {
	if s.code != o.code || !strings.EqualFold(s.alias, o.alias) {
		return false
	}
	if s.alias != "" && (len(s.values) == 0 || len(o.values) == 0) {
		return true
	}
	return slices.Equal(s.values, o.values)
}

// group puts together the servers that say the same of a type, what most say first; what the
// zone's own say comes first between two that are as many. When some of these have an old
// version of the zone, what the others say comes first however many repeat the old one: its
// SOA says so by itself.
func group(answers []Answer, types []string, serials []Serial) []Group {
	current := map[string]bool{}
	for _, s := range serials {
		current[s.Server] = !s.Late && s.Why == ""
	}
	old := slices.ContainsFunc(serials, func(s Serial) bool { return s.Late })
	var out []Group
	for _, typ := range types {
		type set struct {
			said saying
			now  bool
			Group
		}
		var sets []set
		for _, a := range answers {
			if a.Type != typ || !a.Good() {
				continue
			}
			i := slices.IndexFunc(sets, func(s set) bool { return s.said.same(a.said) })
			if i < 0 {
				sets, i = append(sets, set{said: a.said, Group: Group{Type: typ, Code: a.Code}}), len(sets)
			}
			s := &sets[i]
			if len(a.said.values) > len(s.said.values) {
				s.said = a.said
			}
			s.Servers, s.Own = append(s.Servers, a.Server), s.Own || a.Origin == Zone || a.Authoritative
			s.now = s.now || old && a.Origin == Zone && current[a.Server]
		}
		if typ == "SOA" {
			for i, a := range sets {
				sets[i].now = slices.ContainsFunc(sets, func(b set) bool { return after(a.said, b.said) }) &&
					!slices.ContainsFunc(sets, func(b set) bool { return after(b.said, a.said) })
			}
		}
		slices.SortStableFunc(sets, func(a, b set) int {
			return cmp.Or(bit(b.now)-bit(a.now), len(b.Servers)-len(a.Servers), bit(b.Own)-bit(a.Own))
		})
		for _, s := range sets {
			if s.Values = s.said.values; len(s.Values) == 0 && s.said.alias != "" {
				s.Values = []string{s.said.alias}
			}
			out = append(out, s.Group)
		}
	}
	return out
}

// after says that one SOA is a later version of the other, and not another zone's.
func after(a, b saying) bool {
	if len(a.values) != 1 || len(b.values) != 1 {
		return false
	}
	x, y := strings.Fields(a.values[0]), strings.Fields(b.values[0])
	if len(x) < 3 || len(y) < 3 || x[0] != y[0] || x[1] != y[1] {
		return false
	}
	n, err := strconv.ParseUint(x[2], 10, 32)
	m, err2 := strconv.ParseUint(y[2], 10, 32)
	return err == nil && err2 == nil && newer(uint32(n), uint32(m))
}

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}

// newer compares two serials, which go round (RFC 1982).
func newer(a, b uint32) bool { return a != b && int32(a-b) > 0 }

func newest(list []Serial) uint32 {
	n, any := uint32(0), false
	for _, s := range list {
		if s.Why == "" && (!any || newer(s.Serial, n)) {
			n, any = s.Serial, true
		}
	}
	return n
}
