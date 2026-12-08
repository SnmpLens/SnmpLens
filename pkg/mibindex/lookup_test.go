package mibindex

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// What the tree carries is what SnmpLens/mib-index signed: an index edited by
// hand, or taken from anywhere else, fails here rather than in a release.
func TestTheEmbeddedIndexIsSigned(t *testing.T) {
	if err := Verify(embeddedIndex, embeddedSignature); err != nil {
		t.Fatalf("the embedded index: %v (take it with go run ./tools/mibindex take)", err)
	}
	l, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Index.Modules) < 10_000 || len(l.Index.Sources) != len(Sources()) {
		t.Errorf("%d modules from %d sources", len(l.Index.Modules), len(l.Index.Sources))
	}
	for i, s := range l.Index.Sources {
		if s.ID != Sources()[i].ID || s.Repo != Sources()[i].Repo {
			t.Errorf("source %d is %s %s; sources.json declares %s %s", i, s.ID, s.Repo, Sources()[i].ID, Sources()[i].Repo)
		}
	}
}

// The question the Workshop exists for, asked of the real index: the OID of
// cpmCPUTotal5minRev is CISCO-PROCESS-MIB's, under CISCO-SMI's start.
func TestTheEmbeddedIndexKnowsWhoDefinesAnOID(t *testing.T) {
	l, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	oid, _ := ParseOID("1.3.6.1.4.1.9.9.109.1.1.1.1.8.1")
	got := l.Under(oid, nil)
	if len(got) < 2 || got[0].Name != "CISCO-PROCESS-MIB" || got[0].Subtree != "1.3.6.1.4.1.9.9.109" {
		t.Fatalf("Under = %v", names(got))
	}
	if !slices.ContainsFunc(got, func(m Match) bool { return m.Name == "CISCO-SMI" && m.Subtree == "1.3.6.1.4.1.9" }) {
		t.Errorf("CISCO-SMI is not among %v", names(got))
	}
	fetch, _, err := l.Closure(got[0].Module, func(m string) bool { return m == "SNMPv2-SMI" || m == "SNMPv2-TC" || m == "SNMPv2-CONF" }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(fetch, func(m Module) bool { return m.Name == "CISCO-SMI" }) {
		t.Errorf("fetching CISCO-PROCESS-MIB does not bring CISCO-SMI: %v", fetch)
	}
}

func names(ms []Match) []string {
	var out []string
	for _, m := range ms {
		out = append(out, fmt.Sprintf("%s@%s(%s)", m.Name, m.Subtree, m.Source))
	}
	return out
}

func TestAnOIDFindsTheModulesOnItsPathDeepestFirst(t *testing.T) {
	l := NewLookup(sample())
	oid, _ := ParseOID("1.3.6.1.4.1.9.9.109.1.1.1.1.8.1")
	got := l.Under(oid, nil)
	if len(got) != 2 {
		t.Fatalf("Under = %v", names(got))
	}
	// Cisco's copy: pysnmp's starts there too, but the engine read it with
	// errors.
	if got[0].Name != "CISCO-PROCESS-MIB" || got[0].Source != "cisco" || got[0].Depth != 9 ||
		!slices.Equal(got[0].Also, []string{"pysnmp"}) {
		t.Errorf("first = %+v", got[0])
	}
	if got[1].Name != "CISCO-SMI" || got[1].Subtree != "1.3.6.1.4.1.9" {
		t.Errorf("second = %+v", got[1])
	}

	// A subtree only one copy has: that copy, whatever the order says.
	oid, _ = ParseOID("1.3.6.1.4.1.9.9.1000.5")
	if got := l.Under(oid, nil); len(got) == 0 || got[0].Source != "pysnmp" || got[0].Subtree != "1.3.6.1.4.1.9.9.1000" {
		t.Errorf("Under(…1000.5) = %v", names(got))
	}
	// An OID no module is on the path of, and one above every start.
	for _, s := range []string{"1.3.6.1.4.1.2636.1", "1.3.6.1.4.1"} {
		oid, _ = ParseOID(s)
		if got := l.Under(oid, nil); len(got) != 0 {
			t.Errorf("Under(%s) = %v", s, names(got))
		}
	}
}

func TestACopyThatLoadsCleanlyIsPreferred(t *testing.T) {
	ix := sample()
	ix.Modules[0].Errors = 3 // Cisco's CISCO-PROCESS-MIB now has errors too
	l := NewLookup(ix)
	oid, _ := ParseOID("1.3.6.1.4.1.9.9.109.1")
	if got := l.Under(oid, nil); got[0].Source != "cisco" {
		t.Errorf("both have errors, so the sources' order decides: %v", names(got))
	}
	ix.Modules[2].Errors = 0
	l = NewLookup(ix)
	if got := l.Under(oid, nil); got[0].Source != "pysnmp" {
		t.Errorf("pysnmp's copy loads cleanly and Cisco's does not: %v", names(got))
	}
}

// lookupOf builds an index of modules given as "source NAME imports…".
func lookupOf(t *testing.T, lines ...string) *Lookup {
	t.Helper()
	ix := &Index{Built: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC), Engine: "test",
		Sources: []BuiltSource{{ID: "a", Repo: "o/a", Commit: strings.Repeat("a", 40)}, {ID: "b", Repo: "o/b", Commit: strings.Repeat("b", 40)}}}
	for i, line := range lines {
		f := strings.Fields(line)
		imports := f[2:]
		slices.Sort(imports)
		ix.Modules = append(ix.Modules, Module{Source: f[0], Name: f[1], Path: "m/" + f[1], SHA256: strings.Repeat("e", 64),
			Size: 10, Imports: imports, Subtrees: []string{fmt.Sprintf("1.3.6.1.4.1.%d", i+1)}})
	}
	slices.SortFunc(ix.Modules, func(x, y Module) int {
		return strings.Compare(x.Source+" "+x.Name, y.Source+" "+y.Name)
	})
	if err := ix.Validate(); err != nil {
		t.Fatal(err)
	}
	return NewLookup(ix)
}

func TestAFetchBringsWhatTheLibraryLacks(t *testing.T) {
	l := lookupOf(t,
		"a ROOT-MIB HELD-MIB DEP-MIB NOWHERE-MIB",
		"a DEP-MIB ROOT-MIB DEEP-MIB", // a loop back to the root
		"a DEEP-MIB",
		"b DEEP-MIB",
		"b ONLY-B-MIB",
		"b DEP-MIB",
	)
	root, _ := l.Module("a", "ROOT-MIB")
	fetch, missing, err := l.Closure(root, func(m string) bool { return m == "HELD-MIB" }, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range fetch {
		got = append(got, m.Source+":"+m.Name)
	}
	// Every import from the importer's own source, though b holds two of them.
	if want := []string{"a:ROOT-MIB", "a:DEP-MIB", "a:DEEP-MIB"}; !slices.Equal(got, want) {
		t.Errorf("fetch = %v, want %v", got, want)
	}
	if !slices.Equal(missing, []string{"NOWHERE-MIB"}) {
		t.Errorf("missing = %v", missing)
	}

	// An import its own source does not hold comes from another.
	l = lookupOf(t, "a ROOT-MIB ONLY-B-MIB", "b ONLY-B-MIB")
	root, _ = l.Module("a", "ROOT-MIB")
	fetch, _, _ = l.Closure(root, func(string) bool { return false }, nil)
	if len(fetch) != 2 || fetch[1].Source != "b" {
		t.Errorf("fetch = %v", fetch)
	}
}

func TestAFetchIsBounded(t *testing.T) {
	var lines []string
	for i := range MaxClosure + 1 {
		lines = append(lines, fmt.Sprintf("a M%03d-MIB M%03d-MIB", i, i+1))
	}
	l := lookupOf(t, lines...)
	root, _ := l.Module("a", "M000-MIB")
	if _, _, err := l.Closure(root, func(string) bool { return false }, nil); !errors.Is(err, ErrTooMany) {
		t.Errorf("a chain of %d modules: %v", MaxClosure+1, err)
	}
}

// The sources asked decide which copy is offered, and a source not asked is
// never offered.
func TestTheSourcesAskedDecideTheCopy(t *testing.T) {
	ix := sample()
	ix.Modules[2].Errors = 0 // both copies of CISCO-PROCESS-MIB now load cleanly
	l := NewLookup(ix)
	oid, _ := ParseOID("1.3.6.1.4.1.9.9.109.1")

	if got := l.Under(oid, []string{"pysnmp", "cisco"}); got[0].Source != "pysnmp" || !slices.Equal(got[0].Also, []string{"cisco"}) {
		t.Errorf("pysnmp first: %v also %v", names(got), got[0].Also)
	}
	// Cisco off: its CISCO-SMI is offered by nobody, and its copy is not also anywhere.
	got := l.Under(oid, []string{"pysnmp"})
	if len(got) != 1 || got[0].Source != "pysnmp" || len(got[0].Also) != 0 {
		t.Errorf("Cisco off: %v also %v", names(got), got[0].Also)
	}
	// Every source off: nothing at all; an unknown or repeated ID changes nothing.
	if got := l.Under(oid, []string{}); len(got) != 0 {
		t.Errorf("no source asked: %v", names(got))
	}
	if got := l.Under(oid, []string{"nowhere", "cisco", "cisco"}); len(got) != 2 || got[0].Source != "cisco" {
		t.Errorf("an unknown ID: %v", names(got))
	}
	// A clean copy still comes before the order.
	ix.Modules[2].Errors = 2
	l = NewLookup(ix)
	if got := l.Under(oid, []string{"pysnmp", "cisco"}); got[0].Source != "cisco" {
		t.Errorf("pysnmp's copy has errors and Cisco's not: %v", names(got))
	}
}

func TestAFetchTakesNothingFromASourceNotAsked(t *testing.T) {
	l := lookupOf(t, "a ROOT-MIB DEP-MIB ONLY-B-MIB", "b DEP-MIB", "b ONLY-B-MIB")
	root, _ := l.Module("a", "ROOT-MIB")
	fetch, missing, err := l.Closure(root, func(string) bool { return false }, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if len(fetch) != 1 || !slices.Equal(missing, []string{"DEP-MIB", "ONLY-B-MIB"}) {
		t.Errorf("fetch %v, missing %v", fetch, missing)
	}
	// Asked, b gives what a lacks.
	fetch, missing, _ = l.Closure(root, func(string) bool { return false }, []string{"b", "a"})
	if len(fetch) != 3 || len(missing) != 0 {
		t.Errorf("fetch %v, missing %v", fetch, missing)
	}
}

func TestAnIndexIsReadInPart(t *testing.T) {
	data := encode(t, sample())
	head, err := Header(data)
	if err != nil || !head.Built.Equal(sample().Built) || len(head.Sources) != 2 || len(head.Modules) != 0 {
		t.Errorf("Header = %+v, %v", head, err)
	}
	_, counts, err := Count(data)
	if err != nil || counts["cisco"] != 2 || counts["pysnmp"] != 1 {
		t.Errorf("Count = %v, %v", counts, err)
	}
	ix, err := WithChecksums(data, map[string]bool{strings.Repeat("c", 64): true, strings.Repeat("f", 64): true})
	if err != nil || len(ix.Modules) != 1 || ix.Modules[0].Name != "CISCO-SMI" {
		t.Errorf("WithChecksums = %+v, %v", ix, err)
	}
	// A header that does not read is refused by all three.
	bad := gz("snmplens-mib-index 2\n\n")
	if _, err := Header(bad); err == nil {
		t.Error("Header read version 2")
	}
	if _, _, err := Count(bad); err == nil {
		t.Error("Count read version 2")
	}
	if _, err := WithChecksums(bad, nil); err == nil {
		t.Error("WithChecksums read version 2")
	}
}
