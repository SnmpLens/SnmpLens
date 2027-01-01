package mib

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Conceptual tables.
//
// A walk returns a flat list of OIDs. Turning that into a table means matching
// each OID to its column and splitting what is left into the INDEX values the
// MIB declares. The second half was missing: the instance was kept as the raw
// sub-OID string, so tcpConnTable — whose INDEX is four objects — showed one
// opaque "192.168.1.1.161.10.0.0.5.5000" per row, a table keyed by a name
// showed decimal bytes, and sorting by index sorted 10 before 9.
//
// The rules are RFC 2578 section 7.7, and none of them are guessable from the
// OID: how many sub-identifiers an index object consumes depends on its
// SYNTAX, on whether its size is fixed, and on whether the row says IMPLIED.
// That lives in the MIB and nowhere else.

// TableInfo describes a conceptual table and everything needed to read, sort
// and edit it.
type TableInfo struct {
	Oid     string        `json:"oid"`
	Name    string        `json:"name"`
	RowOid  string        `json:"rowOid"`
	RowName string        `json:"rowName"`
	Columns []TableColumn `json:"columns"`
	Index   []IndexPart   `json:"index"`
	Implied bool          `json:"implied"`

	// RowStatusOid is the column whose SYNTAX is RowStatus, when the table has
	// one. Its presence is what makes a table creatable: RFC 2579 gives no
	// other way to bring a conceptual row into existence.
	RowStatusOid string `json:"rowStatusOid,omitempty"`
	// Augments names the row this one extends, when it does. Such a row is
	// indexed by the other's INDEX, which the engine resolves (gomib's
	// EffectiveIndexes).
	Augments string `json:"augments,omitempty"`
}

// IndexKey says what a table is indexed by: two tables of one key have a row for the same
// things. An index that is an interface's, under whatever name, is ifTable's.
func (t *TableInfo) IndexKey() string {
	if len(t.Index) == 0 {
		return t.Oid
	}
	parts := make([]string, len(t.Index))
	for i, p := range t.Index {
		switch {
		case p.Syntax == "InterfaceIndex":
			parts[i] = p.Syntax
		case p.Oid != "":
			parts[i] = p.Oid
		default:
			parts[i] = p.Name
		}
	}
	return strings.Join(parts, " ")
}

// What the columns that say what a row is end in, the likeliest first, and what those a
// person writes in end in: ifName before ifDescr, and ifAlias beside them.
var (
	nameEnds  = []string{"Name", "Descr", "Desc", "Description", "Label"}
	aliasEnds = []string{"Alias"}
)

// NamesRows says how likely a column is to say what each row is, 0 the most, and whether it
// is one a person writes in; ok is false for a column that says nothing of the kind.
func (c *TableColumn) NamesRows() (rank int, alias, ok bool) {
	if c.WireType != "OctetString" {
		return 0, false, false
	}
	ends := func(e string) bool { return strings.HasSuffix(c.Name, e) }
	if i := slices.IndexFunc(nameEnds, ends); i >= 0 {
		return i, false, true
	}
	i := slices.IndexFunc(aliasEnds, ends)
	return i, true, i >= 0
}

// TableColumn is one column of a conceptual table.
type TableColumn struct {
	Name   string `json:"name"`
	Oid    string `json:"oid"`
	Syntax string `json:"syntax"`
	// WireType is the ASN.1 type a SET must carry for this column, decided
	// here where the base type is known. The frontend used to send Syntax —
	// the SMI or textual-convention NAME — into a substring matcher, which
	// mapped Gauge32, TimeTicks and Counter32 onto INTEGER and made every
	// agent that type-checks refuse the whole atomic row-creation SET.
	WireType   string           `json:"wireType"`
	Access     string           `json:"access"`
	IsIndex    bool             `json:"isIndex"`
	Writable   bool             `json:"writable"`
	EnumValues map[string]int64 `json:"enumValues,omitempty"`
}

// IndexPart is one object of a row's INDEX clause.
type IndexPart struct {
	Name    string `json:"name"`
	Oid     string `json:"oid"`
	Syntax  string `json:"syntax"`
	Implied bool   `json:"implied"`
}

// DecodedIndex is one row's instance sub-OID, split into its declared parts.
type DecodedIndex struct {
	Raw   string       `json:"raw"`
	Parts []IndexValue `json:"parts"`
	Error string       `json:"error,omitempty"`
}

// IndexValue is one INDEX object's value for one row.
type IndexValue struct {
	Name string `json:"name"`
	// Display is what a person should read: an address as an address, a
	// DisplayString as text, an enum by its label.
	Display string `json:"display"`
	// Sort is what to order by. Numbers sorting as numbers is most of the
	// reason a decoded index beats the raw string.
	Sort float64 `json:"sort"`
	// Numeric says whether Sort means anything.
	Numeric bool `json:"numeric"`
}

// Table returns the conceptual table containing oid, which may name the table,
// its row, or any of its columns — the three things someone might have
// selected in the tree.
func (s *Service) Table(oid string) (*TableInfo, error) {
	return gomibTableInfo(loaded().mib, oid)
}

// TablesOf are the conceptual tables holding oids, each once, in the order they are
// met: what a walk came through. An OID in no table is passed over.
func (s *Service) TablesOf(oids []string) []TableInfo {
	return gomibTablesOf(loaded().mib, oids)
}

// TablesAlike are the loaded tables with a row for the same things as t, t left out:
// ifXTable for ifTable.
func (s *Service) TablesAlike(t *TableInfo) []TableInfo {
	return gomibTablesAlike(loaded().mib, t)
}

// DecodeIndexes splits each instance sub-OID into the values its INDEX clause
// declares. An instance is the part of a walk result's OID after the column.
func (s *Service) DecodeIndexes(tableOid string, instances []string) []DecodedIndex {
	return gomibDecodeIndexes(loaded().mib, tableOid, instances)
}

// indexObject is one object of a row's INDEX clause, as decoding and encoding
// an instance read it. The engine says what the object is, IMPLIED included;
// the rules that turn it into sub-identifiers and back (RFC 2578 7.7) are this
// file's, the same whichever engine described the MIB.
type indexObject struct {
	name string
	// typeAt is the part before it holding the InetAddressType of an InetAddress,
	// -1 for anything else and for an address none is given for.
	typeAt int
	// decode reads the object off the front of subs and says how many
	// sub-identifiers it took. kind is what the part at typeAt says.
	decode func(subs []uint32, kind inetKind) (IndexValue, int, error)
	encode func(value string, kind inetKind) ([]uint32, error)
}

// kind is what the address is, by the first sub-identifier of each part before it.
func (o indexObject) kind(firsts []uint32) inetKind {
	if o.typeAt < 0 {
		return inetUntyped
	}
	return inetKind(firsts[o.typeAt])
}

func decodeInstance(index []indexObject, raw string) DecodedIndex {
	res := DecodedIndex{Raw: raw}
	subs, err := parseSubIDs(raw)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	if len(index) == 0 {
		res.Error = "the row declares no INDEX"
		return res
	}

	pos := 0
	firsts := make([]uint32, 0, len(index))
	for _, idx := range index {
		value, used, err := idx.decode(subs[pos:], idx.kind(firsts))
		if err != nil {
			res.Error = fmt.Sprintf("%s: %v", idx.name, err)
			return res
		}
		value.Name = idx.name
		res.Parts = append(res.Parts, value)
		firsts = append(firsts, subs[pos])
		pos += used
	}
	if pos != len(subs) {
		res.Error = fmt.Sprintf("%d sub-identifier(s) left over", len(subs)-pos)
	}
	return res
}

// encodeIndex is EncodeIndex once the engine has described the row.
func encodeIndex(tableOid, tableName string, index []indexObject, values []string) (string, error) {
	if len(index) == 0 {
		return "", fmt.Errorf("%s declares no INDEX", tableOid)
	}
	if len(values) != len(index) {
		return "", fmt.Errorf("%s needs %d index value(s), got %d", tableName, len(index), len(values))
	}

	var subs []uint32
	firsts := make([]uint32, len(index))
	for i, idx := range index {
		enc, err := idx.encode(strings.TrimSpace(values[i]), idx.kind(firsts))
		if err != nil {
			return "", fmt.Errorf("%s: %w", idx.name, err)
		}
		if len(enc) > 0 {
			firsts[i] = enc[0]
		}
		subs = append(subs, enc...)
	}

	parts := make([]string, len(subs))
	for i, v := range subs {
		parts[i] = strconv.FormatUint(uint64(v), 10)
	}
	return strings.Join(parts, "."), nil
}

// readOID reads an OBJECT IDENTIFIER index value: the rest of the instance
// when IMPLIED, a length and that many sub-identifiers otherwise.
func readOID(subs []uint32, implied bool) (IndexValue, int, error) {
	n, start, err := lengthOf(subs, implied, -1)
	if err != nil {
		return IndexValue{}, 0, err
	}
	parts := make([]string, n)
	for i := 0; i < n; i++ {
		parts[i] = strconv.FormatUint(uint64(subs[start+i]), 10)
	}
	return IndexValue{Display: strings.Join(parts, ".")}, start + n, nil
}

// readOctets reads an OCTET STRING index value — fixed octets, the rest of the
// instance when IMPLIED, or a length and that many — and has shown say how it
// reads.
func readOctets(subs []uint32, implied bool, fixed int, shown func([]byte) (string, error)) (IndexValue, int, error) {
	n, start, err := lengthOf(subs, implied, fixed)
	if err != nil {
		return IndexValue{}, 0, err
	}
	octets := make([]byte, n)
	for i := 0; i < n; i++ {
		// Through a local, so the bound and the narrowing sit on the same
		// value. Written as two reads of subs[start+i] this is the same
		// code, but neither a reader nor CodeQL can see that the thing
		// checked is the thing converted — it reported it as an unbounded
		// uint32 to uint8.
		sub := subs[start+i]
		if sub > math.MaxUint8 {
			return IndexValue{}, 0, fmt.Errorf("sub-identifier %d is not an octet", sub)
		}
		octets[i] = byte(sub)
	}
	display, err := shown(octets)
	return IndexValue{Display: display}, start + n, err
}

// lengthOf resolves how many sub-identifiers a variable-length index object
// takes, and where its data starts.
//
// Three cases, and getting one wrong shifts every value after it: a fixed SIZE
// carries no length at all, an IMPLIED last index takes whatever remains, and
// anything else is preceded by its length.
func lengthOf(subs []uint32, implied bool, fixed int) (n, start int, err error) {
	switch {
	case fixed >= 0:
		if len(subs) < fixed {
			return 0, 0, fmt.Errorf("need %d sub-identifiers, have %d", fixed, len(subs))
		}
		return fixed, 0, nil
	case implied:
		return len(subs), 0, nil
	default:
		// From the wire, so bounded before it becomes an int: on a 32-bit
		// build a sub-identifier above 2^31 makes int(length) negative, and
		// make([]byte, n) below panics on data an agent chose.
		//
		// Two checks, in this order, because they are about different things.
		// The first bounds the CONVERSION and is the only one that does:
		// MaxInt32 rather than MaxInt so it is a real bound on both builds
		// instead of a comparison that is constantly false on the 64-bit one.
		// The second bounds the VALUE against the data actually present, which
		// is tighter in every real case — but being incidentally tighter is not
		// the same as being about the right thing, and a conversion that
		// happens between the two is guarded by neither.
		length := subs[0]
		if length > math.MaxInt32 {
			return 0, 0, fmt.Errorf("length %d does not fit an int", length)
		}
		n := int(length)
		if n > len(subs)-1 {
			return 0, 0, fmt.Errorf("length %d exceeds the %d sub-identifiers left", n, len(subs)-1)
		}
		return n, 1, nil
	}
}

// exactSize is the size SIZE (min..max) allows when that is one size, or -1.
//
// The upper bound is on the CONVERSION, and it is not theoretical: MinValue is
// an int64 read out of a MIB, MIBs are files the user drops in, and `int` is 32
// bits on a 32-bit build — where a declared SIZE above 2^31 becomes negative and
// the make([]byte, n) it eventually reaches panics. MaxInt32 rather than MaxInt
// so the same file is refused on every platform instead of only on the small
// one, which is the sort of difference nobody finds until someone runs the
// 32-bit build.
func exactSize(minValue, maxValue int64) int {
	if minValue != maxValue || minValue < 0 || minValue > math.MaxInt32 {
		return -1
	}
	return int(minValue)
}

// displayOctets shows a string as text when it is text and as hex when it is
// not: a MAC address read as characters is unreadable, and so is a device name
// read as decimal bytes.
func displayOctets(ipAddress bool, b []byte) string {
	if ipAddress && len(b) == 4 {
		return fmt.Sprintf("%d.%d.%d.%d", b[0], b[1], b[2], b[3])
	}
	printable := len(b) > 0
	for _, c := range b {
		if c < 0x20 || c > 0x7e {
			printable = false
			break
		}
	}
	if printable {
		return string(b)
	}
	parts := make([]string, len(b))
	for i, c := range b {
		parts[i] = fmt.Sprintf("%02x", c)
	}
	return strings.Join(parts, ":")
}

func parseSubIDs(raw string) ([]uint32, error) {
	raw = strings.TrimPrefix(strings.TrimSpace(raw), ".")
	if raw == "" {
		return nil, fmt.Errorf("empty instance")
	}
	fields := strings.Split(raw, ".")
	out := make([]uint32, len(fields))
	for i, f := range fields {
		v, err := strconv.ParseUint(f, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("%q is not a sub-identifier", f)
		}
		out[i] = uint32(v)
	}
	return out, nil
}

// EncodeIndex builds the instance sub-OID for a row from one value per INDEX
// object — what creating a row needs, since the row's identity IS its index.
//
// Deliberately not gosmi's Type.IndexValue: that one always writes a length
// prefix for an OCTET STRING unless IMPLIED, and a fixed-SIZE index carries no
// length at all. An IpAddress index encoded its way comes out five
// sub-identifiers long and addresses a row that does not exist. This mirrors
// decodeOne rule for rule, and a round-trip test holds the two together.
func (s *Service) EncodeIndex(tableOid string, values []string) (string, error) {
	return gomibEncodeIndex(loaded().mib, tableOid, values)
}

// octetsOf is a typed OCTET STRING index value as octets: the hex
// displayOctets shows for a string that is not text, or the text itself.
//
// Without the hex the two halves do not meet: the row reads 00:1b:44:11:3a:b7
// and typing that back gave 17 octets — refused for a fixed SIZE(6), and
// silently accepted as a 17-octet index for a variable-length one, creating a
// row at an address nobody asked for.
func octetsOf(value string) []uint32 {
	if hex, ok := parseHexOctets(value); ok {
		return hex
	}
	octets := make([]uint32, 0, len(value))
	for _, b := range []byte(value) {
		octets = append(octets, uint32(b))
	}
	return octets
}

// withLength prefixes a variable-length index value with its length, following
// the same three cases lengthOf reads back.
func withLength(subs []uint32, implied bool, fixed int) ([]uint32, error) {
	switch {
	case fixed >= 0:
		if len(subs) != fixed {
			return nil, fmt.Errorf("needs exactly %d octet(s), got %d", fixed, len(subs))
		}
		return subs, nil
	case implied:
		return subs, nil
	default:
		// A length sub-identifier is a uint32. The old guard compared against
		// 0xffffffff as an untyped constant, which does not fit in a 32-bit
		// int — pkg/mib stopped compiling for GOARCH=386 and arm — and could
		// never be true on 64-bit anyway.
		if uint64(len(subs)) > math.MaxUint32 {
			return nil, fmt.Errorf("value too long to index")
		}
		return append([]uint32{uint32(len(subs))}, subs...), nil
	}
}

func parseDottedQuad(s string) ([]uint32, error) {
	fields := strings.Split(s, ".")
	if len(fields) != 4 {
		return nil, fmt.Errorf("%q is not an IPv4 address", s)
	}
	out := make([]uint32, 4)
	for i, f := range fields {
		v, err := strconv.ParseUint(f, 10, 8)
		if err != nil {
			return nil, fmt.Errorf("%q is not an IPv4 address", s)
		}
		out[i] = uint32(v)
	}
	return out, nil
}

// parseHexOctets reads the colon- or hyphen-separated hex displayOctets emits.
//
// Deliberately strict: every group exactly two hex digits, at least two
// groups. "ab" is a two-character STRING index and must stay one, and a
// DisplayString that happens to read "de:ad" is three characters, not two
// octets — requiring the pairs to be exactly two digits each is what keeps
// those apart from a real MAC.
func parseHexOctets(s string) ([]uint32, bool) {
	sep := ""
	switch {
	case strings.Contains(s, ":"):
		sep = ":"
	case strings.Contains(s, "-"):
		sep = "-"
	default:
		return nil, false
	}

	parts := strings.Split(s, sep)
	if len(parts) < 2 {
		return nil, false
	}
	out := make([]uint32, len(parts))
	for i, p := range parts {
		if len(p) != 2 {
			return nil, false
		}
		v, err := strconv.ParseUint(p, 16, 8)
		if err != nil {
			return nil, false
		}
		out[i] = uint32(v)
	}
	return out, true
}
