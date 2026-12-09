package mibindex

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// otherSource is a second source: IF-MIB, and a module whose names hold
// ifInOctets at their beginning and in their middle.
func otherSource() []SymbolModule {
	// In the order of their names, as a file holds them.
	return []SymbolModule{
		// The module of the first source, again: two sources hold one module.
		{Name: "CISCO-SMI", SHA256: strings.Repeat("c", 64), Symbols: []Symbol{
			{Name: "cisco", Kind: SymbolNode, OID: []uint32{1, 3, 6, 1, 4, 1, 9}},
		}},
		{Name: "EXTRA-MIB", SHA256: strings.Repeat("f", 64), Symbols: []Symbol{
			{Name: "myIfInOctets", Kind: SymbolScalar, OID: []uint32{1, 3, 6, 1, 4, 1, 99991, 1}},
			{Name: "ifInOctetsExtra", Kind: SymbolScalar, OID: []uint32{1, 3, 6, 1, 4, 1, 99991, 2}},
			// A name that differs from IF-MIB's in its case alone.
			{Name: "IfName", Kind: SymbolScalar, OID: []uint32{1, 3, 6, 1, 4, 1, 99991, 3}},
		}},
		{Name: "IF-MIB", SHA256: strings.Repeat("e", 64), Symbols: []Symbol{
			{Name: "InterfaceIndex", Kind: SymbolTextualConvention},
			{Name: "ifInOctets", Kind: SymbolColumn, OID: []uint32{1, 3, 6, 1, 2, 1, 2, 2, 1, 10}},
			{Name: "ifName", Kind: SymbolColumn, OID: []uint32{1, 3, 6, 1, 2, 1, 31, 1, 1, 1, 1}},
		}},
	}
}

// searchOf builds a search from sources, each read through its file as a
// copy of SnmpLens reads it, and gives back every symbol in the order it was
// added.
func searchOf(t testing.TB, sources map[string][]SymbolModule, order ...string) (*SymbolSearch, []Symbol) {
	t.Helper()
	b := NewSymbolSearchBuilder()
	var all []Symbol
	for _, id := range order {
		file := sampleSymbols()
		file.Source.ID = id
		file.Modules = sources[id]
		if err := b.Source(id); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadSymbols(bytes.NewReader(encodeSymbols(t, file)), func(m SymbolModule) error {
			all = append(all, m.Symbols...)
			return b.Add(m)
		}); err != nil {
			t.Fatal(err)
		}
	}
	return b.Build(), all
}

func twoSources(t testing.TB) (*SymbolSearch, []Symbol) {
	return searchOf(t, map[string][]SymbolModule{"cisco": sampleSymbols().Modules, "librenms": otherSource()}, "cisco", "librenms")
}

func hitsOf(hits []SymbolHit) string {
	var out []string
	for _, h := range hits {
		out = append(out, fmt.Sprintf("%s/%s:%s:%d:%d", h.Source, h.Module, h.Name, h.Match, h.Count))
	}
	return strings.Join(out, " ")
}

func TestEverySymbolIsFoundWithItsOID(t *testing.T) {
	s, all := twoSources(t)
	if s.Len() != len(all) || s.Names() != 19 || !slices.Equal(s.Sources(), []string{"cisco", "librenms"}) {
		t.Fatalf("%d symbols, %d names, sources %v", s.Len(), s.Names(), s.Sources())
	}
	for g, sym := range all {
		if got := s.OID(uint32(g)); !slices.Equal(got, sym.OID) || (got == nil) != (sym.OID == nil) {
			t.Errorf("%s: OID %v, not %v", sym.Name, got, sym.OID)
		}
		found := false
		for _, h := range s.Find(sym.Name, nil) {
			found = found || (h.Name == sym.Name && h.Kind == sym.Kind && h.Match == MatchExact)
		}
		if !found {
			t.Errorf("%s is not found by its name", sym.Name)
		}
	}
	if s.OID(uint32(len(all))) != nil {
		t.Error("a symbol past the last has an OID")
	}
}

func TestASearchFindsModulesByTheirSymbols(t *testing.T) {
	s, _ := twoSources(t)
	for _, c := range []struct{ q, want string }{
		// The name whole first, then those it begins, then the rest; a module
		// once, with how many of its names match.
		{"ifInOctets", "librenms/IF-MIB:ifInOctets:0:1 librenms/EXTRA-MIB:ifInOctetsExtra:1:2"},
		// Whatever the case, given back as the file writes it.
		{"CPMcpuTOTAL5MINREV", "cisco/CISCO-PROCESS-MIB:cpmCPUTotal5minRev:0:1"},
		{"5minrev", "cisco/CISCO-PROCESS-MIB:cpmCPUTotal5minRev:2:1"},
		// An exact name and a longer one, in one module: the exact one.
		{"cpmcpualias", "cisco/CISCO-PROCESS-MIB:cpmCPUAlias:0:2"},
		// Two names differing in case alone are both exact.
		{"IFNAME", "librenms/EXTRA-MIB:IfName:0:1 librenms/IF-MIB:ifName:0:1"},
		// A module two sources hold is a hit in each.
		// CiscoNetworkAddress begins with it too, in the same module.
		{"cisco", "cisco/CISCO-SMI:cisco:0:2 librenms/CISCO-SMI:cisco:0:1 cisco/CISCO-PROCESS-MIB:ciscoProcessMIB:1:2"},
		// Types, which have no OID, are found as the rest are.
		{"processname", "cisco/CISCO-PROCESS-MIB:ProcessName:0:1"},
		{"nothing-like-it", ""},
		{"", ""},
		{"if\nIn", ""},
	} {
		if got := hitsOf(s.Find(c.q, nil)); got != c.want {
			t.Errorf("%q:\n got %s\nwant %s", c.q, got, c.want)
		}
	}
	onlyLibreNMS := func(id string) bool { return id == "librenms" }
	if got := hitsOf(s.Find("cisco", onlyLibreNMS)); got != "librenms/CISCO-SMI:cisco:0:1" {
		t.Errorf("one source kept: %s", got)
	}
	h := s.Find("5minrev", nil)[0]
	if got := FormatOID(s.OID(h.Symbol)); got != "1.3.6.1.4.1.9.9.109.1.1.1.1.10" || h.Kind != SymbolColumn {
		t.Errorf("cpmCPUTotal5minRev at %s, a %s", got, h.Kind)
	}
}

func TestAnEmptySearchFindsNothing(t *testing.T) {
	s := NewSymbolSearchBuilder().Build()
	if s.Len() != 0 || s.Names() != 0 || s.Find("if", nil) != nil || s.OID(0) != nil {
		t.Error("an empty search found something")
	}
	b := NewSymbolSearchBuilder()
	if b.Add(SymbolModule{Name: "IF-MIB"}) == nil {
		t.Error("a module was added before its source")
	}
	b.Source("cisco")
	if b.Source("cisco") == nil {
		t.Error("a source was added twice")
	}
}

// Over many modules of random OIDs, each symbol's OID is read back from its
// module's first: the deltas are the file's, so this is the file's order and
// nothing else.
func TestManyOIDsReadBack(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	var modules []SymbolModule
	for m := range 200 {
		mod := SymbolModule{Name: fmt.Sprintf("M%03d-MIB", m), SHA256: strings.Repeat("a", 64)}
		for i := range r.IntN(60) {
			sym := Symbol{Name: fmt.Sprintf("s%dx%d", m, i), Kind: SymbolScalar}
			if r.IntN(8) == 0 {
				sym.Kind = SymbolType
			} else {
				sym.OID = []uint32{1, 3, 6}
				for range r.IntN(12) {
					sym.OID = append(sym.OID, uint32(r.IntN(4)))
				}
				if r.IntN(10) == 0 {
					sym.OID = append(sym.OID, r.Uint32())
				}
			}
			mod.Symbols = append(mod.Symbols, sym)
		}
		slices.SortFunc(mod.Symbols, CompareSymbols)
		mod.Symbols = slices.CompactFunc(mod.Symbols, func(a, b Symbol) bool { return CompareSymbols(a, b) == 0 })
		modules = append(modules, mod)
	}
	s, all := searchOf(t, map[string][]SymbolModule{"pysnmp": modules}, "pysnmp")
	for g, sym := range all {
		if got := s.OID(uint32(g)); !slices.Equal(got, sym.OID) {
			t.Fatalf("%s: OID %v, not %v", sym.Name, got, sym.OID)
		}
	}
}
