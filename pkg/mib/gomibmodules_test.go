package mib

import (
	"fmt"
	"math/rand/v2"
	"testing"
)

// brokenQualityMib has an object whose type nothing defines and one whose
// parent nothing defines, under it a second one, and an object that is fine.
const brokenQualityMib = `BROKEN-Q-MIB DEFINITIONS ::= BEGIN
IMPORTS OBJECT-TYPE, Integer32, enterprises FROM SNMPv2-SMI;

qRoot OBJECT IDENTIFIER ::= { enterprises 99960 }

qUntyped OBJECT-TYPE
    SYNTAX      NoSuchType
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "A type nobody defines."
    ::= { qRoot 1 }

qUnplaced OBJECT-TYPE
    SYNTAX      Integer32
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "Under a parent nobody defines."
    ::= { noSuchParent 1 }

qFine OBJECT-TYPE
    SYNTAX      Integer32
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "Fine."
    ::= { qRoot 2 }
END
`

// What resolved to nothing is reported, the object under a parent nothing
// defines included. gosmi kept that one with an empty OID outside the module's
// nodes, where its quality check never looked, so the load succeeded and the
// object was gone without a word. gomib leaves it out too and says so in a
// diagnostic whose message names it (orphanName) — a wording gomib could
// change, which this fails on before the warning starts naming a line instead.
func TestALoadReportsWhatResolvedToNothing(t *testing.T) {
	s, _ := vendorDir(t, map[string]string{"BROKEN-Q-MIB": brokenQualityMib})
	resp := s.LoadWithDiagnostics([]string{"BROKEN-Q-MIB"})
	if len(resp.Diagnostics) != 1 || !resp.Diagnostics[0].Success {
		t.Fatalf("the module did not load: %+v", resp.Diagnostics)
	}
	got := resp.Diagnostics[0].Warnings
	want := qualityDiagnostics([]string{"qUntyped"}, []string{"qUnplaced"})
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("the load reports\n  %v\nwant\n  %v", got, want)
	}
}

// A name several SMIs define is offered from the one that replaced the others,
// whatever order the catalogue lists them in; an ASN.1 root and an ASN.1 type
// are never offered at all.
func TestTheCatalogueOffersTheSMIThatReplacedTheOthers(t *testing.T) {
	cat := gomibSymbols(bundledGomibMib(t))
	want := map[string]string{
		"enterprises": "SNMPv2-SMI", "IpAddress": "SNMPv2-SMI", "TimeTicks": "SNMPv2-SMI",
		"Counter": "RFC1155-SMI", "NetworkAddress": "RFC1155-SMI",
		"iso": "", "ccitt": "", "joint-iso-ccitt": "", "INTEGER": "", "OCTET STRING": "",
	}
	for range 20 {
		for name, module := range want {
			if got := cat.lookup().origin[name]; got != module {
				t.Fatalf("%s is offered from %q, want %q", name, got, module)
			}
		}
		rand.Shuffle(len(cat.Symbols), func(i, j int) { cat.Symbols[i], cat.Symbols[j] = cat.Symbols[j], cat.Symbols[i] })
	}
	for _, root := range []string{"iso", "ccitt", "joint-iso-ccitt"} {
		if !cat.lookup().defined[root] {
			t.Errorf("%s is not a name the catalogue knows", root)
		}
	}
}

// A module under { iso 3 6 1 … } that imports nothing for it is missing no
// import: gomib files iso under SNMPv2-SMI, and taken from there the editor
// asked for `iso FROM SNMPv2-SMI`.
func TestIsoNeedsNoImportFromTheGomibCatalogue(t *testing.T) {
	const module = `ISO-ROOTED-MIB DEFINITIONS ::= BEGIN
IMPORTS OBJECT-TYPE, Integer32 FROM SNMPv2-SMI;
isoRooted OBJECT IDENTIFIER ::= { iso 3 6 1 4 1 99961 }
isoValue OBJECT-TYPE
    SYNTAX      Integer32
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "A value."
    ::= { isoRooted 1 }
END
`
	if missing := CheckImports(module, gomibSymbols(bundledGomibMib(t))); len(missing) != 0 {
		t.Errorf("missing imports reported: %+v", missing)
	}
}
