package ntp

import (
	"encoding/binary"
	"strings"
)

// The control messages asked (RFC 9327): what ntpq shows, and nothing that changes a
// server.
const (
	opStatus    = 1
	opVariables = 2
	controlHead = 12
)

// controlQuestion asks for what of an association, 0 being the server itself.
func controlQuestion(op byte, sequence, association uint16) []byte {
	b := make([]byte, controlHead)
	b[0], b[1] = 2<<3|byte(ModeControl), op
	binary.BigEndian.PutUint16(b[2:], sequence)
	binary.BigEndian.PutUint16(b[6:], association)
	return b
}

// control puts together the parts of an answer, which come in any order.
type control struct {
	op       byte
	sequence uint16
	parts    map[int][]byte
	end      int // how long it is, -1 until the last part came
	// refused is why it was not answered, 0 when it was.
	refused byte
}

// add takes a datagram, and says whether it is all there.
func (c *control) add(b []byte) bool {
	if len(b) < controlHead || Mode(b[0]&7) != ModeControl || b[1]&0x80 == 0 || b[1]&0x1f != c.op || binary.BigEndian.Uint16(b[2:]) != c.sequence {
		return false
	}
	if b[1]&0x40 != 0 {
		c.refused = max(b[4], 1)
		return true
	}
	at, n := int(binary.BigEndian.Uint16(b[8:])), int(binary.BigEndian.Uint16(b[10:]))
	if n > len(b)-controlHead {
		return false
	}
	if c.parts == nil {
		c.parts, c.end = map[int][]byte{}, -1
	}
	c.parts[at] = b[controlHead : controlHead+n]
	if b[1]&0x20 == 0 {
		c.end = at + n
	}
	return c.end >= 0 && len(c.data()) == c.end
}

// data is what came, up to the first part missing.
func (c *control) data() []byte {
	var out []byte
	for {
		p, ok := c.parts[len(out)]
		if !ok || len(p) == 0 {
			return out
		}
		out = append(out, p...)
	}
}

// variables reads name=value, separated by commas, the values in quotes having some of
// their own.
func variables(data string) []Var {
	var out []Var
	for data != "" && len(out) < 200 {
		quoted, end := false, len(data)
		for i, c := range data {
			if c == '"' {
				quoted = !quoted
			} else if c == ',' && !quoted {
				end = i
				break
			}
		}
		name, value, _ := strings.Cut(data[:end], "=")
		if name = plain(name); name != "" {
			out = append(out, Var{Name: name, Value: strings.Trim(plain(value), `"`)})
		}
		data = data[min(end+1, len(data)):]
	}
	return out
}

// plain is a text a server wrote, on one line.
func plain(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == 0xfffd {
			return ' '
		}
		return r
	}, s))
}

// associations reads the answer to opStatus: the servers it has, each with its status.
func associations(data []byte) []Peer {
	var out []Peer
	for ; len(data) >= 4 && len(out) < maxPeers; data = data[4:] {
		status := binary.BigEndian.Uint16(data[2:])
		out = append(out, Peer{ID: binary.BigEndian.Uint16(data), Selected: int(status >> 8 & 7), Reachable: status&0x1000 != 0})
	}
	return out
}

// maxPeers is how many of a server's servers are asked about.
const maxPeers = 20

// listQuestion is ntpdc's monlist, the list of a server's last clients: 8 octets that
// bring up to 48 kilobytes from a server of before 2010 (CVE-2013-5211).
var listQuestion = []byte{2<<3 | byte(ModePrivate), 0, 3, 42, 0, 0, 0, 0}

// isList says that b answers it with a list, and not with a refusal.
func isList(b []byte) bool {
	return len(b) > 8 && b[0]&0x80 != 0 && Mode(b[0]&7) == ModePrivate && b[3] == 42 && b[4]>>4 == 0 && binary.BigEndian.Uint16(b[4:])&0xfff > 0
}

// Get is the variable of a name, "" when there is none.
func Get(vars []Var, name string) string {
	for _, v := range vars {
		if v.Name == name {
			return v.Value
		}
	}
	return ""
}
