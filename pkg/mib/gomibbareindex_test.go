package mib

import "testing"

// An SMIv1 INDEX may name a type rather than an object (RFC 1212 4.1.6): the
// instance then carries a value of that type with no object to describe it.
// gosmi refused the whole module; gomib keeps the type's name in the INDEX
// entry, and the instance is split by the rules that type has.
const bareIndexMib = `BARE-INDEX-MIB DEFINITIONS ::= BEGIN
IMPORTS enterprises FROM RFC1155-SMI
        OBJECT-TYPE FROM RFC-1212;

bareTable OBJECT-TYPE
    SYNTAX  SEQUENCE OF BareEntry
    ACCESS  not-accessible
    STATUS  mandatory
    ::= { enterprises 99970 }

bareEntry OBJECT-TYPE
    SYNTAX  BareEntry
    ACCESS  not-accessible
    STATUS  mandatory
    INDEX   { INTEGER, OCTET STRING }
    ::= { bareTable 1 }

BareEntry ::= SEQUENCE { bareValue INTEGER }

bareValue OBJECT-TYPE
    SYNTAX  INTEGER
    ACCESS  read-only
    STATUS  mandatory
    ::= { bareEntry 1 }
END
`

func TestABareTypeIndexDecodes(t *testing.T) {
	g := gomibTables{gomibWithBundled(t, map[string]string{"BARE-INDEX-MIB": bareIndexMib})}
	info, err := g.Table("1.3.6.1.4.1.99970")
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Index) != 2 || info.Index[0].Name != "INTEGER" || info.Index[1].Name != "OCTET STRING" {
		t.Fatalf("INDEX = %+v", info.Index)
	}

	// 7, then "abc" with its length first: an OCTET STRING index that is not
	// IMPLIED and has no fixed size.
	const instance = "7.3.97.98.99"
	got := g.DecodeIndexes(info.Oid, []string{instance})[0]
	if got.Error != "" || len(got.Parts) != 2 || got.Parts[0].Display != "7" || !got.Parts[0].Numeric || got.Parts[1].Display != "abc" {
		t.Errorf("%s decoded as %+v", instance, got)
	}
	enc, err := g.EncodeIndex(info.Oid, []string{"7", "abc"})
	if err != nil || enc != instance {
		t.Errorf("encoded as %q, %v; want %q", enc, err, instance)
	}
}
