package mib

import (
	"slices"
	"testing"
)

// nodesByOid is every node of a tree by its OID.
func nodesByOid(tree []*Node) map[string]*Node {
	nodes := map[string]*Node{}
	var walk func([]*Node)
	walk = func(ns []*Node) {
		for _, n := range ns {
			nodes[n.Oid] = n
			walk(n.Children)
		}
	}
	walk(tree)
	return nodes
}

func TestANodeNamesEveryModuleThatDefinesIt(t *testing.T) {
	s, dir := vendorDir(t, nil)
	names, err := ListMibFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	const sysDescr, ifTable, ifName = "1.3.6.1.2.1.1.1", "1.3.6.1.2.1.2.2", "1.3.6.1.2.1.31.1.1.1.1"
	nodes := nodesByOid(s.LoadWithDiagnostics(names).Tree)
	for oid, want := range map[string][]string{
		// The definition in use first: SNMPv2-MIB took over from RFC1213-MIB.
		sysDescr: {"SNMPv2-MIB", "RFC1213-MIB"},
		ifTable:  {"IF-MIB", "RFC1213-MIB"},
		ifName:   {"IF-MIB"},
	} {
		n := nodes[oid]
		if n == nil {
			t.Fatalf("%s is not in the tree", oid)
		}
		if !slices.Equal(n.Modules, want) {
			t.Errorf("%s is defined by %v, want %v", n.Name, n.Modules, want)
		}
	}
	for oid, n := range nodes {
		if len(n.Modules) == 0 {
			t.Errorf("%s %s names no module", oid, n.Name)
		}
	}

	// Switched off, a module is no longer one the node is in, though others
	// may still import from it.
	names = slices.DeleteFunc(names, func(name string) bool { return name == "RFC1213-MIB" })
	n := nodesByOid(s.LoadWithDiagnostics(names).Tree)[ifTable]
	if n == nil || !slices.Equal(n.Modules, []string{"IF-MIB"}) {
		t.Errorf("with RFC1213-MIB switched off, ifTable is %+v", n)
	}
}

// The tree and the table view answer "is this column in the INDEX" apart: the
// two must not differ.
func TestTheTreeAndTheTableAgreeOnIndexColumns(t *testing.T) {
	s, dir := vendorDir(t, map[string]string{"EXAMPLE-CONSTRUCTS-MIB": constructsMib})
	names, err := ListMibFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	nodes := nodesByOid(s.LoadWithDiagnostics(names).Tree)
	indexes := 0
	for _, n := range nodes {
		if n.IsIndex {
			indexes++
		}
		if n.MibType != "Table" {
			continue
		}
		info, err := s.Table(n.Oid)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range info.Columns {
			if node := nodes[c.Oid]; node == nil || node.IsIndex != c.IsIndex {
				t.Errorf("%s.%s: the table says index %v, the tree says %+v", n.Name, c.Name, c.IsIndex, node)
			}
		}
	}
	if indexes == 0 {
		t.Error("no column is an index")
	}
	if !nodes["1.3.6.1.2.1.2.2.1.1"].IsIndex || nodes["1.3.6.1.2.1.2.2.1.2"].IsIndex {
		t.Error("ifIndex is ifTable's index and ifDescr is not")
	}
}
