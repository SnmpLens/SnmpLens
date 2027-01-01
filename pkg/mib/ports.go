package mib

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// A set of ports, as Q-BRIDGE-MIB's PortList has it and the vendors' own: eight an octet, the
// highest bit of the first octet being port 1. Others count from 0 (Nortel's PortSet), from the
// lowest bit (Transition Networks' PortSelect), or from where each object says (CiscoPortList):
// those are octets like any others, since a port beside the one that was meant is another cable.

var portListRE = regexp.MustCompile(`(?is)first\s+octet\s+specif\w+\s+ports\s+1\s+through\s+8.*\bmost\s+significant\s+bit\s+represents\s+the\s+lowest`)

// portList says that a type is one, by its description, or by its name when it has none: D-Link's
// MIBs declare PortList so.
func portList(name, description string) bool {
	if !strings.Contains(strings.ToLower(name), "port") {
		return false
	}
	return portListRE.MatchString(description) || name == "PortList" && strings.TrimSpace(description) == ""
}

// mostPorts is as many as there is room for in the octets a MIB may give one.
const mostPorts = 8 * 512

// PortsIn are the ports of a set, in order.
func PortsIn(b []byte) []int {
	var out []int
	for i, c := range b {
		for k := range 8 {
			if c&(0x80>>k) != 0 {
				out = append(out, 8*i+k+1)
			}
		}
	}
	return out
}

// PortOctets is the set of those ports, of at least so many octets: an agent may take a set that
// is shorter than its own for one that is not whole.
func PortOctets(ports []int, least int) []byte {
	last := 0
	for _, p := range ports {
		last = max(last, p)
	}
	b := make([]byte, max(least, (last+7)/8, 1))
	for _, p := range ports {
		if p > 0 {
			b[(p-1)/8] |= 0x80 >> ((p - 1) % 8)
		}
	}
	return b
}

// PortsText writes ports in order, those that follow each other together: 1-11, 24.
func PortsText(ports []int) string {
	var parts []string
	for i := 0; i < len(ports); {
		to := i
		for to+1 < len(ports) && ports[to+1] == ports[to]+1 {
			to++
		}
		part := strconv.Itoa(ports[i])
		switch to - i {
		case 0:
		case 1:
			part += ", " + strconv.Itoa(ports[to])
		default:
			part += "-" + strconv.Itoa(ports[to])
		}
		parts = append(parts, part)
		i = to + 1
	}
	return strings.Join(parts, ", ")
}

// portsRE is what begins a list of ports written by their numbers. Without that word, 10 would be
// an octet in hexadecimal as well.
var portsRE = regexp.MustCompile(`(?i)^\s*ports?\b`)

// ParsePorts reads what PortsText writes after the word ports, and none for none of them.
func ParsePorts(text string) ([]int, bool) {
	at := portsRE.FindStringIndex(text)
	if at == nil {
		return nil, false
	}
	list := strings.TrimSpace(text[at[1]:])
	if strings.EqualFold(list, "none") {
		return nil, true
	}
	var out []int
	for _, part := range strings.Split(list, ",") {
		first, last, several := strings.Cut(strings.TrimSpace(part), "-")
		from, err := strconv.Atoi(strings.TrimSpace(first))
		to := from
		if err == nil && several {
			to, err = strconv.Atoi(strings.TrimSpace(last))
		}
		if err != nil || from < 1 || to < from || to > mostPorts {
			return nil, false
		}
		for p := from; p <= to; p++ {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), true
}
