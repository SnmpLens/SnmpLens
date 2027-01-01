package mib

// Conceptual tables described from a gomib load: Service.Table, DecodeIndexes
// and EncodeIndex, with the rules of RFC 2578 7.7 in table.go.

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	gm "github.com/gosnmp/gomib/mib"
)

// gomibWireType is the ASN.1 type a SET must carry for a column of this type,
// from its base type — which gomib keeps through every textual convention, so a
// TimeStamp is TimeTicks on the wire where gosmi, which has no such base, said
// Gauge32.
func gomibWireType(t *gm.Type) string {
	if t == nil {
		return ""
	}
	switch t.EffectiveBase() {
	case gm.BaseInteger32:
		return "Integer"
	case gm.BaseUnsigned32, gm.BaseGauge32:
		return "Gauge32"
	case gm.BaseCounter32:
		return "Counter32"
	case gm.BaseCounter64:
		return "Counter64"
	case gm.BaseTimeTicks:
		return "TimeTicks"
	case gm.BaseIPAddress:
		return "IpAddress"
	case gm.BaseOpaque:
		return "Opaque"
	case gm.BaseObjectIdentifier:
		return "ObjectIdentifier"
	case gm.BaseOctetString, gm.BaseBits:
		return "OctetString"
	}
	return ""
}

// gomibTable is the table holding oid, which may name the table, its row, a
// column or an instance, and the table's row.
func gomibTable(m *gm.Mib, oid string) (*gm.Node, *gm.Object, error) {
	n, _, err := gomibLookup(m, oid)
	if err != nil {
		return nil, nil, fmt.Errorf("%q is not an OID", oid)
	}
	if n == nil {
		return nil, nil, fmt.Errorf("%s is not in any loaded MIB", oid)
	}
	switch n.Kind() {
	case gm.KindColumn:
		n = n.Parent().Parent()
	case gm.KindRow:
		n = n.Parent()
	case gm.KindTable:
	default:
		return nil, nil, fmt.Errorf("%s is a %s, not a table", oid, gomibKind(n.Kind()))
	}
	table := n.Object()
	if table == nil || table.Entry() == nil {
		return nil, nil, fmt.Errorf("%s has no row", oid)
	}
	return n, table.Entry(), nil
}

// indexParts are the objects of a row's INDEX. EffectiveIndexes follows AUGMENTS, IMPLIED
// included: gosmi's Table.Implied did not, and SnmpLens had to read the flag off the
// augmented row itself.
func indexParts(row *gm.Object) []IndexPart {
	var out []IndexPart
	indexes := row.EffectiveIndexes()
	for i, idx := range indexes {
		part := IndexPart{}
		if idx.Object != nil {
			part.Name = idx.Object.Name()
			part.Oid = idx.Object.OID().String()
			part.Syntax = gomibSyntax(idx.Object)
		} else {
			part.Name, part.Syntax = idx.TypeName, idx.TypeName
		}
		part.Implied = idx.Implied && i == len(indexes)-1
		out = append(out, part)
	}
	return out
}

// gomibTableInfo is Service.Table's answer from gomib.
func gomibTableInfo(m *gm.Mib, oid string) (*TableInfo, error) {
	n, row, err := gomibTable(m, oid)
	if err != nil {
		return nil, err
	}
	info := &TableInfo{Oid: n.OID().String(), Name: n.Name(), RowOid: row.OID().String(), RowName: row.Name()}
	if aug := row.Augments(); aug != nil {
		info.Augments = aug.Name()
	}

	info.Index = indexParts(row)
	for _, part := range info.Index {
		info.Implied = info.Implied || part.Implied
	}

	inIndex := indexNames(row)
	for _, col := range row.Columns() {
		c := TableColumn{
			Name: col.Name(), Oid: col.OID().String(), Access: gomibAccess(col.Access()),
			IsIndex: inIndex[col.Name()], Syntax: gomibSyntax(col), WireType: gomibWireType(col.Type()),
			EnumValues: gomibEnums(col),
		}
		switch col.Access() {
		case gm.AccessReadWrite, gm.AccessReadCreate, gm.AccessWriteOnly:
			c.Writable = true
		}
		if t := col.Type(); t != nil && t.Name() == "RowStatus" {
			info.RowStatusOid = c.Oid
		}
		info.Columns = append(info.Columns, c)
	}
	if len(info.Columns) == 0 {
		return nil, fmt.Errorf("%s has no columns", oid)
	}
	return info, nil
}

// gomibTablesOf is Service.TablesOf's answer from gomib. A walk stays in a table for
// as long as it has rows, so the last one found is asked first.
func gomibTablesOf(m *gm.Mib, oids []string) []TableInfo {
	var out []TableInfo
	seen := map[string]bool{}
	last := ""
	for _, oid := range oids {
		if oid = strings.TrimPrefix(oid, "."); last != "" && strings.HasPrefix(oid, last) {
			continue
		}
		n, _, err := gomibTable(m, oid)
		if err != nil {
			continue
		}
		table := n.OID().String()
		if last = table + "."; seen[table] {
			continue
		}
		seen[table] = true
		if info, err := gomibTableInfo(m, table); err == nil {
			out = append(out, *info)
		}
	}
	return out
}

// gomibTablesAlike is Service.TablesAlike's answer from gomib.
func gomibTablesAlike(m *gm.Mib, t *TableInfo) []TableInfo {
	var out []TableInfo
	seen := map[string]bool{t.Oid: true}
	key := t.IndexKey()
	for _, o := range m.Tables() {
		oid := o.OID().String()
		if seen[oid] || o.Entry() == nil {
			continue
		}
		seen[oid] = true
		if (&TableInfo{Oid: oid, Index: indexParts(o.Entry())}).IndexKey() != key {
			continue
		}
		if info, err := gomibTableInfo(m, oid); err == nil {
			out = append(out, *info)
		}
	}
	return out
}

// indexNames are the names in a row's INDEX, AUGMENTS followed. The table view
// and the MIB tree both ask it which columns are in the INDEX: each with a rule
// of its own, they could answer differently for one column.
func indexNames(row *gm.Object) map[string]bool {
	indexes := row.EffectiveIndexes()
	names := make(map[string]bool, len(indexes))
	for _, idx := range indexes {
		if idx.Object != nil {
			names[idx.Object.Name()] = true
		} else {
			names[idx.TypeName] = true
		}
	}
	return names
}

// gomibIndexType is what decoding and encoding an index object need to know of
// its type: its base through every textual convention, the one size its SIZE
// allows (-1 if not one), and its enumeration.
type gomibIndexType struct {
	// known is false when nothing resolved the type; the object is then read
	// as one number, as it was from gosmi.
	known bool
	base  gm.BaseType
	fixed int
	enums []gm.NamedValue
	// name is the type's own: what an InetAddress is, its base does not say.
	name string
}

// enumShown is a value of its enumeration as it is shown, "unknown" for one it
// does not list, as gosmi's Enum.Name answered.
func (t gomibIndexType) enumShown(v int64) string {
	label := "unknown"
	for _, e := range t.enums {
		if e.Value == v {
			label = e.Label
			break
		}
	}
	return fmt.Sprintf("%s(%d)", label, v)
}

// gomibIndexTypeOf is the type of one object of an INDEX clause.
//
// An SMIv1 INDEX may name a type instead of an object (RFC 1212 4.1.6, an
// INDEX { INTEGER }), which gomib keeps as TypeName: it is looked up, and the
// three ASN.1 types such a clause can name are known without a module.
func gomibIndexTypeOf(m *gm.Mib, e gm.IndexEntry) gomibIndexType {
	if o := e.Object; o != nil {
		if o.Type() == nil {
			return gomibIndexType{fixed: -1}
		}
		return gomibIndexType{known: true, base: o.Type().EffectiveBase(),
			fixed: gomibExactSize(o.EffectiveSizes()), enums: o.EffectiveEnums(), name: o.Type().Name()}
	}
	if t := m.Type(e.TypeName); t != nil {
		return gomibIndexType{known: true, base: t.EffectiveBase(),
			fixed: gomibExactSize(t.EffectiveSizes()), enums: t.EffectiveEnums()}
	}
	switch e.TypeName {
	case "INTEGER":
		return gomibIndexType{known: true, base: gm.BaseInteger32, fixed: -1}
	case "OCTET STRING":
		return gomibIndexType{known: true, base: gm.BaseOctetString, fixed: -1}
	case "OBJECT IDENTIFIER":
		return gomibIndexType{known: true, base: gm.BaseObjectIdentifier, fixed: -1}
	}
	return gomibIndexType{fixed: -1}
}

// gomibExactSize is the one size a SIZE constraint allows, or -1: a single
// range whose two ends are the same number, within exactSize's bound.
func gomibExactSize(sizes []gm.Range) int {
	if len(sizes) != 1 {
		return -1
	}
	lo, okLo := sizes[0].Min.AsInt64()
	hi, okHi := sizes[0].Max.AsInt64()
	if !okLo || !okHi {
		return -1
	}
	return exactSize(lo, hi)
}

// gomibIndex is a row's INDEX as gomib describes it, AUGMENTS followed —
// IMPLIED included, which gosmi lost on an augmenting row.
func gomibIndex(m *gm.Mib, row *gm.Object) []indexObject {
	entries := row.EffectiveIndexes()
	out := make([]indexObject, len(entries))
	typeAt := -1
	for i, e := range entries {
		t := gomibIndexTypeOf(m, e)
		name := e.TypeName
		if e.Object != nil {
			name = e.Object.Name()
		}
		implied := e.Implied && i == len(entries)-1
		out[i] = indexObject{
			name:   name,
			typeAt: -1,
			decode: func(subs []uint32, _ inetKind) (IndexValue, int, error) {
				return gomibDecodeOne(t, subs, implied)
			},
			encode: func(value string, _ inetKind) ([]uint32, error) {
				return gomibEncodeOne(t, value, implied)
			},
		}
		switch t.name {
		case "InetAddressType":
			typeAt = i
		case "InetAddress":
			// The type is that of the addresses after it, until another: a group
			// and its source have one (1 369 addresses of netdisco-mibs are right
			// after theirs, 131 further on, and 82 have none).
			out[i].typeAt = typeAt
			out[i].decode = func(subs []uint32, kind inetKind) (IndexValue, int, error) {
				if len(subs) == 0 {
					return IndexValue{}, 0, errNoSubs
				}
				return readOctets(subs, implied, t.fixed, kind.shown)
			}
			out[i].encode = func(value string, kind inetKind) ([]uint32, error) {
				octets, err := kind.octets(value)
				if err != nil {
					return nil, err
				}
				return withLength(octets, implied, t.fixed)
			}
		}
	}
	return out
}

var (
	errNoSubs  = errors.New("ran out of sub-identifiers")
	errNoValue = errors.New("no value given")
)

// gomibIsInteger reports whether an index of this base is one sub-identifier.
func gomibIsInteger(b gm.BaseType) bool {
	switch b {
	case gm.BaseInteger32, gm.BaseUnsigned32, gm.BaseGauge32, gm.BaseCounter32,
		gm.BaseCounter64, gm.BaseTimeTicks:
		return true
	}
	return false
}

// gomibDecodeOne is decodeOne for a type gomib described: the same rules,
// read off the base type, which carries IpAddress through any textual
// convention rather than recognising it by name.
func gomibDecodeOne(t gomibIndexType, subs []uint32, implied bool) (IndexValue, int, error) {
	if len(subs) == 0 {
		return IndexValue{}, 0, errNoSubs
	}
	switch {
	case !t.known || gomibIsInteger(t.base):
		if t.known && t.base == gm.BaseInteger32 && len(t.enums) > 0 {
			v := int64(subs[0])
			return IndexValue{Display: t.enumShown(v), Sort: float64(v), Numeric: true}, 1, nil
		}
		v := uint64(subs[0])
		return IndexValue{Display: strconv.FormatUint(v, 10), Sort: float64(v), Numeric: true}, 1, nil
	case t.base == gm.BaseObjectIdentifier:
		return readOID(subs, implied)
	case t.base == gm.BaseIPAddress:
		return readOctets(subs, implied, 4, func(b []byte) (string, error) { return displayOctets(true, b), nil })
	case t.base == gm.BaseOctetString, t.base == gm.BaseBits, t.base == gm.BaseOpaque:
		return readOctets(subs, implied, t.fixed, func(b []byte) (string, error) { return displayOctets(false, b), nil })
	}
	return IndexValue{}, 0, fmt.Errorf("cannot index on %s", t.base)
}

// gomibEncodeOne is encodeOne for a type gomib described.
func gomibEncodeOne(t gomibIndexType, value string, implied bool) ([]uint32, error) {
	if value == "" {
		return nil, errNoValue
	}
	switch {
	case !t.known || gomibIsInteger(t.base):
		// Its label, its number, or the two as they are shown.
		for _, e := range t.enums {
			if e.Label == value {
				return []uint32{uint32(e.Value)}, nil
			}
		}
		number := value
		if label, n, both := strings.Cut(value, "("); both && label != "" && len(t.enums) > 0 {
			number = strings.TrimSuffix(n, ")")
		}
		v, err := strconv.ParseUint(number, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("%q is not a number", value)
		}
		if shown := t.enumShown(int64(v)); number != value && value != shown {
			return nil, fmt.Errorf("%q is not a value: %d is %s", value, v, shown)
		}
		return []uint32{uint32(v)}, nil
	case t.base == gm.BaseObjectIdentifier:
		subs, err := parseSubIDs(value)
		if err != nil {
			return nil, err
		}
		return withLength(subs, implied, -1)
	case t.base == gm.BaseIPAddress:
		return parseDottedQuad(value)
	case t.base == gm.BaseOctetString, t.base == gm.BaseBits, t.base == gm.BaseOpaque:
		return withLength(octetsOf(value), implied, t.fixed)
	}
	return nil, fmt.Errorf("cannot index on %s", t.base)
}

// gomibDecodeIndexes is Service.DecodeIndexes's answer from gomib.
func gomibDecodeIndexes(m *gm.Mib, tableOid string, instances []string) []DecodedIndex {
	out := make([]DecodedIndex, len(instances))
	_, row, err := gomibTable(m, tableOid)
	if err != nil {
		// With no MIB there is nothing to decode into. Hand back the raw
		// instance rather than failing, so the table still renders.
		for i, raw := range instances {
			out[i] = DecodedIndex{Raw: raw, Error: err.Error()}
		}
		return out
	}
	index := gomibIndex(m, row)
	for i, raw := range instances {
		out[i] = decodeInstance(index, raw)
	}
	return out
}

// gomibEncodeIndex is Service.EncodeIndex's answer from gomib.
func gomibEncodeIndex(m *gm.Mib, tableOid string, values []string) (string, error) {
	n, row, err := gomibTable(m, tableOid)
	if err != nil {
		return "", err
	}
	return encodeIndex(tableOid, n.Name(), gomibIndex(m, row), values)
}
